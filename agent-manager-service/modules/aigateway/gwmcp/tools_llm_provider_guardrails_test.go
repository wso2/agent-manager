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

package gwmcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
)

// policiesMock serves a provider holding the given guardrails, as the console's
// Guardrails tab leaves them: per-route entries beside, or instead of, /*.
type policiesMock struct {
	*MockToolsetHandler
	policies []gwmodels.LLMPolicy
}

func (m policiesMock) GetLLMProvider(ctx context.Context, ouID string, providerID string) (*gwmodels.LLMProvider, error) {
	p, err := m.MockToolsetHandler.GetLLMProvider(ctx, ouID, providerID)
	p.Configuration.Policies = m.policies
	return p, err
}

func (m policiesMock) UpdateLLMProviderGuardrails(
	_ context.Context, ouID string, providerID string, change func([]gwmodels.LLMPolicy) ([]gwmodels.LLMPolicy, error),
) (*gwmodels.LLMProvider, []gwmodels.GatewayDeploymentResult, error) {
	return m.saveGuardrails(ouID, providerID, m.policies, change)
}

func allRoutes(params map[string]any) gwmodels.LLMPolicyPath {
	return gwmodels.LLMPolicyPath{Path: guardrailPathAll, Methods: []string{"*"}, Params: params}
}

func chatRoute(params map[string]any) gwmodels.LLMPolicyPath {
	return gwmodels.LLMPolicyPath{Path: "/chat/completions", Methods: []string{"POST"}, Params: params}
}

