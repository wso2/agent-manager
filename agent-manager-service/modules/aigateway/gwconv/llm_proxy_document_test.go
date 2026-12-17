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

package gwconv

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

func proxyBody(t *testing.T, mutate func(map[string]any)) []byte {
	t.Helper()
	spec := map[string]any{"provider": "openai", "version": "v1", "context": "/px", "description": "d"}
	doc := map[string]any{
		"apiVersion": GroupVersion, "kind": KindLlmProxy,
		"metadata": map[string]any{"name": "px", "annotations": map[string]any{"ai-control-plane.choreolabs.com/project-id": "p"}}, "spec": spec,
	}
	if mutate != nil {
		mutate(doc)
	}
	raw, err := json.Marshal(doc)
	require.NoError(t, err)
	return raw
}

func TestLLMProxyFromDocument(t *testing.T) {
	doc, req, err := LLMProxyFromDocument(proxyBody(t, nil))
	require.NoError(t, err)
	require.Equal(t, "p", modkit.ProjectOf(doc.Metadata.Annotations))
	require.Equal(t, "px", *req.Configuration.Name)
	require.Equal(t, "v1", *req.Configuration.Version)
	require.Equal(t, "openai", *req.Configuration.Provider)
	require.Equal(t, "/px", *req.Configuration.Context)
	require.Equal(t, "d", *req.Description)
}

func TestLLMProxyFromDocumentRefusals(t *testing.T) {
	for name, mutate := range map[string]func(map[string]any){
		"wrong apiVersion": func(d map[string]any) { d["apiVersion"] = "x/v1" },
		"wrong kind":       func(d map[string]any) { d["kind"] = "LlmProvider" },
		"no name": func(d map[string]any) {
			d["metadata"] = map[string]any{"annotations": map[string]any{"ai-control-plane.choreolabs.com/project-id": "p"}}
		},
		"no project": func(d map[string]any) { d["metadata"] = map[string]any{"name": "px"} },
		"unsupported annotation": func(d map[string]any) {
			d["metadata"] = map[string]any{"name": "px", "annotations": map[string]any{
				"ai-control-plane.choreolabs.com/project-id": "p", "team": "x",
			}}
		},
		"no provider": func(d map[string]any) { d["spec"].(map[string]any)["provider"] = "" },
		"no version":  func(d map[string]any) { delete(d["spec"].(map[string]any), "version") },
		"no spec":     func(d map[string]any) { delete(d, "spec") },
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := LLMProxyFromDocument(proxyBody(t, mutate))
			require.ErrorIs(t, err, ErrDocument)
		})
	}
	_, _, err := LLMProxyFromDocument([]byte("{"))
	require.ErrorIs(t, err, ErrDocument)
}

// An absent spec.gateways is told apart from an empty one.
func TestLLMProxyUpdateFromDocumentGateways(t *testing.T) {
	doc, _, err := LLMProxyUpdateFromDocument(proxyBody(t, nil))
	require.NoError(t, err)
	require.Nil(t, doc.Spec.Gateways)

	doc, _, err = LLMProxyUpdateFromDocument(proxyBody(t, func(d map[string]any) { d["spec"].(map[string]any)["gateways"] = []string{} }))
	require.NoError(t, err)
	require.NotNil(t, doc.Spec.Gateways)
	require.Empty(t, doc.Spec.Gateways)

	// An explicit null is refused rather than read as an undeploy.
	_, _, err = LLMProxyUpdateFromDocument(proxyBody(t, func(d map[string]any) { d["spec"].(map[string]any)["gateways"] = nil }))
	require.ErrorIs(t, err, ErrDocument)

	gw := uuid.NewString()
	doc, _, err = LLMProxyUpdateFromDocument(proxyBody(t, func(d map[string]any) { d["spec"].(map[string]any)["gateways"] = []string{gw} }))
	require.NoError(t, err)
	require.Equal(t, []string{gw}, doc.Spec.Gateways)
}

