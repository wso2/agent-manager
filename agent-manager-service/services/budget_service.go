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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/clients/openchoreosvc/client"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/spec"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

const (
	// maxBudgetSearch is the longest search text a budget list takes.
	maxBudgetSearch = 100
	// budgetListStatusLimitReached lists budgets with one shared limit whose spend this period has
	// reached the point they act at (blockAt for Block, the amount for Allow).
	budgetListStatusLimitReached = "limitReached"
	// maxNamedBudgets bounds how many budgets an error names.
	maxNamedBudgets = 5
)

var (
	// budgetListFilterTypes are the types a list filter can name.
	budgetListFilterTypes = []string{
		models.BudgetTypeProject, models.BudgetTypeAgent, models.BudgetTypeAPIKey, models.BudgetTypeLLMProvider,
		models.BudgetTypeEnvironment,
	}
	budgetListStatuses = []string{models.BudgetStatusActive, models.BudgetStatusInactive, budgetListStatusLimitReached}
)

// BudgetGatewayNotifier tells the gateways of an organization about a change to one of its
// control-plane budgets. It is called after the change committed and must not fail the request:
// a gateway that misses the message gets the budget when it next connects.
type BudgetGatewayNotifier interface {
	// BudgetSaved reports a created (created true) or updated control-plane budget.
	BudgetSaved(ctx context.Context, budget *models.Budget, created bool)
	// BudgetDeleted reports a deleted control-plane budget.
	BudgetDeleted(ctx context.Context, budget *models.Budget)
}

type noopBudgetGatewayNotifier struct{}

func (noopBudgetGatewayNotifier) BudgetSaved(context.Context, *models.Budget, bool) {}
func (noopBudgetGatewayNotifier) BudgetDeleted(context.Context, *models.Budget)     {}

// NewNoopBudgetGatewayNotifier returns a notifier that sends nothing, for use until gateways
// receive budget events.
func NewNoopBudgetGatewayNotifier() BudgetGatewayNotifier { return noopBudgetGatewayNotifier{} }

// BudgetListQuery narrows and pages a budget list.
type BudgetListQuery struct {
	// Filters are type:id entries (type project, agent, apiKey, llmProvider or environment), all of which must match.
	Filters []string
	// Labels must all be on the budget.
	Labels []string
	Search string
	// Status is active, inactive or limitReached; empty is every budget.
	Status string
	// Limit is the page size, 1-100; 0 is the default 20.
	Limit  int32
	Offset int32
}

// BudgetReferenceGuard tells which budgets name a resource that is about to be removed or renamed.
type BudgetReferenceGuard interface {
	// BudgetsFilteringOnLLMProvider returns the names of the organization's budgets whose filters
	// or exemptions name the provider.
	BudgetsFilteringOnLLMProvider(ctx context.Context, ouID, providerHandle string) ([]string, error)
	// BudgetsNamingChannel returns the names of the organization's budgets whose warnings name the
	// event destination.
	BudgetsNamingChannel(ctx context.Context, ouID, destinationName string) ([]string, error)
}

// BudgetService manages the organization's budgets: spend limits on LLM traffic that gateways
// enforce.
type BudgetService interface {
	BudgetReferenceGuard
	// Create stores a new budget created in the control plane. createdBy is the caller and
	// orgHandle the handle of the organization in the path.
	Create(ctx context.Context, ouID, orgHandle, createdBy string, kind spec.Budget) (*spec.Budget, error)
	// Import creates the budgets of a CSV file, one per row, all or none.
	Import(ctx context.Context, ouID, orgHandle, createdBy string, file io.Reader, opts BudgetImportOptions) (*spec.BudgetImportResult, error)
	// Get returns the organization's budget named name with its spend this period.
	Get(ctx context.Context, ouID, orgHandle, name string) (*spec.Budget, error)
	// List returns a page of the organization's budgets matching the query.
	List(ctx context.Context, ouID, orgHandle string, q BudgetListQuery) (*spec.BudgetListResponse, error)
	// Update replaces a budget's editable fields. A gateway's budget changes only in the fields
	// gateways never get (displayName, description, warnings, labels).
	Update(ctx context.Context, ouID, orgHandle, name string, kind spec.Budget) (*spec.Budget, error)
	// Usage returns a page of the budget's usages with their spend this period, highest first.
	Usage(ctx context.Context, ouID, name string, limit, offset int32) (*spec.BudgetUsageListResponse, error)
	// Delete deletes a control-plane budget.
	Delete(ctx context.Context, ouID, name string) error
}

