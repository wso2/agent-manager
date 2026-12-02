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

package gwsvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"math/big"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwspec"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dberr"
)

// AI cost stats: gateways with [ai_cost_management.tracking] on count what every LLM
// request cost and send the increments in numbered cost.report batches, each applied
// exactly once and acknowledged by cost.ack; the totals are kept per month and combination
// of project, agent, API key, user, LLM provider and model, for 3 months.

// costMonths is how many months are kept and shown; the current one counts as one.
const costMonths = 3

// Cost group and filter types.
const (
	costByOrganization = "organization"
	costByProject      = "project"
	costByAgent        = "agent"
	costByAPIKey       = "apiKey"
	costByUser         = "user"
	costByLLMProvider  = "llmProvider"
	costByModel        = "model"
)

var costGroupTypes = []string{costByOrganization, costByProject, costByAgent, costByAPIKey, costByUser, costByLLMProvider, costByModel}

// Cost report messages (see AI cost stats, exactly-once cost batches).
const (
	// GatewayMessageCostReport is the type of a gateway's cost batch.
	GatewayMessageCostReport = "cost.report"
	// GatewayMessageCostAck is the type of the control plane's reply to a cost batch.
	GatewayMessageCostAck = "cost.ack"
)

// Cost ack statuses.
const (
	// CostAckApplied: the batch was added; sent after the transaction committed.
	CostAckApplied = "applied"
	// CostAckDuplicate: the batch (source, seq) was applied before; nothing was added.
	CostAckDuplicate = "duplicate"
	// CostAckRejected: the whole batch is permanently unusable; the gateway drops it.
	CostAckRejected = "rejected"
)

const (
	// maxCostSourceLen is the longest source a gateway may report.
	maxCostSourceLen = 64
	// maxCostBatchRows is the most rows one batch may hold.
	maxCostBatchRows = 500
	// costCursorRetention is how long a cursor is kept after its last batch.
	costCursorRetention = 60 * 24 * time.Hour
)

// GatewayCostUsage is how much one combination of values cost in one month, as the
// increment of one batch: what the gateway counted since its previous acknowledged batch.
type GatewayCostUsage struct {
	Month                    string `json:"month"`
	CostKey                  string `json:"costKey"`
	Project                  string `json:"project"`
	Agent                    string `json:"agent"`
	APIKey                   string `json:"apiKey"`
	User                     string `json:"user"`
	LLMProvider              string `json:"llmProvider"`
	Model                    string `json:"model"`
	Cost                     string `json:"cost"`
	MissingPriceRequests     int64  `json:"missingPriceRequests"`
	UsageUnavailableRequests int64  `json:"usageUnavailableRequests"`
}

// CostAck is the payload of the control plane's cost.ack reply.
type CostAck struct {
	Source  string `json:"source"`
	Seq     uint64 `json:"seq"`
	Status  string `json:"status"`
	Applied int    `json:"applied"`
	Skipped int    `json:"skipped"`
	Reason  string `json:"reason,omitempty"`
}

// CostRecorder applies the cost batches gateways report.
type CostRecorder interface {
	// ApplyCostReport applies the payload of a cost.report message of a gateway of
	// organization ouID, exactly once per (source, seq), and returns the ack to send. An
	// error means a transient failure (nothing was applied): send no ack, the gateway
	// sends the same batch again.
	ApplyCostReport(ctx context.Context, ouID string, payload json.RawMessage) (CostAck, error)
}

// CostService keeps and reports AI cost stats.
type CostService interface {
	CostRecorder
	// Costs returns the organization's costs over the kept months, one entry per value of
	// groupBy, limited by every filter (type:value[,value...]). orgName is the organization's
	// handle, the id of its one entry when grouped by organization.
	Costs(ctx context.Context, ouID, orgName, groupBy string, filters []string) (*gwspec.CostReport, error)
}

