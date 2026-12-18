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

// Package scaffold renders the starter folders that `amctl <kind> init`
// writes: one commented document per resource in the shape `amctl apply -f`
// reads. The text is built from templates, not marshalled, so the comments
// that teach a first-time user stay in the file. The package does no I/O
// except Write, and imports nothing from the command layer.
package scaffold

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

// Files maps a file name inside the new folder to its content.
type Files map[string][]byte

const header = "apiVersion: ai-control-plane.choreolabs.com/v1\n"

var (
	nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)
	envRef   = regexp.MustCompile(`\$\{env:([A-Za-z0-9_]+)\}`)
)

// q renders s as a YAML double-quoted scalar (JSON string syntax is valid
// YAML), so a value YAML would otherwise retype, such as null, true or 123,
// stays the string the user gave.
func q(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// bindingEnv is envName for the variables an agent reads its bindings from:
// a variable name cannot start with a digit (the server refuses one), so a
// digit-leading handle gets a leading "_".
// MaxEnvNameLength is the service's limit on an environment variable name
// (gwutil.ValidateEnvironmentVariableName).
const MaxEnvNameLength = 255

// LlmBindingNames are the variable names Agent writes for a model config
// bound to the LLM provider handle: its URL, then its API key.
func LlmBindingNames(handle string) []string {
	u := bindingEnv(handle)
	return []string{u + "_BASE_URL", u + "_API_KEY"}
}

// McpBindingNames are the variable names Agent writes for an MCP config
// bound to the proxy handle: its URL, then its API key.
func McpBindingNames(handle string) []string {
	u := bindingEnv(handle)
	return []string{u + "_MCP_URL", u + "_MCP_API_KEY"}
}

func bindingEnv(handle string) string {
	n := envName(handle)
	if n != "" && n[0] >= '0' && n[0] <= '9' {
		return "_" + n
	}
	return n
}

// envName turns a handle into the NAME part of a variable: uppercased, with
// every non-alphanumeric replaced by "_", so the name is stable and derivable.
func envName(handle string) string {
	return strings.ToUpper(nonAlnum.ReplaceAllString(handle, "_"))
}

// withCommon adds the .gitignore every folder gets and, when the main file
// references secrets through ${env:}, a .env.example listing exactly those
// variables so the two cannot drift.
func withCommon(mainName, mainText string) Files {
	f := Files{
		mainName:     []byte(mainText),
		".gitignore": []byte(".env\n"),
	}
	seen := map[string]bool{}
	var vars []string
	for _, m := range envRef.FindAllStringSubmatch(mainText, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			vars = append(vars, m[1])
		}
	}
	if len(vars) > 0 {
		var b strings.Builder
		b.WriteString("# Copy to .env (git-ignored), fill in, then before apply:\n#   set -a; source .env; set +a\n")
		for _, v := range vars {
			b.WriteString(v + "=\n")
		}
		f[".env.example"] = []byte(b.String())
	}
	return f
}

// LlmProvider renders an org-level LlmProvider folder whose gateway settings
// sit in spec.gatewayConfig, the way apply reads them.
func LlmProvider(name, template string) Files {
	key := "CHOREO_AM_" + envName(name) + "_API_KEY"
	text := header + fmt.Sprintf(`kind: LlmProvider
metadata:
  name: %[1]s
spec:
  displayName: %[1]s
  template: %[2]s                   # default upstream URL and auth scheme (see the llm-provider-templates API)
  upstream:
    main:
      url: https://api.example.com/v1   # replace with the provider's base URL
      auth:
        type: api-key
        header: Authorization
        value: "Bearer ${env:%[3]s}"   # write-only; read from your shell or --env-file
  gatewayConfig:                      # leave out to keep the server's gateway settings
    context: %[4]s
    # Where the control plane deploys it: handles from "amctl gateway list".
    gateways:
      - default
`, q(name), q(template), key, q("/"+name))
	return withCommon("llm-provider.yaml", text)
}

