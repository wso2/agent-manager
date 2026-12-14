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

package tests

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/tests/apitestutils"
	"github.com/wso2/agent-manager/agent-manager-service/wiring"
)

// manage records the AI Gateway as the manager of the row, as an import does.
func manage(t *testing.T, org, kind, id string) {
	t.Helper()
	require.NoError(t, db.GetDB().Create(&models.ManagedResource{
		Kind: kind, ResourceID: uuid.MustParse(id), OrgID: uuid.MustParse(org), Manager: aigateway.Name,
		SourceLabel: "prod-eu", Revision: 1, UpdatedAt: time.Now().UTC(),
	}).Error)
}

func managedProvider(t *testing.T, app http.Handler, org, handle string) apiv1.LlmProviderDocument {
	t.Helper()
	doc := decodeAs[apiv1.LlmProviderDocument](t, mustCall(t, app, http.StatusCreated, http.MethodPost, providersPath(""),
		providerDocument(handle, "Imported", "openai", apiKeyEndpoint("https://api.openai.com/v1", "Bearer sk-1"), nil)))
	manage(t, org, models.ManagedKindLLMProvider, *doc.Metadata.Uid)
	return doc
}

func TestManagedProviderReportsStatus(t *testing.T) {
	app, org := providersApp(t)
	managedProvider(t, app, org, "imported")
	mustCall(t, app, http.StatusCreated, http.MethodPost, providersPath(""),
		providerDocument("users", "Users", "openai", apiKeyEndpoint("https://api.openai.com/v1", "Bearer sk-2"), nil))

	got := decodeAs[apiv1.LlmProviderDocument](t, mustCall(t, app, http.StatusOK, http.MethodGet, providersPath("/imported"), nil))
	require.NotNil(t, got.Status)
	require.NotNil(t, got.Status.Managed)
	assert.Equal(t, apiv1.ManagedStatus{
		Manager: aigateway.Name, ManagerDisplayName: "AI Gateway", ManagerActive: false, SourceLabel: "prod-eu",
		EditableFields: []string{"description"},
	}, *got.Status.Managed, "the gateway is compiled in and off: still locked, reported inactive")

	users := decodeAs[apiv1.LlmProviderDocument](t, mustCall(t, app, http.StatusOK, http.MethodGet, providersPath("/users"), nil))
	assert.Nil(t, users.Status.Managed, "a user's provider is not managed")

	list := decodeAs[apiv1.LLMProviderListResponse](t, mustCall(t, app, http.StatusOK, http.MethodGet, providersPath(""), nil))
	byName := map[string]*apiv1.ManagedStatus{}
	for _, d := range list.List {
		byName[d.Metadata.Name] = d.Status.Managed
	}
	assert.NotNil(t, byName["imported"])
	assert.Nil(t, byName["users"])
}

func TestManagedProviderAllowsOnlyDescriptionEdits(t *testing.T) {
	app, org := providersApp(t)
	managedProvider(t, app, org, "locked")

	body := mustCall(t, app, http.StatusConflict, http.MethodPut, providersPath("/locked"),
		providerDocument("locked", "Renamed", "openai", apiKeyEndpoint("https://api.openai.com/v1", "***REDACTED***"), nil))
	e := decodeAs[apiError](t, body)
	assert.Equal(t, "MANAGED_FIELD_LOCKED", e.Code)
	assert.Contains(t, e.Message+e.Reason, "displayName")

	body = mustCall(t, app, http.StatusConflict, http.MethodPut, providersPath("/locked"),
		providerDocument("locked", "Imported", "openai", apiKeyEndpoint("https://api.openai.com/v1", "Bearer sk-new"), nil))
	assert.Equal(t, "MANAGED_FIELD_LOCKED", decodeAs[apiError](t, body).Code, "a new credential is a change")

	edit := providerDocument("locked", "Imported", "openai", apiKeyEndpoint("https://api.openai.com/v1", "***REDACTED***"), nil)
	edit["spec"].(map[string]any)["description"] = "a user's note"
	got := decodeAs[apiv1.LlmProviderDocument](t, mustCall(t, app, http.StatusOK, http.MethodPut, providersPath("/locked"), edit))
	assert.Equal(t, "a user's note", *got.Spec.Description)
	assert.NotNil(t, got.Status.Managed)
}