type budgetService struct {
	budgetRepo   repositories.BudgetRepository
	usageRepo    repositories.BudgetUsageRepository
	providerRepo repositories.LLMProviderRepository
	apiKeyRepo   repositories.APIKeyRepository
	eventRepo    repositories.EventRepository
	ocClient     client.OpenChoreoClient
	notifier     BudgetGatewayNotifier
	now          func() time.Time
}

// NewBudgetService creates a BudgetService. notifier sends changed budgets to gateways; nil
// sends nothing.
func NewBudgetService(
	budgetRepo repositories.BudgetRepository,
	usageRepo repositories.BudgetUsageRepository,
	providerRepo repositories.LLMProviderRepository,
	apiKeyRepo repositories.APIKeyRepository,
	eventRepo repositories.EventRepository,
	ocClient client.OpenChoreoClient,
	notifier BudgetGatewayNotifier,
) BudgetService {
	if notifier == nil {
		notifier = NewNoopBudgetGatewayNotifier()
	}
	return &budgetService{
		budgetRepo: budgetRepo, usageRepo: usageRepo, providerRepo: providerRepo, apiKeyRepo: apiKeyRepo,
		eventRepo: eventRepo, ocClient: ocClient, notifier: notifier, now: time.Now,
	}
}

func budgetNameTaken() *BudgetError {
	return newBudgetError(utils.ErrCodeBudgetAlreadyExists, "metadata.name", msgExists)
}

// budgetKeyTaken is a budget key another budget of the organization holds, reported like a name
// that is taken, about the field that carries it.
func budgetKeyTaken() *BudgetError {
	return newBudgetError(utils.ErrCodeBudgetAlreadyExists, fieldBudgetKey, msgExists)
}

func budgetNotFound() *BudgetError {
	return newBudgetError(utils.ErrCodeBudgetNotFound, "", msgNotFound)
}

// getBudget loads a budget, answering BUDGET_NOT_FOUND when there is none.
func (s *budgetService) getBudget(ctx context.Context, ouID, name string) (*models.Budget, error) {
	if utils.HasUnstorableText(name) {
		return nil, invalidBudget("budgetName", msgName)
	}
	b, err := s.budgetRepo.Get(ctx, ouID, name)
	if errors.Is(err, utils.ErrBudgetNotFound) {
		return nil, budgetNotFound()
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get budget: %w", err)
	}
	return b, nil
}

// refused is prepareBudget's answer for a request it refuses: the refusal, no failure.
func refused(e *BudgetError) (*models.Budget, []*BudgetError, error) {
	return nil, []*BudgetError{e}, nil
}

// prepareBudget checks a new budget and every name it refers to, and returns it ready to store, or
// every refusal found. Create and Import share it. An error that is not a refusal is returned as err.
func (s *budgetService) prepareBudget(
	ctx context.Context, refs *budgetReferences, ouID, orgHandle, createdBy string, req budgetRequest,
) (*models.Budget, []*BudgetError, error) {
	cfg, errs := validateBudget(req)
	if len(errs) > 0 {
		return nil, errs, nil
	}
	if orgErr := checkBudgetOrg(req.OrgID, orgHandle); orgErr != nil {
		return refused(orgErr)
	}
	refErr, err := refs.checkAll(ctx, ouID, cfg)
	if err != nil {
		return nil, nil, err
	}
	if refErr != nil {
		return refused(refErr)
	}
	budget := &models.Budget{
		OUID: ouID, Name: req.Name, Configuration: *cfg, CreatedBy: createdBy,
	}
	if req.Key != nil {
		budget.Key = *req.Key // else the store makes one
	}
	return budget, nil, nil
}

func (s *budgetService) Create(ctx context.Context, ouID, orgHandle, createdBy string, kind spec.Budget) (*spec.Budget, error) {
	req, reqErr := budgetFromKind(kind)
	if reqErr != nil {
		return nil, reqErr
	}
	if err := requireChannelAccess(ctx, ouID, nil, req.Warnings); err != nil {
		return nil, err
	}
	budget, errs, err := s.prepareBudget(ctx, s.newReferences(), ouID, orgHandle, createdBy, req)
	if err != nil {
		return nil, err
	}
	if len(errs) > 0 {
		return nil, errs[0]
	}
	err = s.budgetRepo.CreateForControlPlane(ctx, budget)
	var keyTaken *repositories.BudgetKeyTakenError
	if errors.As(err, &keyTaken) {
		return nil, budgetKeyTaken()
	}
	if errors.Is(err, utils.ErrBudgetAlreadyExists) {
		return nil, budgetNameTaken()
	}
	audit.Record(ctx, audit.ActionBudgetCreate, budgetAuditOptions(ouID, budget, err)...)
	if err != nil {
		return nil, fmt.Errorf("failed to create budget: %w", err)
	}
	// Sent after the commit and not retried: a gateway that misses it gets the budget when it next
	// connects.
	s.notifier.BudgetSaved(ctx, budget, true)
	return s.committed(ctx, ouID, orgHandle, budget), nil
}