// McpServer renders an org-level McpServer folder. Tools are left out; the
// comment tells the user they can list them. The proxy that fronts the server
// is a commented spec.mcpProxy, and scopes.yaml a commented scope, so applying
// the folder as written deploys nothing.
func McpServer(name string) Files {
	key := "CHOREO_AM_" + envName(name) + "_TOKEN"
	text := header + fmt.Sprintf(`kind: McpServer
metadata:
  name: %[1]s
  # No project-id annotation: an org-level server. To make it a project's, add
  #   annotations:
  #     ai-control-plane.choreolabs.com/project-id: <project handle>
spec:
  displayName: %[1]s
  upstream:
    url: https://mcp.example.com/mcp   # replace with the MCP server's URL
    auth:
      type: api-key
      header: Authorization
      value: "Bearer ${env:%[2]s}"   # write-only; dropping auth removes the credential
  mcpSpecVersions:
    - "2025-06-18"
  # Tools, prompts and resources the server offers can be listed here, as tools/list
  # returns them:
  # tools:
  #   - name: my_tool
  #     description: What the tool does
  #     inputSchema: {type: object}
  # The MCP proxy that fronts this server on the gateways. It is named after the
  # server and lives where the server does; deleting the server deletes it.
  # mcpProxy:
  #   spec:
  #     version: v1.0
  #     context: %[3]s
  #     # Where the control plane deploys the proxy: handles from "amctl gateway list".
  #     # [] undeploys it; leaving the key out keeps where it is.
  #     gateways:
  #       - default
`, q(name), key, q("/"+name))
	f := withCommon("mcp-server.yaml", text)
	f["scopes.yaml"] = scopesExample
	return f
}

// McpProxy renders an McpProxy folder for a proxy that calls url: the org's,
// or project's when project is set. Scopes stay separate documents, so
// scopes.yaml holds only a commented example.
func McpProxy(name, url, project string) Files {
	key := "CHOREO_AM_" + envName(name) + "_TOKEN"
	meta := "  # No project-id annotation: an org-level proxy every project can use.\n"
	if project != "" {
		meta = fmt.Sprintf("  annotations:\n    ai-control-plane.choreolabs.com/project-id: %s\n", q(project))
	}
	text := header + fmt.Sprintf(`kind: McpProxy
metadata:
  name: %[1]s
%[4]sspec:
  displayName: %[1]s
  version: v1.0
  context: %[3]s
  upstream:
    url: %[2]s
    # auth:
    #   type: api-key
    #   header: Authorization
    #   value: "Bearer ${env:%[5]s}"   # write-only; dropping auth removes the credential
  # Where the control plane deploys the proxy: handles from "amctl gateway list".
  # [] undeploys it; leaving the key out keeps where it is.
  gateways:
    - default
`, q(name), q(url), q("/"+name), meta, key)
	f := withCommon("mcp-proxy.yaml", text)
	f["scopes.yaml"] = scopesExample
	return f
}

// scopesExample is the commented scope an MCP proxy's folder starts with.
var scopesExample = []byte(`# Scopes of this folder's MCP proxy, one McpProxyScope document each. They reach
# the gateway as the mcp-authz policy when the proxy uses identity security.
# apiVersion: ai-control-plane.choreolabs.com/v1
# kind: McpProxyScope
# metadata:
#   name: read-issues
# spec:
#   scope: github:issues:read
#   description: Read issues and comments
#   tools:
#     - get_issue
`)

// ModelTarget is one target of a Model folder: an LLM provider and the model
// name it knows.
type ModelTarget struct {
	Provider, Name string
}

// Model renders an org-level Model folder served by targets through the
// built-in openai endpoint, placed on the gateway default. Two or more targets
// get round-robin routing, which the server requires for them; one target gets
// the routing as a comment.
func Model(name string, targets []ModelTarget) Files {
	aliases := targetAliases(targets)
	var b strings.Builder
	b.WriteString(header)
	fmt.Fprintf(&b, `kind: Model
metadata:
  name: %[1]s
spec:
  displayName: %[1]s
  version: v1.0
  modelName: %[1]s                  # the name clients send in "model"; unique in the organization
  endpoints:                        # model endpoints that serve it; openai is built into every gateway
    - openai
  targets:                          # the first is the default
`, q(name))
	for i, t := range targets {
		fmt.Fprintf(&b, `    - provider: %s                 # the LLM provider folder, or one already on the server
      name: %s                     # the model name that provider knows
`, q(t.Provider), q(t.Name))
		if a := aliases[i]; a != "" {
			fmt.Fprintf(&b, "      alias: %s                    # another target has the name; routing names it by this\n", q(a))
		}
	}
	if len(targets) > 1 {
		b.WriteString(`  routing:                          # required with two or more targets
    policy:
      name: model-round-robin       # or model-weighted-round-robin, with params
      version: v1
    # params:
    #   models:                     # each target by alias, or by name when it is unique
    #     - model: <alias or name>
    #       weight: 3
`)
	} else {
		b.WriteString(`  # A second target needs routing:
  # routing:
  #   policy:
  #     name: model-round-robin     # or model-weighted-round-robin, with params
  #     version: v1
`)
	}
	b.WriteString(`  gatewayConfig:                    # leave out to keep the server's gateway settings
    # Where the control plane deploys it: handles from "amctl gateway list", one per environment.
    # Each must already serve the Model's endpoints and target providers.
    gateways:
      - default
`)
	return withCommon("model.yaml", b.String())
}

