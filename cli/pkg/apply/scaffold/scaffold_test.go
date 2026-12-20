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

package scaffold

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

// readBack writes f to a fresh folder and loads it the way apply does.
func readBack(t *testing.T, f Files) []apply.Doc {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "x")
	if err := Write(dir, f); err != nil {
		t.Fatal(err)
	}
	docs, err := apply.Read([]string{dir})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	out, err := apply.Expand(docs)
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	return out
}

func kinds(docs []apply.Doc) map[string]int {
	m := map[string]int{}
	for _, d := range docs {
		m[d.Kind]++
	}
	return m
}

func TestScaffoldLlmProviderParsesAsApplyDoc(t *testing.T) {
	docs := readBack(t, LlmProvider("openai-main", "openai"))
	k := kinds(docs)
	if k[apply.KindLlmProvider] != 1 || k[apply.KindLlmProviderGatewayConfig] != 1 || len(docs) != 2 {
		t.Fatalf("kinds = %v", k)
	}
	spec := docs[0].Body["spec"].(map[string]any)
	if spec["template"] != "openai" || spec["displayName"] != "openai-main" {
		t.Errorf("spec = %v", spec)
	}
	gc := docs[1].Body["spec"].(map[string]any)
	if gc["context"] != "/openai-main" {
		t.Errorf("gatewayConfig = %v", gc)
	}
	f := LlmProvider("a", "anthropic")
	if !strings.Contains(string(f["llm-provider.yaml"]), `template: "anthropic"`) {
		t.Error("template flag not used")
	}
}

func TestScaffoldMcpServerParsesAsApplyDoc(t *testing.T) {
	docs := readBack(t, McpServer("github"))
	if len(docs) != 1 || docs[0].Kind != apply.KindMcpServer {
		t.Fatalf("docs = %+v", docs)
	}
	spec := docs[0].Body["spec"].(map[string]any)
	if _, ok := spec["tools"]; ok {
		t.Error("no tools expected")
	}
	if !strings.Contains(string(McpServer("github")["mcp-server.yaml"]), "CHOREO_AM_GITHUB_TOKEN") {
		t.Error("token variable missing")
	}
}

func TestScaffoldMcpProxyParsesAsApplyDoc(t *testing.T) {
	f := McpProxy("weather", "https://mcp.example.com/mcp", "")
	if !strings.Contains(string(f[".env.example"]), "CHOREO_AM_WEATHER_TOKEN") {
		t.Error(".env.example should name the variable the commented credential reads")
	}
	docs := readBack(t, f)
	k := kinds(docs)
	if len(docs) != 1 || k[apply.KindMcpProxy] != 1 || k[apply.KindMcpProxyScope] != 0 {
		t.Fatalf("kinds = %v", k)
	}
	if docs[0].Project != "" {
		t.Error("org-level proxy must not carry a project")
	}
	spec := docs[0].Body["spec"].(map[string]any)
	up, _ := spec["upstream"].(map[string]any)
	if up["url"] != "https://mcp.example.com/mcp" || spec["context"] != "/weather" || spec["mcpServer"] != nil {
		t.Errorf("spec = %v", spec)
	}
	if !reflect.DeepEqual(spec["gateways"], []any{"default"}) {
		t.Errorf("gateways = %v", spec["gateways"])
	}
	if err := apply.Validate(docs); err != nil {
		t.Errorf("the scaffold must validate: %v", err)
	}

	docs = readBack(t, McpProxy("weather", "https://mcp.example.com/mcp", "shop"))
	if docs[0].Project != "shop" {
		t.Errorf("project = %q", docs[0].Project)
	}
}

// The server's proxy is commented out, so applying the folder as written
// deploys nothing; uncommented, it expands to the server and its proxy.
func TestScaffoldMcpServerProxyIsCommented(t *testing.T) {
	text := string(McpServer("github")["mcp-server.yaml"])
	if !strings.Contains(text, "# mcpProxy:") {
		t.Fatalf("no commented mcpProxy:\n%s", text)
	}
	i := strings.Index(text, "  # mcpProxy:")
	uncommented := text[:i] + strings.NewReplacer("  # mcpProxy:", "  mcpProxy:", "  #   ", "    ").Replace(text[i:])
	f := McpServer("github")
	f["mcp-server.yaml"] = []byte(uncommented)
	docs, err := apply.Expand(readBack(t, f))
	if err != nil {
		t.Fatal(err)
	}
	k := kinds(docs)
	if k[apply.KindMcpServer] != 1 || k[apply.KindMcpProxy] != 1 {
		t.Fatalf("kinds = %v\n%s", k, uncommented)
	}
}

