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
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"sync"

	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/types"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/spec"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// Budget field limits.
const (
	budgetDefaultPageSize = 20
	budgetMaxPageSize     = 100
	budgetDefaultBlockAt  = 100

	maxBudgetDisplayName = 255
	maxBudgetDescription = 1023
	maxBudgetFilters     = 20
	maxBudgetExemptions  = 100
	maxBudgetThresholds  = 10
	maxBudgetThreshold   = 1000
	maxBudgetChannels    = 20
	// MaxBudgetLabels is the most labels a budget may have; a list takes no more label filters.
	MaxBudgetLabels = 10
	// maxBudgetExpression caps an attribute's CEL expression; gateways run it on every request.
	maxBudgetExpression = 1024
	// maxBudgetExpressionCost is the gateway's cost limit for one budget expression per request:
	// above it the gateway stops the expression and the budget counts nothing.
	maxBudgetExpressionCost = 10000
)

var (
	budgetNamePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	// The gateway's own rule (its management API), so every budget saved here is one a gateway
	// accepts: above zero, at most 12 whole digits and 2 decimals, no leading zeros.
	budgetAmountPattern = regexp.MustCompile(`^([1-9][0-9]{0,11}(\.[0-9]{1,2})?|0\.([1-9][0-9]?|0[1-9]))$`)
	// budgetLabelPattern is one label word: letters, digits, '.', '_' or '-', starting and ending
	// with a letter or digit; no spaces.
	budgetLabelPattern = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9._-]{0,61}[a-zA-Z0-9])?$`)
	budgetPeriods      = []string{models.BudgetPeriodDay, models.BudgetPeriodWeek, models.BudgetPeriodMonth}
	// budgetKeyPattern is the gateway's own rule for a budget key (its management API): 1 to 64
	// letters, digits, '.', '_' or '-', so a key saved here is one a gateway accepts.
	budgetKeyPattern = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,64}$`)
	// budgetSplitTypes are the types of limit.splitBy; a filter or an exemption can be of any of them.
	budgetSplitTypes = []string{
		models.BudgetTypeLLMProvider, models.BudgetTypeProject, models.BudgetTypeAgent,
		models.BudgetTypeAPIKey, models.BudgetTypeEnvironment, models.BudgetTypeAttribute,
	}
	budgetFilterTypes = budgetSplitTypes
)

// BudgetError is a budget request the service refuses: Code is the ErrorResponse code, Field the
// payload field it is about (empty when it is about the whole request).
type BudgetError struct {
	Code    string
	Message string
	Field   string
}

func (e *BudgetError) Error() string { return e.Message }

// Unwrap returns the sentinel of the refusal, so callers can match it with errors.Is.
func (e *BudgetError) Unwrap() error {
	switch e.Code {
	case utils.ErrCodeBudgetAlreadyExists:
		return utils.ErrBudgetAlreadyExists
	case utils.ErrCodeBudgetNotFound:
		return utils.ErrBudgetNotFound
	case utils.ErrCodeReferenceNotFound:
		return utils.ErrReferenceNotFound
	case utils.ErrCodeUnsupportedConsumer:
		return utils.ErrUnsupportedConsumer
	case utils.ErrCodeInvalidExpression:
		return utils.ErrInvalidExpression
	case utils.ErrCodeChannelNotAvailable:
		return utils.ErrChannelNotAvailable
	case utils.ErrCodeInvalidCSV:
		return utils.ErrInvalidCSV
	}
	return utils.ErrInvalidInput
}

// Fields named in an error about a budget document are paths from the document root, as the gateway
// names them: apiVersion, kind, metadata.name, metadata.labels, spec.<path>, and an annotation as
// metadata.annotations.<annotation key>.
const (
	fieldOrgAnnotation = "metadata.annotations." + models.BudgetOrgAnnotation
	fieldBudgetKey     = "spec.budgetKey"
)

