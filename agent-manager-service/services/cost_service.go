// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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
	"context"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/spec"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// Cost group and filter types.
const (
	costByOrganization = "organization"
	costByProject      = "project"
	costByAgent        = "agent"
	costByAPIKey       = "apiKey"
	costByEnvironment  = "environment"
	costByUser         = "user"
	costByLLMProvider  = "llmProvider"
	costByModel        = "model"
)

// costGroupTypes are the values groupBy takes; every one but organization is also a filter type.
var costGroupTypes = []string{
	costByOrganization, costByProject, costByAgent, costByAPIKey, costByEnvironment, costByUser, costByLLMProvider, costByModel,
}

// maxCostFilters is how many filter parameters one request may carry.
const maxCostFilters = 10

// CostService reports what LLM traffic cost, from the totals gateways report.
type CostService interface {
	// Costs returns the organization's costs over the kept months (the last three UTC months, the
	// current one included), one entry per value of groupBy, limited by every filter: type:value
	// or type:value1,value2 (any of the values), types combined with AND. orgHandle is the id of
	// the one entry of a report grouped by organization. A groupBy or filter it refuses is a
	// *BudgetError (VALIDATION_ERROR).
	Costs(ctx context.Context, ouID, orgHandle, groupBy string, filters []string) (*spec.CostReport, error)
}

type costService struct {
	repo repositories.CostUsageRepository
	// apiKeys tells which API key names a caller is shown.
	apiKeys repositories.APIKeyRepository
	now     func() time.Time
}

// NewCostService creates a CostService.
func NewCostService(repo repositories.CostUsageRepository, apiKeys repositories.APIKeyRepository) CostService {
	return &costService{repo: repo, apiKeys: apiKeys, now: time.Now}
}

// costFilter is one filter: rows whose value of its type is any of its values.
type costFilter struct {
	typ    string
	values []string
}

func parseCostFilters(filters []string) ([]costFilter, *BudgetError) {
	if len(filters) > maxCostFilters {
		return nil, invalidBudget("filter", msgQuery)
	}
	out := make([]costFilter, 0, len(filters))
	for _, f := range filters {
		typ, values, ok := strings.Cut(f, ":")
		if !ok || typ == costByOrganization || !slices.Contains(costGroupTypes, typ) {
			return nil, invalidBudget("filter", msgQuery)
		}
		var vs []string
		for _, v := range strings.Split(values, ",") {
			v = strings.TrimSpace(v)
			if v == "" {
				continue
			}
			// An agent name is unique only within its project, so it is always project/agent.
			if typ == costByAgent {
				if project, agent, ok := strings.Cut(v, "/"); !ok || project == "" || agent == "" {
					return nil, invalidBudget("filter", msgQuery)
				}
			}
			vs = append(vs, v)
		}
		if len(vs) == 0 {
			return nil, invalidBudget("filter", msgQuery)
		}
		out = append(out, costFilter{typ: typ, values: vs})
	}
	return out, nil
}

// costDimensionKey maps the REST groupBy and filter names to the keys of a cost row's
// dimensions. It is the whitelist: a name not in it is refused before anything is read, and a key
// is never built from a request. A new dimension is added here, to costGroupTypes, to the REST
// enum and to the console list, and to costDimensionMaxLen at ingest; no migration.
var costDimensionKey = map[string]string{
	costByProject:     models.CostDimProject,
	costByAgent:       models.CostDimAgent,
	costByAPIKey:      models.CostDimAPIKey,
	costByEnvironment: models.CostDimEnvironment,
	costByUser:        models.CostDimUser,
	costByLLMProvider: models.CostDimLLMProvider,
	costByModel:       models.CostDimModel,
}

// costValue is a row's value of a type, "" when it has none; an agent is project/agent.
func costValue(r models.CostUsage, typ string) string {
	key, ok := costDimensionKey[typ]
	if !ok {
		return ""
	}
	v := r.Dimensions[key]
	if typ == costByAgent && v != "" {
		return r.Dimensions[models.CostDimProject] + "/" + v
	}
	return v
}

func costMatches(r models.CostUsage, filters []costFilter) bool {
	for _, f := range filters {
		if !slices.Contains(f.values, costValue(r, f.typ)) {
			return false
		}
	}
	return true
}

// costTotals is one group's sums.
type costTotals struct {
	// id is the groupBy value, nil when requests carried none; project is an agent's.
	id, project *string
	byMonth     []*big.Rat
	total       *big.Rat
	missing     int64
	unavailable int64
}

