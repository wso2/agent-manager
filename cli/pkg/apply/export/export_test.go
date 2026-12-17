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

package export

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

const (
	redacted = "***REDACTED***"
	v1       = "ai-control-plane.choreolabs.com/v1"
)

// ---- fixtures: documents as the server returns them ----

func providerServerDoc(keyValue string) map[string]any {
	return map[string]any{
		"apiVersion": v1, "kind": "LlmProvider",
		"metadata": map[string]any{
			"name": "openai-main", "uid": uid1, "creationTimestamp": ts,
			"annotations": map[string]any{apply.AnnotationProject: "triage"},
		},
		"spec": map[string]any{
			"displayName": "OpenAI", "template": "openai",
			"upstream": map[string]any{
				"main": map[string]any{"url": "https://api.openai.com",
					"auth": map[string]any{"type": "api-key", "header": "Authorization", "value": keyValue}},
				"sandbox": map[string]any{"url": "https://sandbox.openai.com",
					"auth": map[string]any{"type": "api-key", "header": "Authorization", "value": keyValue}},
			},
		},
		"status": map[string]any{"createdBy": "admin", "updateTimestamp": ts},
	}
}

func gatewayConfigServer() map[string]any {
	return map[string]any{"context": "/openai", "inCatalog": true, "gateways": []any{"blue"}, "warnings": []any{"green: timeout"}}
}

func mcpServerServerDoc(token string) map[string]any {
	return map[string]any{
		"apiVersion": v1, "kind": "McpServer",
		"metadata": map[string]any{"name": "github-server", "uid": uid1, "creationTimestamp": ts},
		"spec": map[string]any{
			"displayName": "GitHub",
			"upstream": map[string]any{"url": "https://mcp.github.example",
				"auth": map[string]any{"type": "bearer", "header": "Authorization", "value": token}},
			"tools": []any{map[string]any{"name": "search"}},
		},
		"status": map[string]any{"createdBy": "admin"},
	}
}

// mcpProxyServerDoc is a proxy that calls a URL, as the server serves it: with
// the tools and versions it fetched from the URL, and the credential redacted.
func mcpProxyServerDoc() map[string]any {
	return map[string]any{
		"apiVersion": v1, "kind": "McpProxy",
		"metadata": map[string]any{"name": "github-mcp", "uid": uid1, "creationTimestamp": ts},
		"spec": map[string]any{
			"displayName": "GitHub MCP", "version": "v1", "gateways": []any{"blue"},
			"upstream": map[string]any{"url": "https://mcp.github.example",
				"auth": map[string]any{"type": "bearer", "header": "Authorization", "value": redacted}},
			"tools": []any{map[string]any{"name": "search"}}, "mcpSpecVersions": []any{"2025-06-18"},
		},
		"status": map[string]any{"gateways": []any{map[string]any{"gatewayName": "blue", "status": "DEPLOYED"}}},
	}
}

// serverProxyServerDoc is the proxy that fronts github-server, named after it.
func serverProxyServerDoc() map[string]any {
	return map[string]any{
		"apiVersion": v1, "kind": "McpProxy",
		"metadata": map[string]any{"name": "github-server", "uid": uid2, "creationTimestamp": ts},
		"spec": map[string]any{
			"displayName": "GitHub", "version": "v1", "mcpServer": "github-server", "gateways": []any{"blue"},
			"policies": []any{map[string]any{"name": "guard", "version": "v1", "params": map[string]any{"apiKey": "mcp-s3cret"}}},
		},
	}
}

func scopeServerDoc(name string, tools ...string) map[string]any {
	ts := make([]any, len(tools))
	for i, t := range tools {
		ts[i] = t
	}
	return map[string]any{
		"apiVersion": v1, "kind": "McpProxyScope",
		"metadata": map[string]any{"name": name, "uid": uid2, "creationTimestamp": "2026-01-02T03:04:05Z"},
		"spec":     map[string]any{"scope": "github-mcp:" + name, "tools": ts, "description": name + " scope"},
	}
}

func scopeList(docs ...map[string]any) map[string]any {
	l := make([]any, len(docs))
	for i, d := range docs {
		l[i] = d
	}
	return map[string]any{"list": l, "count": len(docs)}
}

// ---- helpers ----

