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

func mcpProxyServerDoc() map[string]any {
	return map[string]any{
		"apiVersion": v1, "kind": "McpProxy",
		"metadata": map[string]any{"name": "github-mcp", "uid": uid1, "creationTimestamp": ts},
		"spec": map[string]any{
			"displayName": "GitHub MCP", "version": "v1", "mcpServer": "github-server",
			"endpoints": []any{map[string]any{"id": "main", "gateways": []any{"blue"}}},
		},
		"status": map[string]any{"gateways": []any{map[string]any{"gatewayName": "blue", "status": "DEPLOYED"}}},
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
	docs, err := LlmProvider(context.Background(), c, "openai-main")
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
	docs, err := LlmProvider(context.Background(), c, "openai-main")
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
	docs, err := LlmProvider(context.Background(), c, "openai-main")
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
		{"gateway disabled", map[string]route{providerKey: {status: 200, body: providerServerDoc(redacted)}, gwcfgKey: {status: 501, body: map[string]any{"code": "MODULE_DISABLED", "message": "off"}}}, clierr.FeatureUnavailable},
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

const mcpServerKey = "GET /mcp-servers/github-server"

func TestMcpServerExport(t *testing.T) {
	c, _ := newFake(t, map[string]route{mcpServerKey: {status: 200, body: mcpServerServerDoc(redacted)}})
	docs, err := McpServer(context.Background(), c, "github-server")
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
	c, _ := newFake(t, map[string]route{mcpServerKey: {status: 200, body: mcpServerServerDoc(redacted)}})
	docs, err := McpServer(context.Background(), c, "github-server")
	if err != nil {
		t.Fatal(err)
	}
	planAll(t, c, docs)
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
	docs, err := McpProxy(context.Background(), c, "github-mcp")
	if err != nil {
		t.Fatal(err)
	}
	want := []Doc{
		{
			"apiVersion": v1, "kind": "McpProxy",
			"metadata": map[string]any{"name": "github-mcp"},
			"spec": map[string]any{
				"displayName": "GitHub MCP", "version": "v1", "mcpServer": "github-server",
				"endpoints": []any{map[string]any{"id": "main", "gateways": []any{"blue"}}},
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
}

func TestMcpProxyExportNoScopes(t *testing.T) {
	c, _ := newFake(t, map[string]route{
		mcpProxyKey: {status: 200, body: mcpProxyServerDoc()},
		scopesKey:   {status: 200, body: scopeList()},
	})
	docs, err := McpProxy(context.Background(), c, "github-mcp")
	if err != nil || len(docs) != 1 {
		t.Fatalf("docs = %v, err = %v", docs, err)
	}
}

func TestMcpProxyRoundTrip(t *testing.T) {
	c, _ := newFake(t, map[string]route{
		mcpProxyKey: {status: 200, body: mcpProxyServerDoc()},
		scopesKey:   {status: 200, body: scopeList(scopeServerDoc("write", "push"), scopeServerDoc("read", "search", "list"))},
	})
	docs, err := McpProxy(context.Background(), c, "github-mcp")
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
			providerKey:  {status: 200, body: providerServerDoc(value)},
			gwcfgKey:     {status: 404, body: nf()},
			mcpServerKey: {status: 200, body: mcpServerServerDoc(value)},
		})
		p, err := LlmProvider(context.Background(), c, "openai-main")
		if err != nil {
			t.Fatal(err)
		}
		m, err := McpServer(context.Background(), c, "github-server")
		if err != nil {
			t.Fatal(err)
		}
		out := toYAML(t, append(p, m...))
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