// budgetAuditOptions describes a budget for its audit record.
func budgetAuditOptions(ouID string, b *models.Budget, err error) []audit.Option {
	return []audit.Option{
		audit.Org(ouID),
		audit.ResourceNamed(audit.ResourceBudget, b.ID.String(), b.Name),
		audit.Detail("budgetName", b.Name),
		audit.Detail("period", b.Configuration.Limit.Period),
		audit.Detail("action", b.Configuration.Limit.Action),
		audit.Result(err),
	}
}

func (s *budgetService) Get(ctx context.Context, ouID, orgHandle, name string) (*spec.Budget, error) {
	b, err := s.getBudget(ctx, ouID, name)
	if err != nil {
		return nil, err
	}
	if namesAPIKey(b.Configuration) {
		shown, err := shownKeysFor(ctx, s.apiKeyRepo, ouID)
		if err != nil {
			return nil, err
		}
		b.Configuration = hideKeys(b.Configuration, shown)
	}
	return s.response(ctx, ouID, orgHandle, b)
}

func (s *budgetService) List(ctx context.Context, ouID, orgHandle string, q BudgetListQuery) (*spec.BudgetListResponse, error) {
	limit, offset := q.Limit, q.Offset
	if limit == 0 {
		limit = budgetDefaultPageSize
	}
	if limit < 1 || limit > budgetMaxPageSize {
		return nil, invalidBudget("limit", msgQuery)
	}
	if offset < 0 {
		return nil, invalidBudget("offset", msgQuery)
	}
	matchers, filterErr := parseBudgetListFilters(q.Filters)
	if filterErr != nil {
		return nil, filterErr
	}
	if q.Status != "" && !slices.Contains(budgetListStatuses, q.Status) {
		return nil, invalidBudget("status", msgQuery)
	}
	if len([]rune(q.Search)) > maxBudgetSearch {
		return nil, invalidBudget("search", msgQuery)
	}
	search := strings.ToLower(strings.TrimSpace(q.Search))
	if unstorableQuery(search, q.Labels, matchers) {
		return spec.NewBudgetListResponse([]spec.Budget{}, 0, limit, offset), nil // no budget holds such text
	}
	query := repositories.BudgetSearch{Text: search, Labels: q.Labels}
	if q.Status == models.BudgetStatusActive || q.Status == models.BudgetStatusInactive {
		query.Status = q.Status
	}
	// agent:<project>/<agent> has rules of its own (budgetCountsAgent) and limitReached needs this
	// period's spend: the database narrows by the rest, and these and the pages are applied here.
	// An apiKey filter is applied to the names the caller is shown, so it is applied here too.
	var agents, keys []budgetListFilter
	for _, f := range matchers {
		switch {
		case f.typ == models.BudgetTypeAgent && strings.Contains(f.id, "/"):
			agents = append(agents, f)
		case f.typ == models.BudgetTypeAPIKey:
			keys = append(keys, f)
		default:
			query.Naming = append(query.Naming, repositories.BudgetRef{Type: f.typ, ID: f.id})
		}
	}
	pageHere := len(agents) > 0 || len(keys) > 0 || q.Status == budgetListStatusLimitReached
	if !pageHere {
		query.Limit, query.Offset = int(limit), int(offset)
	}
	found, count, err := s.budgetRepo.Search(ctx, ouID, query)
	if err != nil {
		return nil, fmt.Errorf("failed to list budgets: %w", err)
	}
	if len(keys) > 0 || slices.ContainsFunc(found, func(b models.Budget) bool { return namesAPIKey(b.Configuration) }) {
		shown, err := shownKeysFor(ctx, s.apiKeyRepo, ouID)
		if err != nil {
			return nil, err
		}
		for i := range found {
			found[i].Configuration = hideKeys(found[i].Configuration, shown)
		}
	}
	matched := make([]*models.Budget, 0, len(found))
	for i := range found {
		if budgetCountsAgents(&found[i].Configuration, agents) && budgetNamesKeys(&found[i].Configuration, keys) {
			matched = append(matched, &found[i])
		}
	}
	if !pageHere {
		page, _, err := s.responses(ctx, ouID, orgHandle, matched)
		if err != nil {
			return nil, err
		}
		return spec.NewBudgetListResponse(page, int32(count), limit, offset), nil //nolint:gosec // bounded by the organization's budgets
	}
	if q.Status == budgetListStatusLimitReached {
		// Needs this period's spend: read for every match, then paged.
		resps, spends, err := s.responses(ctx, ouID, orgHandle, matched)
		if err != nil {
			return nil, err
		}
		reached := make([]spec.Budget, 0, len(resps))
		for i := range resps {
			if budgetLimitReached(&resps[i], spends[i]) {
				reached = append(reached, resps[i])
			}
		}
		total := int32(len(reached)) //nolint:gosec // bounded by the organization's budgets
		start, end := pageBounds(offset, limit, total)
		return spec.NewBudgetListResponse(reached[start:end], total, limit, offset), nil
	}
	total := int32(len(matched)) //nolint:gosec // bounded by the organization's budgets
	start, end := pageBounds(offset, limit, total)
	page, _, err := s.responses(ctx, ouID, orgHandle, matched[start:end])
	if err != nil {
		return nil, err
	}
	return spec.NewBudgetListResponse(page, total, limit, offset), nil
}

