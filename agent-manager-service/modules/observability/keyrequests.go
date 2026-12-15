// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs LLC licenses this file to you under the Apache License,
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

package observability

import (
	"context"
	"database/sql/driver"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/spankeyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// keyRequestsTable holds the calls waiting for a span key.
const keyRequestsTable = "mod_observability_key_requests"

const (
	// permAgentTokenManage is the core permission the core's agent key route
	// checks; a span key needs the same.
	permAgentTokenManage = "agent:token_manage"
	// auditSpanKeyCreate is the span key route's audit action.
	auditSpanKeyCreate = "span_key:create"
	// keyWait is how long the span key route waits for the data plane.
	keyWait = 10 * time.Second
	// keyPoll is how often a waiting call reads its row.
	keyPoll = 200 * time.Millisecond
	// keyRequestLease is how long a leased key request is the leaseholder's.
	keyRequestLease = 10 * time.Second
	// keyRequestMaxAge is the age past which a lease drops a key request: no
	// call waits that long.
	keyRequestMaxAge = time.Minute
	// maxWaitingKeyRequests caps an organization's waiting key requests: their
	// slots run from 0 to one less; cancels take slots from it up.
	maxWaitingKeyRequests = 20
	// defaultKeyLifetime is a span key's lifetime when the caller names none,
	// as the core's agent key's default.
	defaultKeyLifetime = 90 * 24 * time.Hour
	// maxSealedKey caps a returned sealed key, base64url.
	maxSealedKey = 8 << 10
	// defaultEnvironment is the only environment; span keys name it.
	defaultEnvironment = "default"
)

// keyRequest is a call waiting for an agent's span key or a gateway key, or
// a gateway key cancel, by Kind. SealedKey is the signed key sealed to
// SealKey, whose private half only the waiting call holds.
type keyRequest struct {
	ID              string     `gorm:"column:id;primaryKey"`
	Kind            string     `gorm:"column:kind"`
	OrgID           string     `gorm:"column:org_id"`
	Slot            int        `gorm:"column:slot"`
	ProjectID       nullID     `gorm:"column:project_id"`
	AgentID         nullID     `gorm:"column:agent_id"`
	EnvironmentID   nullID     `gorm:"column:environment_id"`
	GatewayID       nullID     `gorm:"column:gateway_id"`
	KeyID           nullID     `gorm:"column:key_id"`
	Organization    string     `gorm:"column:organization"`
	Project         string     `gorm:"column:project"`
	Agent           string     `gorm:"column:agent"`
	LifetimeSeconds int64      `gorm:"column:lifetime_seconds"`
	SealKey         string     `gorm:"column:seal_key"`
	SealedKey       *string    `gorm:"column:sealed_key"`
	ClaimedBy       *string    `gorm:"column:claimed_by"`
	ClaimedUntil    *time.Time `gorm:"column:claimed_until"`
	CreatedAt       time.Time  `gorm:"column:created_at"`
}

func (keyRequest) TableName() string { return keyRequestsTable }

// nullID is an ID column that is NULL when empty: the IDs a kind of key
// request doesn't use.
type nullID string

// Value writes an empty ID as NULL.
func (id nullID) Value() (driver.Value, error) {
	if id == "" {
		return nil, nil //nolint:nilnil // a nil value is NULL
	}
	return string(id), nil
}

// Scan reads NULL as empty.
func (id *nullID) Scan(v any) error {
	switch x := v.(type) {
	case nil:
		*id = ""
	case string:
		*id = nullID(x)
	case []byte:
		*id = nullID(x)
	default:
		return fmt.Errorf("an ID column holds a %T", v)
	}
	return nil
}

// keyRequests passes key requests to observability-query: a call writes a
// row and waits on it, observability-query leases the row, signs the key and
// returns it sealed; a gateway key cancel waits in its row until
// observability-query confirms it. amp never calls the data plane and never
// signs.
type keyRequests struct {
	db   func() *gorm.DB
	core modkit.CoreAPI
	log  *slog.Logger
	wait time.Duration
	poll time.Duration
}

var (
	_ spankeyv1.Issuer        = keyRequests{}
	_ spankeyv1.GatewayIssuer = gatewayKeys{}
)

// AgentKey writes a key request for the agent and waits for its key.
func (k keyRequests) AgentKey(ctx context.Context, req spankeyv1.AgentKeyRequest) (spankeyv1.Key, error) {
	key, _, err := k.agentKey(ctx, req)
	return key, err
}

// agentKey is AgentKey, also returning the agent it looked up.
func (k keyRequests) agentKey(ctx context.Context, req spankeyv1.AgentKeyRequest) (spankeyv1.Key, modkit.Agent, error) {
	lifetime := req.Lifetime
	if lifetime == 0 {
		lifetime = defaultKeyLifetime
	}
	orgID, ok := orgKey(req.OrgID)
	switch {
	case !ok:
		return spankeyv1.Key{}, modkit.Agent{}, fmt.Errorf("%w: the caller names no organization", spankeyv1.ErrInvalid)
	case req.Project == "" || req.Agent == "":
		return spankeyv1.Key{}, modkit.Agent{}, fmt.Errorf("%w: a project and an agent are required", spankeyv1.ErrInvalid)
	case lifetime < time.Second || lifetime > obsproto.MaxKeyLifetime:
		return spankeyv1.Key{}, modkit.Agent{}, fmt.Errorf("%w: the lifetime must be from a second to 10 years", spankeyv1.ErrInvalid)
	}
	org, err := k.core.GetOrg(ctx, req.OrgID)
	if errors.Is(err, modkit.ErrNotFound) {
		return spankeyv1.Key{}, modkit.Agent{}, spankeyv1.ErrNotFound
	}
	if err != nil {
		return spankeyv1.Key{}, modkit.Agent{}, fmt.Errorf("looking up the organization: %w", err)
	}
	agent, err := k.core.GetAgentByName(ctx, req.OrgID, req.Project, req.Agent)
	if errors.Is(err, modkit.ErrNotFound) {
		return spankeyv1.Key{}, modkit.Agent{}, spankeyv1.ErrNotFound
	}
	if err != nil {
		return spankeyv1.Key{}, modkit.Agent{}, fmt.Errorf("looking up the agent: %w", err)
	}
	env, err := k.core.GetEnvironmentByName(ctx, req.OrgID, defaultEnvironment)
	if err != nil {
		return spankeyv1.Key{}, agent, fmt.Errorf("looking up the default environment: %w", err)
	}
	pair, err := obsproto.NewSealPair()
	if err != nil {
		return spankeyv1.Key{}, agent, err
	}
	row := keyRequest{
		ID: uuid.NewString(), Kind: obsproto.KeyKindAgent,
		OrgID: orgID, ProjectID: nullID(agent.ProjectID), AgentID: nullID(agent.ID), EnvironmentID: nullID(env.ID),
		Organization: org.Handle, Project: agent.ProjectName, Agent: agent.Name,
		LifetimeSeconds: int64(lifetime / time.Second), SealKey: pair.Public(), CreatedAt: dbx.Now(),
	}
	if err := k.insert(ctx, row); err != nil {
		return spankeyv1.Key{}, agent, err
	}
	defer k.drop(ctx, row.ID)
	token, err := k.await(ctx, row.ID, pair)
	if err != nil {
		return spankeyv1.Key{}, agent, err
	}
	key, err := checkKey(token, row)
	if err != nil {
		k.log.ErrorContext(ctx, "observability: the data plane returned a span key that doesn't name the agent",
			"request", row.ID, "org", row.OrgID, "agent", row.AgentID, "error", err)
		return spankeyv1.Key{}, agent, errors.New("the data plane returned a key for another agent")
	}
	k.log.InfoContext(ctx, "observability: made a span key", "request", row.ID, "org", row.OrgID,
		"project", row.Project, "agent", row.Agent, "expiresAt", key.ExpiresAt)
	return key, agent, nil
}

// insert writes row, a waiting request, into a free slot of its
// organization, after dropping the organization's waiting requests older than
// a minute; with every slot taken it returns ErrBusy. The unique (org_id,
// slot) holds the cap across concurrent calls and amp-api copies: a slot
// another call took in between is skipped.
func (k keyRequests) insert(ctx context.Context, row keyRequest) error {
	db := k.db().WithContext(ctx)
	if err := db.Where("org_id = ? AND kind <> ? AND created_at < ?", row.OrgID, obsproto.KeyKindGatewayCancel,
		row.CreatedAt.Add(-keyRequestMaxAge)).Delete(&keyRequest{}).Error; err != nil {
		return fmt.Errorf("dropping old key requests: %w", err)
	}
	var slots []int
	if err := db.Model(&keyRequest{}).Where("org_id = ? AND slot < ?", row.OrgID, maxWaitingKeyRequests).
		Pluck("slot", &slots).Error; err != nil {
		return fmt.Errorf("reading waiting key requests: %w", err)
	}
	taken := make(map[int]bool, len(slots))
	for _, s := range slots {
		taken[s] = true
	}
	for slot := range maxWaitingKeyRequests {
		if taken[slot] {
			continue
		}
		row.Slot = slot
		inserted, err := dbx.InsertIfAbsent(db, &row)
		if err != nil {
			return fmt.Errorf("writing the key request: %w", err)
		}
		if inserted {
			return nil
		}
	}
	return spankeyv1.ErrBusy
}

// await reads the row until its sealed key is there, then opens it; it gives
// up when ctx ends or the wait runs out.
func (k keyRequests) await(ctx context.Context, id string, pair obsproto.SealPair) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, k.wait)
	defer cancel()
	t := time.NewTicker(k.poll)
	defer t.Stop()
	for {
		var row keyRequest
		err := k.db().WithContext(ctx).Select("sealed_key").Where("id = ?", id).Take(&row).Error
		switch {
		case ctx.Err() != nil:
			return "", spankeyv1.ErrNoAnswer
		case errors.Is(err, gorm.ErrRecordNotFound):
			return "", spankeyv1.ErrNoAnswer
		case err != nil:
			return "", fmt.Errorf("reading the key request: %w", err)
		case row.SealedKey != nil:
			key, err := pair.Open(id, *row.SealedKey)
			if err != nil {
				return "", err
			}
			return string(key), nil
		}
		select {
		case <-ctx.Done():
			return "", spankeyv1.ErrNoAnswer
		case <-t.C:
		}
	}
}

