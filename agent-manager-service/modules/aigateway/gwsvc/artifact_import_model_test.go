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

// modelImportFixture is the import fixture with an LLM provider "openai-prov" the pushed Models target.
func modelImportFixture(t *testing.T) *templateFixture {
	t.Helper()
	f := newTemplateFixture(t)
	core := &gwtest.Core{}
	core.AddLLMProvider(f.ouID, modkit.LLMProvider{ID: uuid.NewString(), Handle: "openai-prov"}, "")
	f.svc.providers = gwrepo.NewLLMProviderRepo(db.GetDB(), core)
	return f
}

// modelPushWithPolicy is a pushed Model "gpt" whose one policy is named policy.
func modelPushWithPolicy(t *testing.T, modelName, policy string) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"kind": kindModel, "metadata": map[string]any{"name": "gpt"},
		"spec": map[string]any{
			"displayName": "GPT", "version": "v1.0", "modelName": modelName,
			"targets":  []map[string]any{{"name": "gpt-4o", "provider": "openai-prov"}},
			"policies": []map[string]any{{"name": policy, "version": "v1"}},
		},
	})
	require.NoError(t, err)
	return raw
}

func modelGatewayPolicy(t *testing.T, id string) string {
	t.Helper()
	var cfg gwmodels.ModelGateway
	require.NoError(t, db.GetDB().Where("model_id = ?", id).Take(&cfg).Error)
	require.Len(t, cfg.Policies, 1)
	return cfg.Policies[0].Name
}

// A push with a newer deployedAt replaces the Model and its gateway config; an older one changes neither.
func TestImportModelNewerPushWins(t *testing.T) {
	f := modelImportFixture(t)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)

	first := modelEndpointItem(modelPushWithPolicy(t, "gpt-4o", "first"), ImportStatusDeployed, base)
	resp := f.run(first)
	require.Equal(t, 1, resp.Success, "%+v", resp)
	id := resp.Artifacts[first.DPID].ID
	require.NotEmpty(t, id)
	require.Len(t, f.managed.Applied, 1)

	older := modelEndpointItem(modelPushWithPolicy(t, "gpt-4o-old", "older"), ImportStatusDeployed, base.Add(-time.Minute))
	resp = f.run(older)
	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Equal(t, id, resp.Artifacts[older.DPID].ID)
	require.Len(t, f.managed.Applied, 2)
	assert.Equal(t, modkit.OutcomeStale, f.managed.Applied[1].Result.Outcome, "an older push leaves the core Model alone")
	assert.Equal(t, "first", modelGatewayPolicy(t, id), "and its gateway config")

	newer := modelEndpointItem(modelPushWithPolicy(t, "gpt-4o-new", "newer"), ImportStatusDeployed, base.Add(time.Minute))
	resp = f.run(newer)
	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Equal(t, id, resp.Artifacts[newer.DPID].ID, "the same Model")
	require.Len(t, f.managed.Applied, 3)
	assert.Equal(t, modkit.OutcomeUpdated, f.managed.Applied[2].Result.Outcome)
	spec, ok := f.managed.Applied[2].Spec.(managedv1.ModelSpec)
	require.True(t, ok)
	assert.Equal(t, "gpt-4o-new", spec.ModelName)
	assert.Equal(t, "newer", modelGatewayPolicy(t, id))
	assert.Empty(t, spec.Endpoints, "no endpoints pushed: the core gives it the built-in one")
}

// A push of a removed Model marks it undeployed on that gateway and deletes nothing.
func TestImportModelUndeployedRemovesPlacementOnly(t *testing.T) {
	f := modelImportFixture(t)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	it := modelEndpointItem(modelPushWithPolicy(t, "gpt-4o", "p"), ImportStatusDeployed, at)
	id := f.run(it).Artifacts[it.DPID].ID
	require.NotEmpty(t, id)
	applied := len(f.managed.Applied)

	gone := modelEndpointItem(modelPushWithPolicy(t, "gpt-4o", "p"), ImportStatusUndeployed, at)
	gone.UpdatedAt = at.Add(time.Minute)
	resp := f.run(gone)

	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Equal(t, id, resp.Artifacts[gone.DPID].ID)
	placed, ok := f.placement(t, f.gateway, id)
	require.True(t, ok)
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, placed.Status)
	assert.Len(t, f.managed.Applied, applied, "no core write")
	rows, err := f.managed.List(context.Background(), string(managedv1.Model))
	require.NoError(t, err)
	assert.Len(t, rows, 1, "the managed Model stays")
	assert.Equal(t, "p", modelGatewayPolicy(t, id), "its gateway config stays")
}

// A Model a user created in AMP keeps its handle: a gateway's Model of the same name is refused, and the refusal
// claims nothing.
func TestImportModelRefusesAHandleAMPCreated(t *testing.T) {
	f := modelImportFixture(t)
	f.managed.Clash = map[string]*modkit.ClashError{"model/gpt": {ID: uuid.NewString(), Owner: "user"}}
	it := modelEndpointItem(modelPushWithPolicy(t, "gpt-4o", "p"), ImportStatusDeployed, time.Now().UTC().Add(-time.Minute))

	resp := f.run(it)

	require.Equal(t, 1, resp.Failed, "%+v", resp)
	assert.Equal(t, `an artifact named "gpt" was created in Agent Control Plane; rename the gateway's artifact to import it`,
		resp.Artifacts[it.DPID].Error)
	claim, err := f.imports.Claim(context.Background(), nil, f.ouID, gwmodels.CoreKindModel, "gpt")
	require.NoError(t, err)
	assert.Nil(t, claim)
	assert.Empty(t, f.managed.Applied)

	f.managed.Clash = nil
	removal := modelEndpointItem(modelPushWithPolicy(t, "gpt-4o", "p"), ImportStatusUndeployed, time.Now().UTC())
	resp = f.run(removal)
	require.Equal(t, 1, resp.Success, "%+v", resp)
	assert.Empty(t, f.managed.Applied, "a removal of a Model it never imported changes nothing")
}

// A Model detached in AMP is the user's: later pushes of it are refused and its placements are dropped.
func TestImportModelDetachedDropsPlacements(t *testing.T) {
	f := modelImportFixture(t)
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	first := modelEndpointItem(modelPushWithPolicy(t, "gpt-4o", "p"), ImportStatusDeployed, at)
	id := f.run(first).Artifacts[first.DPID].ID
	require.NotEmpty(t, id)
	f.managed.Clash = map[string]*modkit.ClashError{"model/gpt": {ID: id, Owner: "user"}}

	newer := modelEndpointItem(modelPushWithPolicy(t, "gpt-4o", "p"), ImportStatusDeployed, at.Add(time.Minute))
	resp := f.run(newer)

	require.Equal(t, 1, resp.Failed, "%+v", resp)
	assert.Equal(t, msgDetached, resp.Artifacts[newer.DPID].Error)
	_, ok := f.placement(t, f.gateway, id)
	assert.False(t, ok, "the placement is gone")
	claim, err := f.imports.Claim(context.Background(), nil, f.ouID, gwmodels.CoreKindModel, "gpt")
	require.NoError(t, err)
	require.NotNil(t, claim)
	assert.True(t, claim.Detached)
}