func TestManagedProviderDeleteIsRefusedUntilReleased(t *testing.T) {
	app, org := providersApp(t)
	managedProvider(t, app, org, "held")

	e := decodeAs[apiError](t, mustCall(t, app, http.StatusConflict, http.MethodDelete, providersPath("/held"), nil))
	assert.Equal(t, "MANAGED_BY_MODULE", e.Code)

	got := decodeAs[apiv1.LlmProviderDocument](t, mustCall(t, app, http.StatusOK, http.MethodPost, providersPath("/held/release"), nil))
	assert.Nil(t, got.Status.Managed, "released: a user's provider now")
	mustCall(t, app, http.StatusNotFound, http.MethodPost, providersPath("/held/release"), nil)
	mustCall(t, app, http.StatusNoContent, http.MethodDelete, providersPath("/held"), nil)
}

func TestReleaseNeedsTheDeletePermission(t *testing.T) {
	aigateway.SetCurrent(nil)
	org, handle := freshOrg()
	// Clone: adminScopes returns the shared administrator role, which DeleteFunc would change for later tests.
	scopes := slices.DeleteFunc(slices.Clone(adminScopes()), func(p rbac.Permission) bool { return p == rbac.LLMProviderDelete })
	app, _ := apitestutils.MakeAppClientOn(t, wiring.TestClients{
		PlatformRepository: repositories.NewPlatformRepo(db.GetDB()),
		SecretMgmtClient:   apitestutils.CreateMockSecretManagementClient(),
	}, signedIn(org, handle, scopes), []string{aigateway.Name}, nil)
	managedProvider(t, app, org, "guarded")
	mustCall(t, app, http.StatusForbidden, http.MethodPost, providersPath("/guarded/release"), nil)
}

// A module stores its empty lists as [] and model entries with empty fields; the document a user gets back leaves
// those out. Saving that document with only a new description must not count them as changed.
func TestManagedRowsTakeADescriptionEditOfTheirOwnDocument(t *testing.T) {
	app, org := mcpServersApp(t, "")
	srv := decodeAs[apiv1.McpServerDocument](t, mustCall(t, app, http.StatusCreated, http.MethodPost, mcpServersPath(""),
		mcpServerDocument("synced", "Synced", "https://mcp.example.com/mcp", nil)))
	manage(t, org, models.ManagedKindMCPServer, *srv.Metadata.Uid)
	require.NoError(t, db.GetDB().Table("mcp_servers").Where("id = ?", *srv.Metadata.Uid).
		Updates(map[string]any{
			"tools": []byte("[]"), "prompts": []byte("[]"), "resources": []byte("[]"), "server_info": []byte("{}"),
		}).Error)
	doc := decodeAs[apiv1.McpServerDocument](t, mustCall(t, app, http.StatusOK, http.MethodGet, mcpServersPath("/synced"), nil))
	note := "a user's note"
	doc.Spec.Description = &note
	got := decodeAs[apiv1.McpServerDocument](t, mustCall(t, app, http.StatusOK, http.MethodPut, mcpServersPath("/synced"), doc))
	assert.Equal(t, note, *got.Spec.Description)

	papp, porg := providersApp(t)
	p := managedProvider(t, papp, porg, "synced")
	require.NoError(t, db.GetDB().Table("llm_providers").Where("id = ?", *p.Metadata.Uid).
		Update("model_providers", []byte(`[{"id":"openai","name":"OpenAI","models":[]}]`)).Error)
	pdoc := decodeAs[apiv1.LlmProviderDocument](t, mustCall(t, papp, http.StatusOK, http.MethodGet, providersPath("/synced"), nil))
	pdoc.Spec.Description = &note
	gotP := decodeAs[apiv1.LlmProviderDocument](t, mustCall(t, papp, http.StatusOK, http.MethodPut, providersPath("/synced"), pdoc))
	assert.Equal(t, note, *gotP.Spec.Description)
}

