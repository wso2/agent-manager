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
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
)

// modelImportFixture is the kind import fixture with the Model services over the same database.
type modelImportFixture struct {
	*kindImportFixture
	models      gwrepo.ModelRepository
	svc         *ModelService
	deployments *ModelDeploymentService
}

func newModelImportFixture(t *testing.T) *modelImportFixture {
	t.Helper()
	f := &modelImportFixture{kindImportFixture: newKindImportFixture(t)}
	deployments := gwrepo.NewDeploymentRepo(f.gdb)
	gateways := gwrepo.NewGatewayRepo(f.gdb)
	core := reconcile.NewCore(f.gdb, deployments, &recordingEventHub{},
		reconcile.Kinds{NewLLMProviderKind(f.gdb), NewModelKind(f.gdb), NewModelEndpointKind(f.gdb)}, reconcile.Config{},
		slog.New(slog.DiscardHandler))
	f.models = gwrepo.NewModelRepo(f.gdb)
	f.svc = NewModelService(f.models, deployments, gateways, NewTxRunner(f.gdb), core)
	f.deployments = NewModelDeploymentService(f.models, deployments, gateways, NewTxRunner(f.gdb), core)
	return f
}

// defaultEndpointSpec is the default endpoint as a gateway provisions it, at context.
func defaultEndpointSpec(context string) map[string]any {
	return map[string]any{
		"displayName": "OpenAI Model Endpoint", "version": "v1.0", "context": context, "inboundTemplate": "openai",
		"policies": []any{map[string]any{
			"name": "api-key-auth", "version": "v1", "params": map[string]any{"key": "Authorization", "in": "header"},
		}},
		"transformers": []any{map[string]any{
			"template": "anthropic", "type": "openai-to-anthropic-transformer", "version": "v0",
		}},
		"resilience": map[string]any{"timeout": "30s"},
	}
}

// modelSpec is a gateway's Model on the default endpoint with one target on provider, whose auth carries key.
func modelSpec(modelName, provider, key string) map[string]any {
	return map[string]any{
		"displayName": "Chat " + modelName, "version": "v1.0", "modelName": modelName, "endpoints": []any{"openai"},
		"targets": []any{map[string]any{
			"name": "gpt-4o-mini", "provider": provider,
			"auth": map[string]any{"type": "api-key", "header": "Authorization", "value": key},
		}},
	}
}

func (f *modelImportFixture) endpoint(t *testing.T, handle string) *gwmodels.ModelEndpoint {
	t.Helper()
	e, err := f.models.GetEndpointByHandle(context.Background(), f.ouID, handle)
	require.NoError(t, err)
	return e
}

func (f *modelImportFixture) status(t *testing.T, gw *gwmodels.Gateway, ref gwmodels.ArtifactRef) *gwmodels.DeploymentStatusRecord {
	t.Helper()
	row, err := gwrepo.NewDeploymentRepo(f.gdb).GetStatusRecord(context.Background(),
		gwmodels.Placement{ArtifactRef: ref, GatewayUUID: gw.UUID})
	require.NoError(t, err)
	return row
}

// importedModel imports a provider and then a Model over it from g1, and returns the Model.
func (f *modelImportFixture) importedModel(t *testing.T, modelName string) *gwmodels.Model {
	t.Helper()
	f.pushOK(t, f.g1, providerItem(t, ImportStatusDeployed, importT0, "r1", "https://api.example.com"))
	item := kindItem(t, kindModel, "chat-"+modelName, modelSpec(modelName, "gemini-on-gw", "sk-target-secret"),
		ImportStatusDeployed, importT0, "r1")
	result := f.pushOK(t, f.g1, item)
	m, err := f.models.GetModel(context.Background(), f.ouID, uuid.MustParse(result.ID))
	require.NoError(t, err)
	return m
}