// The messages of the feature's errors: short, generic and fixed per kind of problem, like the
// platform's other errors ("Invalid input"). They carry no value and no name; where the problem is
// is the error's Field (additionalData.field).
const (
	msgBudget       = "Budget is invalid"
	msgName         = "Name is invalid"
	msgDescription  = "Description is invalid"
	msgStatus       = "Status is invalid"
	msgLabel        = "Label is invalid"
	msgLabels       = "Labels are invalid"
	msgText         = "Text is invalid"
	msgOrg          = "Organization is invalid"
	msgAnnotations  = "Annotations are invalid"
	msgKey          = "Budget key is invalid"
	msgAmount       = "Amount is invalid"
	msgPeriod       = "Period is invalid"
	msgAction       = "Action is invalid"
	msgBlockPoint   = "Block point is invalid"
	msgSplit        = "Limit split is invalid"
	msgFilter       = "Filter is invalid"
	msgFilters      = "Filters are invalid"
	msgExemption    = "Exemption is invalid"
	msgExemptions   = "Exemptions are invalid"
	msgThresholds   = "Warning percentages are invalid"
	msgChannels     = "Notification channels are invalid"
	msgExpression   = "CEL expression is invalid"
	msgQuery        = "Query is invalid"
	msgCSV          = "CSV file is invalid"
	msgChange       = "Budget change is invalid"
	msgExists       = "Budget already exists"
	msgNotFound     = "Budget not found"
	msgNameRepeated = "Name is repeated"
)

// newBudgetError is a refusal with a generic message, about field.
func newBudgetError(code, field, message string) *BudgetError {
	return &BudgetError{Code: code, Field: field, Message: message}
}

// newExpressionError is an INVALID_EXPRESSION about field: the message is the same for every
// refusal of an expression; the field says which expression.
func newExpressionError(field string) *BudgetError {
	return newBudgetError(utils.ErrCodeInvalidExpression, field, msgExpression)
}

// invalidBudget is a VALIDATION_ERROR about field.
func invalidBudget(field, message string) *BudgetError {
	return newBudgetError(utils.ErrCodeValidation, field, message)
}

// budgetValidator collects every error of a budget, so a caller can show them at once.
type budgetValidator struct{ errs []*BudgetError }

func (v *budgetValidator) add(err *BudgetError) { v.errs = append(v.errs, err) }

func (v *budgetValidator) invalid(field, message string) {
	v.add(invalidBudget(field, message))
}

// first is the first error found, or nil when the budget is valid.
func (v *budgetValidator) first() *BudgetError {
	if len(v.errs) == 0 {
		return nil
	}
	return v.errs[0]
}

// budgetRequest is a budget's fields as sent: from a Budget kind (create, update) or a CSV row
// (import).
type budgetRequest struct {
	Name string
	// Key is spec.budgetKey as sent: nil when left out. A create uses it as the budget's
	// key; an update must carry the budget's own.
	Key *string
	// OrgID is the org-id annotation: nil when left out, filled in with the path's.
	OrgID       *string
	DisplayName *string
	Description *string
	Status      *string
	Limit       spec.BudgetLimit
	Filters     []spec.BudgetFilter
	Exemptions  []spec.BudgetExemption
	Warnings    *spec.BudgetWarnings
	Labels      []string
}

// budgetFromKind reads a Budget kind sent to the API; its org-id annotation, if given, is kept
// for the organization check, and its spec.budgetKey, if given and of the form a gateway
// accepts, for the key; other annotations are ignored.
func budgetFromKind(kind spec.Budget) (budgetRequest, *BudgetError) {
	if kind.ApiVersion != models.BudgetAPIVersion {
		return budgetRequest{}, invalidBudget("apiVersion", msgBudget)
	}
	if kind.Kind != models.BudgetKindName {
		return budgetRequest{}, invalidBudget("kind", msgBudget)
	}
	req := budgetRequest{
		Name: kind.Metadata.Name, DisplayName: kind.Spec.DisplayName, Description: kind.Spec.Description,
		Status: kind.Spec.Status, Limit: kind.Spec.Limit, Filters: kind.Spec.Filters,
		Exemptions: kind.Spec.Exemptions, Warnings: kind.Spec.Warnings, Labels: kind.Metadata.Labels,
	}
	if key := kind.Spec.BudgetKey; key != nil {
		if !budgetKeyPattern.MatchString(*key) {
			return budgetRequest{}, invalidBudget(fieldBudgetKey, msgKey)
		}
		req.Key = key
	}
	if kind.Metadata.Annotations != nil {
		for name := range *kind.Metadata.Annotations {
			if name != models.BudgetOrgAnnotation {
				return budgetRequest{}, invalidBudget("metadata.annotations", msgAnnotations)
			}
		}
		if org, ok := (*kind.Metadata.Annotations)[models.BudgetOrgAnnotation]; ok {
			org = strings.TrimSpace(org)
			if org == "" {
				return budgetRequest{}, invalidBudget(fieldOrgAnnotation, msgOrg)
			}
			req.OrgID = &org
		}
	}
	return req, nil
}