// serverInfo is locked: the module writes it, so a user's PUT may not change it.
func TestManagedMCPServerInfoIsLocked(t *testing.T) {
	app, org := mcpServersApp(t, "")
	srv := decodeAs[apiv1.McpServerDocument](t, mustCall(t, app, http.StatusCreated, http.MethodPost, mcpServersPath(""),
		mcpServerDocument("info", "Info", "https://mcp.example.com/mcp", nil)))
	manage(t, org, models.ManagedKindMCPServer, *srv.Metadata.Uid)
	doc := decodeAs[apiv1.McpServerDocument](t, mustCall(t, app, http.StatusOK, http.MethodGet, mcpServersPath("/info"), nil))
	doc.Spec.ServerInfo = map[string]any{"name": "spoofed"}
	e := decodeAs[apiError](t, mustCall(t, app, http.StatusConflict, http.MethodPut, mcpServersPath("/info"), doc))
	assert.Equal(t, "MANAGED_FIELD_LOCKED", e.Code)
	assert.Contains(t, e.Message+e.Reason, "serverInfo")
}

func TestManagedMCPServerAndTemplateAreLockedAndReleased(t *testing.T) {
	app, org := mcpServersApp(t, "")
	srv := decodeAs[apiv1.McpServerDocument](t, mustCall(t, app, http.StatusCreated, http.MethodPost, mcpServersPath(""),
		mcpServerDocument("imported", "Imported", "https://mcp.example.com/mcp", nil)))
	manage(t, org, models.ManagedKindMCPServer, *srv.Metadata.Uid)
	got := decodeAs[apiv1.McpServerDocument](t, mustCall(t, app, http.StatusOK, http.MethodGet, mcpServersPath("/imported"), nil))
	require.NotNil(t, got.Status.Managed)
	assert.Equal(t, "MANAGED_FIELD_LOCKED", decodeAs[apiError](t, mustCall(t, app, http.StatusConflict, http.MethodPut,
		mcpServersPath("/imported"), mcpServerDocument("imported", "Imported", "https://other.example.com/mcp", nil))).Code)
	assert.Equal(t, "MANAGED_BY_MODULE", decodeAs[apiError](t, mustCall(t, app, http.StatusConflict, http.MethodDelete,
		mcpServersPath("/imported"), nil)).Code)
	mustCall(t, app, http.StatusOK, http.MethodPost, mcpServersPath("/imported/release"), nil)
	mustCall(t, app, http.StatusNoContent, http.MethodDelete, mcpServersPath("/imported"), nil)

	tmpl := decodeAs[apiv1.LlmProviderTemplateDocument](t, mustCall(t, app, http.StatusCreated, http.MethodPost, templatesPath(""),
		templateDocument("imported", "Imported", map[string]any{"endpointUrl": "https://llm.example.com"})))
	manage(t, org, models.ManagedKindLLMProviderTemplate, *tmpl.Metadata.Uid)
	gotT := decodeAs[apiv1.LlmProviderTemplateDocument](t, mustCall(t, app, http.StatusOK, http.MethodGet, templatesPath("/imported"), nil))
	require.NotNil(t, gotT.Status.Managed)
	assert.Equal(t, "MANAGED_FIELD_LOCKED", decodeAs[apiError](t, mustCall(t, app, http.StatusConflict, http.MethodPut,
		templatesPath("/imported"), templateDocument("imported", "Renamed", map[string]any{"endpointUrl": "https://llm.example.com"}))).Code)
	assert.Equal(t, "MANAGED_BY_MODULE", decodeAs[apiError](t, mustCall(t, app, http.StatusConflict, http.MethodDelete,
		templatesPath("/imported"), nil)).Code)
	mustCall(t, app, http.StatusOK, http.MethodPost, templatesPath("/imported/release"), nil)
	mustCall(t, app, http.StatusNoContent, http.MethodDelete, templatesPath("/imported"), nil)
}