// unstorableQuery reports whether the search text, a label or a filter asked for holds text no
// budget can, which the database refuses as a parameter.
func unstorableQuery(search string, labels []string, filters []budgetListFilter) bool {
	if utils.HasUnstorableText(search) || slices.ContainsFunc(labels, utils.HasUnstorableText) {
		return true
	}
	return slices.ContainsFunc(filters, func(f budgetListFilter) bool { return utils.HasUnstorableText(f.id) })
}

// response is a budget as the API returns it, with its spend this period.
func (s *budgetService) response(ctx context.Context, ouID, orgHandle string, b *models.Budget) (*spec.Budget, error) {
	resps, _, err := s.responses(ctx, ouID, orgHandle, []*models.Budget{b})
	if err != nil {
		return nil, err
	}
	return &resps[0], nil
}

// committed is the answer to a create or update that is stored. Spend that cannot be read is left
// out of it, rather than failing a write the caller would then send again.
func (s *budgetService) committed(ctx context.Context, ouID, orgHandle string, b *models.Budget) *spec.Budget {
	resp, err := s.response(ctx, ouID, orgHandle, b)
	if err != nil {
		slog.Error("Failed to read the spend of a saved budget", "budgetId", b.ID, "orgId", ouID, "error", err)
		return budgetAsKind(b, orgHandle)
	}
	return resp
}

// responses are budgets as the API returns them, each with its spend this period
// (status.currentPeriod), read in one query.
func (s *budgetService) responses(ctx context.Context, ouID, orgHandle string, budgets []*models.Budget) ([]spec.Budget, []*big.Rat, error) {
	out := make([]spec.Budget, len(budgets))
	spends := make([]*big.Rat, len(budgets)) // each budget's exact spend: the response shows it rounded
	ids := make([]uuid.UUID, len(budgets))
	for i, b := range budgets {
		out[i] = *budgetAsKind(b, orgHandle)
		ids[i] = b.ID
	}
	rows := []models.BudgetUsage{}
	if len(ids) > 0 {
		var err error
		if rows, err = s.usageRepo.ForBudgets(ctx, ouID, ids); err != nil {
			return nil, nil, fmt.Errorf("failed to read budget usage: %w", err)
		}
	}
	byBudget := map[uuid.UUID][]models.BudgetUsage{}
	for _, r := range rows {
		byBudget[r.BudgetID] = append(byBudget[r.BudgetID], r)
	}
	now := s.now()
	for i, b := range budgets {
		start := budgetPeriodStart(b.Configuration.Limit.Period, now)
		spent, unpriced := new(big.Rat), int64(0)
		for _, r := range byBudget[b.ID] {
			rowSpent, rowUnpriced := spendIn(r, start)
			spent.Add(spent, rowSpent)
			unpriced += rowUnpriced
		}
		out[i].Status.CurrentPeriod = spec.NewBudgetCurrentPeriod(
			start.Format(time.DateOnly), utils.USDString(spent), unpriced)
		spends[i] = spent
	}
	return out, spends, nil
}

