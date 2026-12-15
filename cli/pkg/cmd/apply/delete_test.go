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
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/prompter"
	"github.com/wso2/agent-manager/cli/pkg/render"
)

func deleteOpts(t *testing.T, routes map[string]stub, yes bool) (*DeleteOptions, *fakeAPI, *iostreams.IOStreams, func() string) {
	t.Helper()
	client, api := newAPI(t, routes)
	ios, in, out, _ := iostreams.Test()
	return &DeleteOptions{
		IO:           ios,
		Prompter:     prompter.New(in, ios.ErrOut),
		Client:       client,
		ResolveScope: func(*cobra.Command, bool, bool) (string, string, error) { return "acme", "triage", nil },
		MakeScope:    func(org, proj string) render.Scope { return render.Scope{Instance: "test", Org: org, Project: proj} },
		Scope:        render.Scope{Instance: "test", Org: "acme", Project: "triage"},
		Files:        []string{fixture},
		Yes:          yes,
	}, api, ios, out.String
}

func nothingToDelete() map[string]stub {
	r := nothingExists()
	r["DELETE /agents/triage-bot"] = notFound
	r["DELETE /agents/triage-bot/agent-card/source"] = notFound
	return r
}

func TestDeleteNeedsYesWithoutTTY(t *testing.T) {
	opts, api, _, _ := deleteOpts(t, nothingToDelete(), false)
	err := runDelete(context.Background(), opts, "triage")
	var ce clierr.CLIError
	if !errors.As(err, &ce) || ce.Code != clierr.ConfirmationRequired {
		t.Fatalf("err = %v, want CONFIRMATION_REQUIRED", err)
	}
	if api.total() != 0 {
		t.Errorf("server saw %d requests", api.total())
	}
}

func TestDeleteReverseOrderRows(t *testing.T) {
	opts, _, _, out := deleteOpts(t, nothingToDelete(), true)
	if err := runDelete(context.Background(), opts, "triage"); err != nil {
		t.Fatalf("runDelete: %v", err)
	}
	var kindsSeen []string
	for _, l := range strings.Split(strings.TrimSpace(out()), "\n") {
		kindsSeen = append(kindsSeen, strings.Fields(l)[0])
	}
	want := []string{"AgentModelConfig", "AgentA2A", "Agent"} // the Set keeps everything, so it has no row
	if strings.Join(kindsSeen, ",") != strings.Join(want, ",") {
		t.Fatalf("kinds = %v, want %v", kindsSeen, want)
	}
	if !strings.Contains(out(), "absent") {
		t.Errorf("out = %q", out())
	}
}

func TestDeletePromptsOnTerminal(t *testing.T) {
	opts, api, ios, _ := deleteOpts(t, nothingToDelete(), false)
	ios.SetTerminal(true, true, true)
	in := ios.In.(interface{ WriteString(string) (int, error) })
	_, _ = in.WriteString("n\n")
	err := runDelete(context.Background(), opts, "triage")
	var ce clierr.CLIError
	if !errors.As(err, &ce) || ce.Code != clierr.ConfirmationRequired || api.total() != 0 {
		t.Fatalf("err = %v, requests = %d", err, api.total())
	}
}

func TestDeletePromptAccepted(t *testing.T) {
	opts, _, ios, out := deleteOpts(t, nothingToDelete(), false)
	ios.SetTerminal(true, true, true)
	in := ios.In.(interface{ WriteString(string) (int, error) })
	_, _ = in.WriteString("y\n")
	if err := runDelete(context.Background(), opts, "triage"); err != nil {
		t.Fatalf("runDelete: %v", err)
	}
	if !strings.Contains(out(), "absent") {
		t.Errorf("out = %q", out())
	}
}

func TestDeleteJSONAndFailure(t *testing.T) {
	routes := nothingToDelete()
	routes["DELETE /agents/triage-bot"] = stub{status: 500, body: map[string]any{"code": "BOOM", "message": "boom"}}
	opts, _, ios, out := deleteOpts(t, routes, true)
	ios.JSON = true
	err := runDelete(context.Background(), opts, "triage")
	if err == nil || !render.IsRendered(err) {
		t.Fatalf("err = %v", err)
	}
	if strings.Count(out(), "\"data\"") != 1 || !strings.Contains(out(), "failed") {
		t.Errorf("out = %q", out())
	}
}

func TestDeleteMissingEnvDoesNotBlock(t *testing.T) {
	opts, _, _, out := deleteOpts(t, nothingToDelete(), true)
	opts.Files = []string{writeFile(t, strings.Replace(envAgent, "%s", "CHOREO_AM_UNSET", 1))}
	if err := runDelete(context.Background(), opts, "triage"); err != nil {
		t.Fatalf("runDelete: %v\n%s", err, out())
	}
}

func TestDeleteDoesNotResolveReferences(t *testing.T) {
	opts, _, _, out := deleteOpts(t, nothingToDelete(), true)
	body := strings.Replace(envAgent, "%s", "CHOREO_AM_NEVER_SET", 1)
	body = strings.Replace(body, "  displayName: Triage Bot\n", "  displayName: Triage Bot\n  description: ${file:missing.txt}\n", 1)
	opts.Files = []string{writeFile(t, body)}
	if err := runDelete(context.Background(), opts, "triage"); err != nil {
		t.Fatalf("a missing secret must not block delete: %v\n%s", err, out())
	}
}

