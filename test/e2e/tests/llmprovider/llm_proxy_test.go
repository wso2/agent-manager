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

// J12: a project gets LLM proxies over an org's provider. A developer creates
// one, deploys it, issues keys for it, and an agent consumes the provider
// through its own proxy; the provider can't be deleted while it has consumers.

package llmprovider

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework"
	agentops "github.com/wso2/agent-manager/test/e2e/operations/agent"
	cliagent "github.com/wso2/agent-manager/test/e2e/operations/cli/agent"
	"github.com/wso2/agent-manager/test/e2e/operations/configuration"
	"github.com/wso2/agent-manager/test/e2e/operations/gateway"
	llmproviderop "github.com/wso2/agent-manager/test/e2e/operations/llmprovider"
	"github.com/wso2/agent-manager/test/e2e/operations/llmproxy"
)

var _ = Describe("Project LLM proxies:", Label("llm-provider", "llm-proxy"), Ordered, func() {
	var suffix, providerName, providerID, proxyID, agentName, configID, configName, gatewayID, gatewayHandle string
	proj := framework.E2ESharedProjectName
	px := func(f string, a ...any) string { return llmproxy.URL(proj, fmt.Sprintf(f, a...)) }
	mc := func(f string, a ...any) string {
		return framework.GWAgent(proj, agentName, "/model-configs"+f, a...)
	}

	BeforeAll(func() {
		suffix = uuid.NewString()[:8]
		providerName = framework.E2ELLMProviderPrefix + "px-" + suffix
		agentName = framework.E2EAgentPrefix + suffix
		configName = "e2e-test-px-config-" + suffix
		gatewayID, gatewayHandle, _ = gateway.WaitForActiveGatewayRef(Client, Cfg.DefaultOrg, Cfg.DefaultEnv, 3*time.Minute)
		DeferCleanup(func() {
			if configID != "" {
				framework.Send(Default, Client, http.MethodDelete, mc("/%s", configID), nil)
			}
			agentops.DeleteAgentBestEffort(Client, Cfg.DefaultOrg, proj, agentName)
			if proxyID != "" {
				framework.Send(Default, Client, http.MethodDelete, px("/%s", proxyID), nil)
			}
			framework.Send(Default, Client, http.MethodDelete, "/api/v1/llm-providers/"+providerName, nil)
		})
	})

	It("creates a provider for the project's proxies", func() {
		url, header, value := "https://api.openai.com/v1", "Authorization", "Bearer sk-e2e-placeholder"
		prov := llmproviderop.CreateAndDeployLLMProvider(Default, Client, providerName, framework.LLMProviderSpec{
			DisplayName: providerName, Template: "openai",
			Upstream: framework.UpstreamConfig{Main: &framework.UpstreamEndpoint{
				URL: &url, Auth: &framework.UpstreamAuth{Type: "api-key", Header: &header, Value: &value},
			}},
		}, gatewayHandle)
		providerID = prov.Metadata.UID
	})

	// Gateway artifact handles are unique per kind, so a provider and a proxy can share one. The gateway must
	// serve both: neither deployment may replace the other there.
	It("serves a provider and a proxy that share a handle on the same gateway", func() {
		twin := framework.NewLLMProxyDocument(proj, providerName, providerName, gatewayHandle)
		twin.Spec.Context = "/" + providerName + "-twin"
		llmproxy.CreateLLMProxy(Default, Client, twin)
		DeferCleanup(func() { framework.Send(Default, Client, http.MethodDelete, px("/%s", providerName), nil) })

		deployed := func(g Gomega, path string) {
			var statuses []string
			for _, d := range framework.CallJSON[[]framework.Obj](g, Client, http.MethodGet, path, nil, http.StatusOK) {
				if framework.Str(d, "gatewayId") == gatewayID {
					statuses = append(statuses, framework.Str(d, "status"))
				}
			}
			g.Expect(statuses).To(ContainElement("DEPLOYED"), "%s: not deployed on the gateway", path)
		}
		Eventually(func(g Gomega) {
			deployed(g, "/api/v1/llm-providers/"+providerID+"/deployments")
			deployed(g, px("/%s/deployments", providerName))
		}).WithTimeout(2 * time.Minute).WithPolling(5 * time.Second).Should(Succeed())

		// Each answers on its own context: a route the gateway lost would be a 404.
		base := gateway.BaseURL(Default, Client, gatewayHandle)
		for _, ctx := range []string{"/" + providerName, twin.Spec.Context} {
			Eventually(func(g Gomega) int { return invokeStatus(g, base+ctx+"/chat/completions") }).
				WithTimeout(2*time.Minute).WithPolling(5*time.Second).ShouldNot(Equal(http.StatusNotFound), "nothing serves %s", ctx)
		}

		llmproxy.DeleteLLMProxy(Default, Client, proj, providerName)
	})

	It("creates, reads, lists and updates a project proxy over the provider", func() {
		name := "e2e-test-proxy-" + suffix
		p := llmproxy.CreateLLMProxy(Default, Client, framework.NewLLMProxyDocument(proj, name, providerName))
		// Proxies are addressed by their name.
		proxyID = name
		Expect(p.Metadata.UID).NotTo(BeEmpty())
		Expect(p.Spec.Provider).To(Equal(providerName))

		got := llmproxy.GetLLMProxy(Default, Client, proj, proxyID)
		Expect(got.Metadata.Name).To(Equal(name))
		list := framework.CallJSON[framework.LLMProxyListResponse](Default, Client, http.MethodGet, px(""), nil, http.StatusOK)
		names := []string{}
		for _, l := range list.List {
			names = append(names, l.Metadata.Name)
		}
		Expect(names).To(ContainElement(name))

		desc := "updated"
		doc := framework.NewLLMProxyDocument(proj, name, providerName)
		doc.Spec.Description = &desc
		updated := llmproxy.UpdateLLMProxy(Default, Client, doc)
		Expect(*updated.Spec.Description).To(Equal("updated"))

		other := name + "-x"
		e := framework.CallError(Default, Client, http.MethodPost, framework.AIGW("/llm-proxies"),
			framework.NewLLMProxyDocument(proj, other, framework.E2ELLMProviderPrefix+"absent"), http.StatusBadRequest)
		Expect(e.Message).To(ContainSubstring("provider not found"))
		noVersion := framework.NewLLMProxyDocument(proj, other, providerName)
		noVersion.Spec.Version = ""
		framework.CallError(Default, Client, http.MethodPost, framework.AIGW("/llm-proxies"), noVersion, http.StatusBadRequest)
	})

	It("places the proxy on the gateway through spec.gateways, undeploys and restores it", func() {
		name := proxyID
		placed := llmproxy.UpdateLLMProxy(Default, Client, framework.NewLLMProxyDocument(proj, name, providerName, gatewayHandle))
		Expect(placed.Spec.Gateways).To(ConsistOf(gatewayHandle))

		deps := framework.CallJSON[[]framework.Obj](Default, Client, http.MethodGet, px("/%s/deployments", proxyID), nil, http.StatusOK)
		Expect(deps).NotTo(BeEmpty())
		depID := framework.Str(deps[0], "deploymentId")
		Expect(depID).NotTo(BeEmpty())

		// An empty list undeploys everywhere.
		body := framework.Obj{
			"apiVersion": framework.LLMProviderAPIVersion, "kind": framework.LLMProxyKind,
			"metadata": framework.Obj{"name": name, "annotations": framework.Obj{framework.AnnotationProjectID: proj}},
			"spec":     framework.Obj{"provider": providerName, "version": "v1.0", "context": "/" + name, "gateways": []string{}},
		}
		framework.Call(Default, Client, http.MethodPut, px("/%s", proxyID), body, http.StatusOK)
		Eventually(func(g Gomega) {
			after := framework.CallJSON[[]framework.Obj](g, Client, http.MethodGet, px("/%s/deployments", proxyID), nil, http.StatusOK)
			g.Expect(framework.Field(after, "status")).To(ContainElement("UNDEPLOYED"))
		}).WithTimeout(time.Minute).WithPolling(2 * time.Second).Should(Succeed())

		framework.Call(Default, Client, http.MethodPost,
			px("/%s/deployments/restore", proxyID)+"&deploymentId="+depID+"&gatewayId="+gatewayID, nil, http.StatusOK)
	})

	It("issues, rotates and revokes keys for the proxy", func() {
		key := framework.CallObj(Default, Client, http.MethodPost, px("/%s/api-keys", proxyID),
			framework.Obj{"name": "e2e-px-key", "displayName": "e2e-px-key"}, http.StatusCreated)
		first := framework.Str(key, "apiKey")
		Expect(first).NotTo(BeEmpty())
		keys := framework.CallObj(Default, Client, http.MethodGet, px("/%s/api-keys", proxyID), nil, http.StatusOK)
		Expect(framework.Field(framework.Items(keys, "keys"), "name")).To(ContainElement("e2e-px-key"))
		Expect(string(framework.Call(Default, Client, http.MethodGet, px("/%s/api-keys", proxyID), nil, http.StatusOK))).NotTo(ContainSubstring(first))

		rotated := framework.CallObj(Default, Client, http.MethodPut, px("/%s/api-keys/e2e-px-key", proxyID), framework.Obj{}, http.StatusOK)
		Expect(framework.Str(rotated, "apiKey")).NotTo(Equal(first))
		framework.Call(Default, Client, http.MethodDelete, px("/%s/api-keys/e2e-px-key", proxyID), nil, http.StatusNoContent)
		keys = framework.CallObj(Default, Client, http.MethodGet, px("/%s/api-keys", proxyID), nil, http.StatusOK)
		Expect(framework.Field(framework.Items(keys, "keys"), "name")).NotTo(ContainElement("e2e-px-key"))

		// Rotating a revoked key does not bring it back.
		framework.CallError(Default, Client, http.MethodPut, px("/%s/api-keys/e2e-px-key", proxyID), framework.Obj{}, http.StatusNotFound)
		keys = framework.CallObj(Default, Client, http.MethodGet, px("/%s/api-keys", proxyID), nil, http.StatusOK)
		Expect(framework.Field(framework.Items(keys, "keys"), "name")).NotTo(ContainElement("e2e-px-key"))
	})

	It("lets an agent consume the provider through its own proxy, as amctl shows", func() {
		agentops.CreateAgent(Default, Client, &agentops.CreateAgentParams{
			OrgName: Cfg.DefaultOrg, ProjectName: proj, Request: framework.NewExternalAgentRequest(agentName, "llm proxy consumer"),
		})
		cfg := configuration.CreateAgentModelConfig(Default, Client, proj, agentName, framework.NewModelConfigDocument(proj, agentName, configName, providerName))
		configID = cfg.Metadata.UID
		Expect(cfg.Status).NotTo(BeNil())
		agentProxy := cfg.Status.ProxyUuid
		Expect(agentProxy).NotTo(BeEmpty())

		consumers := framework.CallObj(Default, Client, http.MethodGet, "/api/v1/llm-providers/"+providerID+"/consumers", nil, http.StatusOK)
		Expect(consumers["total"]).To(BeNumerically(">=", 1))
		Expect(cliagent.ListAgentLLM(Default, H, H.Org(), proj, agentName).Names()).To(ContainElement(configName))

		got := configuration.GetAgentModelConfig(Default, Client, proj, agentName, configID)
		Expect(got.Metadata.Name).To(Equal(configName))
		list := configuration.ListAgentModelConfigs(Default, Client, proj, agentName)
		Expect(list.List).NotTo(BeEmpty())

		k := framework.CallObj(Default, Client, http.MethodPost, mc("/%s/api-keys", configID), framework.Obj{"name": "e2e-mc-key", "displayName": "e2e-mc-key"}, http.StatusCreated)
		Expect(framework.Str(k, "apiKey")).NotTo(BeEmpty())
		Expect(framework.Field(framework.Items(framework.CallObj(Default, Client, http.MethodGet, mc("/%s/api-keys", configID), nil, http.StatusOK), "keys"), "name")).To(ContainElement("e2e-mc-key"))
		framework.Call(Default, Client, http.MethodPut, mc("/%s/api-keys/e2e-mc-key", configID), framework.Obj{}, http.StatusOK)
		framework.Call(Default, Client, http.MethodDelete, mc("/%s/api-keys/e2e-mc-key", configID), nil, http.StatusNoContent)

		// The agent reaches the provider through its own proxy's gateway URL.
		Expect(cfg.Status.URL).To(HavePrefix("http"))
	})

	It("refuses to delete the provider while proxies front it, naming them, and keeps it", func() {
		refused := framework.Call(Default, Client, http.MethodDelete, "/api/v1/llm-providers/"+providerName, nil, http.StatusConflict)
		Expect(string(refused)).To(ContainSubstring(proxyID))
		Expect(llmproviderop.GetLLMProvider(Default, Client, providerName).Metadata.UID).To(Equal(providerID))
	})

	It("deletes the provider once its consumers are gone", func() {
		configuration.DeleteAgentModelConfig(Default, Client, proj, agentName, configID)
		Expect(cliagent.ListAgentLLM(Default, H, H.Org(), proj, agentName).Names()).NotTo(ContainElement(configName))
		configID = ""
		llmproxy.DeleteLLMProxy(Default, Client, proj, proxyID)
		framework.CallError(Default, Client, http.MethodGet, px("/%s", proxyID), nil, http.StatusNotFound)
		proxyID = ""
		Eventually(func(g Gomega) {
			framework.Call(g, Client, http.MethodDelete, "/api/v1/llm-providers/"+providerName, nil, http.StatusNoContent)
		}).WithTimeout(time.Minute).WithPolling(2 * time.Second).Should(Succeed())
	})
})

// invokeStatus is the status a keyless chat completion at url gets.
func invokeStatus(g Gomega, url string) int {
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(fmt.Sprintf(`{"model":%q,"messages":[]}`, Cfg.OpenAIModel)))
	g.Expect(err).NotTo(HaveOccurred())
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	g.Expect(err).NotTo(HaveOccurred())
	defer resp.Body.Close()
	return resp.StatusCode
}
