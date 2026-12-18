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

package gwctl

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconv"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

func routedDocument(t *testing.T, kind string, routing any) []byte {
	t.Helper()
	spec := map[string]any{"providerName": "openai-main", "proxyName": "github-mcp"}
	if routing != nil {
		spec["routing"] = routing
	}
	body, err := json.Marshal(map[string]any{
		"apiVersion": gwconv.GroupVersion,
		"kind":       kind,
		"metadata":   map[string]any{"name": "chat", "annotations": *modkit.AgentAnnotations("shop", "helper")},
		"spec":       spec,
	})
	require.NoError(t, err)
	return body
}

var routingBody = map[string]any{
	"strategy":        "weighted",
	"suspendDuration": 60,
	"targets": []any{
		map[string]any{"providerName": "openai-main", "model": "gpt-4o", "weight": 3},
		map[string]any{"providerName": "anthropic-claude", "model": "claude-sonnet-4-5"},
	},
}

func TestAgentModelConfigDocumentCarriesRouting(t *testing.T) {
	req, err := agentConfigCreateFromDocument(routedDocument(t, kindAgentModelConfig, routingBody), modelConfigKind, "shop", "helper")
	require.NoError(t, err)

	three, sixty := 3, 60
	want := &gwmodels.LLMRoutingConfig{
		Strategy: "weighted", SuspendDuration: &sixty,
		Targets: []gwmodels.LLMRoutingTarget{
			{ProviderName: "openai-main", Model: "gpt-4o", Weight: &three},
			{ProviderName: "anthropic-claude", Model: "claude-sonnet-4-5"},
		},
	}
	assert.Equal(t, want, req.EnvMappings[gwmodels.DefaultEnvironmentName].Routing)

	// The stored routing renders back as the spec it came from.
	provider := "openai-main"
	stored := &gwmodels.AgentModelConfigResponse{Name: "chat", EnvModelConfig: map[string]gwmodels.EnvModelConfigResponse{
		gwmodels.DefaultEnvironmentName: {LLMProxy: &gwmodels.LLMProxyInfo{ProviderName: &provider, Routing: want}},
	}}
	doc := agentModelConfigDocument(stored)
	require.NotNil(t, doc.Spec.Routing)
	assert.Equal(t, routingOf(doc.Spec.Routing), want)
}

func TestAgentModelConfigUpdateWithoutRoutingClearsIt(t *testing.T) {
	stored := &gwmodels.AgentModelConfigResponse{Name: "chat", EnvModelConfig: map[string]gwmodels.EnvModelConfigResponse{}}

	req, err := agentConfigUpdateFromDocument(routedDocument(t, kindAgentModelConfig, nil), modelConfigKind, "shop", "helper", stored)

	require.NoError(t, err)
	assert.Nil(t, req.EnvMappings[gwmodels.DefaultEnvironmentName].Routing)
}

func TestAgentMcpConfigDocumentRefusesRouting(t *testing.T) {
	_, err := agentConfigCreateFromDocument(routedDocument(t, kindAgentMcpConfig, routingBody), mcpConfigKind, "shop", "helper")

	require.ErrorIs(t, err, gwconv.ErrDocument)
	assert.Contains(t, err.Error(), "spec.routing")
}

// A binding with no default-environment proxy renders without routing.
func TestAgentModelConfigDocumentWithoutAProxyHasNoRouting(t *testing.T) {
	stored := &gwmodels.AgentModelConfigResponse{Name: "chat", EnvModelConfig: map[string]gwmodels.EnvModelConfigResponse{}}

	assert.Nil(t, agentModelConfigDocument(stored).Spec.Routing)
}
