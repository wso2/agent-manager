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
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func td(parts ...string) string {
	return filepath.Join(append([]string{"testdata", "read"}, parts...)...)
}

func mustRead(t *testing.T, p string) []Doc {
	t.Helper()
	docs, err := Read([]string{p})
	if err != nil {
		t.Fatalf("Read(%s): %v", p, err)
	}
	return docs
}

func wantErr(t *testing.T, p string, substrs ...string) {
	t.Helper()
	_, err := Read([]string{p})
	if err == nil {
		t.Fatalf("Read(%s): expected error", p)
	}
	for _, s := range substrs {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("error %q does not mention %q", err, s)
		}
	}
}

func TestReadSkipsOtherAPIVersions(t *testing.T) {
	docs := mustRead(t, td("skips"))
	if len(docs) != 1 || docs[0].Kind != KindLlmProvider || docs[0].Name != "openai-main" {
		t.Fatalf("got %+v", docs)
	}
}

func TestReadMultiDocFile(t *testing.T) {
	docs := mustRead(t, td("multi", "providers.yaml"))
	if len(docs) != 2 {
		t.Fatalf("got %d docs", len(docs))
	}
	kinds := []string{KindLlmProvider, KindMcpServer}
	for i, d := range docs {
		if d.Index != i || d.Kind != kinds[i] {
			t.Errorf("doc %d: got index %d kind %s", i, d.Index, d.Kind)
		}
	}
}

func TestReadRefusesAgentOwnedKinds(t *testing.T) {
	wantErr(t, td("owned"), "model.yaml", "AgentModelConfig",
		"put model configs under the Agent's spec.modelConfigs")
}

func TestReadRefusesSeparateGatewayConfig(t *testing.T) {
	wantErr(t, td("gwconfig"), "gateway-config.yaml", "LlmProviderGatewayConfig",
		"put the gateway config under the LlmProvider's spec.gatewayConfig")
}

func TestReadScopeOwnerIsFolderProxy(t *testing.T) {
	scopes := 0
	for _, d := range mustRead(t, td("scope")) {
		if d.Kind == KindMcpProxyScope {
			scopes++
			if d.Owner != "github-mcp" {
				t.Errorf("scope %s owner %q", d.Name, d.Owner)
			}
		}
	}
	if scopes != 2 {
		t.Errorf("got %d scopes", scopes)
	}
}

// An McpProxy's owner is only ever the McpServer that expanded it: an agent annotation on a standalone proxy does
// not let it pass as a server's proxy.
func TestReadIgnoresAgentAnnotationOnMcpProxy(t *testing.T) {
	p := filepath.Join(t.TempDir(), "proxy.yaml")
	body := "apiVersion: " + APIVersion + "\nkind: McpProxy\nmetadata:\n  name: github\n  annotations:\n    " +
		AnnotationAgent + ": github\nspec:\n  mcpServer: github\n"
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	docs := mustRead(t, p)
	if len(docs) != 1 || docs[0].Owner != "" {
		t.Fatalf("got %+v", docs)
	}
	if err := Validate(docs); err == nil || !strings.Contains(err.Error(), "spec.mcpProxy") {
		t.Fatalf("Validate = %v, want the standalone server proxy refused", err)
	}
}

func TestReadWalksDirectoriesRecursively(t *testing.T) {
	docs := mustRead(t, td("tree"))
	if len(docs) != 2 || docs[0].Name != "openai-main" || docs[1].Name != "triage-bot" {
		t.Fatalf("got %+v", docs)
	}
}

func TestReadSkipsNonMappingDocuments(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("a-list.yaml", "- one\n- two\n")
	write("b-scalar.yaml", "just a string\n")
	write("c-mixed.yaml", "- x\n---\napiVersion: "+APIVersion+"\nkind: McpServer\nmetadata:\n  name: m\n")
	docs := mustRead(t, dir)
	if len(docs) != 1 || docs[0].Name != "m" {
		t.Fatalf("got %+v", docs)
	}
	write("d-bad.yaml", "apiVersion: "+APIVersion+"\nkey: [unclosed\n")
	wantErr(t, dir, "d-bad.yaml", "document 0")
}

// A repository may hold YAML that is not YAML until rendered (a Helm chart's
// templates). Such a file is skipped unless it names our apiVersion, in which
// case it is meant for apply and the parse error stands.
func TestReadSkipsUnparseableForeignFiles(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("chart/templates/deployment.yaml", "{{- if .Values.x }}\napiVersion: apps/v1\nkind: Deployment\n{{- end }}\n")
	write("server.yaml", "apiVersion: "+APIVersion+"\nkind: McpServer\nmetadata:\n  name: m\n")
	docs := mustRead(t, dir)
	if len(docs) != 1 || docs[0].Name != "m" {
		t.Fatalf("got %+v", docs)
	}
	write("broken.yaml", "apiVersion: "+APIVersion+"\nkind: McpServer\nmetadata:\n  name: [b\n")
	wantErr(t, dir, "broken.yaml")
}