// drop deletes the request row, even when the caller has gone.
func (k keyRequests) drop(ctx context.Context, id string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := k.db().WithContext(ctx).Where("id = ?", id).Delete(&keyRequest{}).Error; err != nil {
		k.log.ErrorContext(ctx, "observability: deleting a key request failed; a lease drops it within a minute",
			"request", id, "error", err)
	}
}

// checkKey reads the times of token, a key the data plane signed, and checks
// that it names the requested agent. The signature is the collector's to check.
func checkKey(token string, row keyRequest) (spankeyv1.Key, error) {
	var c struct {
		jwt.RegisteredClaims
		OrgID       string `json:"org_id"`
		ProjectUID  string `json:"project_uid"`
		AgentUID    string `json:"component_uid"`
		Environment string `json:"environment_uid"`
	}
	if _, _, err := jwt.NewParser().ParseUnverified(token, &c); err != nil {
		return spankeyv1.Key{}, errors.New("not a JWT")
	}
	if c.OrgID != row.OrgID || c.ProjectUID != string(row.ProjectID) || c.AgentUID != string(row.AgentID) ||
		c.Environment != string(row.EnvironmentID) || c.Issuer != obsproto.AgentKeyIssuer || c.IssuedAt == nil || c.ExpiresAt == nil {
		return spankeyv1.Key{}, errors.New("its claims don't match the request")
	}
	return spankeyv1.Key{Token: token, IssuedAt: c.IssuedAt.Time, ExpiresAt: c.ExpiresAt.Time}, nil
}

