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

func envOf(m map[string]string) Lookup {
	return func(n string) (string, bool) { v, ok := m[n]; return v, ok }
}

func TestResolveEnv(t *testing.T) {
	docs := []Doc{{Kind: KindMcpServer, Name: "x", File: "/a/x.yaml", Body: map[string]any{
		"spec": map[string]any{"h": []any{"Bearer ${env:CHOREO_AM_KEY}"}},
	}}}
	if err := Resolve(docs, ResolveOptions{Env: envOf(map[string]string{"CHOREO_AM_KEY": "sk"})}); err != nil {
		t.Fatal(err)
	}
	got := docs[0].Body["spec"].(map[string]any)["h"].([]any)[0]
	if got != "Bearer sk" {
		t.Fatalf("got %v", got)
	}
}

func TestResolveEnvWrongPrefix(t *testing.T) {
	docs := []Doc{{Body: map[string]any{"k": "${env:OPENAI_KEY}"}}}
	err := Resolve(docs, ResolveOptions{Env: envOf(map[string]string{"OPENAI_KEY": "x"})})
	if err == nil || !strings.Contains(err.Error(), "OPENAI_KEY") || !strings.Contains(err.Error(), "CHOREO_AM_") {
		t.Fatalf("err = %v", err)
	}
}

func TestResolveEnvUnset(t *testing.T) {
	docs := []Doc{{Body: map[string]any{"a": "${env:CHOREO_AM_MISSING}", "b": "${env:CHOREO_AM_OTHER}"}}}
	err := Resolve(docs, ResolveOptions{Env: envOf(nil)})
	if err == nil || !strings.Contains(err.Error(), "CHOREO_AM_MISSING") || !strings.Contains(err.Error(), "CHOREO_AM_OTHER") {
		t.Fatalf("expected all unset variables listed, got %v", err)
	}
}

func TestResolveFileRelativeToDocument(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "openapi.yaml"), []byte("openapi: 3"), 0o600); err != nil {
		t.Fatal(err)
	}
	docs := []Doc{{File: filepath.Join(dir, "d.yaml"), Body: map[string]any{"spec": "${file:openapi.yaml}"}}}
	if err := Resolve(docs, ResolveOptions{Roots: []string{dir}}); err != nil {
		t.Fatal(err)
	}
	if docs[0].Body["spec"] != "openapi: 3" {
		t.Fatalf("got %v", docs[0].Body["spec"])
	}
}

func TestResolveFileOutsideRoot(t *testing.T) {
	dir := t.TempDir()
	docs := []Doc{{File: filepath.Join(dir, "d.yaml"), Body: map[string]any{"spec": "${file:../../etc/passwd}"}}}
	err := Resolve(docs, ResolveOptions{Roots: []string{dir}})
	if err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("err = %v", err)
	}
}

func TestResolveDefaultProjectOnlyForAgentKinds(t *testing.T) {
	docs := []Doc{
		{Kind: KindAgent, Body: map[string]any{}},
		{Kind: KindAgentA2A, Body: map[string]any{}},
		{Kind: KindMcpProxy, Body: map[string]any{}},
		{Kind: KindAgent, Project: "own", Body: map[string]any{}},
	}
	if err := Resolve(docs, ResolveOptions{DefaultProject: "def"}); err != nil {
		t.Fatal(err)
	}
	want := []string{"def", "def", "", "own"}
	for i, w := range want {
		if docs[i].Project != w {
			t.Errorf("doc %d project = %q, want %q", i, docs[i].Project, w)
		}
	}
}

func TestResolveFileTrimsOneTrailingNewline(t *testing.T) {
	dir := t.TempDir()
	for name, c := range map[string]struct{ content, want string }{
		"lf":     {"secret\n", "secret"},
		"crlf":   {"secret\r\n", "secret"},
		"two":    {"secret\n\n", "secret\n"},
		"none":   {"secret", "secret"},
		"inside": {"a\nb\n", "a\nb"},
	} {
		if err := os.WriteFile(filepath.Join(dir, name+".txt"), []byte(c.content), 0o600); err != nil {
			t.Fatal(err)
		}
		docs := []Doc{{File: filepath.Join(dir, "d.yaml"), Body: map[string]any{"v": "${file:" + name + ".txt}"}}}
		if err := Resolve(docs, ResolveOptions{Roots: []string{dir}}); err != nil {
			t.Fatal(err)
		}
		if docs[0].Body["v"] != c.want {
			t.Errorf("%s: got %q, want %q", name, docs[0].Body["v"], c.want)
		}
	}
}

