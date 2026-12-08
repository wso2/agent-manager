// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/clients/auditstoresvc"
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/spec"
)

// ErrAuditQueryDisabled is returned when the deployment has not enabled the
// audit query API (AUDIT_QUERY_ENABLED).
var ErrAuditQueryDisabled = errors.New("audit query is not enabled")

// ErrAuditRateLimited is returned when the caller's organization has used its
// audit search budget (AUDIT_QUERY_RATE_LIMIT_PER_MINUTE).
var ErrAuditRateLimited = errors.New("too many audit searches for this organization; try again shortly")

// ErrAuditStoreUnavailable is returned when the log store cannot be queried or
// answers with something unusable. Callers report it without detail.
var ErrAuditStoreUnavailable = errors.New("audit store unavailable")

// AuditQueryService reads the org's audit trail.
//
// Every read is recorded as exactly one audit:read record carrying both the
// search as sent and the HTTP status the caller received. ListEvents records a
// read that reached the service; RecordRejectedRead records one the controller
// refused before it got here (an unparseable limit, sort or time). Either way
// the route's envelope record is suppressed, so the trail never holds a second,
// filter-less record of the same request.
type AuditQueryService interface {
	ListEvents(ctx context.Context, q AuditQuery) (*spec.AuditEventListResponse, error)
	RecordRejectedRead(ctx context.Context, q AuditQuery, reason *AuditParamError)
}

// AuditParamError is a request parameter the controller could not parse. Its
// message is safe to return to the caller.
type AuditParamError struct {
	Param   string
	Message string
}

func (e *AuditParamError) Error() string { return e.Message }

// Unwrap makes a parameter error an invalid query, so it maps to 400.
func (e *AuditParamError) Unwrap() error { return ErrAuditInvalidQuery }

// AuditQueryStatus is the HTTP status a ListEvents result is answered with.
// The controller answers with it and the audit:read record carries it, so the
// two cannot disagree.
func AuditQueryStatus(err error) int {
	switch {
	case err == nil:
		return http.StatusOK
	case errors.Is(err, ErrAuditInvalidQuery):
		return http.StatusBadRequest
	case errors.Is(err, ErrAuditQueryDisabled):
		return http.StatusServiceUnavailable
	case errors.Is(err, ErrAuditRateLimited):
		return http.StatusTooManyRequests
	case errors.Is(err, ErrAuditStoreUnavailable):
		return http.StatusBadGateway
	default:
		return http.StatusInternalServerError
	}
}

type auditQueryService struct {
	enabled           bool
	namespaceFallback bool
	// searchTimeout is sent in the search body so OpenSearch abandons a query
	// the client has stopped waiting for; zero sends none.
	searchTimeout time.Duration
	limiter       *auditOrgLimiter
	store         auditstoresvc.AuditStoreClient
	resolver      AuditAgentResolver
	now           func() time.Time
	logger        *slog.Logger
}

// NewAuditQueryService creates the service. store is nil when the API is
// disabled.
func NewAuditQueryService(
	cfg config.Config, store auditstoresvc.AuditStoreClient, resolver AuditAgentResolver, logger *slog.Logger,
) AuditQueryService {
	return &auditQueryService{
		enabled:           cfg.AuditQuery.Enabled && store != nil,
		namespaceFallback: cfg.AuditQuery.GatewayNamespaceFallback,
		searchTimeout:     auditServerTimeout(cfg.AuditQuery.RequestTimeoutSeconds),
		limiter:           newAuditOrgLimiter(cfg.AuditQuery.RateLimitPerMinute),
		store:             store,
		resolver:          resolver,
		now:               time.Now,
		logger:            logger,
	}
}

// osSearchResponse is the part of an OpenSearch _search response this
// service reads.
type osSearchResponse struct {
	TimedOut bool `json:"timed_out"`
	Shards   struct {
		Failed int `json:"failed"`
	} `json:"_shards"`
	Hits struct {
		Total struct {
			Value    int64  `json:"value"`
			Relation string `json:"relation"`
		} `json:"total"`
		Hits []struct {
			ID     string            `json:"_id"`
			Source json.RawMessage   `json:"_source"`
			Sort   []json.RawMessage `json:"sort"`
		} `json:"hits"`
	} `json:"hits"`
	Aggregations struct {
		Categories struct {
			Buckets map[string]struct {
				DocCount int64 `json:"doc_count"`
			} `json:"buckets"`
		} `json:"categories"`
	} `json:"aggregations"`
}

func (s *auditQueryService) ListEvents(ctx context.Context, q AuditQuery) (*spec.AuditEventListResponse, error) {
	var resp *spec.AuditEventListResponse
	var err error
	switch {
	case !s.enabled:
		err = ErrAuditQueryDisabled
	case !s.limiter.allow(q.OUID):
		err = ErrAuditRateLimited
	default:
		resp, err = s.listEvents(ctx, &q)
	}
	recordAuditRead(ctx, &q, resp, err, "")
	return resp, err
}

