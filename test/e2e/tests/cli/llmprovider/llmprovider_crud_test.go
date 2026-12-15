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

// Validates the amctl CLI llm-provider lifecycle end to end: create, deploy, list
// and delete via the real binary, asserting JSON envelopes and exit codes. The
// providers take their upstream from the template and get no API key, so the suite
// is keyless; one is created in the core only, the other is deployed to the
// default environment's gateway, so the stack needs its AI gateway.

package clillmprovidertests

import (
	"time"

	"github.com/google/uuid"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework"
	cligateway "github.com/wso2/agent-manager/test/e2e/operations/cli/gateway"
	clillmprovider "github.com/wso2/agent-manager/test/e2e/operations/cli/llmprovider"
)

var _ = Describe("amctl llm-provider CRUD", Label("cli", "llm-provider"), Ordered, func() {
	const (
		displayName = "CLI E2E LLM Provider"
		template    = "openai"
	)
	var id, deployedID, gatewayName string

	BeforeAll(func() {
		suffix := uuid.New().String()[:8]
		id = framework.E2ELLMProviderPrefix + suffix
		deployedID = framework.E2ELLMProviderPrefix + "gw-" + suffix
		// Best-effort teardown if a leg fails mid-spec; the stale sweep is the backstop.
		DeferCleanup(func() {
			for _, p := range []string{id, deployedID} {
				_ = H.Run("llm-provider", "delete", p, "--org", H.Org(), "--yes", "--json")
			}
		})
		GinkgoWriter.Printf("CLI llm-provider: %s, %s\n", id, deployedID)
	})

	It("creates a provider in the core only", func() {
		p := clillmprovider.CreateLLMProvider(Default, H, H.Org(), id, displayName, template)
		Expect(p.Metadata.Name).To(Equal(id))
		Expect(p.Spec.DisplayName).To(Equal(displayName))
		Expect(p.Spec.Template).To(Equal(template))
		Expect(p.GatewayConfig).To(BeNil(), "without --gateways there is no second call")
	})

	It("creates a provider and deploys it to a gateway in two calls", func() {
		gatewayName = cligateway.WaitForActiveEgressGateway(H, H.Org(), framework.LoadConfig().DefaultEnv, 3*time.Minute)
		p := clillmprovider.CreateLLMProvider(Default, H, H.Org(), deployedID, displayName, template, gatewayName)
		Expect(p.Metadata.Name).To(Equal(deployedID))
		Expect(p.GatewayConfig).NotTo(BeNil(), "--gateways makes the gateway-config call")
		Expect(p.GatewayConfig.Gateways).To(ConsistOf(gatewayName))
	})

	It("undeploys the provider everywhere and deploys it again", func() {
		Expect(clillmprovider.DeployLLMProvider(Default, H, deployedID).Gateways).To(BeEmpty())
		Expect(clillmprovider.DeployLLMProvider(Default, H, deployedID, gatewayName).Gateways).To(ConsistOf(gatewayName))
	})

	It("lists the created providers", func() {
		list := clillmprovider.ListLLMProviders(Default, H, H.Org())
		Expect(list.Ids()).To(ContainElements(id, deployedID))
	})

	It("deletes the providers, the deployed one too", func() {
		for _, p := range []string{id, deployedID} {
			res := clillmprovider.DeleteLLMProvider(Default, H, H.Org(), p)
			Expect(res.Name).To(Equal(p))
			Expect(res.Deleted).To(BeTrue())
		}
	})

	It("reports the provider as gone after deletion", func() {
		Eventually(func(g Gomega) {
			list := clillmprovider.ListLLMProviders(g, H, H.Org())
			g.Expect(list.Ids()).NotTo(ContainElement(BeElementOf(id, deployedID)))
		}).WithTimeout(30 * time.Second).WithPolling(3 * time.Second).Should(Succeed())
	})
})