// callGuardrailTool runs a tool against a provider holding policies and returns
// whether it failed, its text, and the guardrails it saved (nil when it saved none).
func callGuardrailTool(t *testing.T, policies []gwmodels.LLMPolicy, tool string, args map[string]any) (bool, string, []gwmodels.LLMPolicy) {
	t.Helper()
	mock := policiesMock{MockToolsetHandler: NewMockToolsetHandler(), policies: policies}
	session := setupTestServerWithToolsets(t, &Tools{LLMProviders: mock})
	args["provider_id"] = testProviderID
	res, err := session.CallTool(context.Background(), &gomcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	text := res.Content[0].(*gomcp.TextContent).Text
	calls := mock.calls["UpdateLLMProviderGuardrails"]
	if len(calls) == 0 {
		return res.IsError, text, nil
	}
	return res.IsError, text, calls[0].([]interface{})[2].([]gwmodels.LLMPolicy)
}

// A same-name add must not flatten a guardrail the console scoped to a route
// onto every route, nor drop its per-route params.
func TestAddGuardrailKeepsConsoleRouteScopes(t *testing.T) {
	t.Run("updates the all-routes entry and keeps the route", func(t *testing.T) {
		policies := []gwmodels.LLMPolicy{{Name: testGuardrailName, Version: "v1", Paths: []gwmodels.LLMPolicyPath{
			chatRoute(map[string]any{"mask": "route"}), allRoutes(map[string]any{"mask": "old"}),
		}}}
		failed, text, saved := callGuardrailTool(t, policies, "add_llm_provider_guardrails", map[string]any{
			"guardrails": []any{map[string]any{"name": testGuardrailName, "version": "v1", "params": map[string]any{"mask": false}}},
		})
		if failed {
			t.Fatalf("tool failed: %s", text)
		}
		if len(saved) != 1 || len(saved[0].Paths) != 2 {
			t.Fatalf("saved %+v, want one policy with both paths", saved)
		}
		if route := saved[0].Paths[0]; route.Path != "/chat/completions" || route.Params["mask"] != "route" {
			t.Errorf("route entry changed: %+v", route)
		}
		if all := saved[0].Paths[1]; all.Path != guardrailPathAll || all.Params["mask"] != false {
			t.Errorf("all-routes entry not updated: %+v", all)
		}
	})

	t.Run("adds an all-routes entry to a route-only guardrail", func(t *testing.T) {
		policies := []gwmodels.LLMPolicy{{Name: testGuardrailName, Version: "v1", Paths: []gwmodels.LLMPolicyPath{chatRoute(map[string]any{"mask": "route"})}}}
		_, text, saved := callGuardrailTool(t, policies, "add_llm_provider_guardrails", map[string]any{
			"guardrails": []any{map[string]any{"name": testGuardrailName, "version": "v1"}},
		})
		if len(saved) != 1 || len(saved[0].Paths) != 2 || saved[0].Paths[0].Path != "/chat/completions" || saved[0].Paths[1].Path != guardrailPathAll {
			t.Fatalf("saved %+v (%s), want the route kept and /* added", saved, text)
		}
	})

	t.Run("refuses a different version of a guardrail already there", func(t *testing.T) {
		policies := []gwmodels.LLMPolicy{{Name: testGuardrailName, Version: "v1", Paths: []gwmodels.LLMPolicyPath{allRoutes(nil)}}}
		failed, text, saved := callGuardrailTool(t, policies, "add_llm_provider_guardrails", map[string]any{
			"guardrails": []any{map[string]any{"name": testGuardrailName, "version": "v2"}},
		})
		if !failed || saved != nil {
			t.Fatalf("want an error and no save, got failed=%v saved=%+v", failed, saved)
		}
		if !strings.Contains(text, "version v1") {
			t.Errorf("error should name the version already there: %s", text)
		}
	})
}

// Remove takes away the all-routes guardrail only; routes the console scoped
// the guardrail to stay, and a route-only guardrail is left to the console.
func TestRemoveGuardrailKeepsConsoleRouteScopes(t *testing.T) {
	t.Run("keeps route entries", func(t *testing.T) {
		policies := []gwmodels.LLMPolicy{{Name: testGuardrailName, Version: "v1", Paths: []gwmodels.LLMPolicyPath{chatRoute(nil), allRoutes(nil)}}}
		failed, text, saved := callGuardrailTool(t, policies, "remove_llm_provider_guardrail", map[string]any{"name": testGuardrailName})
		if failed {
			t.Fatalf("tool failed: %s", text)
		}
		if len(saved) != 1 || len(saved[0].Paths) != 1 || saved[0].Paths[0].Path != "/chat/completions" {
			t.Fatalf("saved %+v, want only the route entry left", saved)
		}
		if !strings.Contains(text, `"routes":[{"path":"/chat/completions","methods":["POST"]}]`) || !strings.Contains(text, `"all_routes":false`) {
			t.Errorf("output should show the route still guarded: %s", text)
		}
	})

	t.Run("refuses a route-only guardrail", func(t *testing.T) {
		policies := []gwmodels.LLMPolicy{{Name: testGuardrailName, Version: "v1", Paths: []gwmodels.LLMPolicyPath{chatRoute(nil)}}}
		failed, text, saved := callGuardrailTool(t, policies, "remove_llm_provider_guardrail", map[string]any{"name": testGuardrailName})
		if !failed || saved != nil {
			t.Fatalf("want an error and no save, got failed=%v saved=%+v", failed, saved)
		}
		if !strings.Contains(text, "POST /chat/completions") {
			t.Errorf("error should name the console routes: %s", text)
		}
	})

	twoVersions := []gwmodels.LLMPolicy{
		{Name: testGuardrailName, Version: "v1", Paths: []gwmodels.LLMPolicyPath{allRoutes(nil)}},
		{Name: testGuardrailName, Version: "v2", Paths: []gwmodels.LLMPolicyPath{allRoutes(nil)}},
	}
	t.Run("asks for a version when several are there", func(t *testing.T) {
		failed, text, saved := callGuardrailTool(t, twoVersions, "remove_llm_provider_guardrail", map[string]any{"name": testGuardrailName})
		if !failed || saved != nil || !strings.Contains(text, "v1, v2") {
			t.Fatalf("want an error naming both versions and no save, got failed=%v saved=%+v text=%s", failed, saved, text)
		}
	})

	t.Run("removes only the version asked for", func(t *testing.T) {
		_, text, saved := callGuardrailTool(t, twoVersions, "remove_llm_provider_guardrail", map[string]any{"name": testGuardrailName, "version": "v2"})
		if len(saved) != 1 || saved[0].Version != "v1" {
			t.Fatalf("saved %+v (%s), want only v1 left", saved, text)
		}
	})
}

// Add and remove read the provider once, inside the update, so the guardrails
// they compute are the ones on the record that is saved.
func TestGuardrailUpdatesReadTheProviderOnce(t *testing.T) {
	session, mock := setupTestServer(t)
	for tool, args := range map[string]map[string]any{
		"add_llm_provider_guardrails":   {"guardrails": []any{map[string]any{"name": "word-count", "version": "v1"}}},
		"remove_llm_provider_guardrail": {"name": testGuardrailName},
	} {
		args["provider_id"] = testProviderID
		res, err := session.CallTool(context.Background(), &gomcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil || res.IsError {
			t.Fatalf("%s: err=%v content=%+v", tool, err, res.Content)
		}
	}
	if _, read := mock.calls["GetLLMProvider"]; read {
		t.Error("the tool read the provider itself as well as inside the update")
	}
	if got := len(mock.calls["UpdateLLMProviderGuardrails"]); got != 2 {
		t.Errorf("UpdateLLMProviderGuardrails saved %d times, want 2", got)
	}
}

// failingUpdateMock fails the update itself, as the provider service does for
// a provider that does not exist.
type failingUpdateMock struct{ *MockToolsetHandler }

func (failingUpdateMock) UpdateLLMProviderGuardrails(
	context.Context, string, string, func([]gwmodels.LLMPolicy) ([]gwmodels.LLMPolicy, error),
) (*gwmodels.LLMProvider, []gwmodels.GatewayDeploymentResult, error) {
	return nil, nil, gwerr.ErrLLMProviderNotFound
}

// change's errors already say what to do and reach the model unchanged; the
// service's errors get wrapToolError's hint.
func TestGuardrailUpdateErrors(t *testing.T) {
	failed, text, saved := callGuardrailTool(t, nil, "remove_llm_provider_guardrail", map[string]any{"name": "not-there"})
	if !failed || saved != nil {
		t.Fatalf("want an error and no save, got failed=%v saved=%+v", failed, saved)
	}
	if want := `remove_llm_provider_guardrail: provider "` + testProviderID + `" has no guardrail named "not-there"`; !strings.HasPrefix(text, want) {
		t.Errorf("change error was rewritten:\n got: %s\nwant prefix: %s", text, want)
	}

	session := setupTestServerWithToolsets(t, &Tools{LLMProviders: failingUpdateMock{NewMockToolsetHandler()}})
	res, err := session.CallTool(context.Background(), &gomcp.CallToolParams{
		Name: "remove_llm_provider_guardrail", Arguments: map[string]any{"provider_id": testProviderID, "name": testGuardrailName},
	})
	if err != nil || !res.IsError {
		t.Fatalf("want a tool error, got err=%v res=%+v", err, res)
	}
	if text := res.Content[0].(*gomcp.TextContent).Text; !strings.Contains(text, "list_llm_providers") {
		t.Errorf("service error should carry wrapToolError's hint: %s", text)
	}
}

// noGuardrailGatewaysMock serves a provider placed on gateways that report no
// guardrails: the service gives an empty catalog, not the org's.
type noGuardrailGatewaysMock struct{ policiesMock }

func (m noGuardrailGatewaysMock) ListLLMGuardrails(_ context.Context, ouID string, providerID string) (*gwmodels.PolicyCatalogResponse, error) {
	m.recordCall("ListLLMGuardrails", ouID, providerID)
	return &gwmodels.PolicyCatalogResponse{AvailabilityKnown: true, AvailabilityScope: gwmodels.PolicyAvailabilityScopeDeployed}, nil
}

// A guardrail the gateways do not report, or a gateway policy that is not a
// guardrail, would be stored on the provider and pushed to its gateways, so it
// is refused before anything is saved.
func TestAddGuardrailMustBeOneTheGatewaysReport(t *testing.T) {
	for name, tc := range map[string]struct {
		guardrail map[string]any
		want      string
	}{
		"misspelled name":         {map[string]any{"name": "pii-maskin", "version": "v1"}, `no guardrail named "pii-maskin"`},
		"non-guardrail policy":    {map[string]any{"name": "jwt-auth", "version": "v1"}, "jwt-auth is a gateway policy, not a guardrail"},
		"reported, not guardrail": {map[string]any{"name": "cors", "version": "v1"}, "cors is a gateway policy, not a guardrail"},
		"unavailable version":     {map[string]any{"name": "word-count", "version": "v9"}, "word-count version v9 is not available"},
		"not installed":           {map[string]any{"name": testNotInstalledGuardrail, "version": "v1"}, `no guardrail named "` + testNotInstalledGuardrail + `"`},
	} {
		t.Run(name, func(t *testing.T) {
			failed, text, saved := callGuardrailTool(t, nil, "add_llm_provider_guardrails", map[string]any{"guardrails": []any{tc.guardrail}})
			if !failed || saved != nil {
				t.Fatalf("want a refusal and no save, got failed=%v saved=%+v: %s", failed, saved, text)
			}
			if !strings.Contains(text, tc.want) {
				t.Errorf("error should say %q: %s", tc.want, text)
			}
		})
	}

	t.Run("checked against the provider's catalog only", func(t *testing.T) {
		mock := policiesMock{MockToolsetHandler: NewMockToolsetHandler()}
		session := setupTestServerWithToolsets(t, &Tools{LLMProviders: mock})
		res, err := session.CallTool(context.Background(), &gomcp.CallToolParams{Name: "add_llm_provider_guardrails", Arguments: map[string]any{
			"provider_id": testProviderID,
			"guardrails":  []any{map[string]any{"name": "word-count", "version": "v1"}},
		}})
		if err != nil || res.IsError {
			t.Fatalf("a guardrail in the catalog should be accepted: err=%v %+v", err, res.Content)
		}
		calls := mock.calls["ListLLMGuardrails"]
		if len(calls) != 1 || calls[0].([]interface{})[1] != testProviderID {
			t.Errorf("looked up %v, want one lookup for the provider", calls)
		}
	})

	// A provider whose gateways report no guardrails is not checked against
	// the org's gateways: a guardrail only another gateway has would be saved
	// and then fail to deploy.
	t.Run("provider whose gateways report none is refused", func(t *testing.T) {
		mock := noGuardrailGatewaysMock{policiesMock{MockToolsetHandler: NewMockToolsetHandler()}}
		session := setupTestServerWithToolsets(t, &Tools{LLMProviders: mock})
		res, err := session.CallTool(context.Background(), &gomcp.CallToolParams{Name: "add_llm_provider_guardrails", Arguments: map[string]any{
			"provider_id": testProviderID,
			"guardrails":  []any{map[string]any{"name": "word-count", "version": "v1"}},
		}})
		if err != nil || !res.IsError {
			t.Fatalf("want a refusal, got err=%v %+v", err, res)
		}
		if text := res.Content[0].(*gomcp.TextContent).Text; !strings.Contains(text, `no guardrail named "word-count"`) {
			t.Errorf("unexpected refusal: %s", text)
		}
	})
}

// get_llm_provider_guardrails shows what the provider enforces, with each
// guardrail's scope and params, and no upstream credential.
func TestGetLLMProviderGuardrailsShowsScopeAndParams(t *testing.T) {
	policies := []gwmodels.LLMPolicy{
		{Name: testGuardrailName, Version: "v1", Paths: []gwmodels.LLMPolicyPath{allRoutes(map[string]any{"mask": true}), chatRoute(map[string]any{"mask": false})}},
		{Name: "word-count", Version: "v1", Paths: []gwmodels.LLMPolicyPath{chatRoute(nil)}},
	}
	failed, text, saved := callGuardrailTool(t, policies, "get_llm_provider_guardrails", map[string]any{})
	if failed || saved != nil {
		t.Fatalf("failed=%v saved=%v: %s", failed, saved, text)
	}
	var out getLLMProviderGuardrailsOutput
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("decode %s: %v", text, err)
	}
	if out.ProviderID != testProviderID || len(out.Guardrails) != 2 {
		t.Fatalf("got %+v", out)
	}
	if g := out.Guardrails[0]; !g.AllRoutes || g.Params["mask"] != true || len(g.Routes) != 1 {
		t.Errorf("all-routes guardrail: %+v", g)
	}
	if g := out.Guardrails[1]; g.AllRoutes || len(g.Routes) != 1 || g.Routes[0].Path != "/chat/completions" {
		t.Errorf("route-scoped guardrail: %+v", g)
	}
	if strings.Contains(text, testSecret) {
		t.Error("output carries the upstream credential")
	}
}

// Params that do not match the guardrail's schema are refused before
// anything is saved, by both tools that take guardrails.
func TestGuardrailParamsAreCheckedAgainstTheSchema(t *testing.T) {
	for _, tc := range []struct {
		name   string
		params map[string]any
		ok     bool
	}{
		{"matching params", map[string]any{"mask": true}, true},
		{"no params", nil, true},
		{"wrong type", map[string]any{"mask": "yes"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := map[string]any{"name": "word-count", "version": "v1"}
			if tc.params != nil {
				g["params"] = tc.params
			}
			failed, text, saved := callGuardrailTool(t, nil, "add_llm_provider_guardrails", map[string]any{"guardrails": []any{g}})
			if failed == tc.ok {
				t.Fatalf("failed=%v, want %v: %s", failed, !tc.ok, text)
			}
			if !tc.ok {
				if saved != nil {
					t.Error("saved guardrails with invalid params")
				}
				if !strings.Contains(text, "params_schema") || !strings.Contains(text, "mask") {
					t.Errorf("error does not point at the field and the schema: %s", text)
				}
			}
		})
	}
}

func TestValidateGuardrailParams(t *testing.T) {
	required := map[string]any{
		"type":       "object",
		"properties": map[string]any{"limit": map[string]any{"type": "integer", "minimum": 1}},
		"required":   []any{"limit"},
	}
	if err := validateGuardrailParams(required, map[string]any{"limit": 5}); err != nil {
		t.Errorf("valid params refused: %v", err)
	}
	if err := validateGuardrailParams(required, map[string]any{}); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Errorf("missing required param: got %v", err)
	}
	if err := validateGuardrailParams(required, map[string]any{"limit": 0}); err == nil {
		t.Error("param below its minimum accepted")
	}
	// No schema, or one the validator cannot compile, is left to the gateway.
	if err := validateGuardrailParams(nil, map[string]any{"x": 1}); err != nil {
		t.Errorf("no schema: %v", err)
	}
	if err := validateGuardrailParams(map[string]any{"$schema": "http://json-schema.org/draft-04/schema#", "type": "object", "required": []any{"x"}}, map[string]any{}); err != nil {
		t.Errorf("unsupported schema version: %v", err)
	}
	for name, schema := range map[string]map[string]any{
		"not a schema":   {"type": 5},
		"unresolved ref": {"$ref": "#/$defs/missing"},
	} {
		if err := validateGuardrailParams(schema, map[string]any{}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Policies the gateways report beside the guardrails that are not guardrails
// (upstream auth, transformers, routing, MCP-only) are neither listed nor added.
func TestNonGuardrailPoliciesAreRefused(t *testing.T) {
	for _, name := range []string{"aws-authentication", "openai-to-gemini-transformer", "model-round-robin", "typesafe-jev-tool-filtering", "azure-llm-cost"} {
		if gwsvc.IsGuardrailPolicy(name) {
			t.Errorf("%s is treated as a guardrail", name)
		}
	}
	failed, text, saved := callGuardrailTool(t, nil, "add_llm_provider_guardrails", map[string]any{
		"guardrails": []any{map[string]any{"name": "cors", "version": "v1"}},
	})
	if !failed || saved != nil || !strings.Contains(text, "not a guardrail") {
		t.Errorf("failed=%v saved=%v: %s", failed, saved, text)
	}
}

// A credential the console stored in a guardrail's params is masked in tool
// output, at any depth and on route entries too; other settings are kept.
func TestGuardrailOutputRedactsCredentialParams(t *testing.T) {
	policies := []gwmodels.LLMPolicy{{Name: testGuardrailName, Version: "v1", Paths: []gwmodels.LLMPolicyPath{
		allRoutes(map[string]any{"apiKey": "sk-stored", "mask": true, "nested": map[string]any{"token": "t-stored", "level": 2}}),
		chatRoute(map[string]any{"headers": []any{map[string]any{"client_secret": "c-stored"}}, "mask": false}),
	}}}
	failed, text, _ := callGuardrailTool(t, policies, "get_llm_provider_guardrails", map[string]any{})
	if failed {
		t.Fatalf("tool failed: %s", text)
	}
	for _, stored := range []string{"sk-stored", "t-stored", "c-stored"} {
		if strings.Contains(text, stored) {
			t.Errorf("output carries stored credential %q: %s", stored, text)
		}
	}
	var out getLLMProviderGuardrailsOutput
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	g := out.Guardrails[0]
	if g.Params["apiKey"] != redactedValue || g.Params["mask"] != true || g.Params["nested"].(map[string]any)["level"] != float64(2) {
		t.Errorf("all-routes params: %+v", g.Params)
	}
	if g.Routes[0].Params["mask"] != false {
		t.Errorf("route params lost settings: %+v", g.Routes[0].Params)
	}
	if policies[0].Paths[0].Params["apiKey"] != "sk-stored" {
		t.Error("redaction changed the stored policy")
	}
}

// The guardrail tools' argument and lookup errors say what to call next.
func TestGuardrailToolErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		tool string
		args map[string]any
		want string
	}{
		"get without provider_id": {"get_llm_provider_guardrails", map[string]any{"provider_id": " "}, "list_llm_providers"},
		"remove without name":     {"remove_llm_provider_guardrail", map[string]any{"name": " "}, "get_llm_provider_guardrails"},
		"remove unknown version":  {"remove_llm_provider_guardrail", map[string]any{"name": testGuardrailName, "version": "v9"}, "get_llm_provider_guardrails"},
	} {
		t.Run(name, func(t *testing.T) {
			mock := policiesMock{MockToolsetHandler: NewMockToolsetHandler(), policies: testLLMProvider(testProviderID).Configuration.Policies}
			session := setupTestServerWithToolsets(t, &Tools{LLMProviders: mock})
			args := map[string]any{"provider_id": testProviderID}
			for k, v := range tc.args {
				args[k] = v
			}
			res, err := session.CallTool(context.Background(), &gomcp.CallToolParams{Name: tc.tool, Arguments: args})
			if err != nil {
				t.Fatalf("CallTool: %v", err)
			}
			text := res.Content[0].(*gomcp.TextContent).Text
			if !res.IsError || !strings.Contains(text, tc.want) {
				t.Errorf("isError=%v text=%s, want an error naming %s", res.IsError, text, tc.want)
			}
		})
	}
}

// providerReadMock fails the provider read, or returns no provider.
type providerReadMock struct {
	*MockToolsetHandler
	err error
}

func (m providerReadMock) GetLLMProvider(context.Context, string, string) (*gwmodels.LLMProvider, error) {
	return nil, m.err
}

func TestGetLLMProviderGuardrailsReadErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"not found":      {gwerr.ErrLLMProviderNotFound, "list_llm_providers"},
		"empty response": {nil, "empty response"},
	} {
		t.Run(name, func(t *testing.T) {
			session := setupTestServerWithToolsets(t, &Tools{LLMProviders: providerReadMock{MockToolsetHandler: NewMockToolsetHandler(), err: tc.err}})
			res, err := session.CallTool(context.Background(), &gomcp.CallToolParams{
				Name: "get_llm_provider_guardrails", Arguments: map[string]any{"provider_id": testProviderID},
			})
			if err != nil {
				t.Fatalf("CallTool: %v", err)
			}
			if text := res.Content[0].(*gomcp.TextContent).Text; !res.IsError || !strings.Contains(text, tc.want) {
				t.Errorf("isError=%v text=%s, want an error naming %q", res.IsError, text, tc.want)
			}
		})
	}
}