// budgetPeriodStart is the start of the budget period that holds now: the UTC day, the week from
// Monday, or the month from the 1st.
func budgetPeriodStart(period string, now time.Time) time.Time {
	now = now.UTC()
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	switch period {
	case models.BudgetPeriodDay:
		return day
	case models.BudgetPeriodWeek:
		return day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7))
	default:
		return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	}
}

// spendIn is a usage's spend in the period starting at start: its stored totals, or nothing when
// they belong to an earlier period.
func spendIn(r models.BudgetUsage, start time.Time) (*big.Rat, int64) {
	if !r.PeriodStart.UTC().Equal(start) {
		return new(big.Rat), 0
	}
	spent, ok := new(big.Rat).SetString(r.Spent)
	if !ok {
		spent = new(big.Rat)
	}
	return spent, r.UnpricedRequests
}

func (s *budgetService) Usage(ctx context.Context, ouID, name string, limit, offset int32) (*spec.BudgetUsageListResponse, error) {
	if limit == 0 {
		limit = budgetDefaultPageSize
	}
	if limit < 1 || limit > budgetMaxPageSize {
		return nil, invalidBudget("limit", msgQuery)
	}
	if offset < 0 {
		return nil, invalidBudget("offset", msgQuery)
	}
	b, err := s.getBudget(ctx, ouID, name)
	if err != nil {
		return nil, err
	}
	rows, err := s.usageRepo.ForBudgets(ctx, ouID, []uuid.UUID{b.ID})
	if err != nil {
		return nil, fmt.Errorf("failed to read budget usage: %w", err)
	}
	var shown shownKeys
	if slices.ContainsFunc(rows, func(r models.BudgetUsage) bool { _, ok := r.Usage[models.BudgetTypeAPIKey]; return ok }) {
		if shown, err = shownKeysFor(ctx, s.apiKeyRepo, ouID); err != nil {
			return nil, err
		}
	}
	start := budgetPeriodStart(b.Configuration.Limit.Period, s.now())
	type usage struct {
		row   models.BudgetUsage
		spent *big.Rat
		label string
	}
	all := make([]usage, 0, len(rows))
	others := -1 // the one entry that sums the keys the caller is not shown
	for _, r := range rows {
		spent, unpriced := spendIn(r, start)
		r.UnpricedRequests = unpriced
		if name, ok := r.Usage[models.BudgetTypeAPIKey]; ok && shown.ofName(name) != name {
			if others >= 0 {
				all[others].spent.Add(all[others].spent, spent)
				all[others].row.UnpricedRequests = addCounts(all[others].row.UnpricedRequests, unpriced)
				continue
			}
			r.Usage = map[string]string{models.BudgetTypeAPIKey: otherKeys}
			others = len(all)
		}
		all = append(all, usage{row: r, spent: spent, label: budgetUsageLabel(r.Usage)})
	}
	// Highest spend first; equal spend by usage, so pages are stable.
	sort.SliceStable(all, func(i, j int) bool {
		if c := all[i].spent.Cmp(all[j].spent); c != 0 {
			return c > 0
		}
		return all[i].label < all[j].label
	})
	total := int32(len(all)) //nolint:gosec // bounded by the budget's usages
	from, to := pageBounds(offset, limit, total)
	page := make([]spec.BudgetUsageEntry, 0, to-from)
	for _, u := range all[from:to] {
		values := u.row.Usage
		if values == nil {
			values = map[string]string{}
		}
		page = append(page, *spec.NewBudgetUsageEntry(values, utils.USDString(u.spent), u.row.UnpricedRequests))
	}
	return spec.NewBudgetUsageListResponse(start.Format(time.DateOnly), page, total, limit, offset), nil
}

// budgetUsageLabel names a usage by its values, project first then agent, then the other types by
// name; "" for the shared limit.
func budgetUsageLabel(values map[string]string) string {
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	rank := func(k string) int {
		switch k {
		case models.BudgetTypeProject:
			return 0
		case models.BudgetTypeAgent:
			return 1
		}
		return 2
	}
	sort.Slice(keys, func(i, j int) bool {
		if ri, rj := rank(keys[i]), rank(keys[j]); ri != rj {
			return ri < rj
		}
		return keys[i] < keys[j]
	})
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, values[k])
	}
	return strings.Join(parts, "/")
}

