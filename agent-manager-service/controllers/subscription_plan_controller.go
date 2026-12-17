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

package controllers

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/subscriptionplan"
	"github.com/wso2/agent-manager/agent-manager-service/services"
)

// The subscription plans API (GET/POST /subscription-plans, GET/PUT/DELETE
// /subscription-plans/{subscriptionPlanId}), served by the core at /api/v1/subscription-plans.
// A plan is a document, as Kubernetes resources are: apiVersion, kind, metadata (name is the plan's handle),
// spec (what the caller declares) and status (what the server observes, ignored on input). Bodies are JSON,
// or YAML (plan_document.go). Pricing (paid plans) is not supported.

const (
	maxPlanBodyBytes     = 128 << 10
	planDefaultPageLimit = 20
	planMinPageLimit     = 1
	planMaxPageLimit     = 100
	planBasePath         = "/api/v1/subscription-plans"
)

// Error codes.
const (
	planCodeValidationFailed = "VALIDATION_FAILED"
	planCodePayloadTooLarge  = "PAYLOAD_TOO_LARGE"
	planCodeUnauthorized     = "UNAUTHORIZED"
	planCodeInternal         = "INTERNAL_ERROR"
	planCodeUnavailable      = "SERVICE_UNAVAILABLE"
	planCodeNotFound         = "SUBSCRIPTION_PLAN_NOT_FOUND"
	planCodeExists           = "SUBSCRIPTION_PLAN_EXISTS"
	planCodeInUse            = "SUBSCRIPTION_PLAN_IN_USE"
	planCodeDeprecated       = "SUBSCRIPTION_PLAN_DEPRECATED"
)

// SubscriptionPlanController serves /subscription-plans.
type SubscriptionPlanController interface {
	CreateSubscriptionPlan(w http.ResponseWriter, r *http.Request)
	ListSubscriptionPlans(w http.ResponseWriter, r *http.Request)
	GetSubscriptionPlan(w http.ResponseWriter, r *http.Request)
	UpdateSubscriptionPlan(w http.ResponseWriter, r *http.Request)
	DeprecateSubscriptionPlan(w http.ResponseWriter, r *http.Request)
	DeleteSubscriptionPlan(w http.ResponseWriter, r *http.Request)
}

type planController struct {
	plans services.SubscriptionPlanService
	log   *slog.Logger
}

// NewSubscriptionPlanController returns the subscription plans controller.
func NewSubscriptionPlanController(plans services.SubscriptionPlanService) SubscriptionPlanController {
	return &planController{plans: plans, log: slog.Default().With("component", "subscription-plans")}
}

// planLimitRequest is one entry of the old "limits" field: a request-count window.
type planLimitRequest struct {
	LimitType        string `json:"limitType,omitempty"`
	TimeUnit         string `json:"timeUnit"`
	TimeAmount       int    `json:"timeAmount,omitempty"`
	LimitCount       int    `json:"limitCount"`
	LimitCountUnit   string `json:"limitCountUnit,omitempty"`
	StopOnQuotaReach *bool  `json:"stopOnQuotaReach,omitempty"`
}

// planCreateRequest is a posted document's spec, with ID from metadata.name.
type planCreateRequest struct {
	ID          string             `json:"-"`
	DisplayName string             `json:"displayName"`
	Description string             `json:"description,omitempty"`
	Conditions  json.RawMessage    `json:"conditions,omitempty"`
	Limits      []planLimitRequest `json:"limits,omitempty"`
	ExpiryTime  *string            `json:"expiryTime,omitempty"`
	Status      string             `json:"status,omitempty"`
	Pricing     json.RawMessage    `json:"pricing,omitempty"`
}

// planUpdateRequest is a PUT document's spec. Only displayName is required; an omitted field keeps the stored
// value.
type planUpdateRequest struct {
	DisplayName string              `json:"displayName"`
	Description *string             `json:"description"`
	Conditions  json.RawMessage     `json:"conditions"`
	Limits      *[]planLimitRequest `json:"limits"`
	ExpiryTime  json.RawMessage     `json:"expiryTime"`
	Status      *string             `json:"status"`
	Pricing     json.RawMessage     `json:"pricing"`
}