func TestImportDefaultEndpointFromEachGateway(t *testing.T) {
	f := newModelImportFixture(t)
	ctx := context.Background()

	// Until a gateway pushes it, the default endpoint is placed nowhere.
	before, err := f.svc.GetModelEndpoint(ctx, f.ouID, gwmodels.DefaultModelEndpointHandle)
	require.NoError(t, err)
	assert.Nil(t, before.Endpoint)
	assert.Empty(t, before.Placement)
	assert.Empty(t, before.BaseURLs)

	first := kindItem(t, kindModelEndpoint, "openai", defaultEndpointSpec("/openai/v1"), ImportStatusDeployed, importT0, "r1")
	result := f.pushOK(t, f.g1, first)
	assert.Equal(t, gwmodels.OriginGatewayAPI, result.Origin)

	e := f.endpoint(t, "openai")
	assert.True(t, e.Imported())
	assert.True(t, e.Reserved())
	assert.Equal(t, importedBy, e.CreatedBy)
	assert.True(t, e.Configuration.Security.Enabled, "api-key-auth is the endpoint's API key security")
	assert.Empty(t, e.Configuration.Policies, "api-key-auth is not kept as a policy")
	require.Len(t, e.Configuration.Transformers, 1)
	assert.Equal(t, "anthropic", *e.Configuration.Transformers[0].Template)

	// Another gateway's older push is recorded there but does not rewrite the working copy.
	older := kindItem(t, kindModelEndpoint, "openai", defaultEndpointSpec("/older"), ImportStatusDeployed,
		importT0.Add(-time.Hour), "r0")
	f.pushOK(t, f.g2, older)
	assert.Equal(t, "/openai/v1", f.endpoint(t, "openai").Configuration.Context)

	view, err := f.svc.GetModelEndpoint(ctx, f.ouID, gwmodels.DefaultModelEndpointHandle)
	require.NoError(t, err)
	require.NotNil(t, view.Endpoint)
	assert.Len(t, view.Placement, 2, "deployed on both gateways that pushed it")

	// A newer push, an operator's edit on a gateway, replaces it; the description AMP holds is kept.
	e.Description = "kept"
	require.NoError(t, f.models.UpdateEndpoint(ctx, e))
	newer := kindItem(t, kindModelEndpoint, "openai", defaultEndpointSpec("/openai/v2"), ImportStatusDeployed,
		importT0.Add(time.Hour), "r2")
	f.pushOK(t, f.g2, newer)
	got := f.endpoint(t, "openai")
	assert.Equal(t, "/openai/v2", got.Configuration.Context)
	assert.Equal(t, "kept", got.Description)

	// The list shows it once, first, as the reserved endpoint.
	list, total, err := f.svc.ListModelEndpoints(ctx, f.ouID, nil, 20, 0)
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	require.Len(t, list, 1)
	assert.Equal(t, got.UUID, list[0].Endpoint.UUID)

	// It stays reserved: no write, placement or delete through AMP, by handle or by id.
	_, err = f.svc.UpdateModelEndpoint(ctx, f.ouID, got.UUID.String(), &ModelEndpointInput{Description: "x"})
	assert.ErrorIs(t, err, gwerr.ErrModelEndpointReserved)
	assert.ErrorIs(t, f.svc.DeleteModelEndpoint(ctx, f.ouID, got.UUID.String()), gwerr.ErrModelEndpointReserved)
	_, err = f.deployments.PlaceModelEndpoint(ctx, f.ouID, got.UUID.String(), nil)
	assert.ErrorIs(t, err, gwerr.ErrModelEndpointReserved)
}

func TestImportEndpointRemovalMarksItUndeployed(t *testing.T) {
	f := newModelImportFixture(t)
	f.pushOK(t, f.g1, kindItem(t, kindModelEndpoint, "openai", defaultEndpointSpec("/openai/v1"), ImportStatusDeployed,
		importT0, "r1"))
	e := f.endpoint(t, "openai")

	f.pushOK(t, f.g1, kindItem(t, kindModelEndpoint, "openai", defaultEndpointSpec("/openai/v1"), ImportStatusUndeployed,
		importT0.Add(time.Minute), ""))

	row := f.status(t, f.g1, endpointRef(f.ouID, e.UUID, "openai"))
	require.NotNil(t, row)
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, row.Status)
	f.endpoint(t, "openai") // nothing deleted
}

func TestImportEndpointNamingAnUnknownProviderFails(t *testing.T) {
	f := newModelImportFixture(t)
	spec := defaultEndpointSpec("/partners/v1")
	spec["transformers"] = []any{map[string]any{"provider": "nowhere", "type": "openai-to-anthropic-transformer"}}
	item := kindItem(t, kindModelEndpoint, "partners", spec, ImportStatusDeployed, importT0, "r1")

	results, _ := f.push(t, f.g1, item)

	assert.Equal(t, `transformers[0]: LLM provider "nowhere" does not exist in Agent Manager`, results[item.DPID].Error)
}

