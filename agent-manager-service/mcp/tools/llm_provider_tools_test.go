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

package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// llmProviderWriteToolSpecs are the specs of the LLM provider write tools and the template tools.
func llmProviderWriteToolSpecs() []toolTestSpec {
	return []toolTestSpec{
		{
			name:                "create_llm_provider",
			toolset:             "llm_provider",
			permissions:         []rbac.Permission{rbac.LLMProviderCreate},
			action:              audit.ActionLLMProviderCreate,
			descriptionKeywords: []string{"llm provider", "template", "console"},
			descriptionMinLen:   40,
			requiredParams:      []string{"provider_id", "display_name", "template"},
			optionalParams:      []string{"description", "upstream_url", "model_providers"},
			testArgs: map[string]any{
				"provider_id": "my-openai", "display_name": "My OpenAI", "template": testTemplateID,
				"description": "team provider", "upstream_url": "https://api.openai.com/v1",
				"model_providers": []any{map[string]any{"id": "openai", "models": []any{map[string]any{"id": "gpt-4o"}}}},
			},
			expectedMethod: "CreateLLMProvider",
			validateCall: func(t *testing.T, args []interface{}) {
				in := args[1].(repositories.LLMProviderInput)
				if args[0] != testOrgName || in.Handle != "my-openai" || in.DisplayName != "My OpenAI" || in.Template != testTemplateID ||
					in.Description != "team provider" || in.Upstream.Main == nil || in.Upstream.Main.URL != "https://api.openai.com/v1" {
					t.Errorf("got %v %+v", args[0], in)
				}
				if in.Upstream.Main.Auth != nil || in.CreatedBy != "" {
					t.Errorf("the tool set auth or the creator itself: %+v", in)
				}
				if string(in.ModelProviders) != `[{"id":"openai","models":[{"id":"gpt-4o"}]}]` {
					t.Errorf("model providers: %s", in.ModelProviders)
				}
			},
		},
		{
			name:                "update_llm_provider",
			toolset:             "llm_provider",
			permissions:         []rbac.Permission{rbac.LLMProviderUpdate},
			action:              audit.ActionLLMProviderUpdate,
			descriptionKeywords: []string{"llm provider", "credential", "console"},
			descriptionMinLen:   40,
			requiredParams:      []string{"provider_id"},
			optionalParams:      []string{"display_name", "description", "upstream_url", "model_providers"},
			testArgs:            map[string]any{"provider_id": testProviderID, "display_name": "Renamed"},
			expectedMethod:      "UpdateLLMProvider",
			validateCall: func(t *testing.T, args []interface{}) {
				in := args[1].(repositories.LLMProviderInput)
				if args[0] != testOrgName || in.Handle != testProviderID || in.DisplayName != "Renamed" {
					t.Errorf("got %v %+v", args[0], in)
				}
			},
		},
		{
			name:                "delete_llm_provider",
			toolset:             "llm_provider",
			permissions:         []rbac.Permission{rbac.LLMProviderDelete},
			action:              routeAction("DELETE /llm-providers/{providerId}", rbac.LLMProviderDelete),
			descriptionKeywords: []string{"delete", "llm provider"},
			descriptionMinLen:   20,
			requiredParams:      []string{"provider_id"},
			testArgs:            map[string]any{"provider_id": testProviderID},
			expectedMethod:      "DeleteLLMProvider",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[0] != testOrgName || args[1] != testProviderID {
					t.Errorf("got %v, want [%q %q]", args, testOrgName, testProviderID)
				}
			},
		},
		{
			name:                "list_llm_provider_templates",
			toolset:             "llm_provider_template",
			permissions:         []rbac.Permission{rbac.LLMProviderTemplateRead},
			action:              audit.Action(rbac.LLMProviderTemplateRead),
			descriptionKeywords: []string{"list", "template"},
			descriptionMinLen:   20,
			optionalParams:      []string{"limit", "offset"},
			testArgs:            map[string]any{"limit": 5, "offset": 1},
			expectedMethod:      "ListLLMProviderTemplates",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[0] != testOrgName || args[1] != int32(5) || args[2] != int32(1) {
					t.Errorf("got %v, want [%q 5 1]", args, testOrgName)
				}
			},
		},
		{
			name:                "get_llm_provider_template",
			toolset:             "llm_provider_template",
			permissions:         []rbac.Permission{rbac.LLMProviderTemplateRead},
			action:              audit.Action(rbac.LLMProviderTemplateRead),
			descriptionKeywords: []string{"template"},
			descriptionMinLen:   20,
			requiredParams:      []string{"template_id"},
			testArgs:            map[string]any{"template_id": testTemplateID},
			expectedMethod:      "GetLLMProviderTemplate",
			validateCall: func(t *testing.T, args []interface{}) {
				if args[0] != testOrgName || args[1] != testTemplateID {
					t.Errorf("got %v, want [%q %q]", args, testOrgName, testTemplateID)
				}
			},
		},
	}
}