// CreateSubscriptionPlan handles POST /subscription-plans.
func (a *planController) CreateSubscriptionPlan(w http.ResponseWriter, r *http.Request) {
	org, actor, ok := a.writer(w, r)
	if !ok {
		return
	}
	name, spec, ok := a.readDocument(w, r)
	if !ok {
		return
	}
	var req planCreateRequest
	if err := json.Unmarshal(spec, &req); err != nil {
		a.writeError(w, http.StatusBadRequest, planCodeValidationFailed, "Invalid spec")
		return
	}
	req.ID = name
	if len(req.Pricing) > 0 && string(req.Pricing) != "null" {
		a.writeError(w, http.StatusBadRequest, planCodeValidationFailed, "spec.pricing is not supported: Agent Manager plans are free")
		return
	}
	if utf8.RuneCountInString(req.ID) > subscriptionplan.MaxHandleChars {
		a.writeError(w, http.StatusBadRequest, planCodeValidationFailed, "metadata.name must be at most 40 characters")
		return
	}
	if !subscriptionplan.HandlePattern.MatchString(req.ID) {
		a.writeError(w, http.StatusBadRequest, planCodeValidationFailed,
			"metadata.name must be lowercase letters, digits and hyphens, starting and ending with a letter or digit")
		return
	}
	if strings.TrimSpace(req.DisplayName) == "" {
		a.writeError(w, http.StatusBadRequest, planCodeValidationFailed, "spec.displayName is required")
		return
	}
	if req.Status != "" && req.Status != subscriptionplan.StatusActive && req.Status != subscriptionplan.StatusInactive {
		a.writeError(w, http.StatusBadRequest, planCodeValidationFailed, "Invalid status value; must be ACTIVE or INACTIVE")
		return
	}
	p := &models.SubscriptionPlan{
		Handle: req.ID, Name: strings.TrimSpace(req.DisplayName), Description: strings.TrimSpace(req.Description),
		Status: req.Status, Conditions: []subscriptionplan.Condition{},
	}
	if len(req.Conditions) > 0 {
		// Sent at all, even as [], limits can't come with conditions.
		if req.Limits != nil {
			a.writeError(w, http.StatusBadRequest, planCodeValidationFailed, "send conditions or limits, not both")
			return
		}
		conditions, err := decodePlanConditions(req.Conditions)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		p.Conditions = conditions
	} else {
		requestLimit, msg := planLimitsToRequestCondition(req.Limits)
		if msg != "" {
			a.writeError(w, http.StatusBadRequest, planCodeValidationFailed, msg)
			return
		}
		if requestLimit != nil {
			p.Conditions = []subscriptionplan.Condition{*requestLimit}
		}
	}
	if req.ExpiryTime != nil {
		t, err := time.Parse(time.RFC3339, *req.ExpiryTime)
		if err != nil {
			a.writeError(w, http.StatusBadRequest, planCodeValidationFailed, "Invalid expiryTime format; use RFC3339")
			return
		}
		p.ExpiryTime = &t
	}
	created, err := a.plans.Create(r.Context(), org, actor, p)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	w.Header().Set("Location", planBasePath+"/"+created.Handle)
	a.writeDocument(w, r, http.StatusCreated, planDocumentFor(created, nil))
}

// ListSubscriptionPlans handles GET /subscription-plans?limit&offset&query&status.
func (a *planController) ListSubscriptionPlans(w http.ResponseWriter, r *http.Request) {
	org, _, ok := a.writer(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	opts := models.SubscriptionPlanListOptions{Limit: planDefaultPageLimit, Search: strings.TrimSpace(q.Get("query"))}
	if v := strings.TrimSpace(q.Get("limit")); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			opts.Limit = min(max(n, planMinPageLimit), planMaxPageLimit)
		}
	}
	if v := strings.TrimSpace(q.Get("offset")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			opts.Offset = n
		}
	}
	opts.Status = strings.ToUpper(strings.TrimSpace(q.Get("status")))
	if opts.Status != "" && opts.Status != subscriptionplan.StatusActive && opts.Status != subscriptionplan.StatusInactive {
		a.writeError(w, http.StatusBadRequest, planCodeValidationFailed, "status must be ACTIVE or INACTIVE")
		return
	}
	plans, total, err := a.plans.List(r.Context(), org, opts)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	items := make([]planDocument, 0, len(plans))
	for _, p := range plans {
		items = append(items, planDocumentFor(p, nil))
	}
	a.writeDocument(w, r, http.StatusOK, planListResponse{
		List: items, Count: len(items),
		Pagination: planPagination{Total: total, Offset: opts.Offset, Limit: opts.Limit},
	})
}