// spanKeyBody is the span key route's body: only the lifetime.
type spanKeyBody struct {
	ExpiresIn string `json:"expires_in"`
}

// spanKeyResponse is a span key, as the core's agent key route answers.
type spanKeyResponse struct {
	Token     string `json:"token"`
	ExpiresAt int64  `json:"expires_at"`
	IssuedAt  int64  `json:"issued_at"`
	TokenType string `json:"token_type"`
}

// createSpanKey serves POST /observability/agents/{agentName}/span-key: a
// span key for an agent of the caller's organization, signed by the data
// plane, returned once. The organization is the caller's token's.
func (k keyRequests) createSpanKey(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	project, agentName := r.URL.Query().Get("project"), r.PathValue("agentName")
	if project == "" {
		writeError(w, http.StatusBadRequest, "the project query parameter is required")
		return
	}
	var body spanKeyBody
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxInternalBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "the body may hold only expires_in")
		return
	}
	var lifetime time.Duration
	if body.ExpiresIn != "" {
		d, err := time.ParseDuration(body.ExpiresIn)
		if err != nil || d <= 0 {
			writeError(w, http.StatusBadRequest, "expires_in must be a positive Go duration, such as 720h")
			return
		}
		lifetime = d
	}
	orgID := modkit.OrgID(ctx)
	modkit.AuditDetail(ctx, "agentName", agentName)
	key, agent, err := k.agentKey(ctx, spankeyv1.AgentKeyRequest{
		OrgID: orgID, Project: project, Agent: agentName, Lifetime: lifetime,
	})
	if agent.ID != "" {
		modkit.AuditResource(ctx, "agent", agent.ID, agent.Name)
	}
	switch {
	case errors.Is(err, spankeyv1.ErrInvalid):
		writeError(w, http.StatusBadRequest, strings.TrimPrefix(err.Error(), spankeyv1.ErrInvalid.Error()+": "))
	case errors.Is(err, spankeyv1.ErrNotFound):
		writeError(w, http.StatusNotFound, "agent "+agentName+" was not found in project "+project)
	case errors.Is(err, spankeyv1.ErrBusy):
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusTooManyRequests, "too many span keys are waiting for this organization; try again")
	case errors.Is(err, spankeyv1.ErrNoAnswer):
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusServiceUnavailable, "the observability data plane didn't answer; check that observability-query is running and try again")
	case err != nil:
		k.log.ErrorContext(ctx, "observability: making a span key failed", "org", orgID, "agent", agentName, "error", err)
		writeError(w, http.StatusInternalServerError, "making the span key failed")
	default:
		modkit.AuditDetail(ctx, "expiresIn", int64(key.ExpiresAt.Sub(key.IssuedAt)/time.Second))
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, spanKeyResponse{
			Token: key.Token, ExpiresAt: key.ExpiresAt.Unix(), IssuedAt: key.IssuedAt.Unix(), TokenType: "Bearer",
		})
	}
}