func TestResolveNoSubstituteLeavesReferences(t *testing.T) {
	docs := []Doc{{Kind: KindAgent, File: "/a/d.yaml", Body: map[string]any{
		"a": "${env:CHOREO_AM_UNSET}", "b": "${file:missing.txt}",
	}}}
	if err := Resolve(docs, ResolveOptions{NoSubstitute: true, DefaultProject: "p"}); err != nil {
		t.Fatalf("unresolved references must not fail: %v", err)
	}
	if docs[0].Project != "p" || docs[0].Body["a"] != "${env:CHOREO_AM_UNSET}" {
		t.Fatalf("got %+v", docs[0])
	}
}

func TestResolveCopiesSubstitutedIdentity(t *testing.T) {
	env := envOf(map[string]string{"CHOREO_AM_NAME": "triage-bot", "CHOREO_AM_PROJECT": "triage"})
	docs := []Doc{
		{Kind: KindAgent, Name: "${env:CHOREO_AM_NAME}", Project: "${env:CHOREO_AM_PROJECT}", Body: map[string]any{
			"metadata": map[string]any{"name": "${env:CHOREO_AM_NAME}",
				"annotations": map[string]any{AnnotationProject: "${env:CHOREO_AM_PROJECT}"}}}},
		{Kind: KindAgent, Name: "${env:CHOREO_AM_NAME}", Body: map[string]any{
			"metadata": map[string]any{"name": "${env:CHOREO_AM_NAME}"}}},
	}
	if err := Resolve(docs, ResolveOptions{Env: env, DefaultProject: "fallback"}); err != nil {
		t.Fatal(err)
	}
	if docs[0].Name != "triage-bot" || docs[0].Project != "triage" {
		t.Errorf("doc 0 = %q / %q", docs[0].Name, docs[0].Project)
	}
	if docs[1].Name != "triage-bot" || docs[1].Project != "fallback" {
		t.Errorf("doc 1 = %q / %q", docs[1].Name, docs[1].Project)
	}
}

// Delete resolves only the identity: a reference in metadata is substituted,
// one in spec is left alone and never blocks.
func TestResolveIdentityOnlySubstitutesMetadata(t *testing.T) {
	env := envOf(map[string]string{"CHOREO_AM_NAME": "triage-bot"})
	docs := []Doc{{Kind: KindAgent, Name: "${env:CHOREO_AM_NAME}", Body: map[string]any{
		"metadata": map[string]any{"name": "${env:CHOREO_AM_NAME}"},
		"spec":     map[string]any{"description": "${env:CHOREO_AM_UNSET}"}}}}
	if err := Resolve(docs, ResolveOptions{Env: env, DefaultProject: "triage", NoSubstitute: true}); err != nil {
		t.Fatal(err)
	}
	if docs[0].Name != "triage-bot" || docs[0].Project != "triage" {
		t.Errorf("doc = %q / %q", docs[0].Name, docs[0].Project)
	}
	if got := docs[0].Body["spec"].(map[string]any)["description"]; got != "${env:CHOREO_AM_UNSET}" {
		t.Errorf("spec was substituted: %v", got)
	}
}

func TestResolveScopeOwnerFollowsSubstitutedProxyName(t *testing.T) {
	env := envOf(map[string]string{"CHOREO_AM_PROXY": "github-mcp"})
	docs := []Doc{
		{Kind: KindMcpProxy, Name: "${env:CHOREO_AM_PROXY}", Body: map[string]any{"metadata": map[string]any{"name": "${env:CHOREO_AM_PROXY}"}}},
		{Kind: KindMcpProxyScope, Name: "read", Owner: "${env:CHOREO_AM_PROXY}", Body: map[string]any{"metadata": map[string]any{"name": "read"}}},
	}
	if err := Resolve(docs, ResolveOptions{Env: env}); err != nil {
		t.Fatal(err)
	}
	if docs[1].Owner != "github-mcp" {
		t.Errorf("scope owner = %q", docs[1].Owner)
	}
}

func TestResolveRecordsShortSecrets(t *testing.T) {
	docs := []Doc{{Body: map[string]any{"a": "${env:CHOREO_AM_FIVE}", "b": "${env:CHOREO_AM_FOUR}", "c": "${env:CHOREO_AM_THREE}"}}}
	err := Resolve(docs, ResolveOptions{Env: envOf(map[string]string{"CHOREO_AM_FIVE": "a9X!2", "CHOREO_AM_FOUR": "k3y!", "CHOREO_AM_THREE": "abc"})})
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(docs[0].Secrets, ",")
	if !strings.Contains(got, "a9X!2") || !strings.Contains(got, "k3y!") || strings.Contains(got, "abc") {
		t.Fatalf("secrets = %v", docs[0].Secrets)
	}
}

