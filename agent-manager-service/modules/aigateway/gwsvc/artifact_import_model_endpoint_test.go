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
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/managedv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

// modelEndpointPush is a gateway's ModelEndpoint as it pushes it. A nil policies list is how the gateway serves its
// built-in endpoint: with api-key-auth.
func modelEndpointPush(t *testing.T, handle, contextPath string, spec map[string]any) json.RawMessage {
	t.Helper()
	s := map[string]any{"displayName": "OpenAI Model Endpoint", "version": "v1.0", "context": contextPath}
	for k, v := range spec {
		s[k] = v
	}
	raw, err := json.Marshal(map[string]any{"kind": kindModelEndpoint, "metadata": map[string]any{"name": handle}, "spec": s})
	require.NoError(t, err)
	return raw
}

func modelEndpointItem(cfg json.RawMessage, status string, at time.Time) ImportArtifactRequest {
	return ImportArtifactRequest{
		DPID: uuid.NewString(), Configuration: cfg, Status: status, CreatedAt: at, UpdatedAt: at, DeployedAt: &at,
	}
}

func endpointGatewayConfig(t *testing.T, id string) gwmodels.ModelEndpointGateway {
	t.Helper()
	var cfg gwmodels.ModelEndpointGateway
	require.NoError(t, db.GetDB().Where("endpoint_id = ?", id).Take(&cfg).Error)
	return cfg
}

// Every gateway pushes the openai endpoint it provisions: AMP keeps one row placed on each, issues its keys, and
// knows the context each gateway serves it at.
func TestImportBuiltInModelEndpointFromTwoGateways(t *testing.T) {
	f := newTemplateFixture(t)
	gw2 := f.otherGateway(t)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)

	first := modelEndpointItem(modelEndpointPush(t, "openai", "/openai/v1", nil), ImportStatusDeployed, base)
	resp := f.run(first)
	require.Equal(t, 1, resp.Success, "%+v", resp)
	id := resp.Artifacts[first.DPID].ID
	require.NotEmpty(t, id)

	second := modelEndpointItem(modelEndpointPush(t, "openai", "/edge/openai/v1/", nil), ImportStatusDeployed,
		base.Add(time.Second))
	resp = f.runOn(gw2, second)
	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Equal(t, id, resp.Artifacts[second.DPID].ID, "one row for the built-in endpoint")

	require.Len(t, f.managed.Applied, 2)
	spec, ok := f.managed.Applied[1].Spec.(managedv1.ModelEndpointSpec)
	require.True(t, ok)
	assert.Equal(t, string(managedv1.ModelEndpoint), f.managed.Applied[1].Kind)
	assert.Equal(t, "/edge/openai/v1", spec.Context, "the newest push wins the row")
	assert.Equal(t, gwmodels.ModelInboundOpenAI, spec.InboundFormat)

	assert.True(t, endpointGatewayConfig(t, id).Security.Enabled, "the gateway checks API keys, so AMP issues them")
	mark, err := f.imports.Mark(context.Background(), nil, f.ouID, uuid.MustParse(id))
	require.NoError(t, err)
	require.NotNil(t, mark)
	assert.Equal(t, gwmodels.CoreKindModelEndpoint, *mark.CoreKind)
	_, ok = f.placement(t, f.gateway, id)
	assert.True(t, ok)
	_, ok = f.placement(t, gw2, id)
	assert.True(t, ok)

	e := &gwmodels.ModelEndpoint{
		UUID: uuid.MustParse(id), OrgID: f.ouID, Core: modkit.ModelEndpoint{ID: id, Handle: "openai", Context: "/edge/openai/v1"},
	}
	deployments := gwrepo.NewDeploymentRepo(db.GetDB())
	assert.Equal(t, "/openai/v1", EndpointContextOn(context.Background(), deployments, e, f.gateway.UUID))
	assert.Equal(t, "/edge/openai/v1", EndpointContextOn(context.Background(), deployments, e, gw2.UUID))
	assert.Equal(t, "/edge/openai/v1", EndpointContextOn(context.Background(), deployments, e, uuid.New()),
		"a gateway that did not push it falls back to the row")
}

// The built-in endpoint gets its usual context when the gateway leaves it out.
func TestImportBuiltInModelEndpointDefaultsItsContext(t *testing.T) {
	f := newTemplateFixture(t)
	it := modelEndpointItem(modelEndpointPush(t, "openai", "", nil), ImportStatusDeployed, time.Now().UTC().Add(-time.Minute))
	resp := f.run(it)
	require.Equal(t, 1, resp.Success, "%+v", resp)
	spec := f.managed.Applied[0].Spec.(managedv1.ModelEndpointSpec)
	assert.Equal(t, gwmodels.DefaultModelEndpointContext, spec.Context)
}

// A gateway endpoint with policies of its own keeps them, and maps api-key-auth to the endpoint's key security.
func TestImportModelEndpointMapsItsPolicies(t *testing.T) {
	f := newTemplateFixture(t)
	cfg := modelEndpointPush(t, "partners", "/partners/v1", map[string]any{
		"inboundTemplate": "anthropic",
		"policies": []map[string]any{
			{"name": "set-headers", "version": "v1", "params": map[string]any{"x": "y"}},
		},
	})
	it := modelEndpointItem(cfg, ImportStatusDeployed, time.Now().UTC().Add(-time.Minute))
	resp := f.run(it)
	require.Equal(t, 1, resp.Success, "%+v", resp)
	id := resp.Artifacts[it.DPID].ID
	gw := endpointGatewayConfig(t, id)
	assert.False(t, gw.Security.Enabled, "a list without api-key-auth checks no keys")
	require.Len(t, gw.Policies, 1)
	assert.Equal(t, "set-headers", gw.Policies[0].Name)
	assert.Equal(t, "anthropic", f.managed.Applied[0].Spec.(managedv1.ModelEndpointSpec).InboundFormat)
}

