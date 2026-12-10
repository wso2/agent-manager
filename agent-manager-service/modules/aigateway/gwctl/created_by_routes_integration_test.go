//go:build integration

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

package gwctl_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

func requireResourceCreatedBy(t *testing.T, status *apiv1.ResourceStatus, want string) {
	t.Helper()
	require.NotNil(t, status)
	require.NotNil(t, status.CreatedBy)
	require.Equal(t, want, *status.CreatedBy)
}

func requireDocumentCreatedBy(t *testing.T, status *apiv1.DocumentStatus, want string) {
	t.Helper()
	require.NotNil(t, status)
	require.NotNil(t, status.CreatedBy)
	require.Equal(t, want, *status.CreatedBy)
}

func TestAIGatewayRoutesCreatedByRecordsCallerSubject(t *testing.T) {
	subjects := []struct {
		name    string
		subject string
		want    string
	}{
		{name: "signed-in user", subject: "alice@example.com", want: "alice@example.com"},
		{name: "empty subject falls back to system", subject: "", want: "system"},
	}

	t.Run("llm provider template", func(t *testing.T) {
		for _, tc := range subjects {
			t.Run(tc.name, func(t *testing.T) {
				a := newRouteAPI(t)
				handle := unique("tpl-by")

				created := expectInto[apiv1.LlmProviderTemplateDocument](t,
					a.do(http.MethodPost, llmTemplatesPath, llmTemplateDoc(handle, map[string]any{
						"displayName": "Custom Template",
					}), withSubject(tc.subject)), http.StatusCreated)
				requireDocumentCreatedBy(t, created.Status, tc.want)

				got := expectInto[apiv1.LlmProviderTemplateDocument](t,
					a.do(http.MethodGet, llmTemplatesPath+"/"+handle, nil), http.StatusOK)
				requireDocumentCreatedBy(t, got.Status, tc.want)

				list := expectInto[apiv1.LLMProviderTemplateListResponse](t,
					a.do(http.MethodGet, llmTemplatesPath+"?limit=100", nil), http.StatusOK)
				var listed *apiv1.LlmProviderTemplateDocument
				for i := range list.List {
					if list.List[i].Metadata.Name == handle {
						listed = &list.List[i]
						break
					}
				}
				require.NotNil(t, listed)
				requireDocumentCreatedBy(t, listed.Status, tc.want)
			})
		}
	})

	providerModes := []struct {
		name        string
		withGateway bool
	}{
		{name: "without gateways", withGateway: false},
		{name: "with gateways", withGateway: true},
	}
	for _, mode := range providerModes {
		t.Run("llm provider "+mode.name, func(t *testing.T) {
			for _, tc := range subjects {
				t.Run(tc.name, func(t *testing.T) {
					a := newRouteAPI(t)
					handle := unique("prov-by")
					var gateways []string
					if mode.withGateway {
						gw := gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleEgress)
						gateways = []string{gw.Name}
					}

					created := expectInto[apiv1.LlmProviderDocument](t,
						a.do(http.MethodPost, "/llm-providers", llmProviderDoc(handle, gateways...), withSubject(tc.subject)), http.StatusCreated)
					requireResourceCreatedBy(t, created.Status, tc.want)

					got := expectInto[apiv1.LlmProviderDocument](t,
						a.do(http.MethodGet, "/llm-providers/"+handle, nil), http.StatusOK)
					requireResourceCreatedBy(t, got.Status, tc.want)

					list := expectInto[apiv1.LLMProviderListResponse](t,
						a.do(http.MethodGet, "/llm-providers", nil), http.StatusOK)
					require.Len(t, list.List, 1)
					requireResourceCreatedBy(t, list.List[0].Status, tc.want)
				})
			}
		})
	}

	t.Run("llm proxy", func(t *testing.T) {
		for _, tc := range subjects {
			t.Run(tc.name, func(t *testing.T) {
				a := newRouteAPI(t)
				project := unique("proj")
				dbtest.EnsureProject(t, a.db, a.org, project)
				provider := llmCreateProvider(t, a, unique("prov"))
				handle := unique("px-by")

				created := expectInto[apiv1.LlmProxyDocument](t,
					a.do(http.MethodPost, "/llm-proxies", llmProxyDoc(project, *provider.Metadata.Uid, handle, nil), withSubject(tc.subject)),
					http.StatusCreated)
				requireResourceCreatedBy(t, created.Status, tc.want)

				got := expectInto[apiv1.LlmProxyDocument](t,
					a.do(http.MethodGet, llmProxyURL(project, "/"+handle, ""), nil), http.StatusOK)
				requireResourceCreatedBy(t, got.Status, tc.want)

				list := expectInto[apiv1.LLMProxyListResponse](t,
					a.do(http.MethodGet, llmProxyURL(project, "", ""), nil), http.StatusOK)
				require.Len(t, list.List, 1)
				requireResourceCreatedBy(t, list.List[0].Status, tc.want)
			})
		}
	})

	t.Run("mcp proxy", func(t *testing.T) {
		for _, tc := range subjects {
			t.Run(tc.name, func(t *testing.T) {
				a, _ := agSetup(t)
				gatewayID := agGatewayIn(t, a, a.defaultEnv().String())
				handle := unique("mcp-by")

				created := expectInto[apiv1.McpProxyDocument](t,
					a.do(http.MethodPost, "/mcp-proxies", agMCPProxyBody(handle, gatewayID), withSubject(tc.subject)),
					http.StatusCreated)
				requireResourceCreatedBy(t, created.Status, tc.want)

				got := expectInto[apiv1.McpProxyDocument](t,
					a.do(http.MethodGet, "/mcp-proxies/"+handle, nil), http.StatusOK)
				requireResourceCreatedBy(t, got.Status, tc.want)

				list := expectInto[apiv1.MCPProxyListResponse](t,
					a.do(http.MethodGet, "/mcp-proxies", nil), http.StatusOK)
				require.Len(t, list.List, 1)
				requireResourceCreatedBy(t, list.List[0].Status, tc.want)
			})
		}
	})
}