// checkBudgetOrg checks a budget's org-id annotation, when sent, names the organization in the path.
func checkBudgetOrg(sent *string, orgHandle string) *BudgetError {
	if sent == nil || *sent == orgHandle {
		return nil
	}
	return invalidBudget(fieldOrgAnnotation, msgOrg)
}

// checkBudgetKey checks a budget's spec.budgetKey, when sent, is the key the budget has: the
// key cannot be changed, and what an update sends back is what it loaded.
func checkBudgetKey(sent *string, stored string) *BudgetError {
	if sent == nil || *sent == stored {
		return nil
	}
	return invalidBudget(fieldBudgetKey, msgKey)
}

// validateBudget checks a new budget's payload and returns its settings with defaults filled in,
// or every error found.
func validateBudget(req budgetRequest) (*models.BudgetConfig, []*BudgetError) {
	if errs := unstorableBudgetText(req); len(errs) > 0 {
		return nil, errs
	}
	v := &budgetValidator{}
	if !budgetNamePattern.MatchString(req.Name) {
		v.invalid("metadata.name", msgName)
	}
	limit := v.limit(req.Limit)
	limit.SplitBy = v.split(req.Limit.SplitBy)
	filters := v.filters(req.Filters)
	v.splitAgainstFilters(limit.SplitBy, filters)
	cfg := v.editable(req.Name, req)
	cfg.Limit, cfg.Filters = limit, filters
	if len(v.errs) > 0 {
		return nil, v.errs
	}
	return cfg, nil
}

// validateBudgetEdit checks the fields an update may change; period and splitBy are fixed, so the
// stored ones are kept. It returns the stored settings with the edits, or every error found.
func validateBudgetEdit(name string, stored models.BudgetConfig, req budgetRequest) (*models.BudgetConfig, []*BudgetError) {
	if errs := unstorableBudgetText(req); len(errs) > 0 {
		return nil, errs
	}
	v := &budgetValidator{}
	in := req.Limit
	in.Period = stored.Limit.Period
	limit := v.limit(in)
	limit.SplitBy = stored.Limit.SplitBy
	cfg := v.editable(name, req)
	cfg.Limit, cfg.Filters = limit, stored.Filters
	if len(v.errs) > 0 {
		return nil, v.errs
	}
	return cfg, nil
}

// unstorableBudgetText refuses, for every text of a request, what PostgreSQL rejects (a NUL
// character, bytes that are not UTF-8), so that no field can turn into a server error. It is the
// one place that knows the fields; the errors name the field, never the text.
func unstorableBudgetText(req budgetRequest) []*BudgetError {
	v := &budgetValidator{}
	check := func(field string, p *string) {
		if p != nil && utils.HasUnstorableText(*p) {
			v.invalid(field, msgText)
		}
	}
	str := func(field, s string) { check(field, &s) }
	str("metadata.name", req.Name)
	check(fieldOrgAnnotation, req.OrgID)
	check("spec.displayName", req.DisplayName)
	check("spec.description", req.Description)
	check("spec.status", req.Status)
	for _, l := range req.Labels {
		str("metadata.labels", l)
	}
	str("spec.limit.amount", req.Limit.Amount)
	str("spec.limit.period", req.Limit.Period)
	str("spec.limit.action", req.Limit.Action)
	if s := req.Limit.SplitBy; s != nil {
		str("spec.limit.splitBy.type", s.Type)
		check("spec.limit.splitBy.expression", s.Expression)
	}
	for i, f := range req.Filters {
		field := fmt.Sprintf("spec.filters[%d]", i)
		str(field+".type", f.Type)
		check(field+".id", f.Id)
		check(field+".project", f.Project)
		check(field+".expression", f.Expression)
	}
	for i, e := range req.Exemptions {
		field := fmt.Sprintf("spec.exemptions[%d]", i)
		str(field+".type", e.Type)
		check(field+".id", e.Id)
		check(field+".project", e.Project)
		check(field+".expression", e.Expression)
	}
	if w := req.Warnings; w != nil {
		for i, c := range w.Channels {
			str(fmt.Sprintf("spec.warnings.channels[%d]", i), c)
		}
	}
	return v.errs
}

// editable checks the fields that may change after creation, other than the limit.
func (v *budgetValidator) editable(name string, req budgetRequest) *models.BudgetConfig {
	cfg := &models.BudgetConfig{Description: req.Description}
	cfg.DisplayName = v.displayName(req.DisplayName, name)
	v.description(req.Description)
	cfg.Status = v.status(req.Status)
	cfg.Exemptions = v.exemptions(req.Exemptions)
	cfg.Warnings = v.warnings(req.Warnings)
	cfg.Labels = v.labels(req.Labels)
	return cfg
}

