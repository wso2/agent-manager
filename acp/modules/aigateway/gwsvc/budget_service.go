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
	"io"
	"log/slog"
	"math/big"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/types"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/modkit"
	"github.com/wso2/agent-manager/acp/modkit/contracts/notifyv1"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwaudit"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwutil"
	"github.com/wso2/agent-manager/acp/pkg/apiv1"
	"github.com/wso2/agent-manager/acp/pkg/httpx"
)

// AnnotationOrgID names the organization that owns a budget, by handle. Every budget
// carries it; one sent without it gets the caller's organization.
const AnnotationOrgID = "acp.choreolabs.com/org-id"

// The same annotation on a gateway's Budget.
const GatewayAnnotationOrgID = "gateway.choreolabs.com/org-id"

// The fields of the errors about the organization and the budget's key, as paths from the
// document root. A budget's key, what gateways count its spend under, is spec.budgetKey: the
// control plane makes it when the budget is created and never changes it; a create request
// may carry its own.
const (
	fieldOrgID     = "metadata.annotations." + AnnotationOrgID
	fieldBudgetKey = "spec.budgetKey"
)

// Budget field values and limits.
const (
	budgetAPIVersion      = gwmodels.BudgetAPIVersion
	budgetStatusActive    = "active"
	budgetStatusInactive  = "inactive"
	budgetDefaultPageSize = 20
	budgetMaxPageSize     = 100
	budgetActionBlock     = "block"
	budgetActionAllow     = "allow"
	budgetDefaultBlockAt  = 100

	budgetTypeLLMProvider = gwmodels.BudgetFilterLLMProvider
	budgetTypeProject     = "project"
	budgetTypeAgent       = "agent"
	budgetTypeAPIKey      = "apiKey"
	budgetTypeAttribute   = "attribute"

	maxBudgetDisplayName = 255
	maxBudgetDescription = 1023
	maxBudgetFilters     = 20
	maxBudgetExemptions  = 100
	maxBudgetThresholds  = 10
	maxBudgetThreshold   = 1000
	maxBudgetChannels    = 20
	// maxBudgetExpression caps an attribute's CEL expression; gateways run it on every request.
	maxBudgetExpression = 1024
)

// gatewayConsumerTypes are the consumer types (filter, splitBy and exemption types other
// than llmProvider) gateways can identify: token claims (attribute); the project and agent
// of an agent's hidden LLM proxy, from its annotations; and the API key a request
// authenticated with. A type not listed here is refused (UNSUPPORTED_CONSUMER).
var gatewayConsumerTypes = []string{budgetTypeAttribute, budgetTypeProject, budgetTypeAgent, budgetTypeAPIKey}

var (
	budgetNamePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	// The gateway's own rule for a budget key, so every key sent to a gateway is one it accepts.
	budgetKeyPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	// The gateway's own rule (its management API), so every budget saved here is one a
	// gateway accepts: above zero, at most 12 whole digits and 2 decimals, no leading zeros.
	budgetAmountPattern = regexp.MustCompile(`^([1-9][0-9]{0,11}(\.[0-9]{1,2})?|0\.([1-9][0-9]?|0[1-9]))$`)
	budgetPeriods       = []string{"day", "week", "month"}
	// budgetFilterTypes are the types of a filter and of limit.splitBy.
	budgetFilterTypes = []string{budgetTypeLLMProvider, budgetTypeProject, budgetTypeAgent, budgetTypeAPIKey, budgetTypeAttribute}
)

// BudgetError is a budget request the service refuses: Code is the ErrorResponse code,
// Field the payload field it is about (empty when it is about the whole request).
type BudgetError struct {
	Code    string
	Message string
	Field   string
}

func (e *BudgetError) Error() string { return e.Message }

// Unwrap returns the class of the refusal, which sets the response status.
func (e *BudgetError) Unwrap() error {
	switch e.Code {
	case gwerr.ErrCodeBudgetAlreadyExists:
		return gwerr.ErrBudgetConflict
	case gwerr.ErrCodeBudgetNotFound:
		return gwerr.ErrBudgetNotFound
	case gwerr.ErrCodeArtifactReadOnly:
		return gwerr.ErrArtifactReadOnly
	case gwerr.ErrCodeArtifactDeployed:
		return gwerr.ErrArtifactDeployed
	}
	return gwerr.ErrBudgetInvalid
}

func invalidBudget(field, message string) error {
	return &BudgetError{Code: httpx.ErrCodeValidation, Message: message, Field: field}
}

// budgetCELEnv is the environment gateways compile budget expressions in (the budget
// system policy): the policy engine's request, with Auth.
var budgetCELEnv = sync.OnceValues(func() (*cel.Env, error) {
	return cel.NewEnv(cel.Variable("request", cel.MapType(cel.StringType, cel.DynType)))
})

// checkBudgetExpression refuses an expression gateways would skip (INVALID_EXPRESSION): it
// must compile, and return bool as a condition (a filter or exemption) or a string or list
// as the value a split limit is given by (limit.splitBy). Claims are dynamic, so most types
// are known only when it runs.
func checkBudgetExpression(field, expression string, split bool) error {
	env, err := budgetCELEnv()
	if err != nil {
		return fmt.Errorf("failed to create the expression environment: %w", err)
	}
	invalid := &BudgetError{Code: gwerr.ErrCodeInvalidExpression, Field: field, Message: msgExpression}
	ast, issues := env.Compile(expression)
	if issues != nil && issues.Err() != nil {
		return invalid
	}
	out := ast.OutputType()
	switch {
	case out == types.DynType:
	case split && out != types.StringType && out.Kind() != types.ListKind:
		return invalid
	case !split && out != types.BoolType:
		return invalid
	}
	if tooCostly(env, ast) {
		return invalid
	}
	return nil
}

// maxBudgetExpressionCost is the gateway's cost limit for one budget expression per request
// (system-policies/ai-cost maxExpressionCost): above it the gateway stops the expression and
// the budget counts nothing.
const maxBudgetExpressionCost = 10000

// tooCostly runs the expression once on an empty request under the gateway's cost limit.
// Claims are known only when a request arrives, so a static estimate cannot bound most
// expressions; but one that exceeds the limit with no input (nested macros over large
// literal lists) always will, and the gateway would skip it. Other errors (a claim that
// is not there) are expected here and ignored.
func tooCostly(env *cel.Env, ast *cel.Ast) bool {
	prg, err := env.Program(ast, cel.CostLimit(maxBudgetExpressionCost))
	if err != nil {
		return false
	}
	_, _, err = prg.Eval(map[string]any{"request": map[string]any{}})
	return err != nil && strings.Contains(err.Error(), "cost limit exceeded")
}

func unsupportedConsumer(field string) error {
	return &BudgetError{Code: gwerr.ErrCodeUnsupportedConsumer, Field: field, Message: msgUnsupported}
}

// budgetReferenceNotFound is a budget naming something that does not exist: what is the kind of
// thing ("LLM provider", "project"), and the field says which entry named it.
func budgetReferenceNotFound(field, what string) error {
	return &BudgetError{Code: gwerr.ErrCodeReferenceNotFound, Message: "Referenced " + what + " not found", Field: field}
}

// BudgetService manages the organization's budgets.
type BudgetService interface {
	// Create stores a new, active budget for the organization. createdBy is the caller.
	Create(ctx context.Context, ouID, createdBy string, kind apiv1.Budget) (*apiv1.Budget, error)
	// Import creates the budgets of a CSV file, one per row, all or none.
	// onExisting says what a row naming an existing budget does: fail (default), skip or
	// update.
	// The result lists each row's errors; applied says whether they were saved. A file that
	// cannot be read is a *BudgetError with code INVALID_CSV.
	Import(ctx context.Context, ouID, createdBy string, file io.Reader, dryRun bool, onExisting string) (*apiv1.BudgetImportResult, error)
	// Get returns the organization's budget named name.
	Get(ctx context.Context, ouID, name string) (*apiv1.Budget, error)
	// List returns a page of the organization's budgets matching every filter (type:id).
	List(ctx context.Context, ouID string, filters []string, labels []string, search, status string, limit, offset int32) (*apiv1.BudgetListResponse, error)
	// Update replaces a budget's editable fields.
	Update(ctx context.Context, ouID, name string, kind apiv1.Budget) (*apiv1.Budget, error)
	// Usage returns a page of the budget's usages with their spend this period,
	// highest first (GET /budgets/{budgetName}/budget-usage).
	Usage(ctx context.Context, ouID, name string, limit, offset int32) (*apiv1.BudgetUsageListResponse, error)
	// Delete deletes a budget.
	Delete(ctx context.Context, ouID, name string) error
}

type budgetService struct {
	budgetRepo   gwrepo.BudgetRepository
	imports      gwrepo.GatewayImportRepository
	gatewayRepo  gwrepo.GatewayRepository
	artifactRepo gwrepo.ArtifactRepository
	apiKeyRepo   gwrepo.APIKeyRepository
	core         modkit.CoreAPI
	gateways     BudgetGatewaySender
	usageRepo    gwrepo.BudgetUsageRepository
	channels     notifyv1.Notifier
	perms        *Permissions
	now          func() time.Time
}