func (s *auditQueryService) RecordRejectedRead(ctx context.Context, q AuditQuery, reason *AuditParamError) {
	param := ""
	err := error(ErrAuditInvalidQuery)
	if reason != nil {
		param = reason.Param
		err = reason
	}
	recordAuditRead(ctx, &q, nil, err, param)
}

// auditSearchDetailMax bounds the recorded search text. A valid query is
// already this short; a rejected one is recorded as sent, so it can be longer.
const auditSearchDetailMax = 256

// recordAuditRead records a search of the audit trail: which filters were
// used and how many records came back, so "who searched for agent X" can be
// answered from the trail itself. Fail-open: a read discloses records but
// creates nothing, so refusing it when the recorder is down would cost more
// than it protects.
//
// q is the query after Normalize when that succeeded, so the time range is the
// effective one (defaults applied); a rejected query is recorded as sent. The cursor value is never recorded, only
// whether one was sent. The record carries the HTTP status the caller got, and
// replaces the route's envelope record (audit.Skip), so one read is one record.
// rejectedParam names the parameter the controller could not parse, if any.
func recordAuditRead(ctx context.Context, q *AuditQuery, resp *spec.AuditEventListResponse, err error, rejectedParam string) {
	search := q.Search
	truncated := false
	if r := []rune(search); len(r) > auditSearchDetailMax {
		search = string(r[:auditSearchDetailMax])
		truncated = true
	}
	sort := "desc"
	if q.Ascending {
		sort = "asc"
	}
	opts := []audit.Option{
		audit.Org(q.OUID),
		audit.OrgHandle(q.OrgHandle),
		audit.Detail("categories", nonNilStrings(q.Categories)),
		audit.Detail("agents", nonNilStrings(q.Agents)),
		audit.Detail("outcomes", nonNilStrings(q.Outcomes)),
		audit.Detail("project", q.Project),
		audit.Detail("environment", q.Environment),
		audit.Detail("actor", q.Actor),
		audit.Detail("search", search),
		audit.Detail("searchTruncated", truncated),
		audit.Detail("limit", q.Limit),
		audit.Detail("sort", sort),
		audit.Detail("cursorUsed", q.Cursor != ""),
		audit.Result(auditReadResultError(err)),
		// After Result: the outcome follows the status the caller received.
		audit.Status(AuditQueryStatus(err)),
	}
	if rejectedParam != "" {
		opts = append(opts, audit.Detail("rejectedParameter", rejectedParam))
	}
	if !q.Start.IsZero() {
		opts = append(opts, audit.Detail("startTime", q.Start.UTC().Format(time.RFC3339)))
	}
	if !q.End.IsZero() {
		opts = append(opts, audit.Detail("endTime", q.End.UTC().Format(time.RFC3339)))
	}
	resultCount := 0
	if resp != nil {
		resultCount = len(resp.Events)
		opts = append(opts, audit.Detail("totalMatched", resp.Total))
	}
	opts = append(opts, audit.Detail("resultCount", resultCount))
	audit.Record(ctx, audit.ActionAuditRead, opts...)
	audit.Skip(ctx)
}

// auditReadResultError reduces a query error to what the record may carry. A
// store error wraps the transport cause (hosts, index names), which the caller
// is never shown and the trail does not need either.
func auditReadResultError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrAuditInvalidQuery), errors.Is(err, ErrAuditQueryDisabled), errors.Is(err, ErrAuditRateLimited):
		return err
	case errors.Is(err, ErrAuditStoreUnavailable):
		return ErrAuditStoreUnavailable
	default:
		return errAuditReadInternal
	}
}

var errAuditReadInternal = errors.New("audit query failed")

