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
	"maps"
	"math/big"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dberr"
)

// AI cost stats: gateways with [ai_cost.tracking] on count what every LLM
// request cost and report running totals in cost.report messages. A row is the total one
// source counted for one combination of project, agent, API key, user, LLM provider and
// model in one month, kept for 3 months. As with budget spend, the higher total of each
// source is kept, so a repeated, late or lower row changes nothing and nothing is
// acknowledged; gateways send what changed, and all their totals when they connect. What a
// combination cost is the sum over its sources.
//
// The totals are held in memory per organization until the next write, so a gateway's
// connection never waits on the database, and what the database could not take is written
// later.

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

// GatewayMessageCostReport is the type of the message in which a gateway reports its
// running cost totals.
const GatewayMessageCostReport = "cost.report"

const (
	// maxCostSourceLen is the most characters the source of a cost row may have.
	maxCostSourceLen = 64
	// maxCostReportRows is the most rows one cost.report may carry.
	maxCostReportRows = 500
	// costWriteTimeout bounds one write of an organization's cost totals.
	costWriteTimeout = 30 * time.Second
)

// GatewayCostUsage is the total one source counted for one combination of values in one
// month.
type GatewayCostUsage struct {
	Source                   string `json:"source"`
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

// CostRecorder keeps the cost totals gateways report.
type CostRecorder interface {
	// HoldCostReport takes the payload of a cost.report message of a gateway of
	// organization ouID and holds the highest total of each of its rows until
	// WriteCostTotals. An unreadable message or row is skipped and logged.
	HoldCostReport(ouID string, payload json.RawMessage)
	// WriteCostTotals writes the held totals. Those the database could not take for now
	// stay held for the next write.
	WriteCostTotals(ctx context.Context)
}

// CostService keeps and reports AI cost stats.
type CostService interface {
	CostRecorder
	// Costs returns the organization's costs over the kept months, one entry per value of
	// groupBy, limited by every filter (type:value[,value...]). orgName is the organization's
	// handle, the id of its one entry when grouped by organization.
	Costs(ctx context.Context, ouID, orgName, groupBy string, filters []string) (*apiv1.CostReport, error)
}

type costService struct {
	repo gwrepo.CostUsageRepository
	// apiKeys, core and perms decide which API key names a caller is shown.
	apiKeys gwrepo.APIKeyRepository
	core    modkit.CoreAPI
	perms   *Permissions
	now     func() time.Time

	// pending holds, per organization, the totals not written yet: the highest reported
	// of each.
	pendingMu sync.Mutex
	pending   map[string]heldCosts

	// sweptFrom is the first kept month every organization's older months were last deleted
	// before: the flush does it once per new first month.
	mu        sync.Mutex
	sweptFrom time.Time
}

// costRowID names one source's total for one combination of values in one month.
type costRowID struct {
	month  time.Time
	key    uuid.UUID
	source string
}

type heldCosts map[costRowID]gwmodels.CostUsage

// NewCostService creates a CostService.
func NewCostService(
	repo gwrepo.CostUsageRepository, apiKeys gwrepo.APIKeyRepository, core modkit.CoreAPI, perms *Permissions,
) CostService {
	return &costService{repo: repo, apiKeys: apiKeys, core: core, perms: perms, now: time.Now, pending: map[string]heldCosts{}}
}

func (s *costService) HoldCostReport(ouID string, payload json.RawMessage) {
	ignored := func(reason string) {
		warnLimited("cost:"+ouID, "Cost report ignored", "orgId", ouID, "reason", reason)
	}
	var msg struct {
		Rows []json.RawMessage `json:"rows"`
	}
	if err := json.Unmarshal(payload, &msg); err != nil {
		ignored("it is not a list of cost rows")
		return
	}
	if len(msg.Rows) > maxCostReportRows {
		ignored(fmt.Sprintf("it has %d rows, at most %d", len(msg.Rows), maxCostReportRows))
		return
	}
	first := costFirstMonth(s.now())
	rows := make([]gwmodels.CostUsage, 0, len(msg.Rows))
	for i, raw := range msg.Rows {
		row, err := parseCostRow(ouID, raw)
		if err != nil {
			warnLimited(fmt.Sprintf("cost:%s:%d", ouID, i), "Skipping an unreadable cost row",
				"orgId", ouID, "row", i, "reason", err.Error())
			continue
		}
		if row.Month.Before(first) {
			continue // older than the kept months
		}
		rows = append(rows, row)
	}
	s.hold(ouID, rows)
}

// hold merges totals into the organization's held ones, keeping the higher of each.
func (s *costService) hold(ouID string, rows []gwmodels.CostUsage) {
	if len(rows) == 0 {
		return
	}
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	p := s.pending[ouID]
	if p == nil {
		p = heldCosts{}
		s.pending[ouID] = p
	}
	for _, row := range rows {
		id := costRowID{row.Month, row.CostKey, row.Source}
		if old, seen := p[id]; seen {
			row, _ = gwrepo.HigherCost(old, row)
		}
		p[id] = row
	}
}

func (s *costService) WriteCostTotals(ctx context.Context) {
	s.pendingMu.Lock()
	pending := s.pending
	s.pending = map[string]heldCosts{}
	s.pendingMu.Unlock()
	for ouID, held := range pending {
		s.write(ctx, ouID, slices.Collect(maps.Values(held)))
	}
	s.dropOldMonthsOfAllOrgs(ctx, costFirstMonth(s.now()))
}

// dropOldMonthsOfAllOrgs deletes every organization's months before first, once per new first
// month. A failure is tried again with the next flush.
func (s *costService) dropOldMonthsOfAllOrgs(ctx context.Context, first time.Time) {
	s.mu.Lock()
	done := s.sweptFrom.Equal(first)
	s.mu.Unlock()
	if done {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, costWriteTimeout)
	defer cancel()
	deleted, err := s.repo.DeleteBeforeAllOrgs(ctx, first)
	if err != nil {
		slog.Error("Failed to delete cost usage older than the kept months", "error", err)
		return
	}
	s.mu.Lock()
	s.sweptFrom = first
	s.mu.Unlock()
	if deleted > 0 {
		slog.Info("Deleted cost usage older than the kept months", "rows", deleted)
	}
}

// write stores an organization's totals. Those the database could not take because it could
// not be reached or was busy are held again: a quiet gateway may not report them again. A
// row the database rejects for its data is dropped and does not hold back the others.
func (s *costService) write(ctx context.Context, ouID string, rows []gwmodels.CostUsage) {
	ctx, cancel := context.WithTimeout(ctx, costWriteTimeout)
	defer cancel()
	var failure error
	left := writeIsolating(rows, func(batch []gwmodels.CostUsage) error {
		err := s.repo.Record(ctx, ouID, batch)
		if err != nil && !dberr.IsInvalidData(err) {
			failure = err
		}
		return err
	}, func(row gwmodels.CostUsage, err error) {
		// The row's key and the database's error code, never a value.
		slog.Warn("Rejected cost usage dropped", "orgId", ouID, "costKey", row.CostKey, "code", dberr.Code(err))
	})
	if len(left) > 0 {
		slog.Error("Failed to record cost usage", "orgId", ouID, "rows", len(left), "error", failure)
		s.hold(ouID, left)
	}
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

// checkCostSource validates the source of a cost row: 1 to 64 printable characters.
func checkCostSource(source string) error {
	switch {
	case source == "":
		return errors.New("source is missing")
	case gwutil.HasUnstorableText(source):
		return errors.New("source has a NUL or invalid UTF-8")
	case utf8.RuneCountInString(source) > maxCostSourceLen:
		return fmt.Errorf("source is longer than %d characters", maxCostSourceLen)
	case !printable(source):
		return errors.New("source has a character that is not printable")
	}
	return nil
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
	if err := checkCostSource(c.Source); err != nil {
		return gwmodels.CostUsage{}, err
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
		OUID: ouID, Month: monthOf(month), CostKey: key, Source: c.Source, Dimensions: dims, Cost: c.Cost,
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

func (s *costService) Costs(ctx context.Context, ouID, orgName, groupBy string, filters []string) (*apiv1.CostReport, error) {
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
	shown, err := shownKeysFor(ctx, s.perms, s.apiKeys, s.core, ouID)
	if err != nil {
		return nil, err
	}
	groups := map[string]*costTotals{}
	for _, r := range rows {
		// Before filtering, so that a filter cannot find a hidden name.
		r = hideKey(r, shown)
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
	out := make([]apiv1.CostByGroup, 0, len(ordered))
	for _, g := range ordered {
		monthly := make([]apiv1.MonthlyCost, costMonths)
		for m, c := range g.byMonth {
			monthly[m] = *apiv1.NewMonthlyCost(months[m], usdString(c))
		}
		entry := apiv1.NewCostByGroup(
			*apiv1.NewNullableString(g.id),
			usdString(g.total),
			*apiv1.NewUnpricedRequests(g.missing, g.unavailable),
			monthly,
		)
		entry.Project = g.project
		out = append(out, *entry)
	}
	return apiv1.NewCostReport(out), nil
}

// hideKey returns r with the name of its API key replaced when the caller is not shown it.
func hideKey(r gwmodels.CostUsage, shown shownKeys) gwmodels.CostUsage {
	name, ok := r.Dimensions[gwmodels.CostDimAPIKey]
	if !ok {
		return r
	}
	if as := shown.ofRequest(r.Dimensions[gwmodels.CostDimProject], name); as != name {
		r.Dimensions = maps.Clone(r.Dimensions)
		r.Dimensions[gwmodels.CostDimAPIKey] = as
	}
	return r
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
		// Requests that carried no agent are one group, whichever project they were in.
		agent := dim(costByAgent)
		if agent == nil {
			return nil, nil
		}
		return agent, dim(costByProject)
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
// the server's however the amounts are grouped. Zero is "0". Clients round only for display.
func usdString(r *big.Rat) string {
	s := strings.TrimRight(r.FloatString(6), "0")
	whole, frac, _ := strings.Cut(s, ".")
	if whole == "0" && frac == "" {
		return "0"
	}
	for len(frac) < 2 {
		frac += "0"
	}
	return whole + "." + frac
}