// NewBudgetService creates a BudgetService. gateways sends budgets to the gateways that
// enforce them; usageRepo holds the spend the gateways report; perms answers whether the
// caller may name notification channels. imports and gatewayRepo say which gateways still
// hold a budget they made.
func NewBudgetService(
	budgetRepo gwrepo.BudgetRepository,
	imports gwrepo.GatewayImportRepository,
	gatewayRepo gwrepo.GatewayRepository,
	artifactRepo gwrepo.ArtifactRepository,
	apiKeyRepo gwrepo.APIKeyRepository,
	core modkit.CoreAPI,
	gateways BudgetGatewaySender,
	usageRepo gwrepo.BudgetUsageRepository,
	channels notifyv1.Notifier,
	perms *Permissions,
) BudgetService {
	return &budgetService{
		budgetRepo: budgetRepo, imports: imports, gatewayRepo: gatewayRepo, artifactRepo: artifactRepo, apiKeyRepo: apiKeyRepo, core: core,
		gateways: gateways, usageRepo: usageRepo, channels: channels, perms: perms, now: time.Now,
	}
}

// BuildGatewayBudget turns a stored budget into a gateway's Budget kind, with the org-id
// annotation naming its organization (orgName, its handle) and spec.budgetKey (key, as
// stored).
func BuildGatewayBudget(name, key, orgName string, cfg gwmodels.BudgetConfig) gwmodels.GatewayBudget {
	metadata := gwmodels.BudgetKindMetadata{Name: name}
	if orgName != "" {
		metadata.Annotations = map[string]string{GatewayAnnotationOrgID: orgName}
	}
	return gwmodels.GatewayBudget{
		APIVersion: gwmodels.GatewayBudgetAPIVersion, Kind: gwmodels.KindBudget, Metadata: metadata,
		Spec: gwmodels.GatewayBudgetSpec{
			BudgetKey: key, Status: cfg.Status, Limit: cfg.Limit, Filters: cfg.Filters, Exemptions: cfg.Exemptions,
		},
	}
}

// budgetRequest is a new budget's fields: from a Budget kind (Create, Update) or a CSV
// row (Import).
type budgetRequest struct {
	Name string
	// OrgId is the org-id annotation: nil when left out, filled in with the path's.
	OrgId       *string
	Key         *string // spec.budgetKey: nil when left out, made by the repository
	DisplayName *string
	Description *string
	Status      *string
	Limit       apiv1.BudgetLimit
	Filters     []apiv1.BudgetFilter
	Exemptions  []apiv1.BudgetExemption
	Warnings    *apiv1.BudgetWarnings
	Labels      []string
}

// budgetUpdateRequest is what an update may change; the other fields are fixed after creation.
type budgetUpdateRequest struct {
	DisplayName *string
	Description *string
	Status      *string
	Limit       budgetUpdateLimit
	Exemptions  []apiv1.BudgetExemption
	Warnings    *apiv1.BudgetWarnings
	// Labels replace the budget's labels; they can change on any budget.
	Labels []string
}

// budgetUpdateLimit is the editable part of the limit; period and splitBy are fixed.
type budgetUpdateLimit struct {
	Amount  string
	Action  string
	BlockAt *int32
}

// budgetFromKind reads a Budget kind sent to the API; its org-id annotation, if given, must
// name the caller's organization, and its spec.budgetKey, if given, must be a valid key;
// other annotations are ignored.
func budgetFromKind(kind apiv1.Budget) (budgetRequest, error) {
	if kind.ApiVersion != budgetAPIVersion {
		return budgetRequest{}, invalidBudget("apiVersion", msgBudget)
	}
	if kind.Kind != gwmodels.KindBudget {
		return budgetRequest{}, invalidBudget("kind", msgBudget)
	}
	req := budgetRequest{
		Name: kind.Metadata.Name, DisplayName: kind.Spec.DisplayName, Description: kind.Spec.Description,
		Status: kind.Spec.Status, Limit: kind.Spec.Limit,
		Filters: kind.Spec.Filters, Exemptions: kind.Spec.Exemptions, Warnings: kind.Spec.Warnings,
	}
	req.Labels = kind.Metadata.Labels
	if key := kind.Spec.BudgetKey; key != nil {
		if !budgetKeyPattern.MatchString(*key) {
			return budgetRequest{}, invalidBudget(fieldBudgetKey, msgKey)
		}
		req.Key = key
	}
	if kind.Metadata.Annotations != nil {
		for name := range *kind.Metadata.Annotations {
			if name != AnnotationOrgID {
				return budgetRequest{}, invalidBudget("metadata.annotations", msgAnnotations)
			}
		}
		if org, ok := (*kind.Metadata.Annotations)[AnnotationOrgID]; ok {
			org = strings.TrimSpace(org)
			if org == "" {
				return budgetRequest{}, invalidBudget(fieldOrgID, msgOrg)
			}
			req.OrgId = &org
		}
	}
	return req, nil
}

func (s *budgetService) Create(ctx context.Context, ouID, createdBy string, kind apiv1.Budget) (*apiv1.Budget, error) {
	req, err := budgetFromKind(kind)
	if err != nil {
		return nil, err
	}
	return s.create(ctx, ouID, createdBy, req)
}

func (s *budgetService) create(ctx context.Context, ouID, createdBy string, req budgetRequest) (*apiv1.Budget, error) {
	if ouID == "" {
		return nil, gwerr.ErrOrganizationNotFound
	}
	if err := s.requireChannelAccess(ctx, nil, req.Warnings); err != nil {
		return nil, err
	}
	budget, err := s.prepareBudget(ctx, ouID, createdBy, req)
	if err != nil {
		return nil, err
	}
	if err := s.budgetRepo.CreateForControlPlane(ctx, budget, req.Name); err != nil {
		var keyTaken *gwrepo.BudgetKeyTakenError
		if errors.As(err, &keyTaken) {
			return nil, budgetKeyTaken()
		}
		if errors.Is(err, gwerr.ErrBudgetAlreadyExists) {
			return nil, budgetNameTaken()
		}
		return nil, err
	}
	modkit.AuditResource(ctx, gwaudit.ResourceBudget, budget.ID.String(), req.Name)
	// Sent after the commit and not retried: a failure is logged, and a gateway that
	// misses it gets the budget when it next connects.
	s.gateways.SendBudget(ctx, budget, true)
	return s.committed(ctx, ouID, budget), nil
}

// prepareBudget checks a new budget and every name it refers
// to, and returns it ready to store; Create and Import share it.
func (s *budgetService) prepareBudget(ctx context.Context, ouID, createdBy string, req budgetRequest) (*gwmodels.Budget, error) {
	return s.prepareBudgetWith(ctx, ouID, createdBy, req, func() (string, error) { return s.orgHandle(ctx, ouID) })
}

// prepareBudgetWith is prepareBudget with the organization's handle supplied, so Import
// reads it once for all rows. It is asked for after the budget's own fields pass.
func (s *budgetService) prepareBudgetWith(ctx context.Context, ouID, createdBy string, req budgetRequest, orgHandle func() (string, error)) (*gwmodels.Budget, error) {
	cfg, err := normalizeBudget(req)
	if err != nil {
		return nil, err
	}
	orgName, err := orgHandle()
	if err != nil {
		return nil, err
	}
	if err := sameOrg(req.OrgId, orgName); err != nil {
		return nil, err
	}
	if err := s.checkReferences(ctx, ouID, cfg); err != nil {
		return nil, err
	}
	budget := &gwmodels.Budget{
		OrgID: ouID, Configuration: *cfg, CreatedBy: createdBy,
		OrgName: orgName,
	}
	if req.Key != nil {
		budget.Key = *req.Key
	}
	return budget, nil
}

func budgetNameTaken() error {
	return &BudgetError{Code: gwerr.ErrCodeBudgetAlreadyExists, Field: "metadata.name", Message: msgExists}
}

// budgetKeyTaken is a key another budget of the organization has, refused as a taken name is.
func budgetKeyTaken() error {
	return &BudgetError{Code: gwerr.ErrCodeBudgetAlreadyExists, Field: fieldBudgetKey, Message: msgExists}
}

// sameOrg checks a budget's org-id annotation, when sent, names the organization it is
// created or updated in. A budget belongs to one organization; left out, it is that one.
func sameOrg(sent *string, orgName string) error {
	if sent == nil || *sent == orgName {
		return nil
	}
	return invalidBudget(fieldOrgID, msgOrg)
}

// sameKey checks a budget's spec.budgetKey, when sent on update, is the budget's own:
// the key never changes. Left out, there is nothing to check.
func sameKey(sent *string, stored string) error {
	if sent == nil || *sent == stored {
		return nil
	}
	return invalidBudget(fieldBudgetKey, msgKey)
}

