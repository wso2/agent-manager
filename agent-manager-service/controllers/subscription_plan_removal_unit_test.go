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
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/orgctx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/subscriptionplan"
	"github.com/wso2/agent-manager/agent-manager-service/services"
)

// removalPlans is a plan service that records what is deprecated and refuses every delete as in use.
type removalPlans struct {
	services.SubscriptionPlanService
	deprecated []string
}

func (p *removalPlans) Deprecate(_ context.Context, _, handle, _ string) (*models.SubscriptionPlan, error) {
	p.deprecated = append(p.deprecated, handle)
	return &models.SubscriptionPlan{Handle: handle, Name: handle}, nil
}

func (p *removalPlans) Delete(context.Context, string, string, string) (*models.SubscriptionPlan, error) {
	return nil, subscriptionplan.DeleteInUse("gold")
}

func planRemovalRequest(method, target, body string) *http.Request {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	return req.WithContext(middleware.WithResolvedOrg(req.Context(), orgctx.ResolvedOrg{OUID: "org-1", OuHandle: "acme"}))
}

// POST /subscription-plans/deprecate refuses a body it can't read or one with no id, and deprecates the plan the
// id names, trimmed; DELETE answers 409 SUBSCRIPTION_PLAN_IN_USE for a plan something uses.
func TestSubscriptionPlanDeprecateAndDeleteRequests(t *testing.T) {
	plans := &removalPlans{}
	ctrl := NewSubscriptionPlanController(plans)

	for name, body := range map[string]string{"not JSON": "{", "no id": `{"id": "  "}`} {
		t.Run("deprecate refuses "+name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			ctrl.DeprecateSubscriptionPlan(rec, planRemovalRequest(http.MethodPost, "/subscription-plans/deprecate", body))
			assert.Equal(t, http.StatusBadRequest, rec.Code)
			assert.Contains(t, rec.Body.String(), planCodeValidationFailed)
		})
	}
	require.Empty(t, plans.deprecated, "nothing is deprecated for a refused request")

	t.Run("deprecate deprecates the plan the id names", func(t *testing.T) {
		rec := httptest.NewRecorder()
		ctrl.DeprecateSubscriptionPlan(rec, planRemovalRequest(http.MethodPost, "/subscription-plans/deprecate", `{"id": " gold "}`))
		assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.Equal(t, []string{"gold"}, plans.deprecated)
	})

	t.Run("deprecate refuses a body over the limit", func(t *testing.T) {
		body := `{"id": "` + strings.Repeat("g", maxPlanBodyBytes) + `"}`
		rec := httptest.NewRecorder()
		ctrl.DeprecateSubscriptionPlan(rec, planRemovalRequest(http.MethodPost, "/subscription-plans/deprecate", body))
		assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
	})

	t.Run("delete without an organization answers 401", func(t *testing.T) {
		rec := httptest.NewRecorder()
		ctrl.DeleteSubscriptionPlan(rec, httptest.NewRequest(http.MethodDelete, "/subscription-plans/gold", nil))
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
	})

	t.Run("delete of a plan in use answers 409", func(t *testing.T) {
		req := planRemovalRequest(http.MethodDelete, "/subscription-plans/gold", "")
		req.SetPathValue("subscriptionPlanId", "gold")
		rec := httptest.NewRecorder()
		ctrl.DeleteSubscriptionPlan(rec, req)
		assert.Equal(t, http.StatusConflict, rec.Code)
		assert.Contains(t, rec.Body.String(), planCodeInUse)
	})
}