// A stored policy that is not a guardrail, such as cors saved through the REST
// API, is not shown as one, and is kept on the provider by an update.
func TestGuardrailOutputLeavesOutNonGuardrails(t *testing.T) {
	cors := gwmodels.LLMPolicy{Name: "cors", Version: "v1", Paths: []gwmodels.LLMPolicyPath{allRoutes(nil)}}
	pii := gwmodels.LLMPolicy{Name: testGuardrailName, Version: "v1", Paths: []gwmodels.LLMPolicyPath{allRoutes(map[string]any{"mask": true})}}

	failed, text, _ := callGuardrailTool(t, []gwmodels.LLMPolicy{cors, pii}, "get_llm_provider_guardrails", map[string]any{})
	if failed || strings.Contains(text, `"cors"`) || !strings.Contains(text, testGuardrailName) {
		t.Errorf("failed=%v: %s", failed, text)
	}

	failed, text, saved := callGuardrailTool(t, []gwmodels.LLMPolicy{cors, pii}, "remove_llm_provider_guardrail", map[string]any{"name": testGuardrailName})
	if failed || strings.Contains(text, `"cors"`) {
		t.Errorf("failed=%v: %s", failed, text)
	}
	if len(saved) != 1 || saved[0].Name != "cors" {
		t.Errorf("saved %+v, want cors kept on the provider", saved)
	}
}