// displayName is the display name given, or the budget's name when none is.
func (v *budgetValidator) displayName(in *string, name string) string {
	if in == nil || strings.TrimSpace(*in) == "" {
		return name
	}
	displayName := strings.TrimSpace(*in)
	if len([]rune(displayName)) > maxBudgetDisplayName {
		v.invalid("spec.displayName", msgName)
	}
	return displayName
}

func (v *budgetValidator) description(in *string) {
	if in != nil && len([]rune(*in)) > maxBudgetDescription {
		v.invalid("spec.description", msgDescription)
	}
}

// status is the status given, or active when none is.
func (v *budgetValidator) status(in *string) string {
	if in == nil {
		return models.BudgetStatusActive
	}
	if *in != models.BudgetStatusActive && *in != models.BudgetStatusInactive {
		v.invalid("spec.status", msgStatus)
	}
	return *in
}

// labels checks a budget's metadata.labels: at most 10 one-word labels, no repeats.
func (v *budgetValidator) labels(labels []string) []string {
	if len(labels) > MaxBudgetLabels {
		v.invalid("metadata.labels", msgLabels)
		return nil
	}
	seen := map[string]bool{}
	for _, l := range labels {
		switch {
		case !budgetLabelPattern.MatchString(l):
			v.invalid("metadata.labels", msgLabel)
		case seen[l]:
			v.invalid("metadata.labels", msgLabel)
		}
		seen[l] = true
	}
	if len(labels) == 0 {
		return nil
	}
	return labels
}

// validAmount reports whether s is a decimal above zero in the gateway's amount format. The
// pattern goes first: it refuses exponents and long strings before they are parsed.
func validAmount(s string) bool {
	if !budgetAmountPattern.MatchString(s) {
		return false
	}
	amount, ok := new(big.Rat).SetString(s)
	return ok && amount.Sign() > 0
}

func (v *budgetValidator) limit(in spec.BudgetLimit) models.BudgetLimit {
	out := models.BudgetLimit{Amount: in.Amount, Period: in.Period, Action: in.Action}
	if !validAmount(in.Amount) {
		v.invalid("spec.limit.amount", msgAmount)
	}
	if !slices.Contains(budgetPeriods, in.Period) {
		v.invalid("spec.limit.period", msgPeriod)
	}
	switch in.Action {
	case models.BudgetActionBlock:
		blockAt := int32(budgetDefaultBlockAt)
		if in.BlockAt != nil {
			if *in.BlockAt < 1 || *in.BlockAt > 100 {
				v.invalid("spec.limit.blockAt", msgBlockPoint)
			}
			blockAt = *in.BlockAt
		}
		out.BlockAt = &blockAt
	case models.BudgetActionAllow:
		if in.BlockAt != nil {
			v.invalid("spec.limit.blockAt", msgBlockPoint)
		}
	default:
		v.invalid("spec.limit.action", msgAction)
	}
	return out
}

// split checks limit.splitBy; nil is one shared limit.
func (v *budgetValidator) split(in *spec.BudgetSplit) *models.BudgetSplit {
	if in == nil {
		return nil
	}
	const field = "spec.limit.splitBy"
	if !slices.Contains(budgetSplitTypes, in.Type) {
		v.invalid(field+".type", msgSplit)
		return nil
	}
	if in.Type != models.BudgetTypeAttribute {
		if in.Expression != nil {
			v.invalid(field+".expression", msgSplit)
		}
		return &models.BudgetSplit{Type: in.Type}
	}
	if v.expression(field+".expression", in.Expression, true) {
		return &models.BudgetSplit{Type: in.Type, Expression: in.Expression}
	}
	return nil
}

// expression checks an attribute's CEL expression (required, within its length, valid). It
// reports whether the expression passed.
func (v *budgetValidator) expression(field string, expr *string, split bool) bool {
	switch {
	case expr == nil || strings.TrimSpace(*expr) == "":
		v.invalid(field, msgExpression)
	case len([]rune(*expr)) > maxBudgetExpression:
		v.invalid(field, msgExpression)
	default:
		if err := checkBudgetExpression(field, *expr, split); err != nil {
			v.add(err)
			return false
		}
		return true
	}
	return false
}