// lease serves POST /internal/key-requests/lease: up to the asked number of
// waiting key requests and cancels no live lease holds, each under a new
// lease, of the organizations the calling plane serves. Requests older than
// a minute are deleted first: no call waits for them. Cancels stay until they
// are confirmed.
func (k keyRequests) lease(w http.ResponseWriter, r *http.Request) {
	s, ok := servedBy(w, r, k.db, k.log, "only observability-query leases key requests")
	if !ok {
		return
	}
	var req obsproto.LeaseRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxInternalBody)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "a JSON body with max is required")
		return
	}
	limit := min(max(req.Max, 1), obsproto.MaxKeyLease)
	ctx := r.Context()
	db := k.db().WithContext(ctx)
	now := dbx.Now()
	oldest := now.Add(-keyRequestMaxAge)
	if err := s.only(db.Where("kind <> ? AND created_at < ?", obsproto.KeyKindGatewayCancel, oldest)).
		Delete(&keyRequest{}).Error; err != nil {
		k.fail(w, r, "dropping old key requests", err)
		return
	}
	claimed, err := dbx.ClaimRows(ctx, db, dbx.Claim{
		Table: keyRequestsTable, Key: []string{"id"}, Limit: limit, Now: now, Lease: keyRequestLease,
		Due: func(q *gorm.DB) *gorm.DB {
			return s.only(q.Where("sealed_key IS NULL AND (kind = ? OR created_at >= ?)", obsproto.KeyKindGatewayCancel, oldest)).
				Order("created_at, id")
		},
	})
	if err != nil {
		k.fail(w, r, "leasing key requests", err)
		return
	}
	resp := obsproto.KeyLeaseResponse{Tasks: []obsproto.KeyTask{}}
	if len(claimed.Keys) > 0 {
		var rows []keyRequest
		if err := db.Where("claimed_by = ?", claimed.Token).Order("created_at, id").Find(&rows).Error; err != nil {
			k.fail(w, r, "reading leased key requests", err)
			return
		}
		for _, row := range rows {
			task := obsproto.KeyTask{
				ID: row.ID, LeaseID: claimed.Token, Kind: row.Kind, OrgID: row.OrgID,
				ProjectID: string(row.ProjectID), AgentID: string(row.AgentID), EnvironmentID: string(row.EnvironmentID),
				GatewayID: string(row.GatewayID), KeyID: string(row.KeyID),
				Organization: row.Organization, Project: row.Project, Agent: row.Agent,
				LifetimeSeconds: row.LifetimeSeconds, SealKey: row.SealKey,
			}
			if row.ClaimedUntil != nil {
				task.LeaseExpires = row.ClaimedUntil.UTC()
			}
			resp.Tasks = append(resp.Tasks, task)
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// done serves POST /internal/key-requests/done: the sealed key is written
// into the request if the caller's lease still holds it and hasn't run out,
// no key was returned for it yet, and the calling plane serves its
// organization; otherwise 409, so one request gets one key, from a plane
// allowed to sign it. With no key it confirms a cancel the same way, which
// deletes it.
func (k keyRequests) done(w http.ResponseWriter, r *http.Request) {
	s, ok := servedBy(w, r, k.db, k.log, "only observability-query returns span keys")
	if !ok {
		return
	}
	var req obsproto.KeyDoneRequest
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxSealedKey+maxInternalBody)).Decode(&req)
	if err != nil || !isUUID(req.ID) || req.LeaseID == "" || (req.SealedKey != "" && !isBase64URL(req.SealedKey)) {
		writeError(w, http.StatusBadRequest, "a JSON body with a key request's id, its leaseId and the sealed key, or none for a cancel, is required")
		return
	}
	ctx := r.Context()
	held := s.only(k.db().WithContext(ctx).Where("id = ? AND claimed_by = ? AND claimed_until > ?", req.ID, req.LeaseID, dbx.Now()))
	var res *gorm.DB
	if req.SealedKey == "" {
		res = held.Where("kind = ?", obsproto.KeyKindGatewayCancel).Delete(&keyRequest{})
	} else {
		res = held.Model(&keyRequest{}).Where("kind <> ? AND sealed_key IS NULL", obsproto.KeyKindGatewayCancel).
			Update("sealed_key", req.SealedKey)
	}
	switch {
	case res.Error != nil:
		k.fail(w, r, "returning a key", res.Error)
	case res.RowsAffected == 0:
		writeError(w, http.StatusConflict, "the key request is not held under that lease, its lease ran out, it was answered, it is gone, it is of another kind or of an organization this plane doesn't serve")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// isBase64URL reports whether s is unpadded base64url of at most maxSealedKey.
func isBase64URL(s string) bool {
	if s == "" || len(s) > maxSealedKey {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(s)
	return err == nil
}

// fail answers a database failure with 500, logging what failed.
func (k keyRequests) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	k.log.ErrorContext(r.Context(), "observability: "+what+" failed", "error", err)
	writeError(w, http.StatusInternalServerError, what+" failed")
}