func sub(t *testing.T, m map[string]any, path ...string) map[string]any {
	t.Helper()
	cur := m
	for _, p := range path {
		next, ok := cur[p].(map[string]any)
		if !ok {
			t.Fatalf("no map at %v in %v", path, m)
		}
		cur = next
	}
	return cur
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// ---- Placeholder ----

func TestPlaceholder(t *testing.T) {
	cases := []struct{ handle, part, want string }{
		{"openai-main", "API_KEY", "${env:CHOREO_AM_OPENAI_MAIN_API_KEY}"},
		{"github.server_1", "TOKEN", "${env:CHOREO_AM_GITHUB_SERVER_1_TOKEN}"},
	}
	for _, c := range cases {
		if got := Placeholder(c.handle, c.part); got != c.want {
			t.Errorf("Placeholder(%q,%q) = %q, want %q", c.handle, c.part, got, c.want)
		}
	}
}

// ---- LlmProvider ----

const (
	providerKey = "GET /llm-providers/openai-main"
	gwcfgKey    = "GET /llm-providers/openai-main/gateway-config"
)

func TestLlmProviderExport(t *testing.T) {
	c, _ := newFake(t, map[string]route{
		providerKey: {status: 200, body: providerServerDoc(redacted)},
		gwcfgKey:    {status: 200, body: gatewayConfigServer()},
	})
	res, err := LlmProvider(context.Background(), c, "openai-main")
	docs := res.Docs
	if err != nil {
		t.Fatal(err)
	}
	want := []Doc{{
		"apiVersion": v1, "kind": "LlmProvider",
		"metadata": map[string]any{"name": "openai-main"},
		"spec": map[string]any{
			"displayName": "OpenAI", "template": "openai",
			"upstream": map[string]any{
				"main": map[string]any{"url": "https://api.openai.com",
					"auth": map[string]any{"type": "api-key", "header": "Authorization", "value": "${env:CHOREO_AM_OPENAI_MAIN_API_KEY}"}},
				"sandbox": map[string]any{"url": "https://sandbox.openai.com",
					"auth": map[string]any{"type": "api-key", "header": "Authorization", "value": "${env:CHOREO_AM_OPENAI_MAIN_SANDBOX_API_KEY}"}},
			},
			"gatewayConfig": map[string]any{"context": "/openai", "inCatalog": true, "gateways": []any{"blue"}},
		},
	}}
	if !reflect.DeepEqual(docs, want) {
		t.Fatalf("docs =\n%s\nwant\n%s", asJSON(t, docs), asJSON(t, want))
	}
}

func TestLlmProviderExportWithoutGatewayConfig(t *testing.T) {
	c, _ := newFake(t, map[string]route{
		providerKey: {status: 200, body: providerServerDoc(redacted)},
		gwcfgKey:    {status: 404, body: nf()},
	})
	res, err := LlmProvider(context.Background(), c, "openai-main")
	docs := res.Docs
	if err != nil {
		t.Fatal(err)
	}
	if _, has := sub(t, docs[0], "spec")["gatewayConfig"]; has {
		t.Errorf("gatewayConfig present for a 404: %v", docs[0])
	}
}

func TestLlmProviderRoundTrip(t *testing.T) {
	c, _ := newFake(t, map[string]route{
		providerKey: {status: 200, body: providerServerDoc(redacted)},
		gwcfgKey:    {status: 200, body: gatewayConfigServer()},
	})
	res, err := LlmProvider(context.Background(), c, "openai-main")
	docs := res.Docs
	if err != nil {
		t.Fatal(err)
	}
	if got := planAll(t, c, docs); len(got) != 2 {
		t.Fatalf("planned %d documents, want provider + gateway config", len(got))
	}
}

func TestLlmProviderErrors(t *testing.T) {
	cases := []struct {
		name   string
		routes map[string]route
		code   string
	}{
		{"provider missing", map[string]route{providerKey: {status: 404, body: nf()}}, "NOT_FOUND"},
		{"provider itself disabled", map[string]route{providerKey: {status: 501, body: map[string]any{"code": "MODULE_DISABLED", "message": "off"}}}, clierr.FeatureUnavailable},
		{"gateway config fails", map[string]route{providerKey: {status: 200, body: providerServerDoc(redacted)}, gwcfgKey: {status: 500, body: map[string]any{"code": "BOOM", "message": "x"}}}, "BOOM"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newFake(t, tc.routes)
			_, err := LlmProvider(context.Background(), c, "openai-main")
			var ce clierr.CLIError
			if !errors.As(err, &ce) || ce.Code != tc.code {
				t.Fatalf("err = %v, want code %s", err, tc.code)
			}
		})
	}
}

// ---- McpServer ----

const (
	mcpServerKey      = "GET /mcp-servers/github-server"
	serverProxyKey    = "GET /mcp-proxies/github-server"
	serverProxyScopes = "GET /mcp-proxies/github-server/scopes"
)

