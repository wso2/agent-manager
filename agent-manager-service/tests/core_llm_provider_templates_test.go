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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv2"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/tests/apitestutils"
	"github.com/wso2/agent-manager/agent-manager-service/wiring"
)

// builtInTemplates are the templates every organization has.
var builtInTemplates = []string{"openai", "anthropic", "awsbedrock", "azure-openai", "azureai-foundry", "gemini", "mistralai"}

// templatesApp is the API with the AI Gateway compiled in and on as on says,
// signed in as an admin of a fresh organization.
func templatesApp(t *testing.T, on []string) http.Handler {
	t.Helper()
	aigateway.SetCurrent(nil)
	org, handle := freshOrg()
	app, _ := apitestutils.MakeAppClientOn(t, wiring.TestClients{
		PlatformRepository: repositories.NewPlatformRepo(db.GetDB()),
		SecretMgmtClient:   apitestutils.CreateMockSecretManagementClient(),
	}, signedIn(org, handle, adminScopes()), []string{aigateway.Name}, on)
	return app
}

func templatesPath(suffix string) string { return "/api/v1/llm-provider-templates" + suffix }

func templateDocument(handle, displayName string, metadata map[string]any) map[string]any {
	spec := map[string]any{"displayName": displayName}
	if metadata != nil {
		spec["metadata"] = metadata
	}
	return map[string]any{
		"apiVersion": "ai-control-plane.choreolabs.com/v1",
		"kind":       "LlmProviderTemplate",
		"metadata":   map[string]any{"name": handle},
		"spec":       spec,
	}
}

// With the gateway off, templates are the core's: the built-ins are listed,
// and an org template is created, read, changed and deleted. Only the
// template's gateway settings are the gateway's, and answer 501.
func TestCoreTemplatesWithGatewayOff(t *testing.T) {
	app := templatesApp(t, nil)

	list := decodeAs[apiv2.LLMProviderTemplateListResponse](t, mustCall(t, app, http.StatusOK, http.MethodGet, templatesPath(""), nil))
	names := make([]string, 0, len(list.List))
	for _, d := range list.List {
		names = append(names, d.Metadata.Name)
	}
	assert.ElementsMatch(t, builtInTemplates, names)
	require.NotNil(t, list.Pagination.Total)
	assert.EqualValues(t, len(builtInTemplates), *list.Pagination.Total)

	openai := decodeAs[apiv2.LlmProviderTemplateDocument](t, mustCall(t, app, http.StatusOK, http.MethodGet, templatesPath("/openai"), nil))
	assert.Equal(t, "OpenAI", openai.Spec.DisplayName)
	require.NotNil(t, openai.Spec.Metadata)
	assert.Equal(t, "https://api.openai.com/v1", openai.Spec.Metadata.GetEndpointUrl())
	assert.Equal(t, "Authorization", openai.Spec.Metadata.Auth.GetHeader())
	assert.Equal(t, "Bearer ", openai.Spec.Metadata.Auth.GetValuePrefix())

	created := decodeAs[apiv2.LlmProviderTemplateDocument](t, mustCall(t, app, http.StatusCreated, http.MethodPost, templatesPath(""),
		templateDocument("inhouse", "In-house", map[string]any{
			"endpointUrl": "https://llm.internal/v1",
			"auth":        map[string]any{"type": "api-key", "header": "x-key"},
		})))
	assert.Equal(t, "inhouse", created.Metadata.Name)
	assert.NotEmpty(t, created.Metadata.GetUid())
	assert.Equal(t, "https://llm.internal/v1", created.Spec.Metadata.GetEndpointUrl())

	status, body := call(t, app, http.MethodPost, templatesPath(""), templateDocument("inhouse", "Again", nil))
	assert.Equal(t, http.StatusConflict, status, string(body))

	got := decodeAs[apiv2.LlmProviderTemplateDocument](t, mustCall(t, app, http.StatusOK, http.MethodGet, templatesPath("/inhouse"), nil))
	assert.Equal(t, "In-house", got.Spec.DisplayName)
	assert.Equal(t, "x-key", got.Spec.Metadata.Auth.GetHeader())

	list = decodeAs[apiv2.LLMProviderTemplateListResponse](t, mustCall(t, app, http.StatusOK, http.MethodGet, templatesPath(""), nil))
	assert.EqualValues(t, len(builtInTemplates)+1, *list.Pagination.Total)
	assert.Equal(t, "inhouse", list.List[len(list.List)-1].Metadata.Name, "org templates follow the built-ins")

	updated := decodeAs[apiv2.LlmProviderTemplateDocument](t, mustCall(t, app, http.StatusOK, http.MethodPut, templatesPath("/inhouse"),
		templateDocument("inhouse", "In-house v2", map[string]any{"endpointUrl": "https://llm.internal/v2"})))
	assert.Equal(t, "In-house v2", updated.Spec.DisplayName)
	assert.Equal(t, "https://llm.internal/v2", updated.Spec.Metadata.GetEndpointUrl())
	assert.Nil(t, updated.Spec.Metadata.Auth, "a PUT replaces the spec")

	status, body = call(t, app, http.MethodGet, templatesPath("/openai/gateway-config"), nil)
	assert.Equal(t, http.StatusNotImplemented, status, string(body))

	mustCall(t, app, http.StatusNoContent, http.MethodDelete, templatesPath("/inhouse"), nil)
	status, body = call(t, app, http.MethodGet, templatesPath("/inhouse"), nil)
	assert.Equal(t, http.StatusNotFound, status, string(body))
}