// The decoder fills spec fields whatever the key's case, so a "Gateways":[] must count as declared and undeploy.
func TestLLMProxyUpdateFromDocumentGatewaysKeyCase(t *testing.T) {
	doc, _, err := LLMProxyUpdateFromDocument(proxyBody(t, func(d map[string]any) {
		d["spec"].(map[string]any)["Gateways"] = []string{}
	}))
	require.NoError(t, err)
	require.NotNil(t, doc.Spec.Gateways)
	require.Empty(t, doc.Spec.Gateways)
}

// A document that names spec twice, or in another case, would validate one object and convert the other.
func TestLLMProxyUpdateFromDocumentRefusesARepeatedSpec(t *testing.T) {
	body := `{"apiVersion":"ai-control-plane.choreolabs.com/v1","kind":"LlmProxy","metadata":{"name":"px","annotations":{"ai-control-plane.choreolabs.com/project-id":"p"}},` +
		`"spec":{"provider":"openai","version":"v1","gateways":[]},"Spec":{"description":"d"}}`
	_, _, err := LLMProxyUpdateFromDocument([]byte(body))
	require.ErrorIs(t, err, ErrDocument)
	require.Contains(t, err.Error(), "spec must appear once")

	_, _, err = LLMProxyUpdateFromDocument([]byte(`[]`))
	require.ErrorIs(t, err, ErrDocument)
}

func TestLLMProxyDocumentAndList(t *testing.T) {
	_, err := LLMProxyDocument(nil, "p", "openai", nil, nil)
	require.Error(t, err)

	ctx := "/px"
	now := time.Now()
	gw := uuid.New()
	model := &gwmodels.LLMProxy{
		UUID: uuid.New(), Handle: "px", Description: "d", OpenAPISpec: "openapi: 3", CreatedBy: "me",
		CreatedAt: now, UpdatedAt: now, ProviderUUID: uuid.New(),
		Configuration: gwmodels.LLMProxyConfig{Name: "px", Version: "v1", Context: &ctx, Provider: "x"},
	}
	placement := []gwmodels.DeploymentSummary{{GatewayID: gw, GatewayName: "prod-gw", Status: "DEPLOYED"}}

	doc, err := LLMProxyDocument(model, "p", "openai", placement, nil)
	require.NoError(t, err)
	require.Equal(t, KindLlmProxy, doc.Kind)
	require.Equal(t, "px", doc.Metadata.Name)
	require.Equal(t, "p", modkit.ProjectOf(doc.Metadata.Annotations))
	require.Equal(t, "openai", doc.Spec.Provider, "the provider is its handle, not the stored UUID")
	require.Equal(t, "v1", doc.Spec.Version)
	require.Equal(t, "openapi: 3", *doc.Spec.Openapi)
	require.Equal(t, []string{"prod-gw"}, doc.Spec.Gateways, "spec.gateways reads back as handles")
	require.Equal(t, gw.String(), doc.Status.Gateways[0].GatewayId, "status keeps the UUID")
	require.Len(t, doc.Status.Gateways, 1)

	bare, err := LLMProxyDocument(model, "p", "openai", nil, nil)
	require.NoError(t, err)
	require.Nil(t, bare.Spec.Gateways)
	require.NotNil(t, bare.Status)
	require.Nil(t, bare.Status.Gateways, "an unreported placement is not an empty one")

	list, err := LLMProxyList([]*gwmodels.LLMProxy{model}, "p",
		map[uuid.UUID]string{model.ProviderUUID: "openai"}, map[uuid.UUID][]gwmodels.DeploymentSummary{}, nil, 20, 0, 1)
	require.NoError(t, err)
	require.EqualValues(t, 1, *list.Count)
	require.Nil(t, list.List[0].Spec.Openapi, "a list row leaves the OpenAPI document out")
	require.EqualValues(t, 1, *list.Pagination.Total)

	_, err = LLMProxyList([]*gwmodels.LLMProxy{{}}, "p", nil, nil, nil, 20, 0, 1)
	require.Error(t, err)
}

