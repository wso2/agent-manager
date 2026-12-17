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

// Package subscriptionplan provides E2E operation helpers for the core's subscription plans API.
package subscriptionplan

import (
	"fmt"
	"net/http"
	"net/url"

	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework"
)

// PlansPath is the plans API; the organization comes from the caller's token.
const PlansPath = "/api/v1/subscription-plans"

// CreatePlan creates a subscription plan and expects 201.
func CreatePlan(g Gomega, client *framework.AMPClient, req framework.SubscriptionPlanRequest) framework.SubscriptionPlanResponse {
	resp, err := client.Post(PlansPath, req)
	g.Expect(err).NotTo(HaveOccurred(), "create subscription plan request failed")
	defer resp.Body.Close()
	return framework.ExpectStatusAndDecode[framework.SubscriptionPlanResponse](g, resp, http.StatusCreated)
}

// CreatePlanExpectError creates a plan that must be refused with the status and error code.
func CreatePlanExpectError(g Gomega, client *framework.AMPClient, req framework.SubscriptionPlanRequest, status int, code string) {
	resp, err := client.Post(PlansPath, req)
	g.Expect(err).NotTo(HaveOccurred(), "create subscription plan request failed")
	defer resp.Body.Close()
	body := framework.ExpectStatusAndDecode[framework.APIErrorResponse](g, resp, status)
	g.Expect(body.Code).To(Equal(code))
}

// GetPlan reads a subscription plan and expects 200.
func GetPlan(g Gomega, client *framework.AMPClient, id string) framework.SubscriptionPlanResponse {
	resp, err := client.Get(PlansPath + "/" + url.PathEscape(id))
	g.Expect(err).NotTo(HaveOccurred(), "get subscription plan request failed")
	defer resp.Body.Close()
	return framework.ExpectStatusAndDecode[framework.SubscriptionPlanResponse](g, resp, http.StatusOK)
}

// GetPlanExpectStatus reads a subscription plan and asserts only the status.
func GetPlanExpectStatus(g Gomega, client *framework.AMPClient, id string, status int) {
	resp, err := client.Get(PlansPath + "/" + url.PathEscape(id))
	g.Expect(err).NotTo(HaveOccurred(), "get subscription plan request failed")
	defer resp.Body.Close()
	framework.ExpectStatus(g, resp, status)
}

// ListPlans lists subscription plans matching query (name or description).
func ListPlans(g Gomega, client *framework.AMPClient, query string) framework.SubscriptionPlanListResponse {
	resp, err := client.Get(fmt.Sprintf("%s?limit=100&query=%s", PlansPath, url.QueryEscape(query)))
	g.Expect(err).NotTo(HaveOccurred(), "list subscription plans request failed")
	defer resp.Body.Close()
	return framework.ExpectStatusAndDecode[framework.SubscriptionPlanListResponse](g, resp, http.StatusOK)
}

// UpdatePlan updates a subscription plan and expects 200. The document's metadata.name is the plan's id.
func UpdatePlan(g Gomega, client *framework.AMPClient, id string, req framework.SubscriptionPlanRequest) framework.SubscriptionPlanResponse {
	req.ID = id
	resp, err := client.Put(PlansPath+"/"+url.PathEscape(id), req)
	g.Expect(err).NotTo(HaveOccurred(), "update subscription plan request failed")
	defer resp.Body.Close()
	return framework.ExpectStatusAndDecode[framework.SubscriptionPlanResponse](g, resp, http.StatusOK)
}

// DeprecatePlan deprecates a subscription plan (POST /subscription-plans/deprecate) and returns it.
func DeprecatePlan(g Gomega, client *framework.AMPClient, id string) framework.SubscriptionPlanResponse {
	resp, err := client.Post(PlansPath+"/deprecate", map[string]string{"id": id})
	g.Expect(err).NotTo(HaveOccurred(), "deprecate subscription plan request failed")
	defer resp.Body.Close()
	return framework.ExpectStatusAndDecode[framework.SubscriptionPlanResponse](g, resp, http.StatusOK)
}

// DeletePlan deletes a subscription plan nothing uses and expects 204.
func DeletePlan(g Gomega, client *framework.AMPClient, id string) {
	resp, err := client.Delete(PlansPath + "/" + url.PathEscape(id))
	g.Expect(err).NotTo(HaveOccurred(), "delete subscription plan request failed")
	defer resp.Body.Close()
	framework.ExpectStatus(g, resp, http.StatusNoContent)
}

// DeprecatePlanBestEffort removes a plan in cleanup, whatever state an earlier failure left it in: it deletes the
// plan, and deprecates it when something still uses it.
func DeprecatePlanBestEffort(client *framework.AMPClient, id string) {
	resp, err := client.Delete(PlansPath + "/" + url.PathEscape(id))
	if err != nil {
		return
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusConflict {
		if resp, err := client.Post(PlansPath+"/deprecate", map[string]string{"id": id}); err == nil {
			resp.Body.Close()
		}
	}
}