// splitAgainstFilters refuses a split by the type of a filter that names one value: as on
// gateways, one value cannot be split. A filter without an id (any value) may be split by its
// own type: one limit for each.
func (v *budgetValidator) splitAgainstFilters(split *models.BudgetSplit, filters []models.BudgetFilter) {
	if split == nil || split.Type == models.BudgetTypeAttribute {
		return
	}
	for _, f := range filters {
		if f.Type == split.Type && f.ID != nil && *f.ID != "" {
			v.invalid("spec.limit.splitBy.type", msgSplit)
			return
		}
	}
}

// filters checks the filters. Filters of different types are combined with AND; filters of the
// same type with OR (list the type again for each value), except attribute filters, which are
// all ANDed. llmProvider and environment take an id; project and apiKey take an id or none, agent an id and its
// project or neither; attribute a bool expression. A project, agent or apiKey filter without an
// id matches any value ("is set"): it is then the type's only filter, never listed with filters
// that name values, and no entry is listed twice.
func (v *budgetValidator) filters(in []spec.BudgetFilter) []models.BudgetFilter {
	if len(in) > maxBudgetFilters {
		v.invalid("spec.filters", msgFilters)
		return nil
	}
	before := len(v.errs)
	out := make([]models.BudgetFilter, 0, len(in))
	empty := func(p *string) bool { return p == nil || strings.TrimSpace(*p) == "" }
	for i, f := range in {
		field := fmt.Sprintf("spec.filters[%d]", i)
		if !slices.Contains(budgetFilterTypes, f.Type) {
			v.invalid(field+".type", msgFilter)
			continue
		}
		if f.Type == models.BudgetTypeAttribute {
			if f.Id != nil {
				v.invalid(field+".id", msgFilter)
			}
			if f.Project != nil {
				v.invalid(field+".project", msgFilter)
			}
			v.expression(field+".expression", f.Expression, false)
		} else {
			if f.Expression != nil {
				v.invalid(field+".expression", msgFilter)
			}
			if f.Id != nil && strings.TrimSpace(*f.Id) == "" {
				v.invalid(field+".id", msgFilter)
			}
			if f.Type == models.BudgetTypeLLMProvider && f.Id == nil {
				v.invalid(field+".id", msgFilter)
			}
			if f.Type == models.BudgetTypeEnvironment && f.Id == nil {
				v.invalid(field+".id", msgFilter)
			}
			// An agent also names its project, as an agent exemption does: agent names are
			// unique only per project. Neither given is any agent.
			if f.Type == models.BudgetTypeAgent && (f.Id == nil) != empty(f.Project) {
				v.invalid(field+".project", msgFilter)
			}
			if f.Type != models.BudgetTypeAgent && f.Project != nil {
				v.invalid(field+".project", msgFilter)
			}
		}
		project := f.Project
		if f.Type == models.BudgetTypeAgent && f.Id == nil {
			project = nil
		}
		out = append(out, models.BudgetFilter{Type: f.Type, ID: f.Id, Project: project, Expression: f.Expression})
	}
	if len(v.errs) == before {
		v.filterGroups(out)
	}
	return out
}