func TestPlacementWarnings(t *testing.T) {
	require.Nil(t, PlacementWarnings(nil, nil))
	require.Nil(t, PlacementWarnings(
		[]gwmodels.GatewayDeploymentResult{{GatewayID: "a", Success: true, Error: "", Placed: true}},
		[]gwmodels.GatewayDeploymentResult{{GatewayID: "b", Success: true, Error: "", Placed: false}}), "success is not a warning")

	got := PlacementWarnings(
		[]gwmodels.GatewayDeploymentResult{{GatewayID: "a", Success: false, Error: "boom", Placed: false}},
		[]gwmodels.GatewayDeploymentResult{{GatewayID: "b", Success: false, Error: "bang", Placed: false}})
	require.Equal(t, []string{
		"could not deploy to gateway a: boom",
		"could not undeploy from gateway b: bang",
	}, got)
}

func TestWithWarnings(t *testing.T) {
	require.Nil(t, WithWarnings(nil, nil), "no warnings leaves the status absent")

	created := WithWarnings(nil, []string{"w"})
	require.Equal(t, []string{"w"}, created.Warnings)

	existing := &apiv1.ResourceStatus{}
	require.Same(t, existing, WithWarnings(existing, []string{"w"}))
	require.Equal(t, []string{"w"}, existing.Warnings)
}

func TestAllFailed(t *testing.T) {
	failed := gwmodels.GatewayDeploymentResult{GatewayID: "a", Success: false, Error: "boom", Placed: false}
	took := gwmodels.GatewayDeploymentResult{GatewayID: "b", Success: true, Error: "", Placed: true}

	require.False(t, AllFailed(nil), "nothing attempted is not a failure")
	require.True(t, AllFailed([]gwmodels.GatewayDeploymentResult{failed}))
	require.True(t, AllFailed([]gwmodels.GatewayDeploymentResult{failed, failed}))
	require.False(t, AllFailed([]gwmodels.GatewayDeploymentResult{failed, took}), "a partial failure is a warning")
	require.False(t, AllFailed([]gwmodels.GatewayDeploymentResult{took}))
}

func TestLLMProxyDocumentReportsManaged(t *testing.T) {
	model := &gwmodels.LLMProxy{
		UUID: uuid.New(), Handle: "px", ProviderUUID: uuid.New(), CreatedBy: "gateway-import", UpdatedAt: time.Now(),
		Configuration: gwmodels.LLMProxyConfig{Name: "px", Version: "v1"},
	}
	other := &gwmodels.LLMProxy{
		UUID: uuid.New(), Handle: "own", ProviderUUID: model.ProviderUUID, Configuration: gwmodels.LLMProxyConfig{Name: "own", Version: "v1"},
	}
	mark := &gwmodels.ImportedArtifact{ArtifactUUID: model.UUID, SourceLabel: "edge-gw"}

	doc, err := LLMProxyDocument(model, "p", "openai", nil, mark)
	require.NoError(t, err)
	require.NotNil(t, doc.Status)
	require.Equal(t, &apiv1.ManagedStatus{
		Manager: "ai-gateway", ManagerDisplayName: "AI Gateway", ManagerActive: true, SourceLabel: "edge-gw",
		EditableFields: []string{"description"},
	}, doc.Status.Managed)

	plain, err := LLMProxyDocument(model, "p", "openai", nil, nil)
	require.NoError(t, err)
	require.Nil(t, plain.Status.Managed)

	bare, err := LLMProxyDocument(other, "p", "openai", nil, mark)
	require.NoError(t, err)
	require.NotNil(t, bare.Status, "a managed proxy always has a status, even with nothing else to report")
	require.Equal(t, "edge-gw", bare.Status.Managed.SourceLabel)

	list, err := LLMProxyList([]*gwmodels.LLMProxy{model, other}, "p", map[uuid.UUID]string{model.ProviderUUID: "openai"},
		nil, map[uuid.UUID]gwmodels.ImportedArtifact{model.UUID: *mark}, 20, 0, 2)
	require.NoError(t, err)
	require.NotNil(t, list.List[0].Status.Managed)
	require.Equal(t, "edge-gw", list.List[0].Status.Managed.SourceLabel)
	if list.List[1].Status != nil {
		require.Nil(t, list.List[1].Status.Managed)
	}
}
