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

func writeDoc(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func docYAML(kind, name string) string {
	return "apiVersion: " + APIVersion + "\nkind: " + kind + "\nmetadata:\n  name: " + name + "\n"
}

func TestReadMissingPath(t *testing.T) {
	wantErr(t, filepath.Join(t.TempDir(), "nope.yaml"), "reading", "nope.yaml")
}

func TestReadScopeWithoutProxy(t *testing.T) {
	dir := t.TempDir()
	writeDoc(t, filepath.Join(dir, "scope.yaml"), docYAML(KindMcpProxyScope, "read"))
	wantErr(t, dir, "McpProxyScope", "read", "no MCP proxy")
}

// An McpServer's spec.mcpProxy is the proxy of its directory, so the scopes
// beside it belong to the proxy named after the server.
func TestReadScopeBesideServerProxy(t *testing.T) {
	dir := t.TempDir()
	writeDoc(t, filepath.Join(dir, "server.yaml"), docYAML(KindMcpServer, "github")+"spec:\n  mcpProxy: {}\n")
	writeDoc(t, filepath.Join(dir, "scope.yaml"), docYAML(KindMcpProxyScope, "read"))
	for _, d := range mustRead(t, dir) {
		if d.Kind == KindMcpProxyScope && d.Owner != "github" {
			t.Errorf("owner = %q", d.Owner)
		}
	}
	// A server without spec.mcpProxy writes no proxy for the scope.
	plain := t.TempDir()
	writeDoc(t, filepath.Join(plain, "server.yaml"), docYAML(KindMcpServer, "github"))
	writeDoc(t, filepath.Join(plain, "scope.yaml"), docYAML(KindMcpProxyScope, "read"))
	wantErr(t, plain, "no MCP proxy")
}

func TestReadTwoProxiesInOneDirectory(t *testing.T) {
	dir := t.TempDir()
	writeDoc(t, filepath.Join(dir, "a.yaml"), docYAML(KindMcpProxy, "one"))
	writeDoc(t, filepath.Join(dir, "b.yaml"), docYAML(KindMcpProxy, "two"))
	wantErr(t, dir, "more than one MCP proxy", "one", "two")
}

func TestReadSameProxyTwiceIsFine(t *testing.T) {
	dir := t.TempDir()
	writeDoc(t, filepath.Join(dir, "a.yaml"), docYAML(KindMcpProxy, "one")+"---\n"+docYAML(KindMcpProxy, "one"))
	if docs := mustRead(t, dir); len(docs) != 2 {
		t.Fatalf("got %d docs", len(docs))
	}
}

func TestReadIgnoresNonYAMLFiles(t *testing.T) {
	dir := t.TempDir()
	writeDoc(t, filepath.Join(dir, "notes.txt"), docYAML(KindMcpServer, "x"))
	writeDoc(t, filepath.Join(dir, "Upper.YML"), docYAML(KindMcpServer, "y"))
	docs := mustRead(t, dir)
	if len(docs) != 1 || docs[0].Name != "y" {
		t.Fatalf("got %+v", docs)
	}
}

func TestResolveFileSymlinkCannotEscapeRoot(t *testing.T) {
	outside := t.TempDir()
	writeDoc(t, filepath.Join(outside, "secret.txt"), "top-secret")
	root := t.TempDir()
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "link.txt")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	docs := []Doc{{File: filepath.Join(root, "d.yaml"), Body: map[string]any{"v": "${file:link.txt}"}}}
	err := Resolve(docs, ResolveOptions{Roots: []string{root}})
	if err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "top-secret") {
		t.Fatal("error leaks the file content")
	}
}

func TestResolveFileMissingAndWithoutRoots(t *testing.T) {
	dir := t.TempDir()
	docs := []Doc{{File: filepath.Join(dir, "d.yaml"), Body: map[string]any{"v": "${file:absent.txt}"}}}
	err := Resolve(docs, ResolveOptions{})
	if err == nil || !strings.Contains(err.Error(), "absent.txt") {
		t.Fatalf("err = %v", err)
	}
	// With no roots the document's own directory is the root.
	writeDoc(t, filepath.Join(dir, "ok.txt"), "fine-value")
	docs = []Doc{{File: filepath.Join(dir, "d.yaml"), Body: map[string]any{"v": "${file:ok.txt}", "l": []any{map[string]any{"n": "${file:ok.txt}"}}}}}
	if err := Resolve(docs, ResolveOptions{}); err != nil || docs[0].Body["v"] != "fine-value" {
		t.Fatalf("err = %v, body = %v", err, docs[0].Body)
	}
}

func TestResolveFileRootGivenAsFile(t *testing.T) {
	dir := t.TempDir()
	writeDoc(t, filepath.Join(dir, "ok.txt"), "fine-value")
	docFile := filepath.Join(dir, "d.yaml")
	writeDoc(t, docFile, "x: 1\n")
	docs := []Doc{{File: docFile, Body: map[string]any{"v": "${file:ok.txt}"}}}
	if err := Resolve(docs, ResolveOptions{Roots: []string{docFile}}); err != nil || docs[0].Body["v"] != "fine-value" {
		t.Fatalf("err = %v", err)
	}
}

// Once a file has yielded an amp document, a later parse error fails the read
// even when the apiVersion was spelled with an escape the raw bytes miss:
// skipping the file would silently drop the documents before the error.
func TestReadParseErrorAfterAmpDocument(t *testing.T) {
	dir := t.TempDir()
	// "\u0076" is the YAML escape for "v".
	escaped := strings.Replace(APIVersion, "/v1", "/"+string(rune(92))+"u00761", 1)
	first := "apiVersion: \"" + escaped + "\"\nkind: " + KindMcpServer + "\nmetadata:\n  name: x\n"
	writeDoc(t, filepath.Join(dir, "a.yaml"), first+"---\nkey: [unclosed\n")
	wantErr(t, dir, "a.yaml", "document 1")
}

// A document still on the retired group is refused with the fix, not skipped:
// skipping would leave the resource unchanged and exit 0.
func TestReadRefusesRetiredGroup(t *testing.T) {
	dir := t.TempDir()
	retired := "ai-control-plane" + ".choreolabs.com/v1" // built from parts for the repo's drift guard
	writeDoc(t, filepath.Join(dir, "triage.yaml"), "apiVersion: "+retired+"\nkind: Project\nmetadata:\n  name: triage\n")
	wantErr(t, dir, "triage.yaml", retired, APIVersion, "acp.choreolabs.com/project-id")
}