// orgHandle returns the organization's handle.
func (s *budgetService) orgHandle(ctx context.Context, ouID string) (string, error) {
	org, err := LookupOrg(ctx, s.core, ouID)
	if err != nil {
		return "", fmt.Errorf("failed to get organization: %w", err)
	}
	return org.Handle, nil
}

func budgetNotFound() error {
	return &BudgetError{Code: gwerr.ErrCodeBudgetNotFound, Message: msgNotFound}
}

// getBudget loads a budget, answering BUDGET_NOT_FOUND when there is none.
func (s *budgetService) getBudget(ctx context.Context, ouID, name string) (*gwmodels.Budget, error) {
	if ouID == "" {
		return nil, gwerr.ErrOrganizationNotFound
	}
	b, err := s.budgetRepo.Get(ctx, ouID, name)
	if errors.Is(err, gwerr.ErrBudgetNotFound) {
		return nil, budgetNotFound()
	}
	return b, err
}

func (s *budgetService) Get(ctx context.Context, ouID, name string) (*apiv1.Budget, error) {
	b, err := s.getBudget(ctx, ouID, name)
	if err != nil {
		return nil, err
	}
	shown, err := shownKeysFor(ctx, s.perms, s.apiKeyRepo, s.core, ouID)
	if err != nil {
		return nil, err
	}
	b.Configuration = hideKeys(b.Configuration, shown)
	return s.response(ctx, ouID, b)
}

func (s *budgetService) List(ctx context.Context, ouID string, filters []string, labels []string, search, status string, limit, offset int32) (*apiv1.BudgetListResponse, error) {
	if ouID == "" {
		return nil, gwerr.ErrOrganizationNotFound
	}
	if limit == 0 {
		limit = budgetDefaultPageSize
	}
	if limit < 1 || limit > budgetMaxPageSize {
		return nil, invalidBudget("limit", msgQuery)
	}
	if offset < 0 {
		return nil, invalidBudget("offset", msgQuery)
	}
	matchers, err := parseBudgetFilters(filters)
	if err != nil {
		return nil, err
	}
	if status != "" && !slices.Contains(budgetListStatuses, status) {
		return nil, invalidBudget("status", msgQuery)
	}
	if len([]rune(search)) > maxBudgetSearch {
		return nil, invalidBudget("search", msgQuery)
	}
	search = strings.ToLower(strings.TrimSpace(search))
	// An organization has at most a few thousand budgets, so they are
	// filtered here rather than with database-specific JSON queries.
	all, err := s.budgetRepo.List(ctx, ouID)
	if err != nil {
		return nil, err
	}
	shown, err := shownKeysFor(ctx, s.perms, s.apiKeyRepo, s.core, ouID)
	if err != nil {
		return nil, err
	}
	matched := make([]*gwmodels.Budget, 0, len(all))
	for i := range all {
		// Before filtering, so that a filter cannot find a hidden name.
		all[i].Configuration = hideKeys(all[i].Configuration, shown)
		if !budgetMatches(&all[i].Configuration, matchers) || !budgetHasLabels(&all[i].Configuration, labels) ||
			!budgetSearchMatches(&all[i], search) {
			continue
		}
		if status == budgetStatusActive || status == budgetStatusInactive {
			if all[i].Configuration.Status != status {
				continue
			}
		}
		matched = append(matched, &all[i])
	}
	// Ordered by the name people see, so pages are stable.
	sort.SliceStable(matched, func(a, b int) bool {
		x, y := strings.ToLower(matched[a].Configuration.DisplayName), strings.ToLower(matched[b].Configuration.DisplayName)
		if x != y {
			return x < y
		}
		return matched[a].Name < matched[b].Name
	})
	if status == budgetListStatusLimitReached {
		// Needs this period's spend: read for every match, then paged.
		resps, spends, err := s.responses(ctx, ouID, matched)
		if err != nil {
			return nil, err
		}
		reached := make([]apiv1.Budget, 0, len(resps))
		for i, r := range resps {
			if budgetLimitReached(&r, spends[i]) {
				reached = append(reached, r)
			}
		}
		total := int32(len(reached))
		start, end := pageBounds(offset, limit, total)
		return apiv1.NewBudgetListResponse(reached[start:end], total, limit, offset), nil
	}
	total := int32(len(matched))
	start, end := pageBounds(offset, limit, total)
	page, _, err := s.responses(ctx, ouID, matched[start:end])
	if err != nil {
		return nil, err
	}
	return apiv1.NewBudgetListResponse(page, total, limit, offset), nil
}

// response is a budget as the API returns it, with its spend this period.
func (s *budgetService) response(ctx context.Context, ouID string, b *gwmodels.Budget) (*apiv1.Budget, error) {
	resps, _, err := s.responses(ctx, ouID, []*gwmodels.Budget{b})
	if err != nil {
		return nil, err
	}
	return &resps[0], nil
}

// committed is the answer to a write that is already stored. When the spend cannot be read, the
// budget is returned without it: an error would tell the caller the write did not happen.
func (s *budgetService) committed(ctx context.Context, ouID string, b *gwmodels.Budget) *apiv1.Budget {
	resp, err := s.response(ctx, ouID, b)
	if err != nil {
		slog.Error("Failed to read the spend of a saved budget", "budgetId", b.ID, "orgId", ouID, "error", err)
		return BudgetAsKind(b)
	}
	return resp
}

// responses are budgets as the API returns them, each with its spend this period
// (currentPeriod), read in one query.
func (s *budgetService) responses(ctx context.Context, ouID string, budgets []*gwmodels.Budget) ([]apiv1.Budget, []*big.Rat, error) {
	out := make([]apiv1.Budget, len(budgets))
	spends := make([]*big.Rat, len(budgets))
	ids := make([]uuid.UUID, len(budgets))
	orgName := ""
	for i, b := range budgets {
		if b.OrgName == "" {
			if orgName == "" {
				var err error
				if orgName, err = s.orgHandle(ctx, ouID); err != nil {
					return nil, nil, err
				}
			}
			b.OrgName = orgName
		}
		out[i] = *BudgetAsKind(b)
		ids[i] = b.ID
	}
	var rows []gwmodels.BudgetUsage
	if s.usageRepo != nil && len(ids) > 0 {
		var err error
		if rows, err = s.usageRepo.ForBudgets(ctx, ouID, ids); err != nil {
			return nil, nil, err
		}
	}
	byBudget := map[uuid.UUID][]gwmodels.BudgetUsage{}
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
		current := apiv1.NewBudgetCurrentPeriod(start.Format(time.DateOnly), usdString(spent), unpriced)
		out[i].Status.CurrentPeriod = current
		spends[i] = spent
	}
	if err := s.fillImported(ctx, ouID, budgets, out); err != nil {
		return nil, nil, err
	}
	return out, spends, nil
}

// budgetPeriodStart is the start of the budget period that holds now: the UTC day, the
// week from Monday, or the month from the 1st.
func budgetPeriodStart(period string, now time.Time) time.Time {
	now = now.UTC()
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	switch period {
	case "day":
		return day
	case "week":
		return day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7))
	default:
		return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	}
}

// spendIn is an usage's spend in the period starting at start: its stored totals, or
// nothing when they belong to an earlier period.
func spendIn(r gwmodels.BudgetUsage, start time.Time) (*big.Rat, int64) {
	if !r.PeriodStart.UTC().Equal(start) {
		return new(big.Rat), 0
	}
	spent, ok := new(big.Rat).SetString(r.Spent)
	if !ok {
		spent = new(big.Rat)
	}
	return spent, r.UnpricedRequests
}

// pageBounds is the part of a list of total entries that a page covers; an offset past the end
// gives an empty page. It adds within the list, so that the largest offset and limit cannot
// wrap around: offset+limit would.
func pageBounds(offset, limit, total int32) (start, end int32) {
	start = min(offset, total)
	return start, start + min(limit, total-start)
}

func (s *budgetService) Usage(ctx context.Context, ouID, name string, limit, offset int32) (*apiv1.BudgetUsageListResponse, error) {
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
	rows, err := s.usageRepo.ForBudget(ctx, b.OrgID, b.ID)
	if err != nil {
		return nil, err
	}
	shown, err := shownKeysFor(ctx, s.perms, s.apiKeyRepo, s.core, ouID)
	if err != nil {
		return nil, err
	}
	start := budgetPeriodStart(b.Configuration.Limit.Period, s.now())
	type usage struct {
		row   gwmodels.BudgetUsage
		spent *big.Rat
		label string
	}
	all := make([]usage, 0, len(rows))
	others := -1 // the one entry that sums the keys the caller is not shown
	for _, r := range rows {
		spent, unpriced := spendIn(r, start)
		r.UnpricedRequests = unpriced
		if name, ok := r.Usage[budgetTypeAPIKey]; ok && shown.hides(name) {
			if others >= 0 {
				all[others].spent.Add(all[others].spent, spent)
				all[others].row.UnpricedRequests += unpriced
				continue
			}
			r.Usage = map[string]string{budgetTypeAPIKey: otherKeys}
			others = len(all)
		}
		all = append(all, usage{row: r, spent: spent, label: usageLabel(r.Usage)})
	}
	// Highest spend first; equal spend by usage, so pages are stable.
	sort.SliceStable(all, func(i, j int) bool {
		if c := all[i].spent.Cmp(all[j].spent); c != 0 {
			return c > 0
		}
		return all[i].label < all[j].label
	})
	total := int32(len(all))
	from, to := pageBounds(offset, limit, total)
	page := make([]apiv1.BudgetUsageEntry, 0, to-from)
	for _, u := range all[from:to] {
		usage := u.row.Usage
		if usage == nil {
			usage = map[string]string{}
		}
		page = append(page, *apiv1.NewBudgetUsageEntry(usage, usdString(u.spent), u.row.UnpricedRequests))
	}
	return apiv1.NewBudgetUsageListResponse(start.Format(time.DateOnly), page, total, limit, offset), nil
}