// The provider tools read, write or delete as they say.
func TestLLMProviderToolAnnotations(t *testing.T) {
	session, _ := setupTestServer(t)
	res, err := session.ListTools(context.Background(), &gomcp.ListToolsParams{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	byName := map[string]*gomcp.Tool{}
	for _, tool := range res.Tools {
		byName[tool.Name] = tool
	}
	for _, name := range []string{"list_llm_provider_templates", "get_llm_provider_template"} {
		if a := byName[name].Annotations; a == nil || !a.ReadOnlyHint {
			t.Errorf("%s is not marked read-only", name)
		}
	}
	if a := byName["delete_llm_provider"].Annotations; a == nil || a.DestructiveHint == nil || !*a.DestructiveHint || a.ReadOnlyHint {
		t.Error("delete_llm_provider is not marked destructive")
	}
	for _, name := range []string{"create_llm_provider", "update_llm_provider"} {
		if a := byName[name].Annotations; a == nil || a.DestructiveHint == nil || *a.DestructiveHint || a.ReadOnlyHint {
			t.Errorf("%s is not marked a non-destructive write", name)
		}
	}
}

// The template tools are left out when no template service is wired.
func TestLLMProviderTemplateToolsNeedTheirToolset(t *testing.T) {
	toolsets := allToolsets(NewMockToolsetHandler())
	toolsets.LLMProviderTemplateToolset = nil
	res, err := setupTestServerWithToolsets(t, toolsets).ListTools(context.Background(), &gomcp.ListToolsParams{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	for _, tool := range res.Tools {
		if strings.Contains(tool.Name, "template") {
			t.Errorf("%s registered without a template toolset", tool.Name)
		}
	}
}

// No credential field can be passed to the provider tools: the schema refuses it before the service is reached.
func TestLLMProviderToolsRefuseCredentialFields(t *testing.T) {
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"create_llm_provider", map[string]any{"provider_id": "p", "display_name": "P", "template": testTemplateID, "api_key": testSecret}},
		{"create_llm_provider", map[string]any{"provider_id": "p", "display_name": "P", "template": testTemplateID, "auth": map[string]any{"value": testSecret}}},
		{"update_llm_provider", map[string]any{"provider_id": testProviderID, "auth_value": testSecret}},
		{"update_llm_provider", map[string]any{"provider_id": testProviderID, "upstream": map[string]any{"main": map[string]any{"auth": map[string]any{"value": testSecret}}}}},
	} {
		mock := NewMockToolsetHandler()
		res, err := setupTestServerWithMock(t, mock).CallTool(context.Background(), &gomcp.CallToolParams{Name: tc.tool, Arguments: tc.args})
		if err == nil && !res.IsError {
			t.Errorf("%s accepted a credential field: %v", tc.tool, tc.args)
		}
		if len(mock.calls["CreateLLMProvider"])+len(mock.calls["UpdateLLMProvider"]) != 0 {
			t.Errorf("%s: the service was called: %v", tc.tool, mock.calls)
		}
	}
}

// An upstream URL that carries a credential, or is not an http(s) URL, is refused before anything is stored.
func TestLLMProviderToolsRefuseCredentialURLs(t *testing.T) {
	for _, tc := range []struct{ url, want string }{
		{"https://user:pass@api.example.com/v1", "credentials"},
		{"https://api.example.com/v1?api_key=abc", "credentials"},
		{"https://api.example.com/v1#token", "credentials"},
		{"ftp://api.example.com/v1", "http(s)"},
		{"api.example.com/v1", "http(s)"},
		{"  ", "empty"},
	} {
		for _, call := range []struct {
			tool string
			args map[string]any
		}{
			{"create_llm_provider", map[string]any{"provider_id": "p", "display_name": "P", "template": testTemplateID, "upstream_url": tc.url}},
			{"update_llm_provider", map[string]any{"provider_id": testProviderID, "upstream_url": tc.url}},
		} {
			mock := NewMockToolsetHandler()
			text, isErr := callToolWithMock(t, mock, call.tool, call.args)
			if !isErr || !strings.Contains(text, tc.want) {
				t.Errorf("%s with %q: %s", call.tool, tc.url, text)
			}
			if len(mock.calls["CreateLLMProvider"])+len(mock.calls["UpdateLLMProvider"]) != 0 {
				t.Errorf("%s stored %q", call.tool, tc.url)
			}
		}
	}
}

// A created provider whose upstream takes a key it does not have yet says to add the key in the console, and shows
// no credential.
func TestCreateLLMProviderWithoutACredential(t *testing.T) {
	mock := NewMockToolsetHandler()
	text, isErr := callToolWithMock(t, mock, "create_llm_provider", map[string]any{
		"provider_id": "my-openai", "display_name": "My OpenAI", "template": testTemplateID,
	})
	if isErr {
		t.Fatalf("create_llm_provider: %s", text)
	}
	in := lastCall(mock, "CreateLLMProvider")[1].(repositories.LLMProviderInput)
	// The template's URL is checked here and sent as the provider's own; no auth block, so no credential.
	if in.Upstream.Main == nil || in.Upstream.Main.URL != testLLMProviderTemplate().Metadata.EndpointURL || in.Upstream.Main.Auth != nil ||
		in.Upstream.Sandbox != nil || in.ModelProviders != nil {
		t.Errorf("left-out fields were set: %+v", in)
	}
	var out writtenLLMProviderOutput
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("result: %v: %s", err, text)
	}
	if out.ID != "my-openai" || out.UpstreamAuth || !strings.Contains(out.NextStep, "console") {
		t.Errorf("result: %s", text)
	}
}

// A provider whose upstream takes no credential needs no next step.
func TestCreateLLMProviderNeedingNoCredential(t *testing.T) {
	p := llmProviderFrom(repositories.LLMProviderInput{Handle: "local", Upstream: models.LLMProviderUpstream{Main: &models.LLMProviderEndpoint{
		URL: "http://ollama.example.com", Auth: &models.LLMProviderEndpointAuth{Type: "none"},
	}}})
	if out := toWrittenLLMProviderOutput(p); out.NextStep != "" {
		t.Errorf("next step for a provider taking no credential: %q", out.NextStep)
	}
}

func TestCreateLLMProviderValidationAndErrors(t *testing.T) {
	base := func(override map[string]any) map[string]any {
		args := map[string]any{"provider_id": "my-openai", "display_name": "My OpenAI", "template": testTemplateID}
		for k, v := range override {
			args[k] = v
		}
		return args
	}
	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"bad id", base(map[string]any{"provider_id": "My_OpenAI"}), "invalid provider_id"},
		{"blank display name", base(map[string]any{"display_name": " "}), "display_name is required"},
		{"blank template", base(map[string]any{"template": " "}), "list_llm_provider_templates"},
		{"model without id", base(map[string]any{"model_providers": []any{map[string]any{"id": "openai", "models": []any{map[string]any{"id": " "}}}}}), "models[0].id"},
		{"vendor without id", base(map[string]any{"model_providers": []any{map[string]any{"id": ""}}}), "model_providers[0].id"},
	} {
		mock := NewMockToolsetHandler()
		text, isErr := callToolWithMock(t, mock, "create_llm_provider", tc.args)
		if !isErr || !strings.Contains(text, tc.want) {
			t.Errorf("%s: %s", tc.name, text)
		}
		if len(mock.calls["CreateLLMProvider"]) != 0 {
			t.Errorf("%s: the service was called", tc.name)
		}
	}
	for _, tc := range []struct {
		err  error
		want string
	}{
		{utils.ErrLLMProviderExists, "get_llm_provider"},
		{utils.ErrLLMProviderTemplateNotFound, "list_llm_provider_templates"},
		{utils.ErrManagedByModule, "module manages"},
	} {
		mock := NewMockToolsetHandler()
		mock.errs["CreateLLMProvider"] = tc.err
		text, isErr := callToolWithMock(t, mock, "create_llm_provider", base(nil))
		if !isErr || !strings.Contains(text, tc.want) {
			t.Errorf("%v: %s", tc.err, text)
		}
	}
}

