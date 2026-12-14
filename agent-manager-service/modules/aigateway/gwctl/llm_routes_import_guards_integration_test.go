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

	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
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

const deployedMessage = "the artifact is still deployed on the gateway that created it; remove it there first"

// pushLLMProxy pushes one LlmProxy named handle into project over the provider, in status, and returns its result.
func pushLLMProxy(t *testing.T, a *intAPI, project, provider, handle, status string, at time.Time) gwsvc.ImportArtifactResult {
	t.Helper()
	cfg, err := json.Marshal(map[string]any{
		"apiVersion": "gateway.api-platform.wso2.com/v1", "kind": "LlmProxy",
		"metadata": map[string]any{
			"name": handle, "annotations": map[string]any{"gateway.api-platform.wso2.com/project-id": project},
		},
		"spec": map[string]any{
			"displayName": "Shop " + handle, "version": "v1.0", "context": "/" + handle,
			"provider": map[string]any{"id": provider, "auth": map[string]any{"type": "api-key", "header": "x-key", "value": "sk-pushed"}},
		},
	})
	require.NoError(t, err)
	dpid := uuid.NewString()
	items := []gwsvc.ImportArtifactRequest{{
		DPID: dpid, Configuration: cfg, Status: status, CreatedAt: at, UpdatedAt: at, DeployedAt: &at,
	}}
	body, ct := importForm(t, "artifacts", importZip(t, items))
	resp := expectInto[gwsvc.ImportArtifactsResponse](t, a.call(http.MethodPost, importPath, body, ct), http.StatusOK)
	require.Equal(t, 1, resp.Total)
	return resp.Artifacts[dpid]
}

// importedLLMProxy is an LLM proxy a gateway created and runs, in a project over a provider of the organization.
func importedLLMProxy(t *testing.T) (a *intAPI, project, provider, handle string) {
	t.Helper()
	a = newINTAPI(t)
	project, handle = unique("proj"), unique("shop")
	dbtest.EnsureProject(t, a.db, a.org, project)
	provider = llmCreateProvider(t, a.routeAPI, unique("prov")).Metadata.Name
	res := pushLLMProxy(t, a, project, provider, handle, gwsvc.ImportStatusDeployed, time.Now().UTC().Add(-time.Hour).Truncate(time.Second))
	require.NotEmpty(t, res.ID, "%+v", res)
	require.Empty(t, res.Error)
	return a, project, provider, handle
}

func TestImportedLLMProxyDescriptionOnly(t *testing.T) {
	a, project, _, handle := importedLLMProxy(t)
	url := llmProxyURL(project, "/"+handle, "")

	// The document as read, with a new description, is accepted and saves only the description.
	edit := expect(t, a.do(http.MethodGet, url, nil), http.StatusOK)
	edit["spec"].(map[string]any)["description"] = "Edited in Agent Control Plane"
	saved := expect(t, a.do(http.MethodPut, url, edit), http.StatusOK)
	assert.Equal(t, "Edited in Agent Control Plane", saved["spec"].(map[string]any)["description"])
	after := expect(t, a.do(http.MethodGet, url, nil), http.StatusOK)
	assert.Equal(t, "Edited in Agent Control Plane", after["spec"].(map[string]any)["description"])

	// A changed gateway list is a change of the gateway's own placement.
	changed := expect(t, a.do(http.MethodGet, url, nil), http.StatusOK)
	changed["spec"].(map[string]any)["gateways"] = []string{}
	body := expect(t, a.do(http.MethodPut, url, changed), http.StatusForbidden)
	assert.Equal(t, "ARTIFACT_READ_ONLY", body["code"])
	assert.Equal(t, readOnlyMessage, body["reason"])
	assert.Equal(t, after, expect(t, a.do(http.MethodGet, url, nil), http.StatusOK), "a refused save changes nothing")
}

func TestImportedLLMProxyLockedFieldsAreRefused(t *testing.T) {
	a, project, _, handle := importedLLMProxy(t)
	url := llmProxyURL(project, "/"+handle, "")
	before := expect(t, a.do(http.MethodGet, url, nil), http.StatusOK)

	for _, field := range []struct {
		key   string
		value any
	}{{"context", "/hijacked"}, {"version", "v9.9"}, {"vhost", "hijack.example.com"}} {
		t.Run(field.key, func(t *testing.T) {
			edit := expect(t, a.do(http.MethodGet, url, nil), http.StatusOK)
			spec := edit["spec"].(map[string]any)
			spec["description"] = "Edited in Agent Control Plane"
			spec[field.key] = field.value

			body := expect(t, a.do(http.MethodPut, url, edit), http.StatusForbidden)

			assert.Equal(t, "ARTIFACT_READ_ONLY", body["code"])
			assert.Equal(t, readOnlyMessage, body["reason"])
			assert.Equal(t, before, expect(t, a.do(http.MethodGet, url, nil), http.StatusOK), "a refused save changes nothing")
		})
	}
}