// Built-in templates ship with the server: they cannot be changed, deleted
// or shadowed by an org template.
func TestBuiltInTemplatesAreReadOnly(t *testing.T) {
	app := templatesApp(t, nil)

	for _, tc := range []struct {
		method string
		body   any
	}{
		{http.MethodPut, templateDocument("openai", "Mine", nil)},
		{http.MethodDelete, nil},
	} {
		status, body := call(t, app, tc.method, templatesPath("/openai"), tc.body)
		require.Equal(t, http.StatusConflict, status, "%s: %s", tc.method, body)
		assert.Equal(t, "TEMPLATE_READ_ONLY", errorOf(t, body).Code, tc.method)
	}

	status, body := call(t, app, http.MethodPost, templatesPath(""), templateDocument("openai", "Mine", nil))
	require.Equal(t, http.StatusConflict, status, string(body))
	assert.Equal(t, "TEMPLATE_READ_ONLY", errorOf(t, body).Code)
}

// Template writes refuse bad requests with the matching status, and the list pages.
func TestCoreTemplatesRefusals(t *testing.T) {
	app := templatesApp(t, nil)
	mustCall(t, app, http.StatusCreated, http.MethodPost, templatesPath(""), templateDocument("dup", "Dup", nil))
	wrongKind := templateDocument("x", "x", nil)
	wrongKind["kind"] = "LlmProvider"

	for _, tc := range []struct {
		name, method, path string
		body               any
		status             int
		code               string
	}{
		{"malformed body", http.MethodPost, "", "{", http.StatusBadRequest, ""},
		{"wrong kind", http.MethodPost, "", wrongKind, http.StatusBadRequest, ""},
		{"no display name", http.MethodPost, "", templateDocument("x", "", nil), http.StatusBadRequest, ""},
		{"bad handle", http.MethodPost, "", templateDocument("bad handle!", "x", nil), http.StatusBadRequest, "VALIDATION_ERROR"},
		{"taken handle", http.MethodPost, "", templateDocument("dup", "Again", nil), http.StatusConflict, "LLM_PROVIDER_TEMPLATE_ALREADY_EXISTS"},
		{"name mismatch", http.MethodPut, "/dup", templateDocument("other", "x", nil), http.StatusBadRequest, ""},
		{"update missing", http.MethodPut, "/missing", templateDocument("missing", "x", nil), http.StatusNotFound, "LLM_PROVIDER_TEMPLATE_NOT_FOUND"},
		{"delete missing", http.MethodDelete, "/missing", nil, http.StatusNotFound, "LLM_PROVIDER_TEMPLATE_NOT_FOUND"},
		{"get bad handle", http.MethodGet, "/bad%20handle", nil, http.StatusBadRequest, "VALIDATION_ERROR"},
		{"bad limit", http.MethodGet, "?limit=0", nil, http.StatusBadRequest, ""},
		{"bad offset", http.MethodGet, "?offset=-1", nil, http.StatusBadRequest, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, body := call(t, app, tc.method, templatesPath(tc.path), tc.body)
			require.Equal(t, tc.status, status, string(body))
			if tc.code != "" {
				assert.Equal(t, tc.code, errorOf(t, body).Code)
			}
		})
	}

	page := decodeAs[apiv2.LLMProviderTemplateListResponse](t, mustCall(t, app, http.StatusOK, http.MethodGet,
		templatesPath("?limit=2&offset=6"), nil))
	require.Len(t, page.List, 2)
	assert.Equal(t, "mistralai", page.List[0].Metadata.Name)
	assert.Equal(t, "dup", page.List[1].Metadata.Name)
	assert.EqualValues(t, len(builtInTemplates)+1, *page.Pagination.Total)
}

// An uploaded specification is stored with the template and returned when the template is read, but a list leaves
// it out, and a PUT without it clears it.
func TestTemplateKeepsAnUploadedSpecification(t *testing.T) {
	app := templatesApp(t, nil)
	const spec = "openapi: 3.0.0\ninfo:\n  title: Acme\n  version: '1'\npaths: {}\n"

	created := decodeAs[apiv2.LlmProviderTemplateDocument](t, mustCall(t, app, http.StatusCreated, http.MethodPost, templatesPath(""),
		templateDocument("acme", "Acme", map[string]any{"endpointUrl": "https://api.acme.example/v1", "openapi": spec})))
	assert.Equal(t, spec, created.Spec.Metadata.GetOpenapi())

	got := decodeAs[apiv2.LlmProviderTemplateDocument](t, mustCall(t, app, http.StatusOK, http.MethodGet, templatesPath("/acme"), nil))
	assert.Equal(t, spec, got.Spec.Metadata.GetOpenapi())

	list := decodeAs[apiv2.LLMProviderTemplateListResponse](t, mustCall(t, app, http.StatusOK, http.MethodGet, templatesPath(""), nil))
	for _, d := range list.List {
		if d.Metadata.Name == "acme" {
			assert.Equal(t, "https://api.acme.example/v1", d.Spec.Metadata.GetEndpointUrl())
			assert.False(t, d.Spec.Metadata.HasOpenapi(), "a list leaves the specification out")
		}
	}

	mustCall(t, app, http.StatusOK, http.MethodPut, templatesPath("/acme"),
		templateDocument("acme", "Acme", map[string]any{"endpointUrl": "https://api.acme.example/v1"}))
	got = decodeAs[apiv2.LlmProviderTemplateDocument](t, mustCall(t, app, http.StatusOK, http.MethodGet, templatesPath("/acme"), nil))
	assert.False(t, got.Spec.Metadata.HasOpenapi(), "a PUT replaces the spec")
}