func TestScaffoldAgentParsesAsApplyDoc(t *testing.T) {
	docs := readBack(t, Agent("triage-bot", "support", []string{"openai-main"}, []string{"github-mcp"}))
	k := kinds(docs)
	if k[apply.KindAgent] != 1 || k[apply.KindAgentModelConfig] != 1 || k[apply.KindAgentMcpConfig] != 1 {
		t.Fatalf("kinds = %v", k)
	}
	if docs[0].Project != "support" {
		t.Errorf("project = %q", docs[0].Project)
	}
	if !strings.Contains(string(Agent("a", "p", []string{"openai-main"}, nil)["agent.yaml"]), "OPENAI_MAIN_API_KEY") {
		t.Error("env var names must be derived from the handle")
	}
}

func TestAgentInitOmitsEmptyLists(t *testing.T) {
	f := Agent("triage-bot", "support", nil, nil)
	text := string(f["agent.yaml"])
	for _, key := range []string{"\nspec:", "  provisioning:", "  agentType:"} {
		if !strings.Contains(text, key) {
			t.Errorf("missing %q", key)
		}
	}
	docs := readBack(t, f)
	spec := docs[0].Body["spec"].(map[string]any)
	if _, ok := spec["modelConfigs"]; ok {
		t.Error("modelConfigs must be omitted, an empty list would delete every config on apply")
	}
	if _, ok := spec["mcpConfigs"]; ok {
		t.Error("mcpConfigs must be omitted")
	}
	if len(docs) != 1 {
		t.Errorf("docs = %d, want only the Agent", len(docs))
	}
	if _, ok := f[".env.example"]; ok {
		t.Error("no secret referenced, so no .env.example")
	}
}

func TestWriteRefusesNonEmptyDir(t *testing.T) {
	dir := t.TempDir()
	keep := filepath.Join(dir, "mine.txt")
	if err := os.WriteFile(keep, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := Write(dir, McpServer("github"))
	var ce clierr.CLIError
	if !errors.As(err, &ce) || ce.Code != clierr.Validation {
		t.Fatalf("err = %v, want Validation", err)
	}
	if !strings.Contains(err.Error(), dir) {
		t.Errorf("error should name the folder: %v", err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("files were written: %v", entries)
	}
}

func TestWriteAcceptsEmptyExistingDirAndSetsModes(t *testing.T) {
	dir := t.TempDir()
	if err := Write(dir, McpServer("github")); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, "mcp-server.yaml"))
	// The umask may take bits away; the file must never get more than 0644.
	if err != nil || info.Mode().Perm()&^0o644 != 0 {
		t.Errorf("mode = %v, err = %v", info, err)
	}
	gi, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if strings.TrimSpace(string(gi)) != ".env" {
		t.Errorf(".gitignore = %q", gi)
	}
}

func TestEnvExampleListsEveryReference(t *testing.T) {
	ref := regexp.MustCompile(`\$\{env:([A-Za-z0-9_]+)\}`)
	cases := map[string]struct {
		f    Files
		main string
	}{
		"llm-provider": {LlmProvider("openai-main", "openai"), "llm-provider.yaml"},
		"mcp-server":   {McpServer("github"), "mcp-server.yaml"},
	}
	for name, c := range cases {
		matches := ref.FindAllStringSubmatch(string(c.f[c.main]), -1)
		if len(matches) == 0 {
			t.Fatalf("%s: no env reference", name)
		}
		example := string(c.f[".env.example"])
		for _, m := range matches {
			if !strings.Contains(example, "\n"+m[1]+"=") && !strings.HasPrefix(example, m[1]+"=") {
				t.Errorf("%s: .env.example lacks %s:\n%s", name, m[1], example)
			}
		}
	}
}

func TestEnvName(t *testing.T) {
	if got := envName("my-llm.v2"); got != "MY_LLM_V2" {
		t.Errorf("envName = %q", got)
	}
}

func TestWriteRefusesFilePath(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := Write(p, McpServer("github"))
	var ce clierr.CLIError
	if !errors.As(err, &ce) || ce.Code != clierr.Validation || !strings.Contains(err.Error(), "exists and is not a folder") {
		t.Fatalf("err = %v", err)
	}
	if b, _ := os.ReadFile(p); string(b) != "x" {
		t.Error("file was modified")
	}
}

