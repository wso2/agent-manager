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

package apply

import (
	"strings"
	"testing"
)

func wantValidateErr(t *testing.T, docs []Doc, subs ...string) {
	t.Helper()
	err := Validate(docs)
	if err == nil {
		t.Fatalf("expected error containing %q", subs)
	}
	for _, s := range subs {
		if !strings.Contains(err.Error(), s) {
			t.Fatalf("error %q missing %q", err, s)
		}
	}
}

func TestValidateUnknownKind(t *testing.T) {
	wantValidateErr(t, []Doc{{Kind: "Widget", Name: "w", File: "/a/w.yaml"}}, "/a/w.yaml", "Widget")
}

func TestValidateMissingName(t *testing.T) {
	wantValidateErr(t, []Doc{{Kind: KindLlmProvider, File: "/a/p.yaml"}}, "/a/p.yaml", "metadata.name")
}

func TestValidateDuplicate(t *testing.T) {
	wantValidateErr(t, []Doc{
		{Kind: KindLlmProvider, Name: "openai-main", File: "/a/one.yaml"},
		{Kind: KindLlmProvider, Name: "openai-main", File: "/a/two.yaml"},
	}, "/a/one.yaml", "/a/two.yaml", "openai-main")
}

func TestValidateDuplicateScopedToAgent(t *testing.T) {
	docs := []Doc{
		{Kind: KindAgentModelConfig, Name: "primary-llm", Project: "p", Owner: "a1", File: "/a/1.yaml"},
		{Kind: KindAgentModelConfig, Name: "primary-llm", Project: "p", Owner: "a2", File: "/a/2.yaml"},
	}
	if err := Validate(docs); err != nil {
		t.Fatal(err)
	}
}

func TestValidateOwnerAnnotationDoesNotSplitDuplicate(t *testing.T) {
	wantValidateErr(t, []Doc{
		{Kind: KindLlmProvider, Name: "x", Owner: "a1", File: "/a/1.yaml"},
		{Kind: KindLlmProvider, Name: "x", Owner: "a2", File: "/a/2.yaml"},
	}, "duplicate")
}

func urlProxy(name, project string) Doc {
	return Doc{Kind: KindMcpProxy, Name: name, Project: project, File: "/a/m.yaml",
		Body: map[string]any{"spec": map[string]any{"upstream": map[string]any{"url": "https://mcp.example.com"}}}}
}

func TestValidateProjectLevelMcpProxyAllowed(t *testing.T) {
	if err := Validate([]Doc{urlProxy("m", "p")}); err != nil {
		t.Fatal(err)
	}
}

func TestValidateAgentOwnedNeedsProject(t *testing.T) {
	wantValidateErr(t, []Doc{{Kind: KindAgent, Name: "bot", File: "/a/bot.yaml"}}, "--project")
}

func TestValidateA2ANameIsAgent(t *testing.T) {
	wantValidateErr(t, []Doc{{Kind: KindAgentA2A, Name: "x", Project: "p", Owner: "triage-bot", File: "/a/x.yaml"}}, "triage-bot")
}

func TestValidateSetNameIsAgent(t *testing.T) {
	wantValidateErr(t, []Doc{{Kind: KindAgentModelConfigSet, Name: "x", Project: "p", Owner: "triage-bot", File: "/a/x.yaml"}}, "triage-bot")
	if err := Validate([]Doc{{Kind: KindAgentMcpConfigSet, Name: "bot", Project: "p", Owner: "bot", File: "/a/x.yaml"}}); err != nil {
		t.Fatal(err)
	}
}

func TestSortOrder(t *testing.T) {
	kinds := []string{KindAgentMcpConfigSet, KindAgentMcpConfig, KindAgentA2A, KindAgentModelConfigSet, KindMcpProxyScope, KindAgent, KindMcpServer,
		KindLlmProviderGatewayConfig, KindAgentModelConfig, KindMcpProxy, KindAgentGatewaySettings, KindLlmProvider}
	var docs []Doc
	for _, k := range kinds {
		docs = append(docs, Doc{Kind: k, Name: k})
	}
	got := Sort(docs)
	want := []string{KindMcpServer, KindLlmProvider, KindMcpProxy, KindMcpProxyScope, KindLlmProviderGatewayConfig,
		KindAgent, KindAgentGatewaySettings, KindAgentA2A}
	for i, d := range got {
		switch {
		case i < 8:
			if d.Kind != want[i] {
				t.Fatalf("pos %d: got %s want %s", i, d.Kind, want[i])
			}
		case i < 10:
			// Model and MCP configs share a rank, so they keep input order.
			if d.Kind != KindAgentMcpConfig && d.Kind != KindAgentModelConfig {
				t.Fatalf("pos %d: %s", i, d.Kind)
			}
		default:
			if d.Kind != KindAgentModelConfigSet && d.Kind != KindAgentMcpConfigSet {
				t.Fatalf("pos %d: %s", i, d.Kind)
			}
		}
	}
	if docs[0].Kind != KindAgentMcpConfigSet {
		t.Fatal("Sort mutated its input")
	}
}