func TestMcpServerExport(t *testing.T) {
	c, _ := newFake(t, map[string]route{mcpServerKey: {status: 200, body: mcpServerServerDoc(redacted)},
		serverProxyKey: {status: 404, body: nf()}})
	res, err := McpServer(context.Background(), c, "github-server")
	docs := res.Docs
	if err != nil {
		t.Fatal(err)
	}
	want := []Doc{{
		"apiVersion": v1, "kind": "McpServer",
		"metadata": map[string]any{"name": "github-server"},
		"spec": map[string]any{
			"displayName": "GitHub",
			"upstream": map[string]any{"url": "https://mcp.github.example",
				"auth": map[string]any{"type": "bearer", "header": "Authorization", "value": "${env:CHOREO_AM_GITHUB_SERVER_TOKEN}"}},
			"tools": []any{map[string]any{"name": "search"}},
		},
	}}
	if !reflect.DeepEqual(docs, want) {
		t.Fatalf("docs =\n%s\nwant\n%s", asJSON(t, docs), asJSON(t, want))
	}
}

func TestMcpServerRoundTrip(t *testing.T) {
	c, _ := newFake(t, map[string]route{mcpServerKey: {status: 200, body: mcpServerServerDoc(redacted)},
		serverProxyKey: {status: 404, body: nf()}})
	res, err := McpServer(context.Background(), c, "github-server")
	docs := res.Docs
	if err != nil {
		t.Fatal(err)
	}
	planAll(t, c, docs)
}

// The proxy that fronts the server is exported under its spec.mcpProxy,
// without what the server gives it (its name, project, server and, when the
// same, display name), and its scopes follow; applied back, nothing changes.
func TestMcpServerExportNestsItsProxy(t *testing.T) {
	server := mcpServerServerDoc(redacted)
	server["metadata"].(map[string]any)["annotations"] = map[string]any{apply.AnnotationProject: "shop"}
	// A project server's proxy is in the server's project.
	proxyDoc := serverProxyServerDoc()
	proxyDoc["metadata"].(map[string]any)["annotations"] = map[string]any{apply.AnnotationProject: "shop"}
	c, _ := newFake(t, map[string]route{
		mcpServerKey:      {status: 200, body: server},
		serverProxyKey:    {status: 200, body: proxyDoc},
		serverProxyScopes: {status: 200, body: scopeList(scopeServerDoc("read", "search"))},
	})
	res, err := McpServer(context.Background(), c, "github-server")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Docs) != 2 || res.Docs[1]["kind"] != "McpProxyScope" {
		t.Fatalf("docs =\n%s", asJSON(t, res.Docs))
	}
	meta := res.Docs[0]["metadata"].(map[string]any)
	if !reflect.DeepEqual(meta["annotations"], map[string]any{apply.AnnotationProject: "shop"}) {
		t.Errorf("metadata = %v", meta)
	}
	proxy := sub(t, res.Docs[0], "spec", "mcpProxy", "spec")
	if _, ok := proxy["mcpServer"]; ok {
		t.Error("spec.mcpProxy.spec.mcpServer is the server's own name; it should be left out")
	}
	if _, ok := proxy["displayName"]; ok {
		t.Error("the proxy's display name is the server's; it should be left out")
	}
	if proxy["version"] != "v1" || !reflect.DeepEqual(proxy["gateways"], []any{"blue"}) {
		t.Errorf("proxy spec = %v", proxy)
	}
	if out := toYAML(t, res.Docs); strings.Contains(out, "mcp-s3cret") {
		t.Errorf("policy secret leaked:\n%s", out)
	}
	want := []string{"CHOREO_AM_GITHUB_SERVER_GUARD_APIKEY", "CHOREO_AM_GITHUB_SERVER_TOKEN"}
	if !reflect.DeepEqual(res.Placeholders, want) {
		t.Errorf("placeholders = %v", res.Placeholders)
	}
	got := planAllEnv(t, c, res.Docs, func(n string) (string, bool) { return "mcp-s3cret", true })
	if len(got) != 3 {
		t.Fatalf("planned %d documents, want server + proxy + scope", len(got))
	}
	for _, ch := range got {
		if ch.Action != apply.Unchanged {
			t.Errorf("change = %+v", ch)
		}
	}
}