// Names YAML would read as null, a bool or a number must stay strings.
func TestScaffoldQuotesValuesYAMLWouldRetype(t *testing.T) {
	for _, n := range []string{"null", "true", "123"} {
		docs := readBack(t, Agent(n, n, []string{n}, []string{n}))
		for _, d := range docs {
			if d.Name != n {
				t.Errorf("%s: %s name = %q", n, d.Kind, d.Name)
			}
			if d.Kind == apply.KindAgent && d.Project != n {
				t.Errorf("%s: project = %q", n, d.Project)
			}
		}
		spec := docs[0].Body["spec"].(map[string]any)
		if spec["displayName"] != n {
			t.Errorf("%s: displayName = %#v", n, spec["displayName"])
		}
		for _, d := range readBack(t, LlmProvider(n, n)) {
			if d.Name != n {
				t.Errorf("%s: provider %s name = %q", n, d.Kind, d.Name)
			}
			if d.Kind == apply.KindLlmProvider && d.Body["spec"].(map[string]any)["template"] != n {
				t.Errorf("%s: template = %#v", n, d.Body["spec"].(map[string]any)["template"])
			}
		}
		if d := readBack(t, McpServer(n)); d[0].Name != n {
			t.Errorf("%s: server name = %q", n, d[0].Name)
		}
		px := readBack(t, McpProxy(n, "https://mcp.example.com/mcp", ""))
		if px[0].Name != n || px[0].Body["spec"].(map[string]any)["context"] != "/"+n {
			t.Errorf("%s: proxy = %q, context %#v", n, px[0].Name, px[0].Body["spec"].(map[string]any)["context"])
		}
	}
}

func TestAgentBindingEnvNamesNeverStartWithADigit(t *testing.T) {
	text := string(Agent("bot", "support", []string{"123abc"}, []string{"9tools"})["agent.yaml"])
	for _, want := range []string{"name: _123ABC_BASE_URL", "name: _123ABC_API_KEY", "name: _9TOOLS_MCP_URL", "name: _9TOOLS_MCP_API_KEY"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
	if text := string(Agent("bot", "support", []string{"openai-main"}, nil)["agent.yaml"]); !strings.Contains(text, "name: OPENAI_MAIN_BASE_URL") {
		t.Errorf("ordinary names changed:\n%s", text)
	}
}

func TestScaffoldModelParsesAsApplyDoc(t *testing.T) {
	f := Model("chat", []ModelTarget{{Provider: "openai-main", Name: "gpt-4o"}})
	if _, ok := f[".env.example"]; ok {
		t.Error("a Model has no secrets, so no .env.example")
	}
	docs := readBack(t, f)
	k := kinds(docs)
	if len(docs) != 2 || k[apply.KindModel] != 1 || k[apply.KindModelGatewayConfig] != 1 {
		t.Fatalf("kinds = %v", k)
	}
	spec := docs[0].Body["spec"].(map[string]any)
	if spec["modelName"] != "chat" || spec["routing"] != nil || !strings.Contains(string(f["model.yaml"]), "# routing:") {
		t.Errorf("spec = %v", spec)
	}
	if gw := docs[1].Body["spec"].(map[string]any)["gateways"]; len(gw.([]any)) != 1 {
		t.Errorf("gateways = %v", gw)
	}
	// YAML would read a bare null or 123 as another type.
	two := readBack(t, Model("null", []ModelTarget{{Provider: "p", Name: "123"}, {Provider: "q", Name: "true"}}))
	s := two[0].Body["spec"].(map[string]any)
	if s["modelName"] != "null" || s["targets"].([]any)[0].(map[string]any)["name"] != "123" || s["routing"] == nil {
		t.Errorf("spec = %v", s)
	}
}

// Targets that share a model name, from one provider or several, are told
// apart by alias, as the server requires; distinct names get none.
func TestScaffoldModelAliasesCollidingTargetNames(t *testing.T) {
	aliasesOf := func(targets []ModelTarget) []any {
		docs := readBack(t, Model("chat", targets))
		var out []any
		for _, tg := range docs[0].Body["spec"].(map[string]any)["targets"].([]any) {
			out = append(out, tg.(map[string]any)["alias"])
		}
		return out
	}
	got := aliasesOf([]ModelTarget{{Provider: "openai-main", Name: "gpt-4o"}, {Provider: "azure.openai", Name: "gpt-4o"}, {Provider: "openai-main", Name: "gpt-4o-mini"}})
	if want := []any{nil, "azure-openai-gpt-4o", nil}; !reflect.DeepEqual(got, want) {
		t.Errorf("aliases = %v, want %v", got, want)
	}
	// An alias that another target already uses as its name gets a suffix.
	got = aliasesOf([]ModelTarget{{Provider: "p", Name: "m"}, {Provider: "q", Name: "q-m"}, {Provider: "q", Name: "m"}})
	if want := []any{nil, nil, "q-m-2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("aliases = %v, want %v", got, want)
	}
	if got := aliasesOf([]ModelTarget{{Provider: "p", Name: "m"}, {Provider: "q", Name: "n"}}); got[0] != nil || got[1] != nil {
		t.Errorf("distinct names: aliases = %v", got)
	}
}

// A provider and name made only of what an alias may not hold still get a
// nonempty alias, kept unique by the suffix.
func TestTargetAliasNeverEmpty(t *testing.T) {
	used := map[string]bool{}
	if got := TargetAlias("..", "//", used); got != "target" {
		t.Errorf("first alias: %q, want target", got)
	}
	if got := TargetAlias(".", "@", used); got != "target-2" {
		t.Errorf("second alias: %q, want target-2", got)
	}
}