func TestValidateMcpProxySource(t *testing.T) {
	proxy := func(spec map[string]any, owner string) Doc {
		return Doc{Kind: KindMcpProxy, Name: "github-mcp", Owner: owner, File: "/a/m.yaml", Body: map[string]any{"spec": spec}}
	}
	url := map[string]any{"url": "https://mcp.example.com"}
	wantValidateErr(t, []Doc{proxy(map[string]any{"upstream": url, "endpoints": []any{}}, "")},
		"/a/m.yaml", "github-mcp", "spec.endpoints is gone")
	wantValidateErr(t, []Doc{proxy(map[string]any{"mcpServer": "github"}, "")},
		"github-mcp", "fronts the MCP server \"github\"", "spec.mcpProxy")
	wantValidateErr(t, []Doc{proxy(map[string]any{}, "")}, "github-mcp", "needs spec.upstream.url")
	wantValidateErr(t, []Doc{proxy(map[string]any{"upstream": map[string]any{}}, "")}, "github-mcp", "needs spec.upstream.url")
	wantValidateErr(t, []Doc{proxy(map[string]any{"upstream": nil}, "")}, "github-mcp", "needs spec.upstream.url")
	wantValidateErr(t, []Doc{proxy(map[string]any{"upstream": map[string]any{"url": "  "}}, "")}, "github-mcp", "needs spec.upstream.url")
	if err := Validate([]Doc{proxy(map[string]any{"upstream": url}, "")}); err != nil {
		t.Fatalf("URL proxy: %v", err)
	}
	// A server's spec.mcpProxy writes the proxy with the server as its owner.
	if err := Validate([]Doc{proxy(map[string]any{"mcpServer": "github"}, "github")}); err != nil {
		t.Fatalf("server's proxy: %v", err)
	}
	// Delete reads only identities, so a file the spec checks refuse still deletes.
	if err := ValidateIdentity([]Doc{proxy(map[string]any{"mcpServer": "github"}, "")}); err != nil {
		t.Fatalf("delete: %v", err)
	}
}

// Org-level resources are addressed by name alone, so a project annotation
// does not make two of them different resources.
func TestValidateOrgLevelDuplicateIgnoresProject(t *testing.T) {
	for _, kind := range []string{KindLlmProvider, KindMcpServer, KindMcpProxy, KindLlmProviderGatewayConfig} {
		err := validateIdentity([]Doc{
			{Kind: kind, Name: "x", Project: "p1", File: "/a/1.yaml"},
			{Kind: kind, Name: "x", Project: "p2", File: "/a/2.yaml"},
		}, false)
		if err == nil || !strings.Contains(err.Error(), "duplicate") {
			t.Errorf("%s: err = %v", kind, err)
		}
	}
	wantValidateErr(t, []Doc{
		{Kind: KindMcpProxyScope, Name: "read", Project: "p1", Owner: "m", File: "/a/1.yaml"},
		{Kind: KindMcpProxyScope, Name: "read", Project: "p2", Owner: "m", File: "/a/2.yaml"},
	}, "duplicate")
	if err := Validate([]Doc{
		{Kind: KindAgent, Name: "bot", Project: "p1", File: "/a/1.yaml"},
		{Kind: KindAgent, Name: "bot", Project: "p2", File: "/a/2.yaml"},
	}); err != nil {
		t.Fatalf("agents in two projects: %v", err)
	}
}

func TestValidateIdentitySkipsSpecChecks(t *testing.T) {
	d := []Doc{{Kind: KindMcpProxy, Name: "github-mcp", Body: map[string]any{"spec": map[string]any{"endpoints": []any{}}}}}
	if err := ValidateIdentity(d); err != nil {
		t.Fatal(err)
	}
}
