// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconv"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
)

const modelBody = `{"apiVersion":"ai-control-plane.choreolabs.com/v1","kind":"Model","metadata":{"name":"chat"},
"spec":{"displayName":"Chat","version":"v1.0","modelName":"chat-standard",
"targets":[{"provider":"openai-prod","name":"gpt-4o-mini","alias":"primary"}]%s}}`

func TestDecodeModelDocumentTellsAbsentGatewaysFromEmpty(t *testing.T) {
	cases := []struct {
		name     string
		extra    string
		declared bool
		gateways []string
	}{
		{"absent keeps the placement", ``, false, nil},
		{"empty undeploys", `,"gateways":[]`, true, []string{}},
		{"listed places", `,"gateways":["0f8fad5b-d9cb-469f-a165-70867728950e"]`, true, []string{"0f8fad5b-d9cb-469f-a165-70867728950e"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, d, err := decodeModelDocument([]byte(fmt.Sprintf(modelBody, tc.extra)))
			require.NoError(t, err)
			assert.Equal(t, tc.declared, d.gatewaysDeclared)
			assert.Equal(t, tc.gateways, doc.Spec.Gateways)
		})
	}
}

func TestDecodeModelDocumentRefuses(t *testing.T) {
	cases := map[string]string{
		"wrong kind":       `{"apiVersion":"ai-control-plane.choreolabs.com/v1","kind":"LlmProvider","metadata":{"name":"x"},"spec":{}}`,
		"wrong apiVersion": `{"apiVersion":"v2","kind":"Model","metadata":{"name":"x"},"spec":{}}`,
		"no name":          `{"apiVersion":"ai-control-plane.choreolabs.com/v1","kind":"Model","metadata":{},"spec":{}}`,
		"no spec":          `{"apiVersion":"ai-control-plane.choreolabs.com/v1","kind":"Model","metadata":{"name":"x"}}`,
		"not JSON":         `{`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			_, _, err := decodeModelDocument([]byte(body))
			require.Error(t, err)
			assert.True(t, errors.Is(err, gwconv.ErrDocument))
		})
	}
}

func TestModelInputFromDocumentMapsTheSpec(t *testing.T) {
	doc, _, err := decodeModelDocument([]byte(fmt.Sprintf(modelBody, `,"endpoints":["openai","partners"]`)))
	require.NoError(t, err)
	in := modelInputFromDocument(doc)
	assert.Equal(t, "chat", in.Handle)
	assert.Equal(t, "Chat", in.Name)
	assert.Equal(t, "chat-standard", in.ModelName)
	assert.Equal(t, []string{"openai", "partners"}, in.Endpoints)
	require.Len(t, in.Targets, 1)
	assert.Equal(t, gwsvc.ModelTargetInput{ProviderID: "openai-prod", Name: "gpt-4o-mini", Alias: "primary"}, in.Targets[0])
}

func TestModelDocumentNamesProvidersAndReportsPlacement(t *testing.T) {
	provider, gateway := uuid.New(), uuid.New()
	alias := "primary"
	now := time.Now()
	m := &gwmodels.Model{
		UUID: uuid.New(), ModelName: "chat-standard", CreatedBy: "alice",
		Artifact: &gwmodels.Artifact{CreatedAt: now, UpdatedAt: now},
		Targets:  []gwmodels.ModelTarget{{ProviderID: provider, UpstreamName: "gpt-4o-mini", Alias: &alias}},
	}
	m.Configuration.Handle, m.Configuration.Name, m.Configuration.Version = "chat", "Chat", "v1.0"
	m.Configuration.Endpoints = []string{"openai"}
	v := &gwsvc.ModelView{
		Model:     m,
		Providers: map[uuid.UUID]gwmodels.ModelProviderRef{provider: {UUID: provider, Handle: "openai-prod"}},
		Placement: []gwmodels.DeploymentSummary{{GatewayID: gateway, GatewayName: "default", Status: gwmodels.DeploymentStatusFailed, Reason: "MODEL_ROUTE_ACCESS_DENIED"}},
	}

	doc := modelDocument(v)
	assert.Equal(t, gwconv.GroupVersion, doc.ApiVersion)
	assert.Equal(t, "Model", doc.Kind)
	assert.Equal(t, "chat", doc.Metadata.Name)
	require.NotNil(t, doc.Metadata.Uid)
	assert.Equal(t, "openai-prod", doc.Spec.Targets[0].Provider, "a target names its provider by name")
	assert.Equal(t, []string{"default"}, doc.Spec.Gateways, "read back as handles so a round trip keeps the placement")
	require.NotNil(t, doc.Status)
	require.Len(t, doc.Status.Gateways, 1)
	assert.Equal(t, "FAILED", doc.Status.Gateways[0].Status)
	require.NotNil(t, doc.Status.Gateways[0].Reason)
	assert.Equal(t, "MODEL_ROUTE_ACCESS_DENIED", *doc.Status.Gateways[0].Reason)
}

func TestReservedEndpointDocument(t *testing.T) {
	doc := modelEndpointDocument(&gwsvc.ModelEndpointView{BaseURLs: []gwsvc.ModelEndpointBaseURL{
		{GatewayID: "g2", URL: "https://b.example.com/openai/v1"}, {GatewayID: "g1", URL: "https://a.example.com/openai/v1"},
	}})
	assert.Equal(t, "openai", doc.Metadata.Name)
	assert.Nil(t, doc.Metadata.Uid, "the reserved endpoint has no uid")
	assert.Equal(t, "/openai/v1", doc.Spec.Context)
	require.NotNil(t, doc.Status.Reserved)
	assert.True(t, *doc.Status.Reserved)
	require.Len(t, doc.Status.BaseUrls, 2)
	assert.Equal(t, "https://a.example.com/openai/v1", doc.Status.BaseUrls[0].Url)
}

func TestPlacementWarnings(t *testing.T) {
	warnings := placementWarnings([]gwsvc.PlacementResult{
		{GatewayID: "a"},
		{GatewayID: "b", Err: errors.New("providers p deny every path")},
		{GatewayID: "c", Removed: true, Err: errors.New("in use")},
	})
	assert.Equal(t, []string{"not deployed to gateway b: providers p deny every path", "not undeployed from gateway c: in use"}, warnings)
}

func TestAgentModelConfigSpecEchoesTheEndpoint(t *testing.T) {
	endpoint, handle := "partners", "support-router"
	m := &gwmodels.AgentModelConfigResponse{
		Type: gwmodels.AgentConfigTypeModel,
		EnvModelConfig: map[string]gwmodels.EnvModelConfigResponse{
			gwmodels.DefaultEnvironmentName: {LLMProxy: &gwmodels.LLMProxyInfo{ProviderName: &handle, EndpointName: &endpoint}},
		},
	}
	spec := agentModelConfigSpec(m, handle, nil)
	require.NotNil(t, spec.Model)
	assert.Equal(t, "support-router", *spec.Model)
	require.NotNil(t, spec.Endpoint, "a read must echo the endpoint, or a round trip moves the agent to openai")
	assert.Equal(t, "partners", *spec.Endpoint)
	assert.Nil(t, spec.Provider)
	body, err := json.Marshal(spec)
	require.NoError(t, err)
	assert.JSONEq(t, `{"model":"support-router","endpoint":"partners","environmentVariables":[]}`, string(body))
}