// With the AI Gateway off the server is still exported, alone, with a warning.
func TestMcpServerExportGatewayOff(t *testing.T) {
	c, _ := newFake(t, map[string]route{
		mcpServerKey:   {status: 200, body: mcpServerServerDoc(redacted)},
		serverProxyKey: {status: 501, body: map[string]any{"code": "module_disabled", "message": "off"}},
	})
	res, err := McpServer(context.Background(), c, "github-server")
	if err != nil || len(res.Docs) != 1 || len(res.Warnings) != 1 {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
}

// ---- McpProxy ----

const (
	mcpProxyKey = "GET /mcp-proxies/github-mcp"
	scopesKey   = "GET /mcp-proxies/github-mcp/scopes"
)

func TestMcpProxyExportWithScopes(t *testing.T) {
	c, _ := newFake(t, map[string]route{
		mcpProxyKey: {status: 200, body: mcpProxyServerDoc()},
		scopesKey:   {status: 200, body: scopeList(scopeServerDoc("write", "push"), scopeServerDoc("read", "search", "list"))},
	})
	res, err := McpProxy(context.Background(), c, "github-mcp")
	docs := res.Docs
	if err != nil {
		t.Fatal(err)
	}
	want := []Doc{
		{
			"apiVersion": v1, "kind": "McpProxy",
			"metadata": map[string]any{"name": "github-mcp"},
			"spec": map[string]any{
				"displayName": "GitHub MCP", "version": "v1", "gateways": []any{"blue"},
				"upstream": map[string]any{"url": "https://mcp.github.example",
					"auth": map[string]any{"type": "bearer", "header": "Authorization", "value": "${env:CHOREO_AM_GITHUB_MCP_TOKEN}"}},
			},
		},
		{
			"apiVersion": v1, "kind": "McpProxyScope",
			"metadata": map[string]any{"name": "read"},
			"spec":     map[string]any{"description": "read scope", "tools": []any{"search", "list"}},
		},
		{
			"apiVersion": v1, "kind": "McpProxyScope",
			"metadata": map[string]any{"name": "write"},
			"spec":     map[string]any{"description": "write scope", "tools": []any{"push"}},
		},
	}
	if !reflect.DeepEqual(docs, want) {
		t.Fatalf("docs =\n%s\nwant\n%s", asJSON(t, docs), asJSON(t, want))
	}
	if !reflect.DeepEqual(res.Placeholders, []string{"CHOREO_AM_GITHUB_MCP_TOKEN"}) {
		t.Errorf("placeholders = %v", res.Placeholders)
	}
}

func TestMcpProxyExportNoScopes(t *testing.T) {
	c, _ := newFake(t, map[string]route{
		mcpProxyKey: {status: 200, body: mcpProxyServerDoc()},
		scopesKey:   {status: 200, body: scopeList()},
	})
	res, err := McpProxy(context.Background(), c, "github-mcp")
	docs := res.Docs
	if err != nil || len(docs) != 1 {
		t.Fatalf("docs = %v, err = %v", docs, err)
	}
}

func TestMcpProxyRoundTrip(t *testing.T) {
	c, _ := newFake(t, map[string]route{
		mcpProxyKey: {status: 200, body: mcpProxyServerDoc()},
		scopesKey:   {status: 200, body: scopeList(scopeServerDoc("write", "push"), scopeServerDoc("read", "search", "list"))},
	})
	res, err := McpProxy(context.Background(), c, "github-mcp")
	docs := res.Docs
	if err != nil {
		t.Fatal(err)
	}
	if got := planAll(t, c, docs); len(got) != 3 {
		t.Fatalf("planned %d documents, want proxy + 2 scopes", len(got))
	}
}

func TestMcpProxyErrors(t *testing.T) {
	c, _ := newFake(t, map[string]route{mcpProxyKey: {status: 404, body: nf()}})
	if _, err := McpProxy(context.Background(), c, "github-mcp"); err == nil {
		t.Fatal("want an error for a missing proxy")
	}
	c, _ = newFake(t, map[string]route{
		mcpProxyKey: {status: 200, body: mcpProxyServerDoc()},
		scopesKey:   {status: 500, body: map[string]any{"code": "BOOM", "message": "x"}},
	})
	if _, err := McpProxy(context.Background(), c, "github-mcp"); err == nil {
		t.Fatal("want an error when scopes fail")
	}
}

// ---- secrets ----

// TestExportNeverPrintsSecrets feeds both a redacted value and one the server
// let through in plain text: neither may reach the output.
func TestExportNeverPrintsSecrets(t *testing.T) {
	for _, value := range []string{redacted, "sk-live-very-secret"} {
		c, _ := newFake(t, map[string]route{
			providerKey:    {status: 200, body: providerServerDoc(value)},
			gwcfgKey:       {status: 404, body: nf()},
			mcpServerKey:   {status: 200, body: mcpServerServerDoc(value)},
			serverProxyKey: {status: 404, body: nf()},
		})
		p, err := LlmProvider(context.Background(), c, "openai-main")
		if err != nil {
			t.Fatal(err)
		}
		m, err := McpServer(context.Background(), c, "github-server")
		if err != nil {
			t.Fatal(err)
		}
		out := toYAML(t, append(p.Docs, m.Docs...))
		for _, bad := range []string{"REDACTED", "sk-live-very-secret"} {
			if strings.Contains(out, bad) {
				t.Errorf("value %q: output contains %q:\n%s", value, bad, out)
			}
		}
		if !strings.Contains(out, "${env:CHOREO_AM_OPENAI_MAIN_API_KEY}") || !strings.Contains(out, "${env:CHOREO_AM_GITHUB_SERVER_TOKEN}") {
			t.Errorf("value %q: placeholders missing:\n%s", value, out)
		}
	}
}

func TestMcpServerErrors(t *testing.T) {
	c, _ := newFake(t, map[string]route{mcpServerKey: {status: 404, body: nf()}})
	var ce clierr.CLIError
	if _, err := McpServer(context.Background(), c, "github-server"); !errors.As(err, &ce) || ce.Code != "NOT_FOUND" {
		t.Fatalf("err = %v", err)
	}
}

// TestDocumentKeepsOtherAnnotations: only the project annotation is placement;
// anything else a user set stays.
func TestDocumentKeepsOtherAnnotations(t *testing.T) {
	d, err := document(map[string]any{"metadata": map[string]any{"name": "x", "uid": uid1,
		"annotations": map[string]any{apply.AnnotationProject: "p", "team": "a"}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	if ann := sub(t, d, "metadata", "annotations"); !reflect.DeepEqual(ann, map[string]any{"team": "a"}) {
		t.Errorf("annotations = %v", ann)
	}
	if _, has := sub(t, d, "metadata")["uid"]; has {
		t.Error("uid not dropped")
	}
}

// ---- policy params ----

func guardrailPolicies() []any {
	return []any{map[string]any{
		"name": "semantic-guardrail", "version": "v1",
		"paths": []any{map[string]any{
			"path": "/*", "methods": []any{"POST"},
			"params": map[string]any{
				"apiKey":       "sk-real",
				"apiKeyHeader": "X-Guard-Key", // names the header, not a secret
				"header":       "Authorization",
				"jsonPath":     "$.messages",
				"threshold":    0.5,
				"nested":       map[string]any{"clientSecret": "s3cr3t", "label": "x"},
			},
		}},
	}}
}

func TestPolicySecretsBecomePlaceholders(t *testing.T) {
	c, _ := newFake(t, map[string]route{
		providerKey: {status: 200, body: providerServerDoc(redacted)},
		gwcfgKey:    {status: 200, body: map[string]any{"context": "/openai", "policies": guardrailPolicies()}},
	})
	res, err := LlmProvider(context.Background(), c, "openai-main")
	if err != nil {
		t.Fatal(err)
	}
	out := toYAML(t, res.Docs)
	for _, bad := range []string{"sk-real", "s3cr3t"} {
		if strings.Contains(out, bad) {
			t.Errorf("output contains %q:\n%s", bad, out)
		}
	}
	params := sub(t, res.Docs[0], "spec", "gatewayConfig")["policies"].([]any)[0].(map[string]any)["paths"].([]any)[0].(map[string]any)["params"].(map[string]any)
	want := map[string]any{
		"apiKey":       "${env:CHOREO_AM_OPENAI_MAIN_SEMANTIC_GUARDRAIL_APIKEY}",
		"apiKeyHeader": "X-Guard-Key",
		"header":       "Authorization",
		"jsonPath":     "$.messages",
		"threshold":    0.5,
		"nested":       map[string]any{"clientSecret": "${env:CHOREO_AM_OPENAI_MAIN_SEMANTIC_GUARDRAIL_CLIENTSECRET}", "label": "x"},
	}
	if !reflect.DeepEqual(params, want) {
		t.Errorf("params = %v\nwant %v", params, want)
	}
	wantNames := []string{
		"CHOREO_AM_OPENAI_MAIN_API_KEY", "CHOREO_AM_OPENAI_MAIN_SANDBOX_API_KEY",
		"CHOREO_AM_OPENAI_MAIN_SEMANTIC_GUARDRAIL_APIKEY", "CHOREO_AM_OPENAI_MAIN_SEMANTIC_GUARDRAIL_CLIENTSECRET",
	}
	if !reflect.DeepEqual(res.Placeholders, wantNames) {
		t.Errorf("placeholders = %v, want %v", res.Placeholders, wantNames)
	}
	// Setting each variable to the value the server holds plans unchanged.
	orig := map[string]string{
		"CHOREO_AM_OPENAI_MAIN_SEMANTIC_GUARDRAIL_APIKEY":       "sk-real",
		"CHOREO_AM_OPENAI_MAIN_SEMANTIC_GUARDRAIL_CLIENTSECRET": "s3cr3t",
	}
	planAllEnv(t, c, res.Docs, func(n string) (string, bool) {
		if v, ok := orig[n]; ok {
			return v, true
		}
		return "any", true
	})
}

func TestSecretParamNames(t *testing.T) {
	yes := []string{"apiKey", "api_key", "token", "accessToken", "password", "clientSecret", "credentials", "authKey",
		"authorization", "Authorization", "bearer", "bearerValue", "proxyAuth"}
	no := []string{"jsonPath", "header", "apiKeyHeader", "tokenHeader", "name", "keyName", "keywords", "threshold", "path", "tokenPrefix", "authHeader"}
	for _, n := range yes {
		if !secretParam(n) {
			t.Errorf("%q should be treated as a secret", n)
		}
	}
	for _, n := range no {
		if secretParam(n) {
			t.Errorf("%q should not be treated as a secret", n)
		}
	}
}

func TestPolicySecretNamesStayDistinct(t *testing.T) {
	pol := []any{map[string]any{"name": "g", "version": "v1", "paths": []any{
		map[string]any{"path": "/a", "methods": []any{"POST"}, "params": map[string]any{"apiKey": "one"}},
		map[string]any{"path": "/b", "methods": []any{"POST"}, "params": map[string]any{"apiKey": "two"}},
	}}}
	c, _ := newFake(t, map[string]route{
		providerKey: {status: 200, body: providerServerDoc(redacted)},
		gwcfgKey:    {status: 200, body: map[string]any{"policies": pol}},
	})
	res, err := LlmProvider(context.Background(), c, "openai-main")
	if err != nil {
		t.Fatal(err)
	}
	out := toYAML(t, res.Docs)
	if !strings.Contains(out, "OPENAI_MAIN_G_APIKEY}") || !strings.Contains(out, "OPENAI_MAIN_G_APIKEY_2}") {
		t.Errorf("two same-named params must get two variables:\n%s", out)
	}
}

// ---- disabled AI Gateway ----

var moduleOff = route{status: 501, body: map[string]any{"code": "MODULE_DISABLED", "message": "off"}}

func TestLlmProviderGatewayDisabledWarns(t *testing.T) {
	c, _ := newFake(t, map[string]route{
		providerKey: {status: 200, body: providerServerDoc(redacted)},
		gwcfgKey:    moduleOff,
	})
	res, err := LlmProvider(context.Background(), c, "openai-main")
	if err != nil || len(res.Docs) != 1 {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	if _, has := sub(t, res.Docs[0], "spec")["gatewayConfig"]; has {
		t.Error("gatewayConfig exported for a disabled module")
	}
	if !reflect.DeepEqual(res.Warnings, []string{"AI Gateway is disabled; gateway config were not exported"}) {
		t.Errorf("warnings = %v", res.Warnings)
	}
	planAll(t, c, res.Docs[:1]) // a file without the part still plans unchanged
}

func TestAgentGatewayDisabledWarnsForEveryPart(t *testing.T) {
	r := fullAgentRoutes()
	for _, k := range []string{settingsKey, modelsKey, mcpsKey, cardKey} {
		r[k] = moduleOff
	}
	c, _ := newFake(t, r)
	res, err := Agent(context.Background(), c, "triage", "triage-bot")
	if err != nil {
		t.Fatal(err)
	}
	spec := sub(t, res.Docs[0], "spec")
	for _, k := range []string{"settings", "modelConfigs", "mcpConfigs", "a2a"} {
		if _, has := spec[k]; has {
			t.Errorf("spec.%s exported for a disabled module", k)
		}
	}
	want := []string{"AI Gateway is disabled; settings, model configs, MCP configs, A2A settings were not exported"}
	if !reflect.DeepEqual(res.Warnings, want) {
		t.Errorf("warnings = %v", res.Warnings)
	}
}

func TestAgentProxyDisabledOmitsWholeA2A(t *testing.T) {
	r := fullAgentRoutes()
	r[a2aProxyKey] = moduleOff
	c, _ := newFake(t, r)
	res, err := Agent(context.Background(), c, "triage", "triage-bot")
	if err != nil {
		t.Fatal(err)
	}
	// A card URL alone would make apply remove the proxy it cannot see.
	if _, has := sub(t, res.Docs[0], "spec")["a2a"]; has {
		t.Error("a2a exported although its proxy could not be read")
	}
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "A2A settings") {
		t.Errorf("warnings = %v", res.Warnings)
	}
}

// ---- model config policy secrets ----

func TestModelConfigPolicySecrets(t *testing.T) {
	cfg := modelCfg("fast", uid1, "openai-main")
	cfg["spec"].(map[string]any)["configuration"] = map[string]any{"policies": guardrailPolicies()}
	r := bareAgentRoutes()
	r[modelsKey] = route{status: 200, body: listOf(cfg)}
	c, _ := newFake(t, r)
	res, err := Agent(context.Background(), c, "triage", "triage-bot")
	if err != nil {
		t.Fatal(err)
	}
	out := toYAML(t, res.Docs)
	if strings.Contains(out, "sk-real") || strings.Contains(out, "s3cr3t") {
		t.Errorf("secret printed:\n%s", out)
	}
	if !strings.Contains(out, "${env:CHOREO_AM_TRIAGE_BOT_FAST_SEMANTIC_GUARDRAIL_APIKEY}") {
		t.Errorf("placeholder missing:\n%s", out)
	}
	if len(res.Placeholders) != 2 || res.Placeholders[0] != "CHOREO_AM_TRIAGE_BOT_FAST_SEMANTIC_GUARDRAIL_APIKEY" {
		t.Errorf("placeholders = %v", res.Placeholders)
	}
	planAllEnv(t, c, res.Docs, func(n string) (string, bool) {
		switch {
		case strings.HasSuffix(n, "_APIKEY"):
			return "sk-real", true
		case strings.HasSuffix(n, "_CLIENTSECRET"):
			return "s3cr3t", true
		}
		return "any", true
	})
}

// ---- auth without a value, project proxies ----

func TestAuthTypeWithoutValueGetsPlaceholder(t *testing.T) {
	d := providerServerDoc(redacted)
	up := d["spec"].(map[string]any)["upstream"].(map[string]any)
	delete(up["main"].(map[string]any)["auth"].(map[string]any), "value")
	up["sandbox"].(map[string]any)["auth"] = map[string]any{"type": "none"}
	c, _ := newFake(t, map[string]route{providerKey: {status: 200, body: d}, gwcfgKey: {status: 404, body: nf()}})
	res, err := LlmProvider(context.Background(), c, "openai-main")
	if err != nil {
		t.Fatal(err)
	}
	u := sub(t, res.Docs[0], "spec", "upstream")
	if sub(t, u, "main", "auth")["value"] != "${env:CHOREO_AM_OPENAI_MAIN_API_KEY}" {
		t.Errorf("main auth = %v", sub(t, u, "main", "auth"))
	}
	if _, has := sub(t, u, "sandbox", "auth")["value"]; has {
		t.Errorf("auth type none got a value: %v", sub(t, u, "sandbox", "auth"))
	}
	if !reflect.DeepEqual(res.Placeholders, []string{"CHOREO_AM_OPENAI_MAIN_API_KEY"}) {
		t.Errorf("placeholders = %v", res.Placeholders)
	}
}

// A project proxy keeps its project; the proxy of an MCP server is exported
// with its server, and one an agent published has no source to apply.
func TestMcpProxyExportProjectAndRefusals(t *testing.T) {
	d := mcpProxyServerDoc()
	d["metadata"].(map[string]any)["annotations"] = map[string]any{apply.AnnotationProject: "triage"}
	c, _ := newFake(t, map[string]route{mcpProxyKey: {status: 200, body: d}, scopesKey: {status: 200, body: scopeList()}})
	res, err := McpProxy(context.Background(), c, "github-mcp")
	if err != nil {
		t.Fatal(err)
	}
	if ann := res.Docs[0]["metadata"].(map[string]any)["annotations"]; !reflect.DeepEqual(ann, map[string]any{apply.AnnotationProject: "triage"}) {
		t.Errorf("annotations = %v", ann)
	}

	for name, tc := range map[string]struct {
		spec map[string]any
		want string
	}{
		"server's proxy":     {map[string]any{"displayName": "x", "version": "v1", "mcpServer": "github-server"}, "amctl mcp-server export github-server"},
		"published by agent": {map[string]any{"displayName": "x", "version": "v1"}, "published from an agent"},
	} {
		t.Run(name, func(t *testing.T) {
			d := mcpProxyServerDoc()
			d["spec"] = tc.spec
			c, _ := newFake(t, map[string]route{mcpProxyKey: {status: 200, body: d}})
			_, err := McpProxy(context.Background(), c, "github-mcp")
			var ce clierr.CLIError
			if !errors.As(err, &ce) || ce.Code != clierr.Validation || !strings.Contains(ce.Message, tc.want) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

// A policy parameter must never reuse a variable the upstream credential
// already took: the two credentials are independent.
func TestPolicyPlaceholderAvoidsUpstreamName(t *testing.T) {
	pol := []any{map[string]any{"name": "api", "version": "v1", "paths": []any{
		map[string]any{"path": "/a", "methods": []any{"POST"}, "params": map[string]any{"key": "guard-key"}},
	}}}
	c, _ := newFake(t, map[string]route{
		providerKey: {status: 200, body: providerServerDoc(redacted)},
		gwcfgKey:    {status: 200, body: map[string]any{"policies": pol}},
	})
	res, err := LlmProvider(context.Background(), c, "openai-main")
	if err != nil {
		t.Fatal(err)
	}
	params := sub(t, res.Docs[0], "spec", "gatewayConfig")["policies"].([]any)[0].(map[string]any)["paths"].([]any)[0].(map[string]any)["params"].(map[string]any)
	if params["key"] != "${env:CHOREO_AM_OPENAI_MAIN_API_KEY_2}" {
		t.Errorf("key = %v", params["key"])
	}
	if !reflect.DeepEqual(res.Placeholders, []string{"CHOREO_AM_OPENAI_MAIN_API_KEY", "CHOREO_AM_OPENAI_MAIN_API_KEY_2", "CHOREO_AM_OPENAI_MAIN_SANDBOX_API_KEY"}) {
		t.Errorf("placeholders = %v", res.Placeholders)
	}
}

// Credentials hide under names no word list catches; the value's scheme and
// header-shaped objects give them away.
func TestPolicySecretsByValueAndHeaderObject(t *testing.T) {
	params := map[string]any{
		"authorization": "tok-1",
		"upstream":      "Bearer tok-2",
		"fallback":      "basic dXNlcjpwYXNz",
		"headers": []any{
			map[string]any{"name": "Authorization", "value": "tok-3"},
			map[string]any{"name": "X-Trace", "value": "on"},
		},
		"mode": "strict",
	}
	c := newCollector()
	scrubParams(params, "p", c)
	out := asJSON(t, params)
	for _, bad := range []string{"tok-1", "tok-2", "dXNlcjpwYXNz", "tok-3"} {
		if strings.Contains(out, bad) {
			t.Errorf("%q not scrubbed: %s", bad, out)
		}
	}
	hs := params["headers"].([]any)
	if hs[1].(map[string]any)["value"] != "on" || hs[0].(map[string]any)["name"] != "Authorization" || params["mode"] != "strict" {
		t.Errorf("non-secrets changed: %s", out)
	}
	if hs[0].(map[string]any)["value"] != "${env:CHOREO_AM_P_AUTHORIZATION_2}" {
		t.Errorf("header value = %v", hs[0].(map[string]any)["value"])
	}
}

func mcpProxyWithPolicy() map[string]any {
	d := mcpProxyServerDoc()
	d["spec"].(map[string]any)["policies"] = []any{map[string]any{"name": "guard", "version": "v1", "params": map[string]any{"apiKey": "mcp-s3cret", "mode": "strict"}}}
	return d
}

func TestMcpProxyPolicySecretsBecomePlaceholders(t *testing.T) {
	c, _ := newFake(t, map[string]route{
		mcpProxyKey: {status: 200, body: mcpProxyWithPolicy()},
		scopesKey:   {status: 200, body: scopeList()},
	})
	res, err := McpProxy(context.Background(), c, "github-mcp")
	if err != nil {
		t.Fatal(err)
	}
	if out := toYAML(t, res.Docs); strings.Contains(out, "mcp-s3cret") || !strings.Contains(out, "strict") {
		t.Fatalf("output:\n%s", out)
	}
	if !reflect.DeepEqual(res.Placeholders, []string{"CHOREO_AM_GITHUB_MCP_GUARD_APIKEY", "CHOREO_AM_GITHUB_MCP_TOKEN"}) {
		t.Errorf("placeholders = %v", res.Placeholders)
	}
	planAllEnv(t, c, res.Docs, func(n string) (string, bool) { return "mcp-s3cret", true })
}
