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

package aihub

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/subscriptionplan"
)

// Subscription plans are core resources: the core keeps them and serves their API. The module reads them through
// rt.Core() for its subscriptions, its listings and the gateways, and copies in the plans a developer portal
// sends it (plan_webhook_controller.go).

// Errors of the plan rules the module meets: a plan the organization doesn't have, a deprecated plan (which takes
// no new subscriptions and can't be created again at a portal), and a portal plan with the handle of a plan made
// elsewhere.
var (
	errPlanNotFound       = subscriptionplan.ErrNotFound
	errPlanDeprecated     = subscriptionplan.ErrDeprecated
	errPlanOriginConflict = subscriptionplan.ErrOriginConflict
)

// corePlans reads the organization's plans from the core.
type corePlans struct {
	core func() modkit.CoreAPI
}

func planNotFound(p modkit.SubscriptionPlan, err error) (*modkit.SubscriptionPlan, error) {
	if errors.Is(err, modkit.ErrNotFound) {
		return nil, errPlanNotFound
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// get reads the plan with the handle; errPlanNotFound when there is none.
func (c corePlans) get(ctx context.Context, orgID, handle string) (*modkit.SubscriptionPlan, error) {
	return planNotFound(c.core().GetSubscriptionPlan(ctx, orgID, handle))
}

// getByID reads the plan with the id; errPlanNotFound when there is none.
func (c corePlans) getByID(ctx context.Context, orgID, id string) (*modkit.SubscriptionPlan, error) {
	return planNotFound(c.core().GetSubscriptionPlanByID(ctx, orgID, id))
}

// list lists every plan of the organization, deprecated ones included.
func (c corePlans) list(ctx context.Context, orgID string) ([]modkit.SubscriptionPlan, error) {
	return c.core().ListSubscriptionPlans(ctx, orgID)
}

// applyFromSource copies in a plan created or changed at a developer portal (origin), as of occurredAt there.
// The core applies the plan rules (services: ApplyFromSource): an out-of-date change changes nothing, and a
// deprecated plan or one made elsewhere refuses a creation.
func (c corePlans) applyFromSource(ctx context.Context, orgID, origin string, d *planEventData, name string,
	paid, created bool, occurredAt time.Time,
) error {
	change := modkit.SubscriptionPlanSourceChange{
		OrgID: orgID, Origin: origin, Handle: d.Handle, DisplayName: name, Description: d.Description,
		Paid: paid, Created: created, OccurredAt: occurredAt,
	}
	if d.Conditions != nil {
		conditions := make([]modkit.SubscriptionPlanCondition, 0, len(*d.Conditions))
		for _, cond := range *d.Conditions {
			conditions = append(conditions, modkit.SubscriptionPlanCondition(cond))
		}
		change.Conditions = &conditions
	}
	for _, w := range requestWindowsFrom(d.Limits) {
		change.RequestWindows = append(change.RequestWindows, modkit.SubscriptionPlanWindow(w))
	}
	return c.core().ApplySubscriptionPlanSourceChange(ctx, change)
}

// planConditions are a plan's conditions in the shared plan rules' type.
func planConditions(p *modkit.SubscriptionPlan) []subscriptionplan.Condition {
	out := make([]subscriptionplan.Condition, 0, len(p.Conditions))
	for _, c := range p.Conditions {
		out = append(out, subscriptionplan.Condition(c))
	}
	return out
}

// planUsable reports whether a plan can be offered or subscribed to: active and not deprecated.
func planUsable(p *modkit.SubscriptionPlan) bool {
	return p.Status == subscriptionplan.StatusActive && p.DeprecatedAt == nil
}

// planExpired reports whether a plan is past its expiry time.
func planExpired(p *modkit.SubscriptionPlan, now time.Time) bool {
	return p.ExpiryTime != nil && !now.Before(*p.ExpiryTime)
}

// Error codes of the module's API.
const (
	codeValidationFailed = "VALIDATION_FAILED"
	codePayloadTooLarge  = "PAYLOAD_TOO_LARGE"
	codeUnauthorized     = "UNAUTHORIZED"
	codeInternal         = "INTERNAL_ERROR"
	codeUnavailable      = "SERVICE_UNAVAILABLE"
)

// maxHandleChars and handlePattern are the rules for a handle the module gives a resource (a webhook secret).
const maxHandleChars = 40

var handlePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

// errorResponse is the error shape: { status, code, message, trackingId }.
type errorResponse struct {
	Status     string `json:"status"`
	Code       string `json:"code"`
	Message    string `json:"message"`
	TrackingID string `json:"trackingId,omitempty"`
}

type pagination struct {
	Total  int `json:"total"`
	Offset int `json:"offset"`
	Limit  int `json:"limit"`
}

// validationError is a 400 with a message the caller may see.
type validationError struct{ msg string }

func (e *validationError) Error() string { return e.msg }

func invalid(format string, args ...any) error {
	return &validationError{msg: fmt.Sprintf(format, args...)}
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