// An update keeps the stored credential and every field it was not asked to change: the auth block goes back as
// stored, without a value.
func TestUpdateLLMProviderKeepsTheCredential(t *testing.T) {
	mock := NewMockToolsetHandler()
	stored := testLLMProvider()
	stored.Description, stored.OpenAPI = "stored description", "openapi: 3.0.0"
	stored.Upstream.Sandbox = &models.LLMProviderEndpoint{URL: "https://sandbox.example.com", Auth: &models.LLMProviderEndpointAuth{Type: "api-key", Header: "Authorization", SecretID: stored.Upstream.Main.Auth.SecretID}}
	mock.llmProvider = stored
	text, isErr := callToolWithMock(t, mock, "update_llm_provider", map[string]any{"provider_id": testProviderID, "display_name": "Renamed"})
	if isErr {
		t.Fatalf("update_llm_provider: %s", text)
	}
	in := lastCall(mock, "UpdateLLMProvider")[1].(repositories.LLMProviderInput)
	for name, e := range map[string]*models.LLMProviderEndpoint{"main": in.Upstream.Main, "sandbox": in.Upstream.Sandbox} {
		if e == nil || e.Auth == nil || e.Auth.SecretID == nil || e.Auth.Value != nil || e.Auth.Type != "api-key" || e.Auth.Header != "Authorization" {
			t.Errorf("%s: stored credential not kept: %+v", name, e)
		}
	}
	if in.Upstream.Main.URL != stored.Upstream.Main.URL || in.Description != stored.Description || in.Template != stored.Template ||
		in.OpenAPI != stored.OpenAPI || string(in.ModelProviders) != string(stored.ModelProviders) || in.CreatedBy != "" {
		t.Errorf("unrequested fields changed: %+v", in)
	}
	if in.Upstream.Main == stored.Upstream.Main || in.Upstream.Main.Auth == stored.Upstream.Main.Auth {
		t.Error("the input shares the stored endpoint")
	}
	if strings.Contains(text, "sk-must-never-be-returned") || strings.Contains(text, stored.Upstream.Main.Auth.SecretID.String()) {
		t.Errorf("result discloses a credential: %s", text)
	}
}