// listEvents runs the query. q is replaced by its normalised form only when
// normalisation succeeds, so a rejected query is recorded as the caller sent it.
func (s *auditQueryService) listEvents(ctx context.Context, q *AuditQuery) (*spec.AuditEventListResponse, error) {
	normalized := *q
	if err := normalized.Normalize(s.now()); err != nil {
		return nil, err
	}
	*q = normalized

	idx, err := s.resolver.Index(ctx, q.OUID)
	if err != nil {
		return nil, fmt.Errorf("build audit agent index: %w", err)
	}

	body, err := buildAuditSearchBody(q, idx, s.namespaceFallback)
	if err != nil {
		return nil, err
	}
	if s.searchTimeout > 0 {
		// A search that hits it comes back timed_out and is rejected below.
		body["timeout"] = fmt.Sprintf("%dms", s.searchTimeout.Milliseconds())
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("encode audit search: %w", err)
	}

	raw, err := s.store.Search(ctx, payload)
	if err != nil {
		s.logger.Error("audit store search failed", "ouID", q.OUID, "error", err)
		return nil, fmt.Errorf("%w: %w", ErrAuditStoreUnavailable, err)
	}

	var resp osSearchResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		s.logger.Error("audit store returned an unreadable response", "ouID", q.OUID, "error", err)
		return nil, fmt.Errorf("%w: decode search response: %w", ErrAuditStoreUnavailable, err)
	}
	// A timed-out or partially failed search would silently omit records; an
	// audit trail that may be missing entries must not pass as complete.
	if resp.TimedOut || resp.Shards.Failed > 0 {
		s.logger.Error("audit store search incomplete", "ouID", q.OUID, "timedOut", resp.TimedOut, "failedShards", resp.Shards.Failed)
		return nil, fmt.Errorf("%w: incomplete search result", ErrAuditStoreUnavailable)
	}

	hits := resp.Hits.Hits
	hasMore := len(hits) > q.Limit
	if hasMore {
		hits = hits[:q.Limit]
	}

	events := make([]spec.AuditEvent, 0, len(hits))
	for _, h := range hits {
		doc := map[string]any{}
		dec := json.NewDecoder(bytes.NewReader(h.Source))
		dec.UseNumber()
		if err := dec.Decode(&doc); err != nil {
			// One unreadable document must not hide the rest of the page.
			s.logger.Warn("skipping unreadable audit document", "ouID", q.OUID, "id", h.ID, "error", err)
			doc = map[string]any{}
		}
		events = append(events, normalizeAuditDocument(h.ID, doc, idx))
	}

	nextCursor := *spec.NewNullableString(nil)
	if hasMore && len(hits) > 0 {
		cur, err := encodeAuditCursor(hits[len(hits)-1].Sort, q.Ascending)
		if err != nil {
			return nil, err
		}
		nextCursor = *spec.NewNullableString(&cur)
	}

	relation := "eq"
	if resp.Hits.Total.Relation == "gte" {
		relation = "gte"
	}
	buckets := resp.Aggregations.Categories.Buckets
	counts := spec.NewAuditCategoryCounts(
		buckets[AuditCategoryOperational].DocCount,
		buckets[AuditCategoryLLM].DocCount,
		buckets[AuditCategoryMCP].DocCount,
		buckets[AuditCategoryA2A].DocCount,
		buckets[AuditCategoryOther].DocCount,
	)
	return spec.NewAuditEventListResponse(events, nextCursor, resp.Hits.Total.Value, relation, *counts), nil
}

// auditServerTimeout is the search body's timeout: one second inside the
// client's, so the store gives up first and says so (timed_out) rather than
// running on after the client has disconnected.
func auditServerTimeout(clientSeconds int) time.Duration {
	if clientSeconds <= 0 {
		return 0
	}
	if clientSeconds == 1 {
		return 500 * time.Millisecond
	}
	return time.Duration(clientSeconds-1) * time.Second
}

// auditOrgLimiter is a token bucket per organization. Searches are bounded per
// org, not per caller: the store is shared by every org, and one org's users
// or scripts together must not be able to load it.
type auditOrgLimiter struct {
	mu        sync.Mutex
	perMinute int
	burst     int
	orgs      map[string]*auditOrgBucket
	lastSweep time.Time
	now       func() time.Time
}

type auditOrgBucket struct {
	limiter  *rate.Limiter
	lastUsed time.Time
}

// auditLimiterIdle is how long an org's bucket is kept after its last search.
const auditLimiterIdle = 10 * time.Minute

func newAuditOrgLimiter(perMinute int) *auditOrgLimiter {
	if perMinute <= 0 {
		return nil
	}
	// A page load issues two searches (list and counts) and Load more one per
	// click; a burst of a quarter of the minute's budget absorbs that.
	burst := perMinute / 4
	if burst < 5 {
		burst = 5
	}
	return &auditOrgLimiter{perMinute: perMinute, burst: burst, orgs: map[string]*auditOrgBucket{}, now: time.Now}
}

// allow reports whether the org may search now. A nil limiter allows all.
func (l *auditOrgLimiter) allow(ouID string) bool {
	if l == nil {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if now.Sub(l.lastSweep) >= auditLimiterIdle {
		l.lastSweep = now
		for id, b := range l.orgs {
			if now.Sub(b.lastUsed) >= auditLimiterIdle {
				delete(l.orgs, id)
			}
		}
	}
	b, ok := l.orgs[ouID]
	if !ok {
		b = &auditOrgBucket{limiter: rate.NewLimiter(rate.Limit(float64(l.perMinute)/60), l.burst)}
		l.orgs[ouID] = b
	}
	b.lastUsed = now
	return b.limiter.AllowN(now, 1)
}