func TestImportModelKeepsNoTargetCredential(t *testing.T) {
	f := newModelImportFixture(t)
	m := f.importedModel(t, "chat-a")

	assert.True(t, m.Imported())
	assert.Equal(t, importedBy, m.CreatedBy)
	assert.Equal(t, "chat-a", m.ModelName)
	require.Len(t, m.Targets, 1)
	assert.Equal(t, f.provider(t, "gemini-on-gw").UUID, m.Targets[0].ProviderID)

	row := f.status(t, f.g1, modelRef(f.ouID, m.UUID, m.Configuration.Handle))
	require.NotNil(t, row)
	dep := f.rowDeployment(t, row)
	assert.NotContains(t, string(dep.Content), "sk-target-secret")
	assert.NotContains(t, string(dep.Content), `"auth"`)
}

func TestImportModelNamingAnUnknownProviderFails(t *testing.T) {
	f := newModelImportFixture(t)
	item := kindItem(t, kindModel, "chat-b", modelSpec("chat-b", "nowhere", "k"), ImportStatusDeployed, importT0, "r1")

	results, logs := f.push(t, f.g1, item)

	assert.Equal(t, `targets[0]: LLM provider "nowhere" does not exist in Agent Manager`, results[item.DPID].Error)
	assert.NotContains(t, logs, `"k"`)
}

func TestImportedModelIsTheGateways(t *testing.T) {
	f := newModelImportFixture(t)
	ctx := context.Background()
	m := f.importedModel(t, "chat-c")

	// A save writes only the description.
	view, err := f.svc.UpdateModel(ctx, f.ouID, m.UUID, &ModelInput{Description: "ours", ModelName: "renamed"})
	require.NoError(t, err)
	assert.Equal(t, "ours", view.Model.Description)
	assert.Equal(t, "chat-c", view.Model.ModelName)

	// The placement is the gateway's: an echo changes nothing, a move is refused.
	_, err = f.deployments.PlaceModel(ctx, f.ouID, m.UUID, []string{f.g1.UUID.String()})
	assert.NoError(t, err)
	_, err = f.deployments.PlaceModel(ctx, f.ouID, m.UUID, []string{f.g1.UUID.String(), f.g2.UUID.String()})
	assert.ErrorIs(t, err, gwerr.ErrArtifactReadOnly)

	// Delete waits for the gateway to remove it.
	assert.ErrorIs(t, f.svc.DeleteModel(ctx, f.ouID, m.UUID), gwerr.ErrArtifactDeployed)
	f.pushOK(t, f.g1, kindItem(t, kindModel, "chat-chat-c", modelSpec("chat-c", "gemini-on-gw", "k"),
		ImportStatusUndeployed, importT0.Add(time.Minute), ""))
	require.NoError(t, f.svc.DeleteModel(ctx, f.ouID, m.UUID))
}

func TestImportModelRefusesAHandleAMPCreated(t *testing.T) {
	f := newModelImportFixture(t)
	art := &gwmodels.Artifact{
		UUID: uuid.New(), Handle: "amp-chat", Name: "AMP chat", Version: "v1.0", Kind: gwmodels.KindModel, OUID: f.ouID,
	}
	require.NoError(t, gwrepo.NewArtifactRepo(f.gdb, nil).Create(f.gdb, art))
	item := kindItem(t, kindModel, "amp-chat", modelSpec("amp-chat", "gemini-on-gw", "k"), ImportStatusDeployed,
		importT0, "r1")

	results, _ := f.push(t, f.g1, item)

	assert.Equal(t, ampRefused("amp-chat").Error, results[item.DPID].Error)
}

func TestOpenAIIsReservedForTheDefaultEndpoint(t *testing.T) {
	f := newModelImportFixture(t)

	// A gateway's provider of that name is not imported, and the default endpoint still is.
	provider := kindItem(t, kindLLMProvider, "openai", providerSpec("https://api.openai.com/v1", providerKey),
		ImportStatusDeployed, importT0, "r1")
	endpoint := kindItem(t, kindModelEndpoint, "openai", defaultEndpointSpec("/openai/v1"), ImportStatusDeployed,
		importT0, "r1")
	results, _ := f.push(t, f.g1, provider, endpoint)
	assert.Equal(t, `the name "openai" is reserved for the default model endpoint in Agent Manager; rename the `+
		"gateway's artifact to import it", results[provider.DPID].Error)
	assert.Empty(t, results[endpoint.DPID].Error)
	f.endpoint(t, "openai")

	// Nor can Agent Manager store anything else under it.
	err := gwrepo.NewArtifactRepo(f.gdb, nil).Create(f.gdb, &gwmodels.Artifact{
		UUID: uuid.New(), Handle: "openai", Name: "OpenAI", Version: "v1.0", Kind: gwmodels.KindLLMProvider, OUID: f.ouID,
	})
	assert.ErrorIs(t, err, gwerr.ErrHandleReserved)
}