type costService struct {
	repo gwrepo.CostUsageRepository
	now  func() time.Time

	// keptFrom is, per organization, the first kept month this replica has already
	// deleted the older ones before: the delete runs once when a new month starts, on the
	// organization's first write in it, not on a schedule.
	mu       sync.Mutex
	keptFrom map[string]time.Time
}

// NewCostService creates a CostService.
func NewCostService(repo gwrepo.CostUsageRepository) CostService {
	return &costService{repo: repo, now: time.Now, keptFrom: map[string]time.Time{}}
}

func rejectedCostAck(ack CostAck, reason string) (CostAck, error) {
	ack.Status, ack.Reason, ack.Applied, ack.Skipped = CostAckRejected, reason, 0, 0
	return ack, nil
}

func (s *costService) ApplyCostReport(ctx context.Context, ouID string, payload json.RawMessage) (CostAck, error) {
	var ack CostAck
	var env struct {
		Source *string         `json:"source"`
		Seq    json.RawMessage `json:"seq"`
		Rows   json.RawMessage `json:"rows"`
	}
	if err := json.Unmarshal(payload, &env); err != nil {
		return rejectedCostAck(ack, "the payload is not a JSON object")
	}
	if env.Source != nil {
		ack.Source = *env.Source
	}
	seq, seqErr := strconv.ParseUint(string(env.Seq), 10, 64)
	ack.Seq = seq
	switch {
	case env.Source == nil || ack.Source == "":
		return rejectedCostAck(ack, "source is missing")
	case len(ack.Source) > maxCostSourceLen || !printable(ack.Source):
		return rejectedCostAck(ack, fmt.Sprintf("source must be printable text of at most %d characters", maxCostSourceLen))
	case seqErr != nil || seq == 0 || seq > math.MaxInt64:
		return rejectedCostAck(ack, "seq must be an integer from 1")
	}
	var raw []json.RawMessage
	if len(env.Rows) == 0 || env.Rows[0] != '[' || json.Unmarshal(env.Rows, &raw) != nil {
		return rejectedCostAck(ack, "rows must be an array")
	}
	if len(raw) > maxCostBatchRows {
		return rejectedCostAck(ack, fmt.Sprintf("a batch holds at most %d rows", maxCostBatchRows))
	}

	first := costFirstMonth(s.now())
	rows := make([]gwmodels.CostUsage, 0, len(raw))
	skipped := 0
	for i, r := range raw {
		row, err := parseCostRow(ouID, r)
		if err == nil && row.Month.Before(first) {
			err = errors.New("month is older than the kept months")
		}
		if err != nil {
			skipped++
			warnLimited(fmt.Sprintf("cost:%s:%d", ack.Source, i), "Skipping an unreadable cost row",
				"source", ack.Source, "seq", seq, "row", i, "reason", err.Error())
			continue
		}
		rows = append(rows, row)
	}
	// One transaction per batch; on failure nothing changed and the gateway sends it again.
	applied, err := s.repo.ApplyBatch(ctx, ouID, ack.Source, int64(seq), rows)
	if err != nil {
		if dberr.IsInvalidData(err) {
			// The database refuses this batch's data (for example a sum that no longer fits its
			// column); a retry would fail the same way, so the gateway is told to drop it.
			slog.Error("Cost batch rejected by the database", "source", ack.Source, "seq", seq, "rows", len(rows),
				"code", dberr.Code(err))
			return rejectedCostAck(ack, "the database rejected the batch")
		}
		slog.Error("Failed to apply a cost batch", "source", ack.Source, "seq", seq, "rows", len(rows), "error", err)
		return ack, err
	}
	if !applied {
		ack.Status = CostAckDuplicate
		return ack, nil
	}
	s.dropOldMonths(ctx, ouID, first)
	ack.Status, ack.Applied, ack.Skipped = CostAckApplied, len(rows), skipped
	return ack, nil
}