func (s *budgetService) Update(ctx context.Context, ouID, name string, kind apiv1.Budget) (*apiv1.Budget, error) {
	req, err := budgetFromKind(kind)
	if err != nil {
		return nil, err
	}
	if req.Name != name {
		return nil, invalidBudget("metadata.name", msgName)
	}
	b, err := s.getBudget(ctx, ouID, name)
	if err != nil {
		return nil, err
	}
	orgName := b.OrgName
	if orgName == "" {
		if orgName, err = s.orgHandle(ctx, ouID); err != nil {
			return nil, err
		}
	}
	if err := sameOrg(req.OrgId, orgName); err != nil {
		return nil, err
	}
	if err := sameKey(req.Key, b.Key); err != nil {
		return nil, err
	}
	// Looked up before the write, so a failure cannot make a stored update look like it failed.
	shown, err := shownKeysFor(ctx, s.perms, s.apiKeyRepo, s.core, ouID)
	if err != nil {
		return nil, err
	}
	// A budget read back from a view that hid some keys carries "Other keys" for them.
	if hasOtherKeys(req.Filters, req.Exemptions) {
		req.Filters, req.Exemptions = restoreKeys(req.Filters, req.Exemptions, b.Configuration, shown)
	}
	if b.Origin == gwmodels.BudgetOriginGateway {
		return s.updateImported(ctx, ouID, b, req, shown)
	}
	if err := fixedFieldsUnchanged(b, req); err != nil {
		return nil, err
	}
	if err := s.requireChannelAccess(ctx, b.Configuration.Warnings, req.Warnings); err != nil {
		return nil, err
	}
	return s.update(ctx, ouID, b, budgetUpdateRequest{
		DisplayName: req.DisplayName, Description: req.Description, Status: req.Status,
		Limit:      budgetUpdateLimit{Amount: req.Limit.Amount, Action: req.Limit.Action, BlockAt: req.Limit.BlockAt},
		Exemptions: req.Exemptions, Warnings: req.Warnings, Labels: req.Labels,
	}, shown)
}

// sameBudgetFilters reports whether two filter lists hold the same filters. Their order does not
// matter: filters combine with AND, and a CSV row writes them in its own column order.
func sameBudgetFilters(a, b []gwmodels.BudgetFilter) bool { return sameEntries(a, b) }

// sameEntries reports whether two lists hold the same entries, in any order; an entry is
// strings only, so it always encodes.
func sameEntries[T any](a, b []T) bool {
	keys := func(entries []T) []string {
		out := make([]string, len(entries))
		for i, e := range entries {
			key, _ := json.Marshal(e)
			out[i] = string(key)
		}
		slices.Sort(out)
		return out
	}
	return slices.Equal(keys(a), keys(b))
}

// fixedFieldsUnchanged checks an update sends the fields fixed after creation as stored:
// period, limit.splitBy and filters.
func fixedFieldsUnchanged(b *gwmodels.Budget, req budgetRequest) error {
	fixed := func(field, what string) error {
		return invalidBudget(field, msgChange)
	}
	stored := b.Configuration
	if req.Limit.Period != stored.Limit.Period {
		return fixed("spec.limit.period", "Period")
	}
	splitBy, err := normalizeBudgetSplit(req.Limit.SplitBy)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(splitBy, stored.Limit.SplitBy) {
		return fixed("spec.limit.splitBy", "limit.splitBy")
	}
	filters, err := normalizeBudgetFilters(req.Filters)
	if err != nil {
		return err
	}
	if !sameBudgetFilters(filters, stored.Filters) {
		return fixed("spec.filters", "Filters")
	}
	return nil
}

// importedReadOnly refuses a change to a field the gateways that made a budget own.
func importedReadOnly(field string) error {
	return &BudgetError{
		Code: gwerr.ErrCodeArtifactReadOnly, Field: field,
		Message: field + " is managed by the gateways that created this budget; in ACP only the display name, description and warnings can change",
	}
}

// budgetOnGateway refuses deleting a budget some gateways still hold.
func budgetOnGateway(names []string) error {
	return &BudgetError{
		Code:    gwerr.ErrCodeArtifactDeployed,
		Message: "still on gateway " + strings.Join(names, ", ") + "; delete it there first",
	}
}

// changedImportedField names the first gateway-owned field the request changes, or "". A field
// left out of the request is unchanged: nothing here writes them.
func changedImportedField(b *gwmodels.Budget, req budgetRequest) (string, error) {
	stored := b.Configuration
	if req.Status != nil && *req.Status != stored.Status {
		return "spec.status", nil
	}
	if req.Limit.Amount != "" && !sameAmount(req.Limit.Amount, stored.Limit.Amount) {
		return "spec.limit.amount", nil
	}
	if req.Limit.Action != "" && req.Limit.Action != stored.Limit.Action {
		return "spec.limit.action", nil
	}
	if blockAt := req.Limit.BlockAt; blockAt != nil && (stored.Limit.BlockAt == nil || *blockAt != *stored.Limit.BlockAt) {
		return "spec.limit.blockAt", nil
	}
	if req.Exemptions != nil {
		exemptions, err := normalizeBudgetExemptions(req.Exemptions)
		if err != nil {
			return "", err
		}
		// Exemptions combine with OR, and restoring hidden keys can reorder them.
		if !sameEntries(exemptions, stored.Exemptions) {
			return "spec.exemptions", nil
		}
	}
	if req.Labels != nil && !slices.Equal(req.Labels, stored.Labels) && (len(req.Labels) > 0 || len(stored.Labels) > 0) {
		return "metadata.labels", nil
	}
	return "", nil
}

// sameAmount compares two amounts by value, so 500 and 500.00 are the same. Only amounts of the
// budget amount format are parsed; any other is compared as text.
func sameAmount(a, b string) bool {
	if !budgetAmountPattern.MatchString(a) || !budgetAmountPattern.MatchString(b) {
		return a == b
	}
	x, _ := new(big.Rat).SetString(a)
	y, _ := new(big.Rat).SetString(b)
	return x.Cmp(y) == 0
}

// updateImported edits the three fields of a gateway-made budget ACP owns:
// display name, description and warnings. The gateways own the rest, so a change to any of it is
// refused; nothing is checked against the organization's artifacts or sent to a gateway.
func (s *budgetService) updateImported(
	ctx context.Context, ouID string, b *gwmodels.Budget, req budgetRequest, shown shownKeys,
) (*apiv1.Budget, error) {
	field, err := changedImportedField(b, req)
	if err != nil {
		return nil, err
	}
	if field != "" {
		return nil, importedReadOnly(field)
	}
	if err := fixedFieldsUnchanged(b, req); err != nil {
		return nil, err
	}
	displayName, err := budgetDisplayName(req.DisplayName, b.Name)
	if err != nil {
		return nil, err
	}
	if err := checkBudgetDescription(req.Description); err != nil {
		return nil, err
	}
	warnings, err := normalizeBudgetWarnings(req.Warnings)
	if err != nil {
		return nil, err
	}
	if err := s.requireChannelAccess(ctx, b.Configuration.Warnings, req.Warnings); err != nil {
		return nil, err
	}
	b.Configuration.DisplayName, b.Configuration.Description, b.Configuration.Warnings = displayName, req.Description, warnings
	// Only the columns ACP owns: a gateway push since the read must survive, and the answer shows it.
	if err := s.budgetRepo.UpdateLocalFields(ctx, ouID, b); err != nil {
		if errors.Is(err, gwerr.ErrBudgetNotFound) {
			return nil, budgetNotFound()
		}
		return nil, err
	}
	modkit.AuditResource(ctx, gwaudit.ResourceBudget, b.ID.String(), b.Name)
	view := *b
	view.Configuration = hideKeys(b.Configuration, shown)
	return s.committed(ctx, ouID, &view), nil
}