func (s *budgetService) Update(ctx context.Context, ouID, orgHandle, name string, kind spec.Budget) (*spec.Budget, error) {
	req, reqErr := budgetFromKind(kind)
	if reqErr != nil {
		return nil, reqErr
	}
	if req.Name != name {
		return nil, invalidBudget("metadata.name", msgName)
	}
	b, err := s.getBudget(ctx, ouID, name)
	if err != nil {
		return nil, err
	}
	if orgErr := checkBudgetOrg(req.OrgID, orgHandle); orgErr != nil {
		return nil, orgErr
	}
	if keyErr := checkBudgetKey(req.Key, b.Key); keyErr != nil {
		return nil, keyErr
	}
	if fixedErr := fixedFieldsUnchanged(b, req); fixedErr != nil {
		return nil, fixedErr
	}
	if err := requireChannelAccess(ctx, ouID, b.Configuration.Warnings, req.Warnings); err != nil {
		return nil, err
	}
	cfg, errs := validateBudgetEdit(name, b.Configuration, req)
	if len(errs) > 0 {
		return nil, errs[0]
	}
	if refErr, err := s.newReferences().checkEditable(ctx, ouID, cfg); err != nil {
		return nil, err
	} else if refErr != nil {
		return nil, refErr
	}
	// The read above, the checks and this write are not one transaction: two updates at the same
	// time both pass and the later write wins.
	b.Configuration = *cfg
	err = s.budgetRepo.Update(ctx, b)
	if errors.Is(err, utils.ErrBudgetNotFound) {
		return nil, budgetNotFound()
	}
	audit.Record(ctx, audit.ActionBudgetUpdate, budgetAuditOptions(ouID, b, err)...)
	if err != nil {
		return nil, fmt.Errorf("failed to update budget: %w", err)
	}
	s.notifier.BudgetSaved(ctx, b, false)
	return s.committed(ctx, ouID, orgHandle, b), nil
}

// requireChannelAccess refuses naming a notification channel the budget did not already have
// unless the caller holds events:read, the permission that lists channels. It is checked before
// the channels are looked up. Keeping or removing channels needs nothing more than the write.
// Names are compared as they are stored, trimmed.
func requireChannelAccess(ctx context.Context, ouID string, current *models.BudgetWarnings, next *spec.BudgetWarnings) error {
	if next == nil {
		return nil
	}
	perm, short := jwtassertion.FirstMissingScope(ctx, rbac.EventsRead)
	if !short {
		return nil
	}
	for _, name := range next.Channels {
		if current != nil && slices.Contains(current.Channels, strings.TrimSpace(name)) {
			continue
		}
		// Recorded as requireEnvironmentTier records a missing scope.
		audit.RecordAncillary(
			ctx, audit.ActionAuthzDeny,
			audit.Org(ouID),
			audit.OutcomeOpt(audit.OutcomeDeny),
			audit.RequiredPermissions(perm),
			audit.Detail("reason", "missing-channel-scope"),
			audit.Detail("missingScope", perm.Scope()),
			audit.Detail("grantedScopes", jwtassertion.GrantedScopeCount(ctx)),
		)
		return fmt.Errorf("%w: %s is required to change spec.warnings.channels", utils.ErrForbidden, perm.Scope())
	}
	return nil
}

// fixedFieldsUnchanged checks an update sends the fields fixed after creation as stored: period,
// limit.splitBy and filters.
func fixedFieldsUnchanged(b *models.Budget, req budgetRequest) *BudgetError {
	fixed := func(field, what string) *BudgetError {
		return invalidBudget(field, msgChange)
	}
	stored := b.Configuration
	if req.Limit.Period != stored.Limit.Period {
		return fixed("spec.limit.period", "Period")
	}
	v := &budgetValidator{}
	split := v.split(req.Limit.SplitBy)
	filters := v.filters(req.Filters)
	if first := v.first(); first != nil {
		return first
	}
	if !reflect.DeepEqual(split, stored.Limit.SplitBy) {
		return fixed("spec.limit.splitBy", "What the limit is separated by")
	}
	if !sameBudgetFilters(filters, stored.Filters) {
		return fixed("spec.filters", "Filters")
	}
	return nil
}

// sameBudgetFilters reports whether two budgets cover the same: the order of filters has no meaning.
func sameBudgetFilters(a, b []models.BudgetFilter) bool {
	keys := func(filters []models.BudgetFilter) []string {
		out := make([]string, len(filters))
		for i, f := range filters {
			key, _ := json.Marshal(f) // a filter is strings only, so it always encodes
			out[i] = string(key)
		}
		slices.Sort(out)
		return out
	}
	return slices.Equal(keys(a), keys(b))
}