// Agent renders a project-level Agent folder with one model config per LLM
// provider and one MCP config per proxy. The lists are left out entirely when
// empty: an empty list in a file would delete every config on apply.
func Agent(name, project string, llmProviders, mcpProxies []string) Files {
	var b strings.Builder
	b.WriteString(header)
	fmt.Fprintf(&b, `kind: Agent
metadata:
  name: %[1]s
  annotations:
    ai-control-plane.choreolabs.com/project-id: %[2]s
spec:
  displayName: %[1]s
  provisioning:
    type: external                   # immutable after create
  agentType:
    type: external-agent-api         # immutable after create
`, q(name), q(project))
	if len(llmProviders) > 0 {
		b.WriteString("  modelConfigs:                      # the full set: configs not listed here are deleted on apply\n")
		for _, p := range llmProviders {
			n := LlmBindingNames(p)
			fmt.Fprintf(&b, `    - metadata:
        name: %[1]s
      spec:
        provider: %[1]s              # the LLM provider folder, or one already on the server
        environmentVariables:        # names the agent reads its binding from
          - key: url
            name: %[2]s
          - key: apikey
            name: %[3]s
`, q(p), n[0], n[1])
		}
	}
	if len(mcpProxies) > 0 {
		b.WriteString("  mcpConfigs:                        # the full set: configs not listed here are deleted on apply\n")
		for _, p := range mcpProxies {
			n := McpBindingNames(p)
			fmt.Fprintf(&b, `    - metadata:
        name: %[1]s
      spec:
        proxyName: %[1]s             # the MCP proxy folder, or one already on the server
        environmentVariables:
          - key: url
            name: %[2]s
          - key: apikey
            name: %[3]s
`, q(p), n[0], n[1])
		}
	}
	return withCommon("agent.yaml", b.String())
}

// Write creates dir and writes f into it. It refuses a folder that exists
// and is not empty, before writing anything, because an init that merged into
// existing files could overwrite the user's work.
func Write(dir string, f Files) error {
	if info, serr := os.Stat(dir); serr == nil && !info.IsDir() {
		return clierr.Newf(clierr.Validation, "%s exists and is not a folder", dir)
	}
	entries, err := os.ReadDir(dir)
	switch {
	case err == nil:
		if len(entries) > 0 {
			return clierr.Newf(clierr.Validation, "folder %s already exists and is not empty; choose another name or --dir", dir)
		}
	case os.IsNotExist(err):
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return clierr.Newf(clierr.Internal, "creating %s: %v", dir, err)
		}
	default:
		return clierr.Newf(clierr.Internal, "reading %s: %v", dir, err)
	}
	for name, content := range f {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o644); err != nil { //nolint:gosec // scaffold files are meant to be committed and readable
			return clierr.Newf(clierr.Internal, "writing %s: %v", filepath.Join(dir, name), err)
		}
	}
	return nil
}

// aliasUnsafe is what a target alias may not hold: the server takes letters,
// digits, '-' and '_' only.
var aliasUnsafe = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

// targetAliases gives each target whose name an earlier target already has an
// alias made from its provider and name, as the server requires targets to be
// told apart by alias or name. Other targets get none.
func targetAliases(targets []ModelTarget) []string {
	used := map[string]bool{}
	for _, t := range targets {
		used[t.Name] = true
	}
	seen := map[string]bool{}
	out := make([]string, len(targets))
	for i, t := range targets {
		if !seen[t.Name] {
			seen[t.Name] = true
			continue
		}
		out[i] = TargetAlias(t.Provider, t.Name, used)
	}
	return out
}

// TargetAlias makes an alias for a target from its provider and model name,
// with what the server refuses in an alias replaced by '-', and a -2, -3, ...
// suffix while the alias is in used. A provider and name that leave nothing
// make the alias "target". The alias is added to used.
func TargetAlias(provider, name string, used map[string]bool) string {
	base := strings.Trim(aliasUnsafe.ReplaceAllString(provider+"-"+name, "-"), "-")
	if len(base) > 90 {
		base = strings.TrimRight(base[:90], "-")
	}
	if base == "" {
		base = "target"
	}
	alias := base
	for n := 2; used[alias]; n++ {
		alias = fmt.Sprintf("%s-%d", base, n)
	}
	used[alias] = true
	return alias
}