// printable reports whether s has only printable characters.
func printable(s string) bool {
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// parseCostRow reads one wire row: counters must be non-negative integers, then the
// row's values are checked as costRow does.
func parseCostRow(ouID string, raw json.RawMessage) (gwmodels.CostUsage, error) {
	var w struct {
		GatewayCostUsage
		MissingPriceRequests     json.RawMessage `json:"missingPriceRequests"`
		UsageUnavailableRequests json.RawMessage `json:"usageUnavailableRequests"`
	}
	if err := json.Unmarshal(raw, &w); err != nil {
		return gwmodels.CostUsage{}, errors.New("the row has a field of the wrong type")
	}
	counter := func(name string, v json.RawMessage) (int64, error) {
		if len(v) == 0 {
			return 0, nil
		}
		n, err := strconv.ParseUint(string(v), 10, 63)
		if err != nil {
			return 0, fmt.Errorf("%s must be a non-negative integer", name)
		}
		return int64(n), nil
	}
	var err error
	c := w.GatewayCostUsage
	if c.MissingPriceRequests, err = counter("missingPriceRequests", w.MissingPriceRequests); err != nil {
		return gwmodels.CostUsage{}, err
	}
	if c.UsageUnavailableRequests, err = counter("usageUnavailableRequests", w.UsageUnavailableRequests); err != nil {
		return gwmodels.CostUsage{}, err
	}
	return costRow(ouID, c)
}

// dropOldMonths deletes the organization's months before first, and its cursors not
// updated for 60 days, once per new first month: when a month starts, the oldest kept one
// goes. A failure is tried again with the next write.
func (s *costService) dropOldMonths(ctx context.Context, ouID string, first time.Time) {
	s.mu.Lock()
	done := s.keptFrom[ouID].Equal(first)
	s.mu.Unlock()
	if done {
		return
	}
	deleted, err := s.repo.DeleteBefore(ctx, ouID, first)
	if err != nil {
		slog.Error("Failed to delete cost usage older than the kept months", "orgId", ouID, "error", err)
		return
	}
	cursors, err := s.repo.DeleteCursorsBefore(ctx, ouID, s.now().Add(-costCursorRetention))
	if err != nil {
		slog.Error("Failed to delete old cost report cursors", "orgId", ouID, "error", err)
		return
	}
	s.mu.Lock()
	s.keptFrom[ouID] = first
	s.mu.Unlock()
	if deleted > 0 || cursors > 0 {
		slog.Info("Deleted cost usage older than the kept months", "orgId", ouID, "rows", deleted, "cursors", cursors)
	}
}

// costRow maps a gateway's report row onto its row.
func costRow(ouID string, c GatewayCostUsage) (gwmodels.CostUsage, error) {
	month, err := time.Parse(time.DateOnly, c.Month)
	if err != nil {
		return gwmodels.CostUsage{}, fmt.Errorf("month: %w", err)
	}
	key, err := uuid.Parse(c.CostKey)
	if err != nil {
		return gwmodels.CostUsage{}, fmt.Errorf("costKey: %w", err)
	}
	if strings.TrimSpace(c.LLMProvider) == "" {
		return gwmodels.CostUsage{}, fmt.Errorf("llmProvider is empty")
	}
	if !gwutil.IsCanonicalAmount(c.Cost) {
		return gwmodels.CostUsage{}, errors.New(amountReason("cost", c.Cost))
	}
	if c.MissingPriceRequests < 0 || c.UsageUnavailableRequests < 0 {
		return gwmodels.CostUsage{}, fmt.Errorf("request counts must not be negative")
	}
	dims := map[string]string{}
	for key, v := range map[string]string{
		gwmodels.CostDimProject: c.Project, gwmodels.CostDimAgent: c.Agent, gwmodels.CostDimAPIKey: c.APIKey,
		gwmodels.CostDimUser: c.User, gwmodels.CostDimLLMProvider: c.LLMProvider, gwmodels.CostDimModel: c.Model,
	} {
		if gwutil.HasUnstorableText(v) {
			return gwmodels.CostUsage{}, fmt.Errorf("%s has a NUL or invalid UTF-8", key)
		}
		// An unknown value leaves its key out.
		if v = strings.TrimSpace(v); v != "" {
			dims[key] = v
		}
	}
	return gwmodels.CostUsage{
		OUID: ouID, Month: monthOf(month), CostKey: key, Dimensions: dims, Cost: c.Cost,
		MissingPriceRequests: c.MissingPriceRequests, UsageUnavailableRequests: c.UsageUnavailableRequests,
	}, nil
}

// monthOf is the first of t's UTC month.
func monthOf(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// costFirstMonth is the oldest kept month: the current one and the ones before it.
func costFirstMonth(now time.Time) time.Time {
	return monthOf(now).AddDate(0, -(costMonths - 1), 0)
}

// costFilter is one filter: rows whose value of its type is any of its values.
type costFilter struct {
	typ    string
	values []string
}

func parseCostFilters(filters []string) ([]costFilter, error) {
	out := make([]costFilter, 0, len(filters))
	for _, f := range filters {
		typ, values, ok := strings.Cut(f, ":")
		if !ok || typ == costByOrganization || !slices.Contains(costGroupTypes, typ) {
			return nil, invalidBudget("filter", msgQuery)
		}
		var vs []string
		for _, v := range strings.Split(values, ",") {
			if v = strings.TrimSpace(v); v != "" {
				// An agent name is unique only within its project, so it is always project/agent.
				if typ == costByAgent {
					if project, agent, ok := strings.Cut(v, "/"); !ok || project == "" || agent == "" {
						return nil, invalidBudget("filter", msgQuery)
					}
				}
				vs = append(vs, v)
			}
		}
		if len(vs) == 0 {
			return nil, invalidBudget("filter", msgQuery)
		}
		out = append(out, costFilter{typ: typ, values: vs})
	}
	return out, nil
}

// costDimension maps a REST groupBy or filter type to its key in a row's dimensions: a
// fixed whitelist chosen here, never built from user input.
var costDimension = map[string]string{
	costByProject: gwmodels.CostDimProject, costByAgent: gwmodels.CostDimAgent, costByAPIKey: gwmodels.CostDimAPIKey,
	costByUser: gwmodels.CostDimUser, costByLLMProvider: gwmodels.CostDimLLMProvider, costByModel: gwmodels.CostDimModel,
}

// costValue is a row's value of a type; an agent is project/agent.
func costValue(r gwmodels.CostUsage, typ string) string {
	key, ok := costDimension[typ]
	if !ok {
		return ""
	}
	if typ == costByAgent {
		agent, ok := r.Dimensions[key]
		if !ok {
			return ""
		}
		return r.Dimensions[gwmodels.CostDimProject] + "/" + agent
	}
	return r.Dimensions[key]
}

type costTotals struct {
	// id is the groupBy value (nil when requests carried none); project is an agent's.
	id, project *string
	byMonth     []*big.Rat
	total       *big.Rat
	missing     int64
	unavailable int64
}

func (s *costService) Costs(ctx context.Context, ouID, orgName, groupBy string, filters []string) (*gwspec.CostReport, error) {
	if ouID == "" {
		return nil, gwerr.ErrOrganizationNotFound
	}
	if groupBy == "" {
		groupBy = costByOrganization
	}
	if !slices.Contains(costGroupTypes, groupBy) {
		return nil, invalidBudget("groupBy", msgQuery)
	}
	matchers, err := parseCostFilters(filters)
	if err != nil {
		return nil, err
	}
	first := costFirstMonth(s.now())
	months := make([]string, costMonths)
	for i := range months {
		months[i] = first.AddDate(0, i, 0).Format("2006-01")
	}
	rows, err := s.repo.Since(ctx, ouID, first)
	if err != nil {
		return nil, err
	}
	groups := map[string]*costTotals{}
	for _, r := range rows {
		if !costMatches(r, matchers) {
			continue
		}
		i := (r.Month.UTC().Year()-first.Year())*12 + int(r.Month.UTC().Month()-first.Month())
		if i < 0 || i >= costMonths {
			continue
		}
		key := ""
		if groupBy != costByOrganization {
			key = costValue(r, groupBy)
		}
		g := groups[key]
		if g == nil {
			id, project := costGroupOf(r, groupBy, orgName)
			g = &costTotals{id: id, project: project, byMonth: make([]*big.Rat, costMonths), total: new(big.Rat)}
			for m := range g.byMonth {
				g.byMonth[m] = new(big.Rat)
			}
			groups[key] = g
		}
		cost, ok := new(big.Rat).SetString(r.Cost)
		if !ok {
			cost = new(big.Rat)
		}
		g.byMonth[i].Add(g.byMonth[i], cost)
		g.total.Add(g.total, cost)
		g.missing += r.MissingPriceRequests
		g.unavailable += r.UsageUnavailableRequests
	}
	ordered := make([]*costTotals, 0, len(groups))
	for _, g := range groups {
		ordered = append(ordered, g)
	}
	// Highest total first; equal totals by value, so the order is stable.
	sort.Slice(ordered, func(i, j int) bool {
		if c := ordered[i].total.Cmp(ordered[j].total); c != 0 {
			return c > 0
		}
		return costGroupName(ordered[i]) < costGroupName(ordered[j])
	})
	out := make([]gwspec.CostByGroup, 0, len(ordered))
	for _, g := range ordered {
		monthly := make([]gwspec.MonthlyCost, costMonths)
		for m, c := range g.byMonth {
			monthly[m] = *gwspec.NewMonthlyCost(months[m], usdString(c))
		}
		entry := gwspec.NewCostByGroup(
			*gwspec.NewNullableString(g.id),
			usdString(g.total),
			*gwspec.NewUnpricedRequests(g.missing, g.unavailable),
			monthly,
		)
		entry.Project = g.project
		out = append(out, *entry)
	}
	return gwspec.NewCostReport(out), nil
}

// costMatches reports whether a row passes every filter.
func costMatches(r gwmodels.CostUsage, filters []costFilter) bool {
	for _, f := range filters {
		if !slices.Contains(f.values, costValue(r, f.typ)) {
			return false
		}
	}
	return true
}

// costGroupOf returns a row's groupBy value (nil when the request carried none) and, for an
// agent, its project; grouped by organization, the value is the organization's handle.
func costGroupOf(r gwmodels.CostUsage, groupBy, orgName string) (id, project *string) {
	dim := func(typ string) *string {
		if v, ok := r.Dimensions[costDimension[typ]]; ok {
			return &v
		}
		return nil
	}
	if groupBy == costByOrganization {
		return &orgName, nil
	}
	if groupBy == costByAgent {
		return dim(costByAgent), dim(costByProject)
	}
	if _, ok := costDimension[groupBy]; ok {
		return dim(groupBy), nil
	}
	return nil, nil
}

// costGroupName orders equal costs by project then value, so the order is stable.
func costGroupName(g *costTotals) string {
	parts := []string{}
	for _, p := range []*string{g.project, g.id} {
		if p != nil {
			parts = append(parts, *p)
		}
	}
	return strings.Join(parts, "/")
}

// usdString is an amount of USD as the API returns it: exact to six decimals (a request
// often costs a fraction of a cent), at least two, so totals added up by a client match
// the server's however the amounts are grouped. Clients round only for display.
func usdString(r *big.Rat) string {
	s := strings.TrimRight(r.FloatString(6), "0")
	whole, frac, _ := strings.Cut(s, ".")
	for len(frac) < 2 {
		frac += "0"
	}
	return whole + "." + frac
}