// update changes a budget's editable fields; Update and Import share it.
func (s *budgetService) update(
	ctx context.Context, ouID string, b *gwmodels.Budget, req budgetUpdateRequest, shown shownKeys,
) (*apiv1.Budget, error) {
	name := b.Name
	cfg := b.Configuration
	displayName, err := budgetDisplayName(req.DisplayName, name)
	if err != nil {
		return nil, err
	}
	if err := checkBudgetDescription(req.Description); err != nil {
		return nil, err
	}
	status, err := budgetStatusOf(req.Status)
	if err != nil {
		return nil, err
	}
	// Period and splitBy are fixed: the new amount and action keep them.
	limit, err := normalizeBudgetLimit(apiv1.BudgetLimit{
		Amount: req.Limit.Amount, Period: cfg.Limit.Period, Action: req.Limit.Action, BlockAt: req.Limit.BlockAt,
	})
	if err != nil {
		return nil, err
	}
	limit.SplitBy = cfg.Limit.SplitBy
	exemptions, err := normalizeBudgetExemptions(req.Exemptions)
	if err != nil {
		return nil, err
	}
	warnings, err := normalizeBudgetWarnings(req.Warnings)
	if err != nil {
		return nil, err
	}
	labels, err := budgetLabels(req.Labels)
	if err != nil {
		return nil, err
	}
	cfg.DisplayName, cfg.Description, cfg.Status = displayName, req.Description, status
	cfg.Limit, cfg.Exemptions, cfg.Warnings, cfg.Labels = limit, exemptions, warnings, labels
	if err := s.checkEditableReferences(ctx, ouID, &cfg); err != nil {
		return nil, err
	}
	// The read above, the checks and this write are not one transaction: two updates at
	// the same time both pass and the later write wins.
	b.Configuration = cfg
	if err := s.budgetRepo.Update(ctx, b); err != nil {
		if errors.Is(err, gwerr.ErrBudgetNotFound) {
			return nil, budgetNotFound()
		}
		return nil, err
	}
	modkit.AuditResource(ctx, gwaudit.ResourceBudget, b.ID.String(), name)
	// After the commit, and not retried: see create.
	s.gateways.SendBudget(ctx, b, false)
	// The answer reads as a read does: keys the caller is not shown are "Other keys".
	view := *b
	view.Configuration = hideKeys(b.Configuration, shown)
	return s.committed(ctx, ouID, &view), nil
}

func (s *budgetService) Delete(ctx context.Context, ouID, name string) error {
	b, err := s.getBudget(ctx, ouID, name)
	if err != nil {
		return err
	}
	if b.Origin == gwmodels.BudgetOriginGateway {
		err = s.deleteImported(ctx, ouID, b)
	} else {
		err = s.budgetRepo.Delete(ctx, ouID, name)
	}
	if err != nil {
		if errors.Is(err, gwerr.ErrBudgetNotFound) {
			return budgetNotFound()
		}
		return err
	}
	if b.Origin != gwmodels.BudgetOriginGateway {
		s.gateways.SendBudgetDeleted(ctx, b)
	}
	modkit.AuditResource(ctx, gwaudit.ResourceBudget, b.ID.String(), name)
	modkit.AuditDetail(ctx, "budgetName", name)
	return nil
}

// deleteImported deletes a budget the gateways made once none of them holds it. A push can bring a copy back
// after the first check; every import locks the budget first, so the check is repeated under that lock.
func (s *budgetService) deleteImported(ctx context.Context, ouID string, b *gwmodels.Budget) error {
	held, err := s.holdingGateways(ctx, nil, ouID, b.ID)
	if err == nil && len(held) == 0 {
		err = s.budgetRepo.Transaction(ctx, func(tx *gorm.DB) error {
			locked, err := s.budgetRepo.GetForUpdate(ctx, tx, ouID, b.Name)
			if err != nil {
				return err
			}
			// A budget made under the name since the first check is another budget.
			if locked.ID != b.ID {
				return gwerr.ErrBudgetNotFound
			}
			if held, err = s.holdingGateways(ctx, tx, ouID, b.ID); err != nil || len(held) > 0 {
				return err
			}
			return s.budgetRepo.DeleteInTx(ctx, tx, ouID, b.Name)
		})
	}
	if err != nil || len(held) == 0 {
		return err
	}
	// Named after the transaction, so nothing else is read while the budget is locked.
	names := make([]string, 0, len(held))
	for _, id := range held {
		gateway, err := s.gatewayRepo.GetByUUID(id.String())
		if err != nil {
			return fmt.Errorf("failed to read gateway %s: %w", id, err)
		}
		names = append(names, gateway.Name)
	}
	slices.Sort(names)
	return budgetOnGateway(names)
}

// holdingGateways returns the gateways that still hold a copy of the imported budget, read in tx (nil: outside one).
func (s *budgetService) holdingGateways(ctx context.Context, tx *gorm.DB, ouID string, id uuid.UUID) ([]uuid.UUID, error) {
	copies, err := s.imports.BudgetCopies(ctx, tx, ouID, []uuid.UUID{id})
	if err != nil {
		return nil, err
	}
	var held []uuid.UUID
	for _, c := range copies[id] {
		if c.RemovedAt == nil {
			held = append(held, c.GatewayID)
		}
	}
	return held, nil
}

// budgetListFilterTypes are the types a list filter can name.
var budgetListFilterTypes = []string{budgetTypeProject, budgetTypeAgent, budgetTypeAPIKey, budgetTypeLLMProvider}

// budgetListStatusLimitReached lists budgets with one shared limit whose spend this period
// has reached the point they act at (blockAt for Block, the amount for Allow).
const budgetListStatusLimitReached = "limitReached"

// maxBudgetSearch is the longest search text a budget list takes.
const maxBudgetSearch = 100

var budgetListStatuses = []string{budgetStatusActive, budgetStatusInactive, budgetListStatusLimitReached}

// budgetSearchMatches reports whether the budget's name, display name or one of its labels
// contains the search text (lowercase); an empty search matches every budget.
func budgetSearchMatches(b *gwmodels.Budget, search string) bool {
	if search == "" ||
		strings.Contains(strings.ToLower(b.Name), search) ||
		strings.Contains(strings.ToLower(b.Configuration.DisplayName), search) {
		return true
	}
	for _, l := range b.Configuration.Labels {
		if strings.Contains(strings.ToLower(l), search) {
			return true
		}
	}
	return false
}

// budgetHasLabels reports whether the budget has every label asked for (AND).
func budgetHasLabels(cfg *gwmodels.BudgetConfig, labels []string) bool {
	for _, want := range labels {
		if !slices.Contains(cfg.Labels, want) {
			return false
		}
	}
	return true
}