// The stored credential would follow a new URL, so the URL of a provider holding one is not changed here; sending
// the stored URL back is no change.
func TestUpdateLLMProviderRefusesToMoveACredential(t *testing.T) {
	mock := NewMockToolsetHandler()
	text, isErr := callToolWithMock(t, mock, "update_llm_provider", map[string]any{"provider_id": testProviderID, "upstream_url": "https://other.example.com/v1"})
	if !isErr || !strings.Contains(text, "console") {
		t.Errorf("moved a credentialed provider: %s", text)
	}
	if len(mock.calls["UpdateLLMProvider"]) != 0 {
		t.Error("the provider was saved")
	}

	mock = NewMockToolsetHandler()
	stored := testLLMProvider()
	stored.Upstream.Main.URL = "https://api.openai.com/v1"
	mock.llmProvider = stored
	if text, isErr := callToolWithMock(t, mock, "update_llm_provider", map[string]any{"provider_id": testProviderID, "upstream_url": "https://api.openai.com/v1"}); isErr {
		t.Errorf("the stored URL was refused: %s", text)
	}
}

// A provider without a credential can move, and its new models replace the stored ones; an empty list clears them.
func TestUpdateLLMProviderWithoutACredential(t *testing.T) {
	mock := NewMockToolsetHandler()
	stored := testLLMProvider()
	stored.Upstream.Main = &models.LLMProviderEndpoint{Ref: "old-ref", Auth: &models.LLMProviderEndpointAuth{Type: "api-key", Header: "Authorization"}}
	mock.llmProvider = stored
	text, isErr := callToolWithMock(t, mock, "update_llm_provider", map[string]any{
		"provider_id": testProviderID, "upstream_url": "https://other.example.com/v1", "description": "",
		"model_providers": []any{map[string]any{"id": "openai", "name": "OpenAI", "models": []any{map[string]any{"id": "gpt-5", "description": "new"}}}},
	})
	if isErr {
		t.Fatalf("update_llm_provider: %s", text)
	}
	in := lastCall(mock, "UpdateLLMProvider")[1].(repositories.LLMProviderInput)
	if m := in.Upstream.Main; m.URL != "https://other.example.com/v1" || m.Ref != "" || m.Auth == nil || m.Auth.Type != "api-key" || in.Description != "" {
		t.Errorf("got %+v %+v", m, in)
	}
	if string(in.ModelProviders) != `[{"id":"openai","models":[{"description":"new","id":"gpt-5"}],"name":"OpenAI"}]` {
		t.Errorf("model providers: %s", in.ModelProviders)
	}

	mock = NewMockToolsetHandler()
	mock.llmProvider = testLLMProvider()
	if text, isErr := callToolWithMock(t, mock, "update_llm_provider", map[string]any{"provider_id": testProviderID, "model_providers": []any{}}); isErr {
		t.Fatalf("update_llm_provider: %s", text)
	}
	if in := lastCall(mock, "UpdateLLMProvider")[1].(repositories.LLMProviderInput); in.ModelProviders != nil {
		t.Errorf("models not cleared: %s", in.ModelProviders)
	}

	// A provider with no main endpoint gets one.
	mock = NewMockToolsetHandler()
	stored = testLLMProvider()
	stored.Upstream.Main = nil
	mock.llmProvider = stored
	if text, isErr := callToolWithMock(t, mock, "update_llm_provider", map[string]any{"provider_id": testProviderID, "upstream_url": "https://other.example.com/v1"}); isErr {
		t.Fatalf("update_llm_provider: %s", text)
	}
	if in := lastCall(mock, "UpdateLLMProvider")[1].(repositories.LLMProviderInput); in.Upstream.Main == nil || in.Upstream.Main.URL != "https://other.example.com/v1" {
		t.Errorf("main endpoint: %+v", in.Upstream.Main)
	}
}

func TestUpdateLLMProviderValidationAndErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"nothing to change", map[string]any{"provider_id": testProviderID}, "give display_name"},
		{"blank id", map[string]any{"provider_id": " ", "display_name": "x"}, "list_llm_providers"},
		{"blank display name", map[string]any{"provider_id": testProviderID, "display_name": " "}, "display_name cannot be empty"},
		{"unknown provider", map[string]any{"provider_id": "nope", "display_name": "x"}, "list_llm_providers"},
		{"model without id", map[string]any{"provider_id": testProviderID, "model_providers": []any{map[string]any{"id": ""}}}, "model_providers[0].id"},
	} {
		mock := NewMockToolsetHandler()
		text, isErr := callToolWithMock(t, mock, "update_llm_provider", tc.args)
		if !isErr || !strings.Contains(text, tc.want) {
			t.Errorf("%s: %s", tc.name, text)
		}
		if len(mock.calls["UpdateLLMProvider"]) != 0 {
			t.Errorf("%s: the provider was saved", tc.name)
		}
	}
	mock := NewMockToolsetHandler()
	mock.errs["UpdateLLMProvider"] = utils.ErrManagedFieldLocked
	if text, isErr := callToolWithMock(t, mock, "update_llm_provider", map[string]any{"provider_id": testProviderID, "display_name": "x"}); !isErr || !strings.Contains(text, "module manages") {
		t.Errorf("managed provider: %s", text)
	}
}