// filterGroups checks the filters of each type except attribute as one OR group: a filter
// without an id (any value) stands alone, and no entry is repeated.
func (v *budgetValidator) filterGroups(filters []models.BudgetFilter) {
	first := map[string]int{} // the first entry of each distinct value, by its key
	count := map[string]int{}
	for _, f := range filters {
		if f.Type != models.BudgetTypeAttribute {
			count[f.Type]++
		}
	}
	for i, f := range filters {
		if f.Type == models.BudgetTypeAttribute {
			continue
		}
		field := fmt.Sprintf("spec.filters[%d]", i)
		if count[f.Type] > 1 && f.ID == nil {
			v.invalid(field+".id", msgFilter)
			continue
		}
		key := f.Type + "\x00" + deref(f.Project) + "\x00" + deref(f.ID)
		if _, ok := first[key]; ok {
			v.invalid(field, msgFilter)
			continue
		}
		first[key] = i
	}
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (v *budgetValidator) exemptions(in []spec.BudgetExemption) []models.BudgetExemption {
	if len(in) > maxBudgetExemptions {
		v.invalid("spec.exemptions", msgExemptions)
		return nil
	}
	out := make([]models.BudgetExemption, 0, len(in))
	empty := func(p *string) bool { return p == nil || *p == "" }
	for i, e := range in {
		field := fmt.Sprintf("spec.exemptions[%d]", i)
		switch e.Type {
		case models.BudgetTypeProject:
			if empty(e.Id) || e.Project != nil || e.Expression != nil {
				v.invalid(field, msgExemption)
			}
		case models.BudgetTypeLLMProvider, models.BudgetTypeAPIKey:
			if empty(e.Id) || e.Project != nil || e.Expression != nil {
				v.invalid(field, msgExemption)
			}
		case models.BudgetTypeEnvironment:
			if empty(e.Id) || e.Project != nil || e.Expression != nil {
				v.invalid(field, msgExemption)
			}
		case models.BudgetTypeAgent:
			if empty(e.Id) || empty(e.Project) || e.Expression != nil {
				v.invalid(field, msgExemption)
			}
		case models.BudgetTypeAttribute:
			if e.Id != nil || e.Project != nil || e.Expression == nil || strings.TrimSpace(*e.Expression) == "" {
				v.invalid(field, msgExemption)
			} else {
				v.expression(field+".expression", e.Expression, false)
			}
		default:
			v.invalid(field+".type", msgExemption)
			continue
		}
		out = append(out, models.BudgetExemption{Type: e.Type, ID: e.Id, Project: e.Project, Expression: e.Expression})
	}
	return out
}

func (v *budgetValidator) warnings(in *spec.BudgetWarnings) *models.BudgetWarnings {
	if in == nil {
		return nil
	}
	if len(in.Thresholds) < 1 || len(in.Thresholds) > maxBudgetThresholds {
		v.invalid("spec.warnings.thresholds", msgThresholds)
	}
	seenThreshold := map[int32]bool{}
	for i, t := range in.Thresholds {
		if t < 1 || t > maxBudgetThreshold || seenThreshold[t] {
			v.invalid(fmt.Sprintf("spec.warnings.thresholds[%d]", i), msgThresholds)
		}
		seenThreshold[t] = true
	}
	if len(in.Channels) < 1 || len(in.Channels) > maxBudgetChannels {
		v.invalid("spec.warnings.channels", msgChannels)
	}
	// Channels are the organization's event destinations, named, and stored as named.
	channels := make([]string, 0, len(in.Channels))
	seenChannel := map[string]bool{}
	for i, raw := range in.Channels {
		name := strings.TrimSpace(raw)
		if name == "" || seenChannel[name] {
			v.invalid(fmt.Sprintf("spec.warnings.channels[%d]", i), msgChannels)
		}
		seenChannel[name] = true
		channels = append(channels, name)
	}
	return &models.BudgetWarnings{Thresholds: in.Thresholds, Channels: channels}
}

// budgetCELEnv is the environment gateways compile budget expressions in (the budget system
// policy): the policy engine's request.
var budgetCELEnv = sync.OnceValues(func() (*cel.Env, error) {
	return cel.NewEnv(cel.Variable("request", cel.MapType(cel.StringType, cel.DynType)))
})

// checkBudgetExpression refuses an expression gateways would skip (INVALID_EXPRESSION): it must
// compile, and return bool as a condition (a filter or exemption) or a string or list as the
// value a split limit is given by (limit.splitBy). Claims are dynamic, so most types are known
// only when it runs.
func checkBudgetExpression(field, expression string, split bool) *BudgetError {
	env, err := budgetCELEnv()
	if err != nil {
		return newExpressionError(field)
	}
	ast, issues := env.Compile(expression)
	if issues != nil && issues.Err() != nil {
		return newExpressionError(field)
	}
	out := ast.OutputType()
	switch {
	case out == types.DynType:
	case split && out != types.StringType && out.Kind() != types.ListKind:
		return newExpressionError(field)
	case !split && out != types.BoolType:
		return newExpressionError(field)
	}
	if expressionTooCostly(env, ast) {
		return newExpressionError(field)
	}
	return nil
}

// expressionTooCostly runs the expression once on an empty request under the gateway's cost
// limit. Claims are known only when a request arrives, so a static estimate cannot bound most
// expressions; but one that exceeds the limit with no input (nested macros over large literal
// lists) always will, and the gateway would skip it. Other errors (a claim that is not there)
// are expected here and ignored.
func expressionTooCostly(env *cel.Env, ast *cel.Ast) bool {
	prg, err := env.Program(ast, cel.CostLimit(maxBudgetExpressionCost))
	if err != nil {
		return false
	}
	_, _, err = prg.Eval(map[string]any{"request": map[string]any{}})
	return err != nil && strings.Contains(err.Error(), "cost limit exceeded")
}
