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
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

// pushTemplate pushes one LlmProviderTemplate named handle and returns its result.
func pushTemplate(t *testing.T, a *intAPI, handle string) gwsvc.ImportArtifactResult {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	cfg, err := json.Marshal(map[string]any{
		"kind": "LlmProviderTemplate", "metadata": map[string]any{"name": handle},
		"spec": map[string]any{
			"displayName": "Gateway template",
			"metadata":    map[string]any{"endpointUrl": "https://llm.example.com"},
			"totalTokens": map[string]any{"location": "payload", "identifier": "$.usage.total"},
		},
	})
	require.NoError(t, err)
	dpid := uuid.NewString()
	items := []gwsvc.ImportArtifactRequest{{
		DPID: dpid, Configuration: cfg, Status: gwsvc.ImportStatusDeployed, CreatedAt: now, UpdatedAt: now,
	}}
	body, ct := importForm(t, "artifacts", importZip(t, items))
	resp := expectInto[gwsvc.ImportArtifactsResponse](t, a.call(http.MethodPost, importPath, body, ct), http.StatusOK)
	require.Equal(t, 1, resp.Success, "%+v", resp)
	return resp.Artifacts[dpid]
}

const readOnlyMessage = "the artifact was created on a gateway, which manages its runtime configuration"

func importedProviderWithID(t *testing.T) (*intAPI, string, string) {
	t.Helper()
	a := newINTAPI(t)
	handle := unique("openai")
	_, res := pushProvider(t, a, handle, time.Now().UTC().Add(-time.Hour).Truncate(time.Second))
	require.NotEmpty(t, res.ID, "%+v", res)
	return a, handle, res.ID
}

func importedProvider(t *testing.T) (*intAPI, string) {
	t.Helper()
	a, handle, _ := importedProviderWithID(t)
	return a, handle
}

func TestImportedProviderGatewayConfigIs403(t *testing.T) {
	a, handle := importedProvider(t)

	before := expect(t, a.do(http.MethodGet, llmProviderGatewayConfigPath(handle), nil), http.StatusOK)

	body := expect(t, a.do(http.MethodPut, llmProviderGatewayConfigPath(handle), map[string]any{"context": "/x"}), http.StatusForbidden)

	assert.Equal(t, "ARTIFACT_READ_ONLY", body["code"])
	assert.Equal(t, readOnlyMessage, body["reason"])
	after := expect(t, a.do(http.MethodGet, llmProviderGatewayConfigPath(handle), nil), http.StatusOK)
	assert.Equal(t, before, after, "a refused save changes nothing")
}

func TestImportedProviderRestoreIs403(t *testing.T) {
	a, handle := importedProvider(t)

	rec := a.do(http.MethodPost, llmDeploymentsPath(handle)+"/restore"+llmDeploymentQuery(uuid.NewString(), a.gateway.UUID.String()), nil)

	body := expect(t, rec, http.StatusForbidden)
	assert.Equal(t, "ARTIFACT_READ_ONLY", body["code"])
	assert.Equal(t, readOnlyMessage, body["reason"])
}

func TestImportedTemplateGatewayConfigIs403(t *testing.T) {
	a := newINTAPI(t)
	handle := unique("tpl")
	pushTemplate(t, a, handle)

	body := expect(t, a.do(http.MethodPut, templateGatewayConfig(handle), map[string]any{}), http.StatusForbidden)

	assert.Equal(t, "ARTIFACT_READ_ONLY", body["code"])
	assert.Equal(t, readOnlyMessage, body["reason"])
}

func TestImportedProviderAPIKeysAllowed(t *testing.T) {
	a, handle := importedProvider(t)

	rec := a.do(http.MethodPost, "/llm-providers/"+handle+"/api-keys", map[string]any{"displayName": "CI key"})

	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
}

func TestReleasedProviderGatewayConfigEditableAndCleaned(t *testing.T) {
	a, handle, id := importedProviderWithID(t)
	expect(t, a.raw(http.MethodPost, "/api/v1/llm-providers/"+handle+"/release", nil), http.StatusOK)

	rec := a.do(http.MethodPut, llmProviderGatewayConfigPath(handle), map[string]any{"context": "/" + handle})

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var rows int64
	require.NoError(t, a.db.Raw(`SELECT COUNT(*) FROM mod_ai_gateway_artifact_deployments d
		JOIN mod_ai_gateway_artifacts x ON x.id = d.artifact_id WHERE x.handle = ? AND x.org_id = ? AND d.name = 'gateway-import'`,
		handle, a.org).Scan(&rows).Error)
	assert.Zero(t, rows, "no import placement is left")
	var status, deployments int64
	require.NoError(t, a.db.Model(&gwmodels.DeploymentStatusRecord{}).Where("artifact_id = ?", id).Count(&status).Error)
	require.NoError(t, a.db.Table("mod_ai_gateway_artifact_deployments").Where("artifact_id = ?", id).Count(&deployments).Error)
	assert.Zero(t, status, "the released provider is not sent back to the gateway that created it")
	assert.Zero(t, deployments)
	_, again := pushProvider(t, a, handle, time.Now().UTC().Truncate(time.Second))
	assert.Equal(t, "released in Agent Control Plane; no longer imported", again.Error)
}

