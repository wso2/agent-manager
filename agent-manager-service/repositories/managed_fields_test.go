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

package repositories

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/models"
)

// Every field a user's update of a managed row can carry is either compared by the kind's change check (locked),
// the description (editable), or not a user-editable value at all (identity). A field added to an input fails here
// until it is classified, and a locked one is then added to the change check.
func TestEveryManagedInputFieldIsClassified(t *testing.T) {
	// Project is fixed once the row is made: an update cannot change it, managed or not. ExpectedUpdatedAt is the
	// revision an update was built from, a condition on the write rather than a value it stores.
	identity := []string{"Handle", "CreatedBy", "Project", "ExpectedUpdatedAt"}
	editable := []string{"Description"}
	for _, c := range []struct {
		input  any
		locked []string
	}{
		{LLMProviderInput{}, []string{"DisplayName", "Template", "Upstream", "ModelProviders", "OpenAPI"}},
		{MCPServerInput{}, []string{
			"DisplayName", "Upstream", "SpecVersions", "Tools", "Prompts", "Resources", "ServerInfo",
		}},
		{LLMProviderTemplateInput{}, []string{"DisplayName", "Metadata"}},
	} {
		typ := reflect.TypeOf(c.input)
		for i := range typ.NumField() {
			name := typ.Field(i).Name
			classified := slices.Contains(identity, name) || slices.Contains(editable, name) || slices.Contains(c.locked, name)
			assert.True(t, classified, "%s.%s is neither locked, editable nor identity", typ.Name(), name)
		}
	}
}

func TestJSONEqual(t *testing.T) {
	for _, c := range []struct {
		name  string
		a, b  string
		equal bool
	}{
		{"absent and empty list", "", "[]", true},
		{"null and empty object", "null", "{}", true},
		{"key order", `{"a":1,"b":2}`, `{"b":2,"a":1}`, true},
		{"an empty string inside a schema counts", `[{"inputSchema":{"const":""}}]`, `[{"inputSchema":{}}]`, false},
		{"an empty list inside a value counts", `[{"models":[]}]`, `[{}]`, false},
		{"large integers are not rounded", `{"const":9007199254740993}`, `{"const":9007199254740992}`, false},
		{"a number spelled differently is the same number", `[{"minimum":1.0,"max":1e2}]`, `[{"minimum":1,"max":100}]`, true},
		{"different numbers differ", `{"minimum":1.5}`, `{"minimum":1}`, false},
		{"a number is not a string", `{"const":"1"}`, `{"const":1}`, false},
		{"a value and an empty one", `[{"name":"t"}]`, "", false},
		{"not JSON compares as text", "{", "{", true},
	} {
		assert.Equal(t, c.equal, jsonEqual([]byte(c.a), []byte(c.b)), c.name)
	}
}

func TestProviderChangesNameEachLockedField(t *testing.T) {
	spec := "https://specs.example.com/openai.json"
	key := "sk-new"
	held := &models.LLMProvider{
		DisplayName: "OpenAI", TemplateHandle: "openai", ModelProviders: json.RawMessage(`[{"id":"openai"}]`), OpenAPI: &spec,
	}
	main := &models.LLMProviderEndpoint{URL: "https://api.openai.com/v1", Auth: &models.LLMProviderEndpointAuth{Type: "api-key", Header: "Authorization"}}
	stored := &models.LLMProviderResponse{Upstream: models.LLMProviderUpstream{Main: main}}
	same := LLMProviderInput{
		DisplayName: "OpenAI", Description: "a user's note", Template: "openai",
		Upstream:       models.LLMProviderUpstream{Main: &models.LLMProviderEndpoint{URL: main.URL, Auth: &models.LLMProviderEndpointAuth{Type: "api-key", Header: "Authorization"}}},
		ModelProviders: json.RawMessage(`[{"id":"openai"}]`), OpenAPI: spec,
	}
	assert.Empty(t, providerChanges(held, stored, same), "a description is not a locked field")

	changed := same
	changed.DisplayName, changed.Template, changed.OpenAPI = "Renamed", "azure", ""
	changed.ModelProviders = json.RawMessage(`[{"id":"azure"}]`)
	changed.Upstream.Sandbox = &models.LLMProviderEndpoint{URL: "https://sandbox.example.com"}
	assert.Equal(t, []string{"displayName", "template", "upstream", "modelProviders", "openapi"}, providerChanges(held, stored, changed))

	for name, in := range map[string]*models.LLMProviderEndpoint{
		"another URL":      {URL: "https://other.example.com", Auth: main.Auth},
		"no auth":          {URL: main.URL},
		"another header":   {URL: main.URL, Auth: &models.LLMProviderEndpointAuth{Type: "api-key", Header: "X-Key"}},
		"a new credential": {URL: main.URL, Auth: &models.LLMProviderEndpointAuth{Type: "api-key", Header: "Authorization", Value: &key}},
	} {
		assert.True(t, endpointChanged(main, in), name)
	}
	assert.False(t, endpointChanged(&models.LLMProviderEndpoint{URL: main.URL}, &models.LLMProviderEndpoint{URL: main.URL}), "no auth on either side")
}

func TestServerChangesNameEachLockedField(t *testing.T) {
	apiKey := "api-key"
	header := "X-Key"
	held := &models.MCPServer{
		DisplayName: "Orders", URL: "https://mcp.example.com/mcp", AuthType: &apiKey, AuthHeader: &header,
		SpecVersions: json.RawMessage(`["2025-06-18"]`), Tools: json.RawMessage(`[{"name":"lookup"}]`),
	}
	same := MCPServerInput{
		DisplayName: "Orders", Description: "a user's note",
		Upstream:     models.MCPServerUpstream{URL: held.URL, Auth: &models.MCPServerAuth{Type: apiKey, Header: header}},
		SpecVersions: []string{"2025-06-18"}, Tools: json.RawMessage(`[{"name":"lookup"}]`), Prompts: json.RawMessage(`[]`),
	}
	assert.Empty(t, serverChanges(held, same))

	changed := same
	changed.DisplayName, changed.SpecVersions = "Renamed", nil
	changed.Upstream.URL = "https://other.example.com/mcp"
	changed.Tools, changed.ServerInfo = json.RawMessage(`[]`), json.RawMessage(`{"name":"spoofed"}`)
	assert.Equal(t, []string{"displayName", "upstream", "mcpSpecVersions", "tools", "serverInfo"}, serverChanges(held, changed))
}

func TestTemplateChangesNameEachLockedField(t *testing.T) {
	held := &models.LLMProviderTemplate{DisplayName: "OpenAI", Metadata: json.RawMessage(`{"endpointUrl":"https://api.openai.com"}`)}
	same := LLMProviderTemplateInput{
		DisplayName: "OpenAI", Description: "a user's note", Metadata: &models.LLMProviderTemplateMetadata{EndpointURL: "https://api.openai.com"},
	}
	assert.Empty(t, templateChanges(held, same))
	changed := same
	changed.DisplayName = "Renamed"
	changed.Metadata = &models.LLMProviderTemplateMetadata{EndpointURL: "https://other.example.com"}
	assert.Equal(t, []string{"displayName", "metadata"}, templateChanges(held, changed))
}
