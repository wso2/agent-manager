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

// Validates subscription plans, core resources served whichever modules are on: a plan is created with
// conditions, refused when duplicated or priced, found by search, updated (omitted fields kept) and deleted.

package subscriptionplan

import (
	"net/http"

	"github.com/google/uuid"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework"
	planop "github.com/wso2/agent-manager/test/e2e/operations/subscriptionplan"
)

var _ = Describe("Subscription Plans", Label("subscription-plans"), Ordered, func() {
	var planID string

	BeforeAll(func() {
		planID = "e2e-test-plan-" + uuid.New().String()[:8]
	})

	AfterAll(func() {
		if planID != "" {
			planop.RemovePlanBestEffort(Client, planID)
		}
	})

	It("should create a plan whose conditions are normalized", func() {
		description := "E2E plan"
		plan := planop.CreatePlan(Default, Client, framework.SubscriptionPlanRequest{
			ID: planID, DisplayName: "E2E Gold", Description: &description,
			Conditions: []framework.PlanCondition{
				{Type: "request-count", Params: framework.PlanConditionParams{
					Limits: []framework.PlanLimit{{Count: 1000, TimeUnit: "HOUR"}}}},
				{Type: "tool-call-count", Params: framework.PlanConditionParams{
					Limits: []framework.PlanLimit{{Count: 30, TimeAmount: 1, TimeUnit: "MINUTE"}}, OnExceed: "allow"}},
			},
		})
		Expect(plan.ID).To(Equal(planID))
		Expect(plan.Status).To(Equal("ACTIVE"), "a new plan is active by default")
		Expect(plan.Conditions).To(HaveLen(2))
		Expect(plan.Conditions[0].ID).To(Equal("requests"))
		Expect(plan.Conditions[0].Params.OnExceed).To(Equal("reject"), "onExceed defaults to reject")
		Expect(plan.Conditions[0].Params.Limits[0].TimeAmount).To(Equal(1), "timeAmount defaults to 1")
		Expect(plan.Conditions[1].ID).To(Equal("tool-calls"))
		Expect(plan.Conditions[1].Params.OnExceed).To(Equal("allow"))
	})

	It("should refuse a duplicate plan", func() {
		planop.CreatePlanExpectError(Default, Client,
			framework.SubscriptionPlanRequest{ID: planID, DisplayName: "Duplicate"},
			http.StatusConflict, "SUBSCRIPTION_PLAN_EXISTS")
	})

	It("should refuse a priced plan", func() {
		planop.CreatePlanExpectError(Default, Client,
			framework.SubscriptionPlanRequest{ID: planID + "-paid", DisplayName: "Paid",
				Pricing: map[string]any{"flatAmount": 10, "currency": "USD", "billingPeriod": "MONTH"}},
			http.StatusBadRequest, "VALIDATION_FAILED")
	})

	It("should find the plan by search", func() {
		list := planop.ListPlans(Default, Client, planID)
		Expect(list.List).To(HaveLen(1))
		Expect(list.List[0].ID).To(Equal(planID))
	})

	It("should update the plan, keeping omitted fields", func() {
		plan := planop.UpdatePlan(Default, Client, planID, framework.SubscriptionPlanRequest{
			DisplayName: "E2E Gold v2", Status: "INACTIVE"})
		Expect(plan.DisplayName).To(Equal("E2E Gold v2"))
		Expect(plan.Status).To(Equal("INACTIVE"))
		Expect(plan.Description).To(Equal("E2E plan"), "an omitted description is kept")
		Expect(plan.Conditions).To(HaveLen(2), "omitted conditions are kept")
		Expect(planop.GetPlan(Default, Client, planID).DisplayName).To(Equal("E2E Gold v2"))
	})

	It("should create the plan with the control plane as its origin", func() {
		Expect(planop.GetPlan(Default, Client, planID).Origin).To(Equal("ai-control-plane"))
	})

	It("should deprecate the plan, which stays read only", func() {
		plan := planop.DeprecatePlan(Default, Client, planID)
		Expect(plan.Deprecated).To(BeTrue())
		Expect(planop.GetPlan(Default, Client, planID).Deprecated).To(BeTrue(), "a deprecated plan is kept")

		resp, err := Client.Put(planop.PlansPath+"/"+planID, framework.SubscriptionPlanRequest{ID: planID, DisplayName: "E2E Gold v3"})
		Expect(err).NotTo(HaveOccurred())
		defer resp.Body.Close()
		Expect(resp.StatusCode).To(Equal(http.StatusConflict), "a deprecated plan can't change")
	})

	It("should delete a plan nothing uses, answering 204", func() {
		unused := framework.E2EProjectPrefix + "unused-plan-" + uuid.New().String()[:8]
		planop.CreatePlan(Default, Client, framework.SubscriptionPlanRequest{ID: unused, DisplayName: "E2E Unused"})
		planop.DeletePlan(Default, Client, unused)
		planop.GetPlanExpectStatus(Default, Client, unused, http.StatusNotFound)
	})
})
