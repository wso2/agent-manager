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

// Validates that an MCP proxy offers subscription plans: it refuses a plan that doesn't exist, offers an
// existing one, which counts the offer without locking the plan, and refuses to offer a deprecated plan, while
// a proxy that already offers it keeps it. The proxies front one core MCP server and are deployed to the default
// environment, so the stack needs its AI gateway.

package aihub

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework"
	"github.com/wso2/agent-manager/test/e2e/operations/gateway"
	mcpproxyop "github.com/wso2/agent-manager/test/e2e/operations/mcpproxy"
	planop "github.com/wso2/agent-manager/test/e2e/operations/subscriptionplan"
)

var _ = Describe("Subscription Plans offered by an MCP proxy", Label("ai-hub", "subscription-plans", "mcp-proxy"), Ordered, func() {
	var planID, serverID, proxyID, otherProxyID, envUUID, gatewayHandle string

	// The proxy over the server is named after it; any other proxy fronts the server's URL directly.
	proxySpec := func(id string, plans ...string) framework.MCPProxySpec {
		ctxPath := "/" + id
		spec := framework.MCPProxySpec{
			DisplayName: "E2E Plans Proxy " + id[len(id)-8:], Version: "v1.0", Context: &ctxPath,
			Gateways: []string{gatewayHandle}, SubscriptionPlans: plans,
		}
		if id == serverID {
			spec.McpServer = serverID
		} else {
			spec.Upstream = &framework.MCPServerUpstream{URL: framework.TestMCPServerURL}
		}
		return spec
	}
	proxyDocument := func(id string, plans ...string) framework.MCPProxyDocument {
		return framework.MCPProxyDocument{
			APIVersion: framework.MCPProxyAPIVersion, Kind: framework.MCPProxyKind,
			Metadata: framework.DocumentMetadata{Name: id}, Spec: proxySpec(id, plans...),
		}
	}

	BeforeAll(func() {
		skipWithoutAIHub()
		_, gatewayHandle, envUUID = gateway.WaitForActiveGatewayRef(Client, Cfg.DefaultOrg, Cfg.DefaultEnv, 3*time.Minute)
		Expect(envUUID).NotTo(BeEmpty(), "expected an environment UUID for %s", Cfg.DefaultEnv)
		suffix := uuid.New().String()[:8]
		planID = "e2e-test-offered-plan-" + suffix
		serverID = framework.E2EMCPServerPrefix + "plans-" + suffix
		proxyID = serverID
		otherProxyID = "e2e-test-plans-proxy-b-" + suffix
		mcpproxyop.CreateMCPServer(Default, Client, serverID, framework.MCPServerSpec{
			DisplayName: "E2E Plans Server " + suffix,
			Upstream:    framework.MCPServerUpstream{URL: framework.TestMCPServerURL},
		})
		planop.CreatePlan(Default, Client, framework.SubscriptionPlanRequest{ID: planID, DisplayName: "E2E Offered " + suffix})
	})

	AfterAll(func() {
		// The server's delete takes its proxy with it.
		if otherProxyID != "" {
			mcpproxyop.DeleteMCPProxyBestEffort(context.Background(), Client, otherProxyID)
		}
		mcpproxyop.DeleteMCPServerBestEffort(context.Background(), Client, serverID)
		if planID != "" {
			planop.DeprecatePlanBestEffort(Client, planID)
		}
	})

	It("should refuse to offer a plan that doesn't exist", func() {
		resp, err := Client.Post("/api/v1/mcp-proxies",
			proxyDocument(proxyID, "e2e-test-no-such-plan-"+uuid.New().String()[:8]))
		Expect(err).NotTo(HaveOccurred())
		defer resp.Body.Close()
		Expect(resp.StatusCode).To(Equal(http.StatusBadRequest))
	})

	It("should offer the plan", func() {
		proxy := mcpproxyop.CreateMCPProxy(Default, Client, proxyID, proxySpec(proxyID, planID))
		Expect(proxy.Spec.SubscriptionPlans).To(ConsistOf(planID))
		Expect(mcpproxyop.GetMCPProxy(Default, Client, proxyID).Spec.SubscriptionPlans).To(ConsistOf(planID))
	})

	It("should count the offer without locking the plan", func() {
		plan := planop.GetPlan(Default, Client, planID)
		Expect(plan.Usage).NotTo(BeNil())
		Expect(plan.Usage.MCPProxies).To(Equal(1))
		Expect(plan.Usage.InUse).To(BeFalse(), "only subscriptions lock a plan")
		renamed := planop.UpdatePlan(Default, Client, planID, framework.SubscriptionPlanRequest{DisplayName: "E2E Offered renamed"})
		Expect(renamed.DisplayName).To(Equal("E2E Offered renamed"))
	})

	It("should keep a deprecated plan where it is offered, and refuse to offer it again", func() {
		Expect(planop.DeprecatePlan(Default, Client, planID).Deprecated).To(BeTrue())
		Expect(mcpproxyop.GetMCPProxy(Default, Client, proxyID).Spec.SubscriptionPlans).To(ConsistOf(planID))

		resp, err := Client.Post("/api/v1/mcp-proxies", proxyDocument(otherProxyID, planID))
		Expect(err).NotTo(HaveOccurred())
		defer resp.Body.Close()
		Expect(resp.StatusCode).To(Equal(http.StatusBadRequest), "a deprecated plan can't be offered")
	})
})