// GetSubscriptionPlan handles GET /subscription-plans/{subscriptionPlanId}. Only this read carries usage, so a client can show
// a change of name, conditions or expiry as refused before it is tried.
func (a *planController) GetSubscriptionPlan(w http.ResponseWriter, r *http.Request) {
	org, _, ok := a.writer(w, r)
	if !ok {
		return
	}
	p, err := a.plans.Get(r.Context(), org, r.PathValue("subscriptionPlanId"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	use, err := a.plans.Usage(r.Context(), p)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.writeDocument(w, r, http.StatusOK, planDocumentFor(p, &use))
}

// UpdateSubscriptionPlan handles PUT /subscription-plans/{subscriptionPlanId}. metadata.name must be the plan's handle and
// spec.displayName is required. An omitted description, conditions, status or expiryTime keeps the stored
// value, so a document read with GET can be sent back as it is; "expiryTime": null clears the expiry.
func (a *planController) UpdateSubscriptionPlan(w http.ResponseWriter, r *http.Request) {
	org, actor, ok := a.writer(w, r)
	if !ok {
		return
	}
	handle := r.PathValue("subscriptionPlanId")
	name, spec, ok := a.readDocument(w, r)
	if !ok {
		return
	}
	if name != handle {
		a.writeError(w, http.StatusBadRequest, planCodeValidationFailed,
			"metadata.name must be the plan's handle, "+strconv.Quote(handle)+": it can't change")
		return
	}
	var req planUpdateRequest
	if err := json.Unmarshal(spec, &req); err != nil {
		a.writeError(w, http.StatusBadRequest, planCodeValidationFailed, "Invalid spec")
		return
	}
	if req.Pricing != nil {
		a.writeError(w, http.StatusBadRequest, planCodeValidationFailed, "spec.pricing is not supported: Agent Manager plans are free")
		return
	}
	if strings.TrimSpace(req.DisplayName) == "" {
		a.writeError(w, http.StatusBadRequest, planCodeValidationFailed, "spec.displayName is required")
		return
	}
	u := &models.SubscriptionPlanUpdate{Name: &req.DisplayName, Description: req.Description}
	if req.ExpiryTime != nil {
		if string(req.ExpiryTime) == "null" {
			u.ClearExpiryTime = true
		} else {
			// Decoded to a string first, so a JSON escape (\u005a for Z) reads as the character it stands for.
			var raw string
			t, err := time.Time{}, json.Unmarshal(req.ExpiryTime, &raw)
			if err == nil {
				t, err = time.Parse(time.RFC3339, raw)
			}
			if err != nil {
				a.writeError(w, http.StatusBadRequest, planCodeValidationFailed, "Invalid expiryTime format; use RFC3339")
				return
			}
			u.ExpiryTime = &t
		}
	}
	if req.Conditions != nil {
		if req.Limits != nil {
			a.writeError(w, http.StatusBadRequest, planCodeValidationFailed, "send conditions or limits, not both")
			return
		}
		conditions, err := decodePlanConditions(req.Conditions)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		u.Conditions = &conditions
	} else if req.Limits != nil {
		requestLimit, msg := planLimitsToRequestCondition(*req.Limits)
		if msg != "" {
			a.writeError(w, http.StatusBadRequest, planCodeValidationFailed, msg)
			return
		}
		if requestLimit != nil {
			u.RequestLimit = requestLimit
		} else {
			u.ClearLimit = true
		}
	}
	if req.Status != nil {
		if *req.Status != subscriptionplan.StatusActive && *req.Status != subscriptionplan.StatusInactive {
			a.writeError(w, http.StatusBadRequest, planCodeValidationFailed, "Invalid status value; must be ACTIVE or INACTIVE")
			return
		}
		u.Status = req.Status
	}
	updated, err := a.plans.Update(r.Context(), org, handle, actor, u)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.writeDocument(w, r, http.StatusOK, planDocumentFor(updated, nil))
}

// deprecatePlanRequest is the body of POST /subscription-plans/deprecate.
type deprecatePlanRequest struct {
	// ID is the plan's id (its handle), as in GET and DELETE /subscription-plans/{subscriptionPlanId}.
	ID string `json:"id"`
}

// DeprecateSubscriptionPlan handles POST /subscription-plans/deprecate, with the plan's id in the body. The plan
// stays, read only, for the subscriptions on it, and the response is the deprecated plan. Deprecating a deprecated
// plan changes nothing.
func (a *planController) DeprecateSubscriptionPlan(w http.ResponseWriter, r *http.Request) {
	org, actor, ok := a.caller(w, r)
	if !ok {
		return
	}
	body, ok := a.readBody(w, r)
	if !ok {
		return
	}
	var req deprecatePlanRequest
	if err := json.Unmarshal(body, &req); err != nil {
		a.writeError(w, http.StatusBadRequest, planCodeValidationFailed, "Invalid request body")
		return
	}
	handle := strings.TrimSpace(req.ID)
	if handle == "" {
		a.writeError(w, http.StatusBadRequest, planCodeValidationFailed, "id is required: the id of the plan to deprecate")
		return
	}
	p, err := a.plans.Deprecate(r.Context(), org, handle, actor)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.writeDocument(w, r, http.StatusOK, planDocumentFor(p, nil))
}

// DeleteSubscriptionPlan handles DELETE /subscription-plans/{subscriptionPlanId}: the plan is deleted, only while
// nothing uses it (409 SUBSCRIPTION_PLAN_IN_USE otherwise; deprecate such a plan instead). The response is the plan
// as it was when it was deleted.
func (a *planController) DeleteSubscriptionPlan(w http.ResponseWriter, r *http.Request) {
	org, actor, ok := a.caller(w, r)
	if !ok {
		return
	}
	p, err := a.plans.Delete(r.Context(), org, r.PathValue("subscriptionPlanId"), actor)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.writeDocument(w, r, http.StatusOK, planDocumentFor(p, nil))
}

// decodePlanConditions reads the "conditions" field. null or a non-array is refused.
func decodePlanConditions(raw json.RawMessage) ([]subscriptionplan.Condition, error) {
	if string(raw) == "null" {
		return nil, subscriptionplan.Invalid("conditions must be an array; send [] for a plan with no conditions")
	}
	var conditions []subscriptionplan.Condition
	if err := json.Unmarshal(raw, &conditions); err != nil {
		return nil, subscriptionplan.Invalid("conditions must be an array of {id, type, params}")
	}
	return conditions, nil
}

// planLimitsToRequestCondition turns old "limits" into a request-count condition. Only the
// first limit is validated; later limits that are invalid or repeat a window length are skipped, and blocking over
// the limit is taken from the first limit.
func planLimitsToRequestCondition(limits []planLimitRequest) (*subscriptionplan.Condition, string) {
	if len(limits) == 0 {
		return nil, ""
	}
	if msg := normalizePlanLimit(&limits[0]); msg != "" {
		return nil, msg
	}
	windows := make([]subscriptionplan.Window, 0, len(limits))
	seen := map[string]bool{}
	for i := range limits {
		if i > 0 && normalizePlanLimit(&limits[i]) != "" {
			continue
		}
		key := subscriptionplan.WindowKey(limits[i].TimeAmount, limits[i].TimeUnit)
		if seen[key] || len(windows) == subscriptionplan.MaxConditionWindows {
			continue
		}
		seen[key] = true
		windows = append(windows, subscriptionplan.Window{Count: limits[i].LimitCount, TimeAmount: limits[i].TimeAmount, TimeUnit: limits[i].TimeUnit})
	}
	onExceed := subscriptionplan.OnExceedReject
	if limits[0].StopOnQuotaReach != nil && !*limits[0].StopOnQuotaReach {
		onExceed = subscriptionplan.OnExceedAllow
	}
	params, _ := json.Marshal(subscriptionplan.Limits{Limits: windows, OnExceed: onExceed})
	return &subscriptionplan.Condition{ID: subscriptionplan.ConditionIDRequests, Type: subscriptionplan.ConditionTypeRequestCount, Params: params}, ""
}

func normalizePlanLimit(l *planLimitRequest) string {
	if l.LimitType == "" {
		l.LimitType = "REQUEST_COUNT"
	} else if l.LimitType != "REQUEST_COUNT" {
		return "limitType: only REQUEST_COUNT is currently supported"
	}
	if !subscriptionplan.IsTimeUnit(l.TimeUnit) {
		return "timeUnit is required and must be one of: MINUTE, HOUR, DAY, MONTH"
	}
	if l.LimitCount < 1 {
		return "limitCount must be at least 1"
	}
	if l.TimeAmount == 0 {
		l.TimeAmount = 1
	} else if l.TimeAmount < 0 {
		return "timeAmount must be at least 1"
	}
	return ""
}

// writer is caller, and makes sure the organization exists first, as the core's own routes do. The list and the
// read of one plan use it too, so a new organization's first request already sees its default plans. It runs
// before the plan is read, so a failure answers 500 before anything changes.
func (a *planController) writer(w http.ResponseWriter, r *http.Request) (org, actor string, ok bool) {
	if org, actor, ok = a.caller(w, r); !ok {
		return "", "", false
	}
	if err := a.plans.EnsureOrg(r.Context(), org); err != nil {
		a.log.ErrorContext(r.Context(), "could not read the caller's organization", "orgId", org, "error", err)
		a.writeError(w, http.StatusInternalServerError, planCodeInternal, "Failed to read the organization")
		return "", "", false
	}
	return org, actor, true
}

// caller returns the organization and the acting user of a request. The core has signed the caller in
// and set the organization from the token; the actor is the token's subject.
func (a *planController) caller(w http.ResponseWriter, r *http.Request) (org, actor string, ok bool) {
	org = middleware.OUIDFromRequest(r)
	if org == "" {
		a.writeError(w, http.StatusUnauthorized, planCodeUnauthorized, "Invalid or expired credentials.")
		return "", "", false
	}
	if c := jwtassertion.GetTokenClaims(r.Context()); c != nil {
		actor = c.Sub
	}
	return org, actor, true
}

func (a *planController) readBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPlanBodyBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			a.writeError(w, http.StatusRequestEntityTooLarge, planCodePayloadTooLarge, "request body exceeds the maximum allowed size")
			return nil, false
		}
		a.writeError(w, http.StatusBadRequest, planCodeValidationFailed, "Invalid request body")
		return nil, false
	}
	return body, true
}

