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

// Validates the MCP proxy lifecycle: discovering a live upstream MCP server and
// registering it as a core MCP server, creating a proxy that fronts it (with a
// single endpoint deployed to the default environment's AI gateway), reading it
// back by handle, listing, deleting it, and then deleting the server.

package mcpproxy

import (
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/wso2/agent-manager/test/e2e/framework"
	"github.com/wso2/agent-manager/test/e2e/operations/gateway"
	mcpproxyop "github.com/wso2/agent-manager/test/e2e/operations/mcpproxy"
)

var _ = Describe("MCP Proxy Lifecycle", Label("mcp-proxy"), Ordered, func() {
	var (
		suffix        string
		proxyID       string
		urlProxyID    string
		serverID      string
		gatewayUUID   string
		gatewayHandle string
		envUUID       string
	)

	BeforeAll(func() {
		suffix = uuid.New().String()[:8]
		serverID = framework.E2EMCPServerPrefix + suffix
		// A proxy over a server is named after it, and goes with it.
		proxyID = serverID
		urlProxyID = framework.E2EMCPProxyPrefix + "url-" + suffix
		DeferCleanup(func(ctx SpecContext) {
			mcpproxyop.DeleteMCPServerBestEffort(ctx, Client, serverID)
			mcpproxyop.DeleteMCPProxyBestEffort(ctx, Client, urlProxyID)
		})
	})

	It("should have a running AI gateway", func() {
		gatewayUUID, gatewayHandle, envUUID = gateway.WaitForActiveGatewayRef(Client, Cfg.DefaultOrg, Cfg.DefaultEnv, 3*time.Minute)
		Expect(gatewayUUID).NotTo(BeEmpty())
		Expect(envUUID).NotTo(BeEmpty(), "expected an environment UUID for %s", Cfg.DefaultEnv)
	})

	It("should discover the upstream MCP server and register it", func() {
		info := mcpproxyop.FetchServerInfo(Default, Client,
			framework.MCPServerInfoFetchRequest{
				URL: framework.TestMCPServerURL,
			})
		Expect(len(info.Tools)).To(BeNumerically(">", 0), "expected the everything server to report tools")
		GinkgoWriter.Printf("Discovered MCP server: %d tools, %d prompts, %d resources\n",
			len(info.Tools), len(info.Prompts), len(info.Resources))

		server := mcpproxyop.CreateTestMCPServer(Default, Client, serverID)
		Expect(server.Kind).To(Equal(framework.MCPServerKind))
		Expect(server.Spec.Upstream.URL).To(Equal(framework.TestMCPServerURL))
		Expect(server.Spec.Tools).To(HaveLen(len(info.Tools)))
		Expect(mcpproxyop.GetMCPServer(Default, Client, serverID).Metadata.Name).To(Equal(serverID))
	})

	It("should refuse a proxy over a server that doesn't exist", func() {
		absent := framework.E2EMCPServerPrefix + "absent-" + suffix
		ctx := "/" + absent
		framework.CallError(Default, Client, http.MethodPost, "/api/v1/mcp-proxies", framework.MCPProxyDocument{
			APIVersion: framework.MCPProxyAPIVersion, Kind: framework.MCPProxyKind,
			Metadata: framework.DocumentMetadata{Name: absent},
			Spec: framework.MCPProxySpec{
				DisplayName: "E2E MCP Proxy " + suffix, Version: "v1.0", Context: &ctx,
				McpServer: absent, Gateways: []string{gatewayHandle},
			},
		}, http.StatusBadRequest)
	})

	It("should refuse a proxy over a server that is not named after it", func() {
		other := framework.E2EMCPProxyPrefix + "renamed-" + suffix
		ctx := "/" + other
		framework.CallError(Default, Client, http.MethodPost, "/api/v1/mcp-proxies", framework.MCPProxyDocument{
			APIVersion: framework.MCPProxyAPIVersion, Kind: framework.MCPProxyKind,
			Metadata: framework.DocumentMetadata{Name: other},
			Spec: framework.MCPProxySpec{
				DisplayName: "E2E MCP Proxy " + suffix, Version: "v1.0", Context: &ctx,
				McpServer: serverID, Gateways: []string{gatewayHandle},
			},
		}, http.StatusBadRequest)
	})

	It("should create an MCP proxy over the server, deployed to the gateway", func() {
		ctx := "/" + proxyID

		proxy := mcpproxyop.CreateMCPProxy(Default, Client, proxyID,
			framework.MCPProxySpec{
				DisplayName: "E2E MCP Proxy " + suffix,
				Version:     "v1.0",
				Context:     &ctx,
				McpServer:   serverID,
				// Deployed to DefaultEnv's gateway, named by handle.
				Security: &framework.SecurityConfig{
					Enabled: true,
					APIKey: &framework.SecurityAPIKey{
						Enabled: true,
						Key:     "X-API-Key",
						In:      "header",
					},
				},
				Gateways: []string{gatewayHandle},
			})
		Expect(proxy.Metadata.Name).To(Equal(proxyID))
		GinkgoWriter.Printf("Created MCP proxy %s (env %s deployed to gateway %s)\n", proxy.Metadata.Name, envUUID, gatewayUUID)
	})

	It("should get the MCP proxy by handle", func() {
		proxy := mcpproxyop.GetMCPProxy(Default, Client, proxyID)
		Expect(proxy.Metadata.Name).To(Equal(proxyID))
		Expect(proxy.Spec.DisplayName).To(Equal("E2E MCP Proxy " + suffix))
		Expect(proxy.Spec.McpServer).To(Equal(serverID), "expected the proxy to front its server")
		Expect(proxy.Spec.Upstream).To(BeNil(), "a proxy over a server takes the server's upstream")
		Expect(proxy.Spec.Security).NotTo(BeNil())
		Expect(proxy.Spec.Gateways).To(ContainElement(gatewayHandle), "expected the proxy deployed to %s, by handle", gatewayHandle)
		Expect(proxy.Status).NotTo(BeNil(), "expected the placement in status")
		placed := make([]string, 0, len(proxy.Status.Gateways))
		for _, g := range proxy.Status.Gateways {
			placed = append(placed, g.GatewayID)
		}
		Expect(placed).To(ContainElement(gatewayUUID), "expected status to place the proxy on %s", gatewayUUID)
	})

	It("should list the MCP proxy", func() {
		list := mcpproxyop.ListMCPProxies(Default, Client)
		found := false
		for _, p := range list.List {
			if p.Metadata.Name == proxyID {
				found = true
				break
			}
		}
		Expect(found).To(BeTrue(), "expected created proxy %s in the list", proxyID)
	})

	It("should update the MCP proxy's description", func() {
		// The spec replaces the stored one, so the update carries the spec just read back.
		proxy := mcpproxyop.GetMCPProxy(Default, Client, proxyID)
		desc := "updated by e2e"
		proxy.Spec.Description = &desc
		mcpproxyop.UpdateMCPProxy(Default, Client, proxyID, proxy.Spec)
		got := mcpproxyop.GetMCPProxy(Default, Client, proxyID)
		Expect(got.Spec.Description).NotTo(BeNil())
		Expect(*got.Spec.Description).To(Equal(desc))
	})

	It("should manage the proxy's tool scopes", func() {
		scopes := fmt.Sprintf("/api/v1/mcp-proxies/%s/scopes", proxyID)
		// A scope is named by metadata.name: the action. Renaming one means delete + create.
		scopeDoc := func(action, description string, tools []string) framework.MCPProxyScopeDocument {
			return framework.MCPProxyScopeDocument{
				APIVersion: framework.MCPProxyAPIVersion,
				Kind:       framework.MCPProxyScopeKind,
				Metadata:   framework.DocumentMetadata{Name: action},
				Spec:       framework.MCPProxyScopeSpec{Description: &description, Tools: tools},
			}
		}
		actions := func(list framework.MCPProxyScopeListResponse) []string {
			out := make([]string, 0, len(list.List))
			for _, sc := range list.List {
				out = append(out, sc.Metadata.Name)
			}
			return out
		}
		listScopes := func() framework.MCPProxyScopeListResponse {
			return framework.CallJSON[framework.MCPProxyScopeListResponse](Default, Client, http.MethodGet, scopes, nil, http.StatusOK)
		}

		framework.Call(Default, Client, http.MethodPost, scopes, scopeDoc("e2e-read", "read", []string{"echo"}), http.StatusCreated)
		Expect(actions(listScopes())).To(ContainElement("e2e-read"))

		framework.Call(Default, Client, http.MethodPut, scopes+"/e2e-read", scopeDoc("e2e-read", "renamed", []string{"echo", "add"}), http.StatusOK)
		// Read the list once: asserting presence on a second call would leave the loop below
		// free to pass over a list that never contained the scope.
		updated := listScopes()
		Expect(actions(updated)).To(ContainElement("e2e-read"))
		for _, sc := range updated.List {
			if sc.Metadata.Name == "e2e-read" {
				Expect(sc.Spec.Tools).To(ConsistOf("echo", "add"))
			}
		}

		// The scope is offered to agent identity roles in the proxy's environments.
		agentScopes := framework.CallObj(Default, Client, http.MethodGet, framework.AIGW("/agent-identities/scopes"), nil, http.StatusOK)
		Expect(agentScopes).To(HaveKey("scopes"))

		framework.Call(Default, Client, http.MethodDelete, scopes+"/e2e-read", nil, http.StatusNoContent)
		Expect(actions(listScopes())).NotTo(ContainElement("e2e-read"))
		framework.CallError(Default, Client, http.MethodDelete, scopes+"/e2e-read", nil, http.StatusNotFound)
	})

	It("should list the policies an MCP proxy can use", func() {
		policies := framework.CallObj(Default, Client, http.MethodGet, "/api/v1/mcp-proxies/policies", nil, http.StatusOK)
		Expect(policies["count"]).To(BeNumerically(">", 0))
	})

	It("should create an MCP proxy over a URL, taking its tools from the URL", func() {
		ctx := "/" + urlProxyID
		proxy := mcpproxyop.CreateMCPProxy(Default, Client, urlProxyID, framework.MCPProxySpec{
			DisplayName: "E2E MCP URL Proxy " + suffix,
			Version:     "v1.0",
			Context:     &ctx,
			Upstream:    &framework.MCPServerUpstream{URL: framework.TestMCPServerURL},
			Gateways:    []string{gatewayHandle},
		})
		Expect(proxy.Metadata.Name).To(Equal(urlProxyID))
		got := mcpproxyop.GetMCPProxy(Default, Client, urlProxyID)
		Expect(got.Spec.McpServer).To(BeEmpty())
		Expect(got.Spec.Upstream).NotTo(BeNil())
		Expect(got.Spec.Upstream.URL).To(Equal(framework.TestMCPServerURL))
		Expect(got.Spec.Tools).NotTo(BeEmpty(), "expected the tools fetched from the URL")
	})

	It("should delete the URL proxy and then return 404", func() {
		mcpproxyop.DeleteMCPProxy(Default, Client, urlProxyID)
		mcpproxyop.GetMCPProxyExpectStatus(Default, Client, urlProxyID, http.StatusNotFound)
	})

	It("should refuse to delete the server's proxy on its own", func() {
		refused := framework.Call(Default, Client, http.MethodDelete, "/api/v1/mcp-proxies/"+proxyID, nil, http.StatusConflict)
		Expect(string(refused)).To(ContainSubstring("MCP_SERVER_OWNED"))
		Expect(mcpproxyop.GetMCPProxy(Default, Client, proxyID).Metadata.Name).To(Equal(proxyID))
	})

	It("should delete the server, and its proxy with it", func() {
		mcpproxyop.DeleteMCPServer(Default, Client, serverID)
		framework.CallError(Default, Client, http.MethodGet, "/api/v1/mcp-servers/"+serverID, nil, http.StatusNotFound)
		// The proxy is deleted by the server's deleted event, after the server's delete returns.
		Eventually(func(g Gomega) {
			mcpproxyop.GetMCPProxyExpectStatus(g, Client, proxyID, http.StatusNotFound)
		}, time.Minute, 2*time.Second).Should(Succeed())
	})
})