// patchVersionMock reports word-count at a patch version, as a gateway does: the catalog lists one installed
// version per name.
type patchVersionMock struct{ policiesMock }

func (m patchVersionMock) ListLLMGuardrails(ctx context.Context, ouID string, providerID string) (*gwmodels.PolicyCatalogResponse, error) {
	resp, err := m.MockToolsetHandler.ListLLMGuardrails(ctx, ouID, providerID)
	for i := range resp.List {
		if resp.List[i].Name == "word-count" {
			resp.List[i].Version = "v1.0.2"
		}
	}
	return resp, err
}

// The catalog carries one installed version per guardrail, so a request for another version of the same major is
// accepted; a different major, or a not-installed guardrail, is still refused.
func TestAddGuardrailAcceptsSameMajorVersion(t *testing.T) {
	for name, tc := range map[string]struct {
		version string
		refused bool
	}{
		"exact":             {"v1.0.2", false},
		"major only":        {"v1", false},
		"newer minor":       {"v1.3.0", false},
		"no v prefix":       {"1.1.0", false},
		"upper case prefix": {"V1", false},
		"other major":       {"v2", true},
		"other major full":  {"v2.0.0", true},
		"prefix lookalike":  {"v10", true},
	} {
		t.Run(name, func(t *testing.T) {
			mock := patchVersionMock{policiesMock{MockToolsetHandler: NewMockToolsetHandler()}}
			session := setupTestServerWithToolsets(t, &Tools{LLMProviders: mock})
			res, err := session.CallTool(context.Background(), &gomcp.CallToolParams{Name: "add_llm_provider_guardrails", Arguments: map[string]any{
				"provider_id": testProviderID,
				"guardrails":  []any{map[string]any{"name": "word-count", "version": tc.version}},
			}})
			if err != nil {
				t.Fatalf("CallTool: %v", err)
			}
			if res.IsError != tc.refused {
				t.Fatalf("version %s: refused=%v, want %v: %+v", tc.version, res.IsError, tc.refused, res.Content)
			}
			if tc.refused {
				text := res.Content[0].(*gomcp.TextContent).Text
				if !strings.Contains(text, "is not available") || !strings.Contains(text, "v1.0.2") {
					t.Errorf("refusal should name the available version: %s", text)
				}
			}
		})
	}

	t.Run("not installed stays refused at any version", func(t *testing.T) {
		mock := patchVersionMock{policiesMock{MockToolsetHandler: NewMockToolsetHandler()}}
		session := setupTestServerWithToolsets(t, &Tools{LLMProviders: mock})
		res, err := session.CallTool(context.Background(), &gomcp.CallToolParams{Name: "add_llm_provider_guardrails", Arguments: map[string]any{
			"provider_id": testProviderID,
			"guardrails":  []any{map[string]any{"name": testNotInstalledGuardrail, "version": "v1"}},
		}})
		if err != nil || !res.IsError {
			t.Fatalf("a not-installed guardrail must be refused: err=%v %+v", err, res.Content)
		}
	})
}