// teardownGateways lists the gateways the recorded teardowns of the provider name.
func teardownGateways(t *testing.T, a *intAPI, providerID string) []string {
	t.Helper()
	var rows []gwsvc.LLMProviderTeardown
	require.NoError(t, a.db.Where("provider_id = ?", providerID).Find(&rows).Error)
	var out []string
	for _, r := range rows {
		out = append(out, r.Gateways...)
	}
	return out
}

func TestDeleteReleasedProviderSendsNoEventToItsGateway(t *testing.T) {
	a, handle, id := importedProviderWithID(t)
	expect(t, a.raw(http.MethodPost, "/api/v1/llm-providers/"+handle+"/release", nil), http.StatusOK)

	rec := a.raw(http.MethodDelete, "/api/v1/llm-providers/"+handle, nil)

	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	assert.NotContains(t, teardownGateways(t, a, id), a.gateway.UUID.String(), "the importing gateway gets no delete")
	var claims, marks int64
	require.NoError(t, a.db.Table("mod_ai_gateway_import_claims").Where("org_id = ? AND core_id = ?", a.org, id).Count(&claims).Error)
	require.NoError(t, a.db.Table("mod_ai_gateway_imported_artifacts").Where("org_id = ? AND core_id = ?", a.org, id).Count(&marks).Error)
	assert.Zero(t, claims, "the import bookkeeping is gone")
	assert.Zero(t, marks)
	_, again := pushProvider(t, a, handle, time.Now().UTC().Truncate(time.Second))
	require.Empty(t, again.Error)
	require.NotEmpty(t, again.ID, "%+v", again)
	doc := expect(t, a.raw(http.MethodGet, "/api/v1/llm-providers/"+handle, nil), http.StatusOK)
	status, _ := doc["status"].(map[string]any)
	assert.NotNil(t, status["managed"], "document: %v", doc)
}

func TestDeleteProviderAfterLearnedReleaseSendsNoEventToItsGateway(t *testing.T) {
	a, handle, id := importedProviderWithID(t)
	expect(t, a.raw(http.MethodPost, "/api/v1/llm-providers/"+handle+"/release", nil), http.StatusOK)
	// A guarded edit makes the module learn of the release and drop the import placement.
	require.Equal(t, http.StatusOK, a.do(http.MethodPut, llmProviderGatewayConfigPath(handle), map[string]any{"context": "/" + handle}).Code)
	var placements int64
	require.NoError(t, a.db.Raw(`SELECT COUNT(*) FROM mod_ai_gateway_artifact_deployments WHERE artifact_id = ? AND name = 'gateway-import'`,
		id).Scan(&placements).Error)
	require.Zero(t, placements, "the module has learned of the release")
	var active bool
	require.NoError(t, a.db.Raw(`SELECT is_active FROM mod_ai_gateway_gateways WHERE id = ?`, a.gateway.UUID).Scan(&active).Error)
	require.True(t, active)

	rec := a.raw(http.MethodDelete, "/api/v1/llm-providers/"+handle, nil)

	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	assert.NotContains(t, teardownGateways(t, a, id), a.gateway.UUID.String(), "the importing gateway gets no delete")
}

func TestDeleteReleasedTemplateHandsBack(t *testing.T) {
	a := newINTAPI(t)
	handle := unique("tpl")
	pushTemplate(t, a, handle)
	expect(t, a.raw(http.MethodPost, "/api/v1/llm-provider-templates/"+handle+"/release", nil), http.StatusOK)
	other := gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleEgress)
	for _, gw := range []uuid.UUID{a.gateway.UUID, other.UUID} {
		require.NoError(t, gwrepo.NewGatewayImportRepo(a.db).RefuseTemplate(context.Background(), nil, a.org, gw, handle))
	}

	rec := a.raw(http.MethodDelete, "/api/v1/llm-provider-templates/"+handle, nil)

	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	var claims, refused int64
	require.NoError(t, a.db.Table("mod_ai_gateway_import_claims").Where("org_id = ? AND handle = ?", a.org, handle).Count(&claims).Error)
	require.NoError(t, a.db.Table("mod_ai_gateway_import_refused_templates").Where("org_id = ? AND template_handle = ?", a.org, handle).Count(&refused).Error)
	assert.Zero(t, claims)
	assert.Zero(t, refused, "the refusals of both gateways are cleared")
	again := pushTemplate(t, a, handle)
	require.Empty(t, again.Error, "%+v", again)
	doc := expect(t, a.raw(http.MethodGet, "/api/v1/llm-provider-templates/"+handle, nil), http.StatusOK)
	status, _ := doc["status"].(map[string]any)
	assert.NotNil(t, status["managed"], "managed again: %v", doc)
}

func TestManagedProviderDeleteRefusedByCore(t *testing.T) {
	a, handle := importedProvider(t)

	body := expect(t, a.raw(http.MethodDelete, "/api/v1/llm-providers/"+handle, nil), http.StatusConflict)

	assert.Equal(t, "MANAGED_BY_MODULE", body["code"])
}