// budgetLabelPattern is one label word: letters, digits, '.', '_' or '-', starting and
// ending with a letter or digit; no spaces.
var budgetLabelPattern = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9._-]{0,61}[a-zA-Z0-9])?$`)

// MaxBudgetLabels is the most labels a budget may have; a list takes no more label filters.
const MaxBudgetLabels = 10

// budgetLabels checks a budget's metadata.labels: at most 10 one-word labels, no repeats.
func budgetLabels(labels []string) ([]string, error) {
	if len(labels) > MaxBudgetLabels {
		return nil, invalidBudget("metadata.labels", msgLabels)
	}
	seen := map[string]bool{}
	for _, l := range labels {
		if !budgetLabelPattern.MatchString(l) {
			return nil, invalidBudget("metadata.labels", msgLabel)
		}
		if seen[l] {
			return nil, invalidBudget("metadata.labels", msgLabel)
		}
		seen[l] = true
	}
	if len(labels) == 0 {
		return nil, nil
	}
	return labels, nil
}

// budgetLimitReached reports whether a budget with one shared limit has spent up to the
// point it acts at this period. A split budget has a limit per value, so it never does.
// spent is the exact amount: the response's is rounded.
func budgetLimitReached(b *apiv1.Budget, spent *big.Rat) bool {
	if b.Spec.Limit.SplitBy != nil || b.Status == nil || b.Status.CurrentPeriod == nil {
		return false
	}
	limit, ok := new(big.Rat).SetString(b.Spec.Limit.Amount)
	if !ok || limit.Sign() <= 0 {
		return false
	}
	point := new(big.Rat).Set(limit)
	if b.Spec.Limit.Action == budgetActionBlock && b.Spec.Limit.BlockAt != nil {
		point.Mul(point, big.NewRat(int64(*b.Spec.Limit.BlockAt), 100))
	}
	return spent.Cmp(point) >= 0
}

type budgetListFilter struct{ typ, id string }

// parseBudgetFilters reads type:id list filters.
func parseBudgetFilters(filters []string) ([]budgetListFilter, error) {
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

// budgetMatches reports whether the budget's filters or exemptions name every list
// filter's value.
func budgetMatches(c *gwmodels.BudgetConfig, filters []budgetListFilter) bool {
	for _, f := range filters {
		if !budgetNames(c, f) {
			return false
		}
	}
	return true
}

// budgetNames reports whether a filter or exemption of the budget names the list filter's
// value; a project is also named by an agent filter or exemption of that project, and
// matches the budgets on every agent that name no project, since those count its agents.
// Otherwise an id-less filter (any value) names no value.
func budgetNames(c *gwmodels.BudgetConfig, f budgetListFilter) bool {
	// agent:<project>/<agent>: the budgets that count that agent's usage, those naming
	// it, or naming its project and no agent.
	if project, agent, ok := strings.Cut(f.id, "/"); ok && f.typ == budgetTypeAgent {
		return budgetCountsAgent(c, project, agent)
	}
	is := func(p *string) bool { return p != nil && *p == f.id }
	for _, x := range c.Filters {
		if (x.Type == f.typ && is(x.ID)) || (f.typ == budgetTypeProject && is(x.Project)) {
			return true
		}
	}
	for _, x := range c.Exemptions {
		if (x.Type == f.typ && is(x.ID)) || (f.typ == budgetTypeProject && is(x.Project)) {
			return true
		}
	}
	return f.typ == budgetTypeProject && budgetCountsEveryAgent(c)
}

// budgetCountsEveryAgent reports whether the budget has a filter for any agent and none
// naming an agent or a project: it counts the agents of every project.
func budgetCountsEveryAgent(c *gwmodels.BudgetConfig) bool {
	anyAgent := false
	for _, x := range c.Filters {
		if x.Type != budgetTypeAgent && x.Type != budgetTypeProject {
			continue
		}
		if x.ID != nil {
			return false
		}
		anyAgent = anyAgent || x.Type == budgetTypeAgent
	}
	return anyAgent
}

// budgetCountsAgent reports whether the budget names the agent, or names the agent's
// project without naming any agent. Filters of one type are alternatives: the agent
// matches when any of the type's filters does. An id-less agent filter (any agent) counts
// the agent when the budget's project filters name its project, or when the budget names
// no project at all (it counts every agent); an id-less project filter names no project.
// Other filters (provider, API key, attributes) are not considered.
func budgetCountsAgent(c *gwmodels.BudgetConfig, project, agent string) bool {
	projectsNamed, projectNamed, anyAgent, agentsNamed, agentNamed := false, false, false, false, false
	for _, x := range c.Filters {
		switch {
		case x.Type == budgetTypeAgent && x.ID == nil:
			anyAgent = true
		case x.Type == budgetTypeAgent:
			agentsNamed = true
			if x.Project != nil && *x.Project == project && *x.ID == agent {
				agentNamed = true
			}
		case x.Type == budgetTypeProject && x.ID != nil:
			projectsNamed = true
			if *x.ID == project {
				projectNamed = true
			}
		}
	}
	for _, e := range c.Exemptions {
		switch {
		case e.Type == budgetTypeProject && e.ID != nil && *e.ID == project:
			return false
		case e.Type == budgetTypeAgent && e.ID != nil && e.Project != nil && *e.Project == project && *e.ID == agent:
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

// budgetDisplayName is the display name given, or the budget's name when none is.
func budgetDisplayName(in *string, name string) (string, error) {
	if in == nil || strings.TrimSpace(*in) == "" {
		return name, nil
	}
	displayName := strings.TrimSpace(*in)
	if len([]rune(displayName)) > maxBudgetDisplayName || gwutil.HasUnstorableText(displayName) {
		return "", invalidBudget("spec.displayName", msgName)
	}
	return displayName, nil
}

// checkBudgetDescription refuses a description that is too long or cannot be stored.
func checkBudgetDescription(in *string) error {
	if in != nil && (len([]rune(*in)) > maxBudgetDescription || gwutil.HasUnstorableText(*in)) {
		return invalidBudget("spec.description", msgDescription)
	}
	return nil
}

// budgetStatusOf is the status given, or active when none is.
func budgetStatusOf(in *string) (string, error) {
	if in == nil {
		return budgetStatusActive, nil
	}
	if *in != budgetStatusActive && *in != budgetStatusInactive {
		return "", invalidBudget("spec.status", msgStatus)
	}
	return *in, nil
}

// normalizeBudget checks the payload and returns the budget's settings
// with defaults filled in.
func normalizeBudget(req budgetRequest) (*gwmodels.BudgetConfig, error) {
	if !budgetNamePattern.MatchString(req.Name) {
		return nil, invalidBudget("metadata.name", msgName)
	}
	displayName, err := budgetDisplayName(req.DisplayName, req.Name)
	if err != nil {
		return nil, err
	}
	if err := checkBudgetDescription(req.Description); err != nil {
		return nil, err
	}
	limit, err := normalizeBudgetLimit(req.Limit)
	if err != nil {
		return nil, err
	}
	if limit.SplitBy, err = normalizeBudgetSplit(req.Limit.SplitBy); err != nil {
		return nil, err
	}
	filters, err := normalizeBudgetFilters(req.Filters)
	if err != nil {
		return nil, err
	}
	if limit.SplitBy != nil && limit.SplitBy.Type != budgetTypeAttribute {
		for _, f := range filters {
			// As on gateways: one value cannot be split. A filter without an id (any value)
			// may be split by its own type: one limit for each.
			if f.Type == limit.SplitBy.Type && f.ID != nil && *f.ID != "" {
				return nil, invalidBudget("spec.limit.splitBy.type", msgSplit)
			}
		}
	}
	exemptions, err := normalizeBudgetExemptions(req.Exemptions)
	if err != nil {
		return nil, err
	}
	warnings, err := normalizeBudgetWarnings(req.Warnings)
	if err != nil {
		return nil, err
	}
	status, err := budgetStatusOf(req.Status)
	if err != nil {
		return nil, err
	}
	labels, err := budgetLabels(req.Labels)
	if err != nil {
		return nil, err
	}
	return &gwmodels.BudgetConfig{
		DisplayName: displayName, Description: req.Description, Status: status,
		Limit: limit, Filters: filters, Exemptions: exemptions, Warnings: warnings, Labels: labels,
	}, nil
}

func normalizeBudgetLimit(in apiv1.BudgetLimit) (gwmodels.BudgetLimit, error) {
	out := gwmodels.BudgetLimit{Amount: in.Amount, Period: in.Period, Action: in.Action}
	// The pattern goes first: it refuses exponents and long strings before they are parsed.
	valid := budgetAmountPattern.MatchString(in.Amount)
	if valid {
		amount, ok := new(big.Rat).SetString(in.Amount)
		valid = ok && amount.Sign() > 0
	}
	if !valid {
		return out, invalidBudget("spec.limit.amount", msgAmount)
	}
	if !slices.Contains(budgetPeriods, in.Period) {
		return out, invalidBudget("spec.limit.period", msgPeriod)
	}
	switch in.Action {
	case budgetActionBlock:
		blockAt := int32(budgetDefaultBlockAt)
		if in.BlockAt != nil {
			if *in.BlockAt < 1 || *in.BlockAt > 100 {
				return out, invalidBudget("spec.limit.blockAt", msgBlockPoint)
			}
			blockAt = *in.BlockAt
		}
		out.BlockAt = &blockAt
	case budgetActionAllow:
		if in.BlockAt != nil {
			return out, invalidBudget("spec.limit.blockAt", msgBlockPoint)
		}
	default:
		return out, invalidBudget("spec.limit.action", msgAction)
	}
	return out, nil
}

// normalizeBudgetSplit checks limit.splitBy; nil is one shared limit.
func normalizeBudgetSplit(in *apiv1.BudgetSplit) (*gwmodels.BudgetSplit, error) {
	if in == nil {
		return nil, nil //nolint:nilnil // no split: one shared limit
	}
	const field = "spec.limit.splitBy"
	if !slices.Contains(budgetFilterTypes, in.Type) {
		return nil, invalidBudget(field+".type", msgSplit)
	}
	if in.Type != budgetTypeLLMProvider && !slices.Contains(gatewayConsumerTypes, in.Type) {
		return nil, unsupportedConsumer(field + ".type")
	}
	if in.Type != budgetTypeAttribute {
		if in.Expression != nil {
			return nil, invalidBudget(field+".expression", msgSplit)
		}
		return &gwmodels.BudgetSplit{Type: in.Type}, nil
	}
	if in.Expression == nil || strings.TrimSpace(*in.Expression) == "" {
		return nil, invalidBudget(field+".expression", msgExpression)
	}
	if len([]rune(*in.Expression)) > maxBudgetExpression {
		return nil, invalidBudget(field+".expression", msgExpression)
	}
	if err := checkBudgetExpression(field+".expression", *in.Expression, true); err != nil {
		return nil, err
	}
	return &gwmodels.BudgetSplit{Type: in.Type, Expression: in.Expression}, nil
}

// normalizeBudgetFilters checks the filters. Filters of different types are combined with
// AND; filters of the same type with OR (list the type again for each value), except
// attribute filters, which are all ANDed. llmProvider takes an id; project and apiKey take
// an id or none, agent an id and its project or neither; attribute a bool expression. A
// project, agent or apiKey filter without an id matches any value ("is set"): usage that
// carries one; it is then the type's only filter, never listed with filters that name
// values, and no entry is listed twice.
func normalizeBudgetFilters(in []apiv1.BudgetFilter) ([]gwmodels.BudgetFilter, error) {
	if len(in) > maxBudgetFilters {
		return nil, invalidBudget("spec.filters", msgFilters)
	}
	out := make([]gwmodels.BudgetFilter, 0, len(in))
	empty := func(p *string) bool { return p == nil || strings.TrimSpace(*p) == "" }
	for i, f := range in {
		field := fmt.Sprintf("spec.filters[%d]", i)
		if !slices.Contains(budgetFilterTypes, f.Type) {
			return nil, invalidBudget(field+".type", msgFilter)
		}
		if f.Type != budgetTypeLLMProvider && !slices.Contains(gatewayConsumerTypes, f.Type) {
			return nil, unsupportedConsumer(field + ".type")
		}
		if f.Type == budgetTypeAttribute {
			if empty(f.Expression) {
				return nil, invalidBudget(field+".expression", msgExpression)
			}
			if f.Id != nil {
				return nil, invalidBudget(field+".id", msgFilter)
			}
			if f.Project != nil {
				return nil, invalidBudget(field+".project", msgFilter)
			}
			if len([]rune(*f.Expression)) > maxBudgetExpression {
				return nil, invalidBudget(field+".expression", msgExpression)
			}
			if err := checkBudgetExpression(field+".expression", *f.Expression, false); err != nil {
				return nil, err
			}
		} else {
			if f.Expression != nil {
				return nil, invalidBudget(field+".expression", msgFilter)
			}
			if f.Id != nil && strings.TrimSpace(*f.Id) == "" {
				return nil, invalidBudget(field+".id", msgFilter)
			}
			if f.Type == budgetTypeLLMProvider && f.Id == nil {
				return nil, invalidBudget(field+".id", msgFilter)
			}
			// An agent also names its project, as an agent exemption does: agent names are
			// unique only per project. Neither given is any agent.
			if f.Type == budgetTypeAgent && (f.Id == nil) != empty(f.Project) {
				return nil, invalidBudget(field+".project", msgFilter)
			}
			if f.Type != budgetTypeAgent && f.Project != nil {
				return nil, invalidBudget(field+".project", msgFilter)
			}
		}
		project := f.Project
		if f.Type == budgetTypeAgent && f.Id == nil {
			project = nil
		}
		out = append(out, gwmodels.BudgetFilter{Type: f.Type, ID: f.Id, Project: project, Expression: f.Expression})
	}
	if err := checkFilterGroups(out); err != nil {
		return nil, err
	}
	return out, nil
}

// checkFilterGroups checks the filters of each type except attribute as one OR group: a
// filter without an id (any value) stands alone, and no entry is repeated.
func checkFilterGroups(filters []gwmodels.BudgetFilter) error {
	first := map[string]int{} // the first entry of each distinct value, by its key
	count := map[string]int{}
	for _, f := range filters {
		if f.Type != budgetTypeAttribute {
			count[f.Type]++
		}
	}
	for i, f := range filters {
		if f.Type == budgetTypeAttribute {
			continue
		}
		field := fmt.Sprintf("spec.filters[%d]", i)
		if count[f.Type] > 1 && f.ID == nil {
			return invalidBudget(field+".id", msgFilter)
		}
		key := f.Type + "\x00" + deref(f.Project) + "\x00" + deref(f.ID)
		if _, ok := first[key]; ok {
			return invalidBudget(field, msgFilter)
		}
		first[key] = i
	}
	return nil
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func normalizeBudgetExemptions(in []apiv1.BudgetExemption) ([]gwmodels.BudgetExemption, error) {
	if len(in) > maxBudgetExemptions {
		return nil, invalidBudget("spec.exemptions", msgExemptions)
	}
	out := make([]gwmodels.BudgetExemption, 0, len(in))
	empty := func(p *string) bool { return p == nil || *p == "" }
	for i, e := range in {
		field := fmt.Sprintf("spec.exemptions[%d]", i)
		switch e.Type {
		case budgetTypeProject:
			if empty(e.Id) || e.Project != nil || e.Expression != nil {
				return nil, invalidBudget(field, msgExemption)
			}
		case budgetTypeLLMProvider, budgetTypeAPIKey:
			if empty(e.Id) || e.Project != nil || e.Expression != nil {
				return nil, invalidBudget(field, msgExemption)
			}
		case budgetTypeAgent:
			if empty(e.Id) || empty(e.Project) || e.Expression != nil {
				return nil, invalidBudget(field, msgExemption)
			}
		case budgetTypeAttribute:
			if empty(e.Expression) || e.Id != nil || e.Project != nil {
				return nil, invalidBudget(field, msgExemption)
			}
			if len([]rune(*e.Expression)) > maxBudgetExpression {
				return nil, invalidBudget(field+".expression", msgExpression)
			}
			if err := checkBudgetExpression(field+".expression", *e.Expression, false); err != nil {
				return nil, err
			}
		default:
			return nil, invalidBudget(field+".type", msgExemption)
		}
		out = append(out, gwmodels.BudgetExemption{Type: e.Type, ID: e.Id, Project: e.Project, Expression: e.Expression})
	}
	return out, nil
}

func normalizeBudgetWarnings(in *apiv1.BudgetWarnings) (*gwmodels.BudgetWarnings, error) {
	if in == nil {
		return nil, nil //nolint:nilnil // warnings are optional
	}
	if len(in.Thresholds) < 1 || len(in.Thresholds) > maxBudgetThresholds {
		return nil, invalidBudget("spec.warnings.thresholds", msgThresholds)
	}
	seenThreshold := map[int32]bool{}
	for i, t := range in.Thresholds {
		if t < 1 || t > maxBudgetThreshold || seenThreshold[t] {
			return nil, invalidBudget(fmt.Sprintf("spec.warnings.thresholds[%d]", i), msgThresholds)
		}
		seenThreshold[t] = true
	}
	if len(in.Channels) < 1 || len(in.Channels) > maxBudgetChannels {
		return nil, invalidBudget("spec.warnings.channels", msgChannels)
	}
	// Channels are named by handle, and stored by handle as received (the kind as received).
	channels := make([]string, 0, len(in.Channels))
	seenChannel := map[string]bool{}
	for i, raw := range in.Channels {
		handle := strings.TrimSpace(raw)
		if handle == "" || seenChannel[handle] {
			return nil, invalidBudget(fmt.Sprintf("spec.warnings.channels[%d]", i), msgChannels)
		}
		seenChannel[handle] = true
		channels = append(channels, handle)
	}
	return &gwmodels.BudgetWarnings{Thresholds: in.Thresholds, Channels: channels}, nil
}

// checkReferences checks that the providers, projects, agents and channels the budget
// names exist in the organization. An id-less filter (any value) names none.
func (s *budgetService) checkReferences(ctx context.Context, ouID string, b *gwmodels.BudgetConfig) error {
	for i, f := range b.Filters {
		if f.ID == nil {
			continue
		}
		field := fmt.Sprintf("spec.filters[%d].id", i)
		var err error
		switch f.Type {
		case budgetTypeLLMProvider:
			err = s.checkArtifact(ouID, gwmodels.KindLLMProvider, *f.ID, field, "LLM provider")
		case budgetTypeProject:
			err = s.checkProject(ctx, ouID, *f.ID, field)
		case budgetTypeAgent:
			err = s.checkAgent(ctx, ouID, *f.Project, *f.ID, field)
		case budgetTypeAPIKey:
			err = s.checkAPIKey(ouID, *f.ID, field)
		}
		if err != nil {
			return err
		}
	}
	return s.checkEditableReferences(ctx, ouID, b)
}

// budgetProjects are the projects a budget counts, if any, in the order listed: those its
// project filters name, else those its agent filters' projects are. Empty when it counts
// projects without naming them.
func budgetProjects(b *gwmodels.BudgetConfig) []string {
	var projects, agentProjects []string
	add := func(list []string, p string) []string {
		if slices.Contains(list, p) {
			return list
		}
		return append(list, p)
	}
	for _, f := range b.Filters {
		switch {
		case f.Type == budgetTypeProject && f.ID != nil:
			projects = add(projects, *f.ID)
		case f.Type == budgetTypeAgent && f.Project != nil:
			agentProjects = add(agentProjects, *f.Project)
		}
	}
	if len(projects) > 0 {
		return projects
	}
	return agentProjects
}

// budgetProject is the one project a budget counts, or "" when it names none or several
// (an event for it then belongs to no one project).
func budgetProject(b *gwmodels.BudgetConfig) string {
	if projects := budgetProjects(b); len(projects) == 1 {
		return projects[0]
	}
	return ""
}

// checkEditableReferences checks the references an update can change: the exempt
// projects, agents and API keys, and the warning channels.
func (s *budgetService) checkEditableReferences(ctx context.Context, ouID string, b *gwmodels.BudgetConfig) error {
	for i, e := range b.Exemptions {
		field := fmt.Sprintf("spec.exemptions[%d].id", i)
		var err error
		switch e.Type {
		case budgetTypeLLMProvider:
			err = s.checkArtifact(ouID, gwmodels.KindLLMProvider, *e.ID, field, "LLM provider")
		case budgetTypeProject:
			err = s.checkProject(ctx, ouID, *e.ID, field)
		case budgetTypeAgent:
			err = s.checkAgent(ctx, ouID, *e.Project, *e.ID, field)
		case budgetTypeAPIKey:
			err = s.checkAPIKey(ouID, *e.ID, field)
		}
		if err != nil {
			return err
		}
	}
	return s.checkChannels(ctx, ouID, warningProjects(b), b.Warnings)
}

// warningProjects are the projects a budget's channels are checked against: those its warnings
// can be sent for. A limit split by project or agent warns for the project of the usage that
// crossed it. Any other budget warns for the one project it counts, so one counting several
// warns for none, and may use only the channels an organization-level budget may.
func warningProjects(b *gwmodels.BudgetConfig) []string {
	projects := budgetProjects(b)
	split := b.Limit.SplitBy
	if len(projects) > 1 && (split == nil || (split.Type != budgetTypeProject && split.Type != budgetTypeAgent)) {
		return nil
	}
	return projects
}

// requireChannelAccess refuses naming a notification channel the budget does not already have
// unless the caller holds events:read, the permission that lists channels. It is checked before
// the channels are looked up. Keeping or removing channels needs nothing more than the write.
// Names are compared as they are stored, trimmed.
func (s *budgetService) requireChannelAccess(ctx context.Context, current *gwmodels.BudgetWarnings, next *apiv1.BudgetWarnings) error {
	if next == nil || len(next.Channels) == 0 || s.canNameChannels(ctx) {
		return nil
	}
	for _, name := range next.Channels {
		if current != nil && slices.Contains(current.Channels, strings.TrimSpace(name)) {
			continue
		}
		// The request's own audit record carries the refusal: the 403 makes its outcome a denial,
		// and these say which scope was missing.
		modkit.AuditDetail(ctx, "reason", "missing-channel-scope")
		modkit.AuditDetail(ctx, "missingScope", gwperm.Scope(gwperm.EventsRead))
		return fmt.Errorf("%w: %s is required to change spec.warnings.channels", httpx.ErrForbidden, gwperm.Scope(gwperm.EventsRead))
	}
	return nil
}

// canNameChannels reports whether the caller holds events:read.
func (s *budgetService) canNameChannels(ctx context.Context) bool {
	return s.perms != nil && s.perms.Can(ctx, gwperm.EventsRead)
}

// checkChannels checks each warning channel, given by handle, exists and is available to
// the budget: availability all or org, or projects when the budget's project is one of
// them. A budget counting several projects (budgetProjects) may use a channel only when
// every one of them may; with none named, the organization's own channels only.
func (s *budgetService) checkChannels(ctx context.Context, ouID string, projects []string, warnings *gwmodels.BudgetWarnings) error {
	if s.channels == nil || warnings == nil || len(warnings.Channels) == 0 {
		return nil
	}
	if len(projects) == 0 {
		projects = []string{""}
	}
	// The channels no project can use, or that one of the projects cannot, by handle.
	unusableBy := map[string]bool{} // handle → missing
	for _, project := range projects {
		unusable, err := s.channels.Unusable(ctx, ouID, project, warnings.Channels)
		if err != nil {
			return fmt.Errorf("failed to check notification channels: %w", err)
		}
		for _, u := range unusable {
			unusableBy[u.Handle] = unusableBy[u.Handle] || u.Missing
		}
	}
	// The first of the budget's channels, in its order, that cannot be used.
	for idx, handle := range warnings.Channels {
		missing, bad := unusableBy[handle]
		if !bad {
			continue
		}
		field := fmt.Sprintf("spec.warnings.channels[%d]", idx)
		if missing {
			return &BudgetError{Code: gwerr.ErrCodeChannelNotAvailable, Field: field, Message: "Notification channel not found"}
		}
		return &BudgetError{Code: gwerr.ErrCodeChannelNotAvailable, Field: field, Message: "Notification channel is not available"}
	}
	return nil
}

func (s *budgetService) checkArtifact(ouID, kind, handle, field, what string) error {
	exists, err := s.artifactRepo.Exists(kind, handle, ouID)
	if err != nil {
		return fmt.Errorf("failed to check %s %q: %w", what, handle, err)
	}
	if !exists {
		return budgetReferenceNotFound(field, what)
	}
	return nil
}

// budgetAPIKeyKinds are the artifact kinds whose API keys a budget can name: those of LLM
// providers and proxies, and of the artifacts a platform-hosted agent calls through.
func budgetAPIKeyKinds() []string {
	return append([]string{gwmodels.KindLLMProvider, gwmodels.KindLLMProxy}, gwmodels.AgentArtifactKinds...)
}

// checkAPIKey checks a key of that name exists on one of the organization's artifacts. API
// keys are named per artifact and gateways match the name, so the name alone identifies any.
func (s *budgetService) checkAPIKey(ouID, name, field string) error {
	if name == otherKeys {
		return budgetReferenceNotFound(field, "API key") // the aggregate of keys not shown, never a key
	}
	keys, err := s.apiKeyRepo.ListPermanentByArtifactKinds(ouID, budgetAPIKeyKinds())
	if err != nil {
		return fmt.Errorf("failed to list API keys: %w", err)
	}
	for i := range keys {
		if keys[i].Name == name {
			return nil
		}
	}
	return budgetReferenceNotFound(field, "API key")
}

func (s *budgetService) checkProject(ctx context.Context, ouID, name, field string) error {
	if _, err := LookupProject(ctx, s.core, ouID, name); err != nil {
		if errors.Is(err, gwerr.ErrProjectNotFound) {
			return budgetReferenceNotFound(field, "project")
		}
		return fmt.Errorf("failed to get project %q: %w", name, err)
	}
	return nil
}

func (s *budgetService) checkAgent(ctx context.Context, ouID, project, name, field string) error {
	if _, err := LookupAgent(ctx, s.core, ouID, project, name); err != nil {
		if errors.Is(err, gwerr.ErrAgentNotFound) || errors.Is(err, gwerr.ErrProjectNotFound) {
			return budgetReferenceNotFound(field, "agent")
		}
		return fmt.Errorf("failed to get agent %q: %w", name, err)
	}
	return nil
}

// BudgetAsKind is a stored budget as the API returns it: the Budget kind, with the org-id
// annotation, spec.budgetKey and the server's fields in status.
func BudgetAsKind(b *gwmodels.Budget) *apiv1.Budget {
	c := b.Configuration
	filters := make([]apiv1.BudgetFilter, 0, len(c.Filters))
	for _, x := range c.Filters {
		filters = append(filters, apiv1.BudgetFilter{Type: x.Type, Id: x.ID, Project: x.Project, Expression: x.Expression})
	}
	exemptions := make([]apiv1.BudgetExemption, 0, len(c.Exemptions))
	for _, x := range c.Exemptions {
		exemptions = append(exemptions, apiv1.BudgetExemption{Type: x.Type, Id: x.ID, Project: x.Project, Expression: x.Expression})
	}
	displayName, status := c.DisplayName, c.Status
	budgetSpec := apiv1.BudgetSpec{
		DisplayName: &displayName, Description: c.Description, Status: &status,
		Limit:   apiv1.BudgetLimit{Amount: c.Limit.Amount, Period: c.Limit.Period, Action: c.Limit.Action, BlockAt: c.Limit.BlockAt},
		Filters: filters, Exemptions: exemptions,
	}
	if c.Limit.SplitBy != nil {
		budgetSpec.Limit.SplitBy = &apiv1.BudgetSplit{Type: c.Limit.SplitBy.Type, Expression: c.Limit.SplitBy.Expression}
	}
	if c.Warnings != nil {
		budgetSpec.Warnings = &apiv1.BudgetWarnings{Thresholds: c.Warnings.Thresholds, Channels: c.Warnings.Channels}
	}
	metadata := apiv1.BudgetMetadata{Name: b.Name}
	metadata.Labels = c.Labels
	annotations := map[string]string{}
	if b.OrgName != "" {
		annotations[AnnotationOrgID] = b.OrgName
	}
	if b.Key != "" {
		budgetSpec.BudgetKey = &b.Key
	}
	if len(annotations) > 0 {
		metadata.Annotations = &annotations
	}
	serverStatus := apiv1.NewBudgetServerStatus(b.CreatedAt, b.UpdatedAt)
	if b.CreatedBy != "" {
		serverStatus.CreatedBy = &b.CreatedBy
	}
	kind := apiv1.NewBudget(budgetAPIVersion, gwmodels.KindBudget, metadata, budgetSpec)
	kind.Status = serverStatus
	return kind
}