// unknownAvailabilityMock serves a catalog where no gateway has reported its policies: every row is not_installed
// and the response says installation is unknown.
type unknownAvailabilityMock struct {
	policiesMock
	// readFailed: availability is unknown because a gateway's manifest could not be read.
	readFailed bool
	// schemaless: rows carry no parameter schema, as policy hub entries do.
	schemaless bool
}

func (m unknownAvailabilityMock) ListLLMGuardrails(ctx context.Context, ouID string, providerID string) (*gwmodels.PolicyCatalogResponse, error) {
	resp, err := m.MockToolsetHandler.ListLLMGuardrails(ctx, ouID, providerID)
	resp.AvailabilityKnown = false
	resp.ManifestReadFailed = m.readFailed
	for i := range resp.List {
		resp.List[i].Status = gwmodels.PolicyCatalogStatusNotInstalled
		if m.schemaless {
			resp.List[i].Parameters = nil
		}
	}
	return resp, err
}

// readFailedProviderMock fails the provider's own manifest read and lists nothing for it, while the org-wide
// catalog reads fine.
type readFailedProviderMock struct{ policiesMock }

func (m readFailedProviderMock) ListLLMGuardrails(ctx context.Context, ouID string, providerID string) (*gwmodels.PolicyCatalogResponse, error) {
	if providerID != "" {
		return &gwmodels.PolicyCatalogResponse{List: []gwmodels.PolicyCatalogItem{}, ManifestReadFailed: true}, nil
	}
	return m.MockToolsetHandler.ListLLMGuardrails(ctx, ouID, providerID)
}