func (s *budgetService) Delete(ctx context.Context, ouID, name string) error {
	b, err := s.getBudget(ctx, ouID, name)
	if err != nil {
		return err
	}
	err = s.budgetRepo.Delete(ctx, ouID, name)
	if errors.Is(err, utils.ErrBudgetNotFound) {
		return budgetNotFound()
	}
	audit.Record(ctx, audit.ActionBudgetDelete,
		audit.Org(ouID), audit.ResourceNamed(audit.ResourceBudget, b.ID.String(), name),
		audit.Detail("budgetName", name), audit.Result(err))
	if err != nil {
		return fmt.Errorf("failed to delete budget: %w", err)
	}
	s.notifier.BudgetDeleted(ctx, b)
	return nil
}

func (s *budgetService) BudgetsFilteringOnLLMProvider(ctx context.Context, ouID, providerHandle string) ([]string, error) {
	all, err := s.budgetRepo.List(ctx, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to list budgets: %w", err)
	}
	names := []string{}
	for i := range all {
		if budgetNamesLLMProvider(&all[i].Configuration, providerHandle) {
			names = append(names, all[i].Name)
		}
	}
	return names, nil
}

// budgetNamesLLMProvider reports whether a filter or an exemption of the budget names the provider.
func budgetNamesLLMProvider(c *models.BudgetConfig, providerHandle string) bool {
	names := func(typ string, id *string) bool {
		return typ == models.BudgetTypeLLMProvider && id != nil && *id == providerHandle
	}
	return slices.ContainsFunc(c.Filters, func(f models.BudgetFilter) bool { return names(f.Type, f.ID) }) ||
		slices.ContainsFunc(c.Exemptions, func(e models.BudgetExemption) bool { return names(e.Type, e.ID) })
}

func (s *budgetService) BudgetsNamingChannel(ctx context.Context, ouID, destinationName string) ([]string, error) {
	all, err := s.budgetRepo.List(ctx, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to list budgets: %w", err)
	}
	names := []string{}
	for i := range all {
		if w := all[i].Configuration.Warnings; w != nil && slices.Contains(w.Channels, destinationName) {
			names = append(names, all[i].Name)
		}
	}
	return names, nil
}

// describeBudgets names up to maxNamedBudgets budgets for an error message.
func describeBudgets(names []string) string {
	if len(names) <= maxNamedBudgets {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:maxNamedBudgets], ", "), len(names)-maxNamedBudgets)
}

// budgetLimitReached reports whether a budget with one shared limit has spent up to the point it
// acts at this period. A split budget has a limit per value, so it never does.
func budgetLimitReached(b *spec.Budget, spent *big.Rat) bool {
	if b.Spec.Limit.SplitBy != nil || b.Status == nil || b.Status.CurrentPeriod == nil {
		return false
	}
	limit, ok := new(big.Rat).SetString(b.Spec.Limit.Amount)
	if !ok || limit.Sign() <= 0 {
		return false
	}
	point := new(big.Rat).Set(limit)
	if b.Spec.Limit.Action == models.BudgetActionBlock && b.Spec.Limit.BlockAt != nil {
		point.Mul(point, big.NewRat(int64(*b.Spec.Limit.BlockAt), 100))
	}
	return spent.Cmp(point) >= 0
}

type budgetListFilter struct{ typ, id string }

// parseBudgetListFilters reads type:id list filters.
func parseBudgetListFilters(filters []string) ([]budgetListFilter, *BudgetError) {
	out := make([]budgetListFilter, 0, len(filters))
	for i, f := range filters {
		typ, id, ok := strings.Cut(f, ":")
		if !ok || id == "" || !slices.Contains(budgetListFilterTypes, typ) {
			return nil, invalidBudget(fmt.Sprintf("filter[%d]", i), msgQuery)
		}
		out = append(out, budgetListFilter{typ: typ, id: id})
	}
	return out, nil
}

// budgetNamesKeys reports whether a filter or exemption of the budget names every API key asked for, each
// an apiKey list filter.
func budgetNamesKeys(c *models.BudgetConfig, keys []budgetListFilter) bool {
	for _, f := range keys {
		named := func(typ string, id *string) bool { return typ == models.BudgetTypeAPIKey && id != nil && *id == f.id }
		if !slices.ContainsFunc(c.Filters, func(x models.BudgetFilter) bool { return named(x.Type, x.ID) }) &&
			!slices.ContainsFunc(c.Exemptions, func(x models.BudgetExemption) bool { return named(x.Type, x.ID) }) {
			return false
		}
	}
	return true
}