func TestDeleteLLMProvider(t *testing.T) {
	mock := NewMockToolsetHandler()
	text, isErr := callToolWithMock(t, mock, "delete_llm_provider", map[string]any{"provider_id": testProviderID})
	if isErr || !strings.Contains(text, `"deleted":true`) {
		t.Errorf("delete_llm_provider: %s", text)
	}
	if text, isErr := callToolWithMock(t, mock, "delete_llm_provider", map[string]any{"provider_id": " "}); !isErr || !strings.Contains(text, "list_llm_providers") {
		t.Errorf("blank id: %s", text)
	}
	for _, tc := range []struct {
		err  error
		want string
	}{
		{utils.ErrLLMProviderNotFound, "list_llm_providers"},
		// A module's refusal is written for the caller; anything else is not shown.
		{&modkit.Error{Status: 409, Message: "LLM provider \"p\" is used by 1 LLM proxy(ies): px; delete them first"}, "delete them first"},
		{errors.New("pq: relation llm_providers is locked"), "failed on the server"},
	} {
		mock := NewMockToolsetHandler()
		mock.errs["DeleteLLMProvider"] = tc.err
		if text, isErr := callToolWithMock(t, mock, "delete_llm_provider", map[string]any{"provider_id": testProviderID}); !isErr || !strings.Contains(text, tc.want) {
			t.Errorf("%v: %s", tc.err, text)
		}
	}
}

// The template tools show a template's defaults, never its inline specification or a credential in a URL.
func TestLLMProviderTemplateTools(t *testing.T) {
	session, _ := setupTestServer(t)
	text, isErr := callToolOn(t, session, "list_llm_provider_templates", map[string]any{})
	if isErr || !strings.Contains(text, `"id":"openai"`) || !strings.Contains(text, `"auth_type":"api-key"`) || !strings.Contains(text, `"built_in":true`) {
		t.Errorf("list_llm_provider_templates: %s", text)
	}
	text, isErr = callToolOn(t, session, "get_llm_provider_template", map[string]any{"template_id": testTemplateID})
	if isErr || !strings.Contains(text, "openai.yaml") {
		t.Errorf("get_llm_provider_template: %s", text)
	}
	for _, leak := range []string{"must-never-be-returned", "openapi: 3.0.0", "Bearer"} {
		if strings.Contains(text, leak) {
			t.Errorf("get_llm_provider_template returned %q: %s", leak, text)
		}
	}
	if text, isErr := callToolOn(t, session, "get_llm_provider_template", map[string]any{"template_id": "nope"}); !isErr || !strings.Contains(text, "list_llm_provider_templates") {
		t.Errorf("unknown template: %s", text)
	}
	if text, isErr := callToolOn(t, session, "get_llm_provider_template", map[string]any{"template_id": " "}); !isErr || !strings.Contains(text, "template_id is required") {
		t.Errorf("blank template: %s", text)
	}
	mock := NewMockToolsetHandler()
	mock.errs["ListLLMProviderTemplates"] = utils.ErrOrganizationNotFound
	if text, isErr := callToolWithMock(t, mock, "list_llm_provider_templates", map[string]any{}); !isErr || !strings.Contains(text, "Re-authenticate") {
		t.Errorf("list error: %s", text)
	}
}

// A template whose default URL would not be accepted as upstream_url is not used as the provider's URL unchecked.
func TestCreateLLMProviderChecksTheTemplateURL(t *testing.T) {
	for _, bad := range []string{"https://api.example.com/v1?api_key=sk-must-never-be-returned", "ftp://api.example.com/v1"} {
		template := testLLMProviderTemplate()
		template.Metadata.EndpointURL = bad
		mock := NewMockToolsetHandler()
		mock.llmTemplate = template
		text, isErr := callToolWithMock(t, mock, "create_llm_provider", map[string]any{
			"provider_id": "my-openai", "display_name": "My OpenAI", "template": testTemplateID,
		})
		if !isErr || !strings.Contains(text, "upstream_url") || strings.Contains(text, "sk-must-never-be-returned") {
			t.Errorf("%s: %s", bad, text)
		}
		if len(mock.calls["CreateLLMProvider"]) != 0 {
			t.Errorf("%s was stored", bad)
		}
		// An upstream_url of its own makes the template's unused.
		mock = NewMockToolsetHandler()
		mock.llmTemplate = template
		if text, isErr := callToolWithMock(t, mock, "create_llm_provider", map[string]any{
			"provider_id": "my-openai", "display_name": "My OpenAI", "template": testTemplateID, "upstream_url": "https://api.example.com/v1",
		}); isErr {
			t.Errorf("with upstream_url: %s", text)
		}
	}
}