// A failed read on the provider's own gateways refuses the guardrail even though the org-wide catalog would list it.
func TestAddGuardrailRefusedWhenProviderManifestReadFails(t *testing.T) {
	mock := readFailedProviderMock{policiesMock{MockToolsetHandler: NewMockToolsetHandler()}}
	session := setupTestServerWithToolsets(t, &Tools{LLMProviders: mock})
	res, err := session.CallTool(context.Background(), &gomcp.CallToolParams{Name: "add_llm_provider_guardrails", Arguments: map[string]any{
		"provider_id": testProviderID, "guardrails": []any{map[string]any{"name": "word-count", "version": "v1"}},
	}})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if !res.IsError {
		t.Fatalf("want a refusal, got %+v", res.Content)
	}
	if len(mock.calls["UpdateLLMProviderGuardrails"]) != 0 {
		t.Errorf("guardrail must not be saved")
	}
}

// When no gateway has reported yet, a not-installed catalog guardrail is accepted (the major version must still
// match, its params must match its schema, and non-guardrail policies are still refused), and the guardrail list
// says availability is unknown.
func TestGuardrailsWhenAvailabilityUnknown(t *testing.T) {
	newSession := func() (*testSession, unknownAvailabilityMock) {
		mock := unknownAvailabilityMock{policiesMock: policiesMock{MockToolsetHandler: NewMockToolsetHandler()}}
		return setupTestServerWithToolsets(t, &Tools{LLMProviders: mock}), mock
	}
	add := func(session *testSession, g map[string]any) *gomcp.CallToolResult {
		res, err := session.CallTool(context.Background(), &gomcp.CallToolParams{Name: "add_llm_provider_guardrails", Arguments: map[string]any{
			"provider_id": testProviderID, "guardrails": []any{g},
		}})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		return res
	}

	t.Run("accepts a catalog guardrail whatever its status", func(t *testing.T) {
		session, mock := newSession()
		if res := add(session, map[string]any{"name": "word-count", "version": "v1"}); res.IsError {
			t.Fatalf("want accepted, got %+v", res.Content)
		}
		if len(mock.calls["UpdateLLMProviderGuardrails"]) != 1 {
			t.Errorf("guardrail was not saved")
		}
	})

	t.Run("refuses every guardrail when a gateway's manifest could not be read", func(t *testing.T) {
		mock := unknownAvailabilityMock{policiesMock: policiesMock{MockToolsetHandler: NewMockToolsetHandler()}, readFailed: true}
		session := setupTestServerWithToolsets(t, &Tools{LLMProviders: mock})
		res := add(session, map[string]any{"name": "word-count", "version": "v1"})
		if !res.IsError {
			t.Fatalf("want a refusal, got %+v", res.Content)
		}
		if text := res.Content[0].(*gomcp.TextContent).Text; !strings.Contains(text, "Try again") {
			t.Errorf("the refusal should say to retry: %s", text)
		}
		if len(mock.calls["UpdateLLMProviderGuardrails"]) != 0 {
			t.Errorf("guardrail must not be saved")
		}
	})

	t.Run("refuses a guardrail with no schema to check its params against", func(t *testing.T) {
		mock := unknownAvailabilityMock{policiesMock: policiesMock{MockToolsetHandler: NewMockToolsetHandler()}, schemaless: true}
		session := setupTestServerWithToolsets(t, &Tools{LLMProviders: mock})
		res := add(session, map[string]any{"name": "word-count", "version": "v1"})
		if !res.IsError {
			t.Fatalf("want a refusal, got %+v", res.Content)
		}
		if text := res.Content[0].(*gomcp.TextContent).Text; !strings.Contains(text, "once a gateway has connected") {
			t.Errorf("the refusal should say when to retry: %s", text)
		}
		if len(mock.calls["UpdateLLMProviderGuardrails"]) != 0 {
			t.Errorf("guardrail must not be saved")
		}
	})

	t.Run("still refuses a different major, an unknown name and a non-guardrail", func(t *testing.T) {
		session, _ := newSession()
		for name, g := range map[string]map[string]any{
			"other major":   {"name": "word-count", "version": "v9"},
			"unknown name":  {"name": "pii-maskin", "version": "v1"},
			"non-guardrail": {"name": "cors", "version": "v1"},
		} {
			if res := add(session, g); !res.IsError {
				t.Errorf("%s: want a refusal", name)
			}
		}
	})

	t.Run("list does not filter by status and flags the unknown availability", func(t *testing.T) {
		session, _ := newSession()
		res, err := session.CallTool(context.Background(), &gomcp.CallToolParams{Name: "list_llm_guardrails", Arguments: map[string]any{}})
		if err != nil || res.IsError {
			t.Fatalf("CallTool: %v %+v", err, res.Content)
		}
		text := res.Content[0].(*gomcp.TextContent).Text
		for _, want := range []string{"word-count", testNotInstalledGuardrail, `"availability_known":false`, "not known which are installed"} {
			if !strings.Contains(text, want) {
				t.Errorf("list should contain %q: %s", want, text)
			}
		}
	})
}