func TestImportedLLMProxyDeleteWhilePlacedIs409(t *testing.T) {
	a, project, provider, handle := importedLLMProxy(t)
	url := llmProxyURL(project, "/"+handle, "")
	before := expect(t, a.do(http.MethodGet, url, nil), http.StatusOK)

	body := expect(t, a.do(http.MethodDelete, url, nil), http.StatusConflict)

	assert.Equal(t, "ARTIFACT_DEPLOYED", body["code"])
	assert.Equal(t, deployedMessage, body["reason"])
	assert.Equal(t, before, expect(t, a.do(http.MethodGet, url, nil), http.StatusOK), "a refused delete changes nothing")

	res := pushLLMProxy(t, a, project, provider, handle, gwsvc.ImportStatusUndeployed, time.Now().UTC().Truncate(time.Second))
	require.Empty(t, res.Error, "%+v", res)
	rec := a.do(http.MethodDelete, url, nil)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	expect(t, a.do(http.MethodGet, url, nil), http.StatusNotFound)
}

func TestImportedLLMProxyRestoreIs403(t *testing.T) {
	a, project, _, handle := importedLLMProxy(t)
	url := llmProxyURL(project, "/"+handle+"/deployments/restore", "deploymentId="+uuid.NewString()+"&gatewayId="+a.gateway.UUID.String())

	body := expect(t, a.do(http.MethodPost, url, nil), http.StatusForbidden)

	assert.Equal(t, "ARTIFACT_READ_ONLY", body["code"])
	assert.Equal(t, readOnlyMessage, body["reason"])
}

func TestImportedLLMProxyDocumentReportsManaged(t *testing.T) {
	a, project, provider, handle := importedLLMProxy(t)
	own := unique("own")
	llmCreateProxy(t, a.routeAPI, project, provider, own)

	doc := expect(t, a.do(http.MethodGet, llmProxyURL(project, "/"+handle, ""), nil), http.StatusOK)
	managed, _ := doc["status"].(map[string]any)["managed"].(map[string]any)
	require.NotNil(t, managed, "document: %v", doc)
	assert.Equal(t, "ai-gateway", managed["manager"])
	assert.Equal(t, "AI Gateway", managed["managerDisplayName"])
	assert.Equal(t, true, managed["managerActive"])
	assert.Equal(t, a.gateway.Name, managed["sourceLabel"])
	assert.Equal(t, []any{"description"}, managed["editableFields"])

	list := expectInto[map[string]any](t, a.do(http.MethodGet, llmProxyURL(project, "", ""), nil), http.StatusOK)
	byName := map[string]map[string]any{}
	for _, row := range list["list"].([]any) {
		r := row.(map[string]any)
		byName[r["metadata"].(map[string]any)["name"].(string)] = r
	}
	require.Contains(t, byName, handle)
	require.Contains(t, byName, own)
	assert.NotNil(t, byName[handle]["status"].(map[string]any)["managed"])
	if status, ok := byName[own]["status"].(map[string]any); ok {
		assert.Nil(t, status["managed"], "a proxy created here is not managed")
	}
}

// A gateway that imported a proxy owns its copy: deleting the proxy tells neither it nor any other active gateway.
func TestImportedLLMProxyDeleteSendsNoEventToAnyGateway(t *testing.T) {
	a, project, provider, handle := importedLLMProxy(t)
	other := gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleBoth)
	res := pushLLMProxy(t, a, project, provider, handle, gwsvc.ImportStatusUndeployed, time.Now().UTC().Truncate(time.Second))
	require.Empty(t, res.Error, "%+v", res)
	before := eventsTo(t, a, a.gateway, other)

	rec := a.do(http.MethodDelete, llmProxyURL(project, "/"+handle, ""), nil)

	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	assert.Equal(t, before, eventsTo(t, a, a.gateway, other), "no gateway is told to delete the imported proxy")
}

// The control: a proxy created here is deleted on every active gateway, so the assertion above is not vacuous.
func TestLLMProxyCreatedHereDeleteTellsActiveGateways(t *testing.T) {
	a, project, provider, _ := importedLLMProxy(t)
	other := gwtest.Gateway(t, a.db, a.org, gwmodels.GatewayRoleBoth)
	own := unique("own")
	llmCreateProxy(t, a.routeAPI, project, provider, own)
	before := eventsTo(t, a, a.gateway, other)

	rec := a.do(http.MethodDelete, llmProxyURL(project, "/"+own, ""), nil)

	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	after := eventsTo(t, a, a.gateway, other)
	assert.Greater(t, after[a.gateway.Name], before[a.gateway.Name])
	assert.Greater(t, after[other.Name], before[other.Name])
}
