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

// J4 (administration): an AI lead adds a custom provider template, builds a
// provider from it, deploys it to the gateway and takes it down again, and
// rotates its upstream key; amctl sees the same providers.

package llmprovider

import (
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework"
	clillmprovider "github.com/wso2/agent-manager/test/e2e/operations/cli/llmprovider"
	"github.com/wso2/agent-manager/test/e2e/operations/gateway"
	llmproviderop "github.com/wso2/agent-manager/test/e2e/operations/llmprovider"
)

var _ = Describe("LLM provider administration:", Label("llm-provider", "admin"), Ordered, func() {
	var suffix, templateID, providerName, providerID, gatewayID, gatewayHandle string
	tpl := func(f string, a ...any) string { return fmt.Sprintf("/api/v1/llm-provider-templates"+f, a...) }
	dep := func(f string, a ...any) string {
		return fmt.Sprintf("/api/v1/llm-providers/%s/deployments"+f, append([]any{providerID}, a...)...)
	}
	// gatewayDeployments are the provider's deployment ids on the gateway.
	gatewayDeployments := func(g Gomega) []string {
		var ids []string
		for _, d := range framework.CallJSON[[]framework.Obj](g, Client, http.MethodGet, dep(""), nil, http.StatusOK) {
			if framework.Str(d, "gatewayId") == gatewayID {
				ids = append(ids, framework.Str(d, "deploymentId"))
			}
		}
		return ids
	}

	BeforeAll(func() {
		suffix = uuid.NewString()[:8]
		templateID = "e2e-test-tpl-" + suffix
		providerName = framework.E2ELLMProviderPrefix + "adm-" + suffix
		gatewayID, gatewayHandle, _ = gateway.WaitForActiveGatewayRef(Client, Cfg.DefaultOrg, Cfg.DefaultEnv, 3*time.Minute)
		DeferCleanup(func() {
			framework.Send(Default, Client, http.MethodDelete, "/api/v1/llm-providers/"+providerName, nil)
			framework.Send(Default, Client, http.MethodDelete, tpl("/%s", templateID), nil)
		})
	})

	It("adds, reads and updates a custom provider template", func() {
		doc := func(spec framework.Obj) framework.Obj {
			return framework.Obj{
				"apiVersion": "ai-control-plane.choreolabs.com/v1", "kind": "LlmProviderTemplate",
				"metadata": framework.Obj{"name": templateID}, "spec": spec,
			}
		}
		framework.CallObj(Default, Client, http.MethodPost, tpl(""), doc(framework.Obj{
			"displayName": "E2E template " + suffix, "description": "custom",
			"metadata": framework.Obj{"endpointUrl": "https://llm.example.test/v1", "auth": framework.Obj{"type": "api-key", "header": "Authorization", "valuePrefix": "Bearer "}},
		}), http.StatusCreated)
		got := framework.CallObj(Default, Client, http.MethodGet, tpl("/%s", templateID), nil, http.StatusOK)
		Expect(framework.Str(got, "kind")).To(Equal("LlmProviderTemplate"))
		Expect(framework.Str(got, "spec", "displayName")).To(Equal("E2E template " + suffix))
		Expect(framework.Str(got, "spec", "metadata", "endpointUrl")).To(Equal("https://llm.example.test/v1"))

		framework.CallObj(Default, Client, http.MethodPut, tpl("/%s", templateID), doc(framework.Obj{
			"displayName": "E2E template " + suffix, "description": "renamed",
			"metadata": framework.Obj{"endpointUrl": "https://llm.example.test/v2"},
		}), http.StatusOK)
		got = framework.CallObj(Default, Client, http.MethodGet, tpl("/%s", templateID), nil, http.StatusOK)
		Expect(framework.Str(got, "spec", "description")).To(Equal("renamed"))
		list := llmproviderop.ListLLMProviderTemplates(Default, Client)
		ids := []string{}
		for _, t := range list.List {
			ids = append(ids, t.Metadata.Name)
		}
		Expect(ids).To(ContainElements(templateID, "openai"))

		// Built-in templates are read-only.
		status, _ := framework.Send(Default, Client, http.MethodDelete, tpl("/openai"), nil)
		Expect(status).To(BeNumerically(">=", 400))
		framework.CallError(Default, Client, http.MethodPost, tpl(""), doc(framework.Obj{"displayName": "dup"}), http.StatusConflict)
	})

	It("builds a core provider from the template, which amctl lists", func() {
		url, header, value := "https://llm.example.test/v2", "Authorization", "Bearer sk-e2e-placeholder"
		prov := llmproviderop.CreateLLMProvider(Default, Client, providerName, framework.LLMProviderSpec{
			DisplayName: providerName, Template: templateID,
			Upstream: framework.UpstreamConfig{Main: &framework.UpstreamEndpoint{
				URL: &url, Auth: &framework.UpstreamAuth{Type: "api-key", Header: &header, Value: &value},
			}},
		})
		providerID = prov.Metadata.UID
		// A template can't be deleted while a provider is built from it.
		Expect(string(framework.Call(Default, Client, http.MethodDelete, tpl("/%s", templateID), nil, http.StatusConflict))).
			To(ContainSubstring(providerName))
		Expect(clillmprovider.ListLLMProviders(Default, H, H.Org()).Ids()).To(ContainElement(providerName))
		list := framework.CallObj(Default, Client, http.MethodGet, "/api/v1/llm-providers", nil, http.StatusOK)
		Expect(list["count"]).To(BeNumerically(">=", 1))
		policies := framework.CallObj(Default, Client, http.MethodGet, "/api/v1/llm-providers/policies", nil, http.StatusOK)
		Expect(framework.Field(framework.Items(policies, "list"), "name")).To(ContainElement("content-length-guardrail"))
	})

	It("rotates the provider's upstream key without exposing it", func() {
		doc := llmproviderop.GetLLMProvider(Default, Client, providerName)
		rotated := "Bearer sk-e2e-rotated-" + suffix
		doc.Spec.Upstream.Main.Auth.Value = &rotated
		framework.Call(Default, Client, http.MethodPut, "/api/v1/llm-providers/"+providerName, doc, http.StatusOK)
		raw := framework.Call(Default, Client, http.MethodGet, "/api/v1/llm-providers/"+providerName, nil, http.StatusOK)
		Expect(string(raw)).NotTo(ContainSubstring("sk-e2e-rotated-"), "the upstream key must not be returned")
	})

	It("deploys the provider through its gateway config, keeping the settings a placement change leaves out", func() {
		cfg := llmproviderop.DeployLLMProvider(Default, Client, providerName, gatewayHandle)
		Expect(cfg.Gateways).To(ConsistOf(gatewayHandle))
		Expect(cfg.Warnings).To(BeEmpty())
		Expect(gatewayDeployments(Default)).NotTo(BeEmpty(), "the provider wasn't deployed to the gateway")

		got := llmproviderop.GetGatewayConfig(Default, Client, providerName)
		Expect(got.Context).To(Equal("/" + providerName))
		Expect(got.Gateways).To(ConsistOf(gatewayHandle))
		Expect(got.Security).NotTo(BeNil())
		Expect(got.Security.APIKey).NotTo(BeNil())
		Expect(got.Security.APIKey.Key).To(Equal("API-Key"))

		// A PUT without gateways keeps the placement.
		got.Gateways = nil
		kept := llmproviderop.PutGatewayConfig(Default, Client, providerName, got)
		Expect(kept.Gateways).To(ConsistOf(gatewayHandle))
	})

	It("redeploys the provider where it is placed when its upstream changes", func() {
		before := gatewayDeployments(Default)
		doc := llmproviderop.GetLLMProvider(Default, Client, providerName)
		moved := "https://llm.example.test/v3"
		doc.Spec.Upstream.Main.URL = &moved
		framework.Call(Default, Client, http.MethodPut, "/api/v1/llm-providers/"+providerName, doc, http.StatusOK)
		Eventually(func(g Gomega) {
			g.Expect(len(gatewayDeployments(g))).To(BeNumerically(">", len(before)), "no new deployment after the upstream change")
		}).WithTimeout(time.Minute).WithPolling(2 * time.Second).Should(Succeed())
	})

	It("undeploys the provider with an empty placement and restores it", func() {
		deps := gatewayDeployments(Default)
		Expect(deps).NotTo(BeEmpty(), "the provider has no deployment on the gateway to restore")
		depID := deps[0]
		Expect(llmproviderop.PlaceLLMProvider(Default, Client, providerName, []string{}).Gateways).To(BeEmpty())
		framework.Call(Default, Client, http.MethodPost, dep("/restore?deploymentId=%s&gatewayId=%s", depID, gatewayID), nil, http.StatusOK)
		Expect(gatewayDeployments(Default)).To(ContainElement(depID))
		llmproviderop.PlaceLLMProvider(Default, Client, providerName, []string{})
	})

	It("deletes the provider and then the template", func() {
		clillmprovider.DeleteLLMProvider(Default, H, H.Org(), providerName)
		framework.CallError(Default, Client, http.MethodGet, "/api/v1/llm-providers/"+providerName, nil, http.StatusNotFound)
		Eventually(func(g Gomega) {
			framework.Call(g, Client, http.MethodDelete, tpl("/%s", templateID), nil, http.StatusNoContent)
		}).WithTimeout(30 * time.Second).WithPolling(2 * time.Second).Should(Succeed())
		framework.CallError(Default, Client, http.MethodGet, tpl("/%s", templateID), nil, http.StatusNotFound)
	})
})