func TestDeleteJSONMarksFailure(t *testing.T) {
	routes := nothingToDelete()
	routes["DELETE /agents/triage-bot"] = stub{status: 500, body: map[string]any{"code": "BOOM", "message": "boom"}}
	opts, _, ios, out := deleteOpts(t, routes, true)
	ios.JSON = true
	_ = runDelete(context.Background(), opts, "triage")
	var env struct {
		Data struct {
			Failed bool `json:"failed"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out()), &env); err != nil || !env.Data.Failed {
		t.Fatalf("data.failed missing: %v %q", err, out())
	}
	opts, _, ios, out = deleteOpts(t, nothingToDelete(), true)
	ios.JSON = true
	if err := runDelete(context.Background(), opts, "triage"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out(), "\"failed\":true") {
		t.Fatalf("a clean run must not be marked failed: %q", out())
	}
}

func TestDeletePromptListsOnlyUserFacingDocuments(t *testing.T) {
	opts, _, ios, _ := deleteOpts(t, nothingToDelete(), false)
	ios.SetTerminal(true, true, true)
	in := ios.In.(interface{ WriteString(string) (int, error) })
	_, _ = in.WriteString("n\n")
	_ = runDelete(context.Background(), opts, "triage")
	errOut := ios.ErrOut.(interface{ String() string }).String()
	if !strings.Contains(errOut, "Agent triage-bot") || strings.Contains(errOut, "ConfigSet") || strings.Contains(errOut, "AgentA2A") {
		t.Fatalf("prompt = %q", errOut)
	}
	if !strings.Contains(errOut, "Delete these 1 resources?") {
		t.Fatalf("count wrong: %q", errOut)
	}
}

type failingPrompter struct{ prompter.Prompter }

func (failingPrompter) Confirm(string) (bool, error) { return false, errors.New("no tty") }

func TestDeletePrompterErrorRefuses(t *testing.T) {
	opts, api, ios, _ := deleteOpts(t, nothingToDelete(), false)
	ios.SetTerminal(true, true, true)
	opts.Prompter = failingPrompter{}
	err := runDelete(context.Background(), opts, "triage")
	var ce clierr.CLIError
	if !errors.As(err, &ce) || ce.Code != clierr.ConfirmationRequired || api.total() != 0 {
		t.Fatalf("err = %v, requests = %d", err, api.total())
	}
}

func TestDeleteProviderKeepsGatewayConfigAndPromptsOnce(t *testing.T) {
	routes := map[string]stub{
		"GET /llm-providers/openai-main":    {status: 200, body: map[string]any{}},
		"DELETE /llm-providers/openai-main": {status: 200, body: map[string]any{}},
	}
	opts, api, ios, out := deleteOpts(t, routes, false)
	opts.Files = []string{writeFile(t, providerWithGatewayConfig)}
	ios.SetTerminal(true, true, true)
	in := ios.In.(interface{ WriteString(string) (int, error) })
	_, _ = in.WriteString("y\n")
	if err := runDelete(context.Background(), opts, "triage"); err != nil {
		t.Fatal(err)
	}
	errOut := ios.ErrOut.(interface{ String() string }).String()
	if !strings.Contains(errOut, "LlmProvider openai-main") || strings.Contains(errOut, "GatewayConfig") || !strings.Contains(errOut, "Delete these 1 resources?") {
		t.Fatalf("prompt = %q", errOut)
	}
	if got := strings.Join(api.writes(), ","); got != "DELETE /llm-providers/openai-main" {
		t.Fatalf("writes = %s", got)
	}
	if !strings.Contains(out(), "kept") {
		t.Errorf("gateway config row should be kept: %q", out())
	}
}

func TestDeleteIgnoresApplyOnlySpecChecks(t *testing.T) {
	routes := nothingToDelete()
	routes["GET /agents/triage-bot/mcp-configs"] = emptyList()
	opts, api, _, out := deleteOpts(t, routes, true)
	body := strings.Replace(envAgent, "%s", "CHOREO_AM_UNSET", 1)
	body += "  modelConfigs:\n  mcpConfigs:\n    - metadata:\n        name: gh\n"
	opts.Files = []string{writeFile(t, body)}
	if err := runDelete(context.Background(), opts, "triage"); err != nil {
		t.Fatalf("runDelete: %v\n%s", err, out())
	}
	if !strings.Contains(out(), "AgentMcpConfig") {
		t.Errorf("the named MCP config was not looked up: %s (requests %v)", out(), api.writes())
	}
}

func TestDeleteResolvesReferencesInTheName(t *testing.T) {
	opts, api, _, out := deleteOpts(t, nothingToDelete(), true)
	opts.Files = []string{writeFile(t, strings.Replace(strings.Replace(envAgent, "%s", "CHOREO_AM_UNSET", 1),
		"name: triage-bot", "name: ${env:CHOREO_AM_AGENT}", 1))}
	opts.Env = func(n string) (string, bool) { return "triage-bot", n == "CHOREO_AM_AGENT" }
	if err := runDelete(context.Background(), opts, "triage"); err != nil {
		t.Fatalf("runDelete: %v\n%s", err, out())
	}
	if !strings.Contains(strings.Join(api.writes(), ","), "DELETE /agents/triage-bot") {
		t.Errorf("writes = %v", api.writes())
	}
}

func TestDeleteReportsIgnoredProjectFlag(t *testing.T) {
	opts, _, _, out := deleteOpts(t, nothingToDelete(), true)
	opts.ProjectFlag = "staging"
	if err := runDelete(context.Background(), opts, "staging"); err != nil {
		t.Fatalf("runDelete: %v", err)
	}
	if !strings.Contains(out(), `--project "staging" ignored`) {
		t.Errorf("out = %q", out())
	}
}