// A transformer naming a provider AMP does not have fails only that item, with a reason the gateway can show.
func TestImportModelEndpointUnknownProviderFailsTheItem(t *testing.T) {
	f := newTemplateFixture(t)
	cfg := modelEndpointPush(t, "partners", "/partners/v1", map[string]any{
		"transformers": []map[string]any{{"provider": "missing", "type": "openai-to-anthropic"}},
	})
	it := modelEndpointItem(cfg, ImportStatusDeployed, time.Now().UTC().Add(-time.Minute))
	resp := f.run(it)
	require.Equal(t, 1, resp.Failed, "%+v", resp)
	assert.Contains(t, resp.Artifacts[it.DPID].Error, `LLM provider "missing" does not exist`)
	assert.Empty(t, f.managed.Applied)
}

// An undeployed push drops that gateway's placement; the row stays for the other gateways.
func TestImportModelEndpointUndeployedRemovesPlacementOnly(t *testing.T) {
	f := newTemplateFixture(t)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	it := modelEndpointItem(modelEndpointPush(t, "openai", "/openai/v1", nil), ImportStatusDeployed, at)
	id := f.run(it).Artifacts[it.DPID].ID
	require.NotEmpty(t, id)

	gone := modelEndpointItem(modelEndpointPush(t, "openai", "/openai/v1", nil), ImportStatusUndeployed, at.Add(time.Second))
	resp := f.run(gone)
	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Equal(t, id, resp.Artifacts[gone.DPID].ID)
	placed, ok := f.placement(t, f.gateway, id)
	if ok {
		assert.NotEqual(t, gwmodels.DeploymentStatusDeployed, placed.Status)
	}
	mark, err := f.imports.Mark(context.Background(), nil, f.ouID, uuid.MustParse(id))
	require.NoError(t, err)
	assert.NotNil(t, mark, "the import stays")
}

func modelPush(t *testing.T, handle, provider string) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"kind": kindModel, "metadata": map[string]any{"name": handle},
		"spec": map[string]any{
			"displayName": "GPT", "version": "v1.0", "modelName": "gpt-4o", "endpoints": []string{"openai"},
			"targets": []map[string]any{{
				"name": "gpt-4o", "provider": provider, "auth": map[string]any{"type": "api-key", "value": "sk-SECRET"},
			}},
			"policies": []map[string]any{{"name": "set-headers", "version": "v1"}},
		},
	})
	require.NoError(t, err)
	return raw
}

// A gateway's Model is a managed core Model placed on each gateway that pushed it; a target's credential is never
// kept.
func TestImportModelFromTwoGateways(t *testing.T) {
	f := newTemplateFixture(t)
	core := &gwtest.Core{}
	core.AddLLMProvider(f.ouID, modkit.LLMProvider{ID: uuid.NewString(), Handle: "openai-prov"}, "")
	f.svc.providers = gwrepo.NewLLMProviderRepo(db.GetDB(), core)
	gw2 := f.otherGateway(t)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)

	first := modelEndpointItem(modelPush(t, "gpt", "openai-prov"), ImportStatusDeployed, base)
	resp := f.run(first)
	require.Equal(t, 1, resp.Success, "%+v", resp)
	id := resp.Artifacts[first.DPID].ID
	second := modelEndpointItem(modelPush(t, "gpt", "openai-prov"), ImportStatusDeployed, base.Add(time.Second))
	resp = f.runOn(gw2, second)
	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Equal(t, id, resp.Artifacts[second.DPID].ID, "one Model")

	spec, ok := f.managed.Applied[0].Spec.(managedv1.ModelSpec)
	require.True(t, ok)
	assert.Equal(t, "gpt-4o", spec.ModelName)
	assert.Equal(t, []managedv1.ModelTarget{{Provider: "openai-prov", Name: "gpt-4o"}}, spec.Targets)
	assert.Equal(t, []string{"openai"}, spec.Endpoints)

	var cfg gwmodels.ModelGateway
	require.NoError(t, db.GetDB().Where("model_id = ?", id).Take(&cfg).Error)
	require.Len(t, cfg.Policies, 1)
	_, ok = f.placement(t, f.gateway, id)
	assert.True(t, ok)
	_, ok = f.placement(t, gw2, id)
	assert.True(t, ok)
	var deployments []gwmodels.Deployment
	require.NoError(t, db.GetDB().Where("artifact_id = ?", id).Find(&deployments).Error)
	require.NotEmpty(t, deployments)
	for _, d := range deployments {
		assert.NotContains(t, string(d.Content), "sk-SECRET", "a target's credential is never kept")
	}
}

// A target on a provider AMP does not have fails only that item.
func TestImportModelUnknownProviderFailsTheItem(t *testing.T) {
	f := newTemplateFixture(t)
	it := modelEndpointItem(modelPush(t, "gpt", "missing"), ImportStatusDeployed, time.Now().UTC().Add(-time.Minute))
	resp := f.run(it)
	require.Equal(t, 1, resp.Failed, "%+v", resp)
	assert.Contains(t, resp.Artifacts[it.DPID].Error, `targets[0]: LLM provider "missing" does not exist`)
	assert.NotContains(t, resp.Artifacts[it.DPID].Error, "sk-SECRET")
	assert.Empty(t, f.managed.Applied)
}
