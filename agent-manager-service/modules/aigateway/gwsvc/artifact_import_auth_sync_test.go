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

package gwsvc

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/resources"
)

// keyedProviderItem is a push of the provider gemini-on-gw, deployed at deployedAt, whose gateway checks an API key
// in header, as AMP renders that check.
func keyedProviderItem(t *testing.T, deployedAt time.Time, header string) ImportArtifactRequest {
	t.Helper()
	spec := providerSpec("https://llm.example.com", providerKey)
	spec["policies"] = []any{map[string]any{
		"name": apiKeyAuthPolicyName, "version": apiKeyAuthPolicyVersion,
		"paths": []any{map[string]any{"path": "/*", "methods": []any{"*"}, "params": map[string]any{
			"key": header, "in": "header",
		}}},
	}}
	return kindItem(t, kindLLMProvider, "gemini-on-gw", spec, ImportStatusDeployed, deployedAt, header)
}

// A newer push that changes the key an imported provider checks reaches the proxy AMP provisioned over it for an
// agent, as an edit of an AMP provider's key settings does.
func TestNewerProviderPushSyncsTheAgentProxysKeyHeaders(t *testing.T) {
	f := newProxyGuardFixture(t)
	ctx := context.Background()
	store := NewLLMTemplateStore()
	store.Load(resources.BuiltInLLMProviderTemplates)
	providerSvc := NewLLMProviderService(f.gdb, f.providers, f.templates, store, f.proxies, nil,
		gwrepo.NewGatewayRepo(f.gdb), f.deployments, nil, nil)
	f.svc = NewArtifactImportService(f.gdb, gwrepo.NewArtifactRepo(f.gdb, f.secrets), f.deployments,
		gwrepo.NewGatewayRepo(f.gdb), uuidGatewayArtifacts, NewLLMProviderTemplateService(f.templates, store),
		f.providers, f.proxies, nil, &projectCore{Core: &gwtest.Core{}, byName: map[string]string{"shop": f.shop.String()}},
		providerSvc, f.proxySvc, f.deploySvc)
	f.pushOK(t, f.g1, keyedProviderItem(t, importT0.Add(time.Hour), "X-Key-A"))
	provider := f.provider(t, f.providerHandle)
	require.True(t, provider.Configuration.Security.RequiresAPIKey())

	minted := "sk-minted-for-the-agent"
	agentProxy, err := f.proxySvc.Create(ctx, f.ouID, "me", &gwmodels.LLMProxy{
		ProjectUUID: f.shop,
		Configuration: gwmodels.LLMProxyConfig{
			Name: "support-agent-proxy", Version: gwmodels.DefaultProxyVersion, Provider: provider.UUID.String(),
			Security: newProxyIngressSecurity(provider),
			UpstreamAuth: &gwmodels.UpstreamAuth{
				Type: gwutil.StrAsStrPointer(gwmodels.AuthTypeAPIKey), Header: gwutil.StrAsStrPointer("X-Key-A"), Value: &minted,
			},
		},
	})
	require.NoError(t, err)

	f.pushOK(t, f.g1, keyedProviderItem(t, importT0.Add(2*time.Hour), "X-Key-B"))

	require.Eventually(t, func() bool {
		p, err := f.proxies.GetByID(agentProxy.Handle, f.ouID)
		if err != nil || p.Configuration.UpstreamAuth == nil || p.Configuration.UpstreamAuth.Header == nil {
			return false
		}
		return *p.Configuration.UpstreamAuth.Header == "X-Key-B" && p.Configuration.Security.APIKey.Key == "X-Key-B"
	}, 5*time.Second, 20*time.Millisecond, "the agent's proxy forwards, and asks for, the key the gateway now checks")
}