// budgetCountsAgents reports whether the budget counts every agent asked for, each an
// agent:<project>/<agent> list filter.
func budgetCountsAgents(c *models.BudgetConfig, agents []budgetListFilter) bool {
	for _, f := range agents {
		project, agent, _ := strings.Cut(f.id, "/")
		if !budgetCountsAgent(c, project, agent) {
			return false
		}
	}
	return true
}

// budgetCountsAgent reports whether the budget names the agent, or names the agent's project
// without naming any agent. Filters of one type are alternatives: the agent matches when any of
// the type's filters does. An id-less agent filter (any agent) counts the agent when the budget's
// project filters name its project, or when the budget names no project at all (it counts every
// agent); an id-less project filter names no project. Other filters (provider, API key,
// attributes) are not considered.
func budgetCountsAgent(c *models.BudgetConfig, project, agent string) bool {
	projectsNamed, projectNamed, anyAgent, agentsNamed, agentNamed := false, false, false, false, false
	for _, x := range c.Filters {
		switch {
		case x.Type == models.BudgetTypeAgent && x.ID == nil:
			anyAgent = true
		case x.Type == models.BudgetTypeAgent:
			agentsNamed = true
			if x.Project != nil && *x.Project == project && *x.ID == agent {
				agentNamed = true
			}
		case x.Type == models.BudgetTypeProject && x.ID != nil:
			projectsNamed = true
			if *x.ID == project {
				projectNamed = true
			}
		}
	}
	for _, e := range c.Exemptions {
		switch {
		case e.Type == models.BudgetTypeProject && e.ID != nil && *e.ID == project:
			return false
		case e.Type == models.BudgetTypeAgent && e.ID != nil && e.Project != nil && *e.Project == project && *e.ID == agent:
			return false
		}
	}
	switch {
	case agentsNamed:
		return agentNamed && (!projectsNamed || projectNamed)
	case anyAgent:
		return !projectsNamed || projectNamed
	}
	return projectNamed
}

// pageBounds are the ends of one page within total items. The offset is the caller's, so it is never
// added to before it is bounded.
func pageBounds(offset, limit, total int32) (start, end int32) {
	start = min(offset, total)
	return start, start + min(limit, total-start)
}

// budgetAsKind is a stored budget as the API returns it: the Budget kind, with the org-id
// annotation, spec.budgetKey and the server's fields in status.
func budgetAsKind(b *models.Budget, orgHandle string) *spec.Budget {
	c := b.Configuration
	filters := make([]spec.BudgetFilter, 0, len(c.Filters))
	for _, x := range c.Filters {
		filters = append(filters, spec.BudgetFilter{Type: x.Type, Id: x.ID, Project: x.Project, Expression: x.Expression})
	}
	exemptions := make([]spec.BudgetExemption, 0, len(c.Exemptions))
	for _, x := range c.Exemptions {
		exemptions = append(exemptions, spec.BudgetExemption{Type: x.Type, Id: x.ID, Project: x.Project, Expression: x.Expression})
	}
	displayName, status := c.DisplayName, c.Status
	budgetSpec := spec.BudgetSpec{
		DisplayName: &displayName, Description: c.Description, Status: &status,
		Limit:   spec.BudgetLimit{Amount: c.Limit.Amount, Period: c.Limit.Period, Action: c.Limit.Action, BlockAt: c.Limit.BlockAt},
		Filters: filters, Exemptions: exemptions,
	}
	if c.Limit.SplitBy != nil {
		budgetSpec.Limit.SplitBy = &spec.BudgetSplit{Type: c.Limit.SplitBy.Type, Expression: c.Limit.SplitBy.Expression}
	}
	if c.Warnings != nil {
		budgetSpec.Warnings = &spec.BudgetWarnings{Thresholds: c.Warnings.Thresholds, Channels: c.Warnings.Channels}
	}
	budgetSpec.BudgetKey = &b.Key
	annotations := map[string]string{}
	if orgHandle != "" {
		annotations[models.BudgetOrgAnnotation] = orgHandle
	}
	metadata := spec.BudgetMetadata{Name: b.Name, Labels: c.Labels, Annotations: &annotations}
	serverStatus := spec.NewBudgetServerStatus(b.CreatedAt, b.UpdatedAt)
	if b.CreatedBy != "" {
		createdBy := b.CreatedBy
		serverStatus.CreatedBy = &createdBy
	}
	kind := spec.NewBudget(models.BudgetAPIVersion, models.BudgetKindName, metadata, budgetSpec)
	kind.Status = serverStatus
	return kind
}