// planErrorResponse is the error shape: { status, code, message, trackingId }.
type planErrorResponse struct {
	Status     string `json:"status"`
	Code       string `json:"code"`
	Message    string `json:"message"`
	TrackingID string `json:"trackingId,omitempty"`
}

// fail maps a service error to a status and code. Unexpected errors are logged with a tracking id that the
// response carries.
func (a *planController) fail(w http.ResponseWriter, r *http.Request, err error) {
	var v *subscriptionplan.ValidationError
	var inUse *subscriptionplan.InUseError
	switch {
	case errors.As(err, &v):
		a.writeError(w, http.StatusBadRequest, planCodeValidationFailed, v.Error())
	case errors.As(err, &inUse):
		a.writeError(w, http.StatusConflict, planCodeInUse, inUse.Error())
	case errors.Is(err, subscriptionplan.ErrNotFound):
		a.writeError(w, http.StatusNotFound, planCodeNotFound, "The specified subscription plan could not be found.")
	case errors.Is(err, subscriptionplan.ErrExists):
		a.writeError(w, http.StatusConflict, planCodeExists, "A subscription plan with this name already exists.")
	case errors.Is(err, subscriptionplan.ErrDeprecated):
		a.writeError(w, http.StatusConflict, planCodeDeprecated, "The subscription plan is deprecated and can't be changed.")
	default:
		tracking := uuid.NewString()
		a.log.ErrorContext(r.Context(), "subscription plan request failed", "method", r.Method, "path", r.URL.Path,
			"orgId", middleware.OUIDFromRequest(r), "trackingId", tracking, "error", err)
		a.writeJSON(w, http.StatusInternalServerError, planErrorResponse{
			Status: "error", Code: planCodeInternal,
			Message: "An unexpected error occurred.", TrackingID: tracking,
		})
	}
}

func (a *planController) writeError(w http.ResponseWriter, status int, code, message string) {
	a.writeJSON(w, status, planErrorResponse{Status: "error", Code: code, Message: message})
}

func (a *planController) writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