func (s *costService) Costs(ctx context.Context, ouID, orgHandle, groupBy string, filters []string) (*spec.CostReport, error) {
	if groupBy == "" {
		groupBy = costByOrganization
	}
	if !slices.Contains(costGroupTypes, groupBy) {
		return nil, invalidBudget("groupBy", msgQuery)
	}
	matchers, badFilter := parseCostFilters(filters)
	if badFilter != nil {
		return nil, badFilter
	}
	first := costFirstMonth(s.now())
	months := make([]string, costMonthsKept)
	for i := range months {
		months[i] = first.AddDate(0, i, 0).Format("2006-01")
	}
	rows, err := s.repo.Since(ctx, ouID, first)
	if err != nil {
		return nil, fmt.Errorf("failed to read cost usage: %w", err)
	}
	// An API key's name is shown only where the caller could already list it; it is read only when the report
	// groups by key or a filter names one.
	namesKeys := groupBy == costByAPIKey || slices.ContainsFunc(matchers, func(f costFilter) bool { return f.typ == costByAPIKey })
	var shown shownKeys
	if namesKeys {
		if shown, err = shownKeysFor(ctx, s.apiKeys, ouID); err != nil {
			return nil, err
		}
	}
	groups := map[string]*costTotals{}
	for _, r := range rows {
		if namesKeys {
			// Before filtering, so that a filter cannot find a hidden name.
			r = hideKey(r, shown)
		}
		if !costMatches(r, matchers) {
			continue
		}
		month := r.Month.UTC()
		i := (month.Year()-first.Year())*12 + int(month.Month()-first.Month())
		if i < 0 || i >= costMonthsKept {
			continue
		}
		key := ""
		if groupBy != costByOrganization {
			key = costValue(r, groupBy)
		}
		g := groups[key]
		if g == nil {
			id, project := costGroupOf(r, groupBy, orgHandle)
			g = &costTotals{id: id, project: project, byMonth: make([]*big.Rat, costMonthsKept), total: new(big.Rat)}
			for m := range g.byMonth {
				g.byMonth[m] = new(big.Rat)
			}
			groups[key] = g
		}
		// Requests no price or usage was found for cost nothing; they are counted, not summed.
		if cost, ok := new(big.Rat).SetString(r.Cost); ok {
			g.byMonth[i].Add(g.byMonth[i], cost)
			g.total.Add(g.total, cost)
		}
		g.missing += r.MissingPriceRequests
		g.unavailable += r.UsageUnavailableRequests
	}
	ordered := make([]*costTotals, 0, len(groups))
	for _, g := range groups {
		ordered = append(ordered, g)
	}
	// Highest total first; equal totals by name, so the order is stable.
	sort.Slice(ordered, func(i, j int) bool {
		if c := ordered[i].total.Cmp(ordered[j].total); c != 0 {
			return c > 0
		}
		return costGroupName(ordered[i]) < costGroupName(ordered[j])
	})
	out := make([]spec.CostByGroup, 0, len(ordered))
	for _, g := range ordered {
		monthly := make([]spec.MonthlyCost, costMonthsKept)
		for m, c := range g.byMonth {
			monthly[m] = *spec.NewMonthlyCost(months[m], utils.USDString(c))
		}
		entry := spec.NewCostByGroup(*spec.NewNullableString(g.id), utils.USDString(g.total),
			*spec.NewUnpricedRequests(g.missing, g.unavailable), monthly)
		entry.Project = g.project
		out = append(out, *entry)
	}
	return spec.NewCostReport(out), nil
}

// hideKey returns r with the name of its API key replaced when the caller is not shown it.
func hideKey(r models.CostUsage, shown shownKeys) models.CostUsage {
	name, ok := r.Dimensions[models.CostDimAPIKey]
	if !ok {
		return r
	}
	if as := shown.ofRequest(r.Dimensions[models.CostDimProject], name); as != name {
		r.Dimensions = maps.Clone(r.Dimensions)
		r.Dimensions[models.CostDimAPIKey] = as
	}
	return r
}

// costGroupOf returns a row's groupBy value (nil when the requests carried none) and, for an
// agent, its project; grouped by organization the value is the organization's handle.
func costGroupOf(r models.CostUsage, groupBy, orgHandle string) (id, project *string) {
	if groupBy == costByOrganization {
		return &orgHandle, nil
	}
	key, ok := costDimensionKey[groupBy]
	if !ok {
		return nil, nil
	}
	value := func(k string) *string {
		if v, has := r.Dimensions[k]; has {
			return &v
		}
		return nil
	}
	if groupBy == costByAgent {
		if value(key) == nil {
			return nil, nil // requests that came from no agent are one group, whatever their project
		}
		return value(key), value(models.CostDimProject)
	}
	return value(key), nil
}

// costGroupName orders groups of equal cost by project, then value.
func costGroupName(g *costTotals) string {
	parts := []string{}
	for _, p := range []*string{g.project, g.id} {
		if p != nil {
			parts = append(parts, *p)
		}
	}
	return strings.Join(parts, "/")
}