// An annotation that differs from an explicit --project wins, and the row
// says so; a linked default or a matching flag adds nothing.
func TestResolveNotesIgnoredProjectFlag(t *testing.T) {
	docs := []Doc{
		{Kind: KindAgent, Project: "prod", Body: map[string]any{}},
		{Kind: KindAgent, Project: "staging", Body: map[string]any{}},
		{Kind: KindAgent, Body: map[string]any{}},
		{Kind: KindLlmProvider, Project: "prod", Body: map[string]any{}},
	}
	if err := Resolve(docs, ResolveOptions{DefaultProject: "staging", ProjectFlag: "staging"}); err != nil {
		t.Fatal(err)
	}
	want := []string{`project "prod" from the annotation; --project "staging" ignored`, "", "", ""}
	for i, w := range want {
		if docs[i].Note != w {
			t.Errorf("doc %d note = %q, want %q", i, docs[i].Note, w)
		}
	}
	linked := []Doc{{Kind: KindAgent, Project: "prod", Body: map[string]any{}}}
	if err := Resolve(linked, ResolveOptions{DefaultProject: "staging"}); err != nil {
		t.Fatal(err)
	}
	if linked[0].Note != "" {
		t.Errorf("linked project noted: %q", linked[0].Note)
	}
}

// Delete addresses resources by name and project only: config names inside
// the Agent are resolved, while other annotations and every spec value are
// left as written, so an unset variable there never blocks a delete.
func TestResolveIdentityScope(t *testing.T) {
	env := envOf(map[string]string{"CHOREO_AM_CFG": "primary-llm", "CHOREO_AM_MCP": "github", "CHOREO_AM_PROJECT": "triage"})
	docs := []Doc{{Kind: KindAgent, Name: "triage-bot", Body: map[string]any{
		"metadata": map[string]any{"name": "triage-bot", "annotations": map[string]any{
			AnnotationProject:    "${env:CHOREO_AM_PROJECT}",
			"example.com/source": "${env:CHOREO_AM_UNSET}",
		}},
		"spec": map[string]any{
			"modelConfigs": []any{map[string]any{
				"metadata": map[string]any{"name": "${env:CHOREO_AM_CFG}"},
				"spec":     map[string]any{"providerName": "${env:CHOREO_AM_UNSET}"},
			}},
			"mcpConfigs": []any{map[string]any{"metadata": map[string]any{"name": "${env:CHOREO_AM_MCP}"}}},
		},
	}}}
	if err := Resolve(docs, ResolveOptions{Env: env, NoSubstitute: true}); err != nil {
		t.Fatal(err)
	}
	if docs[0].Project != "triage" {
		t.Errorf("project = %q", docs[0].Project)
	}
	ann := docs[0].Body["metadata"].(map[string]any)["annotations"].(map[string]any)
	if ann["example.com/source"] != "${env:CHOREO_AM_UNSET}" {
		t.Errorf("other annotation substituted: %v", ann["example.com/source"])
	}
	spec := docs[0].Body["spec"].(map[string]any)
	mc := spec["modelConfigs"].([]any)[0].(map[string]any)
	if mc["metadata"].(map[string]any)["name"] != "primary-llm" || mc["spec"].(map[string]any)["providerName"] != "${env:CHOREO_AM_UNSET}" {
		t.Errorf("model config = %v", mc)
	}
	if n := spec["mcpConfigs"].([]any)[0].(map[string]any)["metadata"].(map[string]any)["name"]; n != "github" {
		t.Errorf("mcp config name = %v", n)
	}
}

// Two folders may name their proxy the same way (${file:proxy-name}); each
// scope keeps the proxy of its own folder.
func TestResolveScopeOwnerPerDirectory(t *testing.T) {
	root := t.TempDir()
	var docs []Doc
	for _, p := range []string{"proxy-a", "proxy-b"} {
		dir := filepath.Join(root, p)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "proxy-name"), []byte(p+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		ref := "${file:proxy-name}"
		docs = append(docs,
			Doc{Kind: KindMcpProxy, Name: ref, File: filepath.Join(dir, "proxy.yaml"), Body: map[string]any{"metadata": map[string]any{"name": ref}}},
			Doc{Kind: KindMcpProxyScope, Name: "read-" + p, Owner: ref, File: filepath.Join(dir, "scope.yaml"), Body: map[string]any{"metadata": map[string]any{"name": "read-" + p}}},
		)
	}
	if err := Resolve(docs, ResolveOptions{Roots: []string{root}}); err != nil {
		t.Fatal(err)
	}
	if docs[1].Owner != "proxy-a" || docs[3].Owner != "proxy-b" {
		t.Fatalf("owners = %q, %q", docs[1].Owner, docs[3].Owner)
	}
}
