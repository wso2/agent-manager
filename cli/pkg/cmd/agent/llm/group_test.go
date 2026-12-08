// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/config"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
)

func Test_NewLLMCmd_registersSubcommands(t *testing.T) {
	ios, _, _, _ := iostreams.Test()
	cmd := NewLLMCmd(&cmdutil.Factory{IOStreams: ios})

	if cmd.Use != "llm" {
		t.Errorf("Use = %q, want llm", cmd.Use)
	}
	want := map[string]bool{"list": false, "get": false, "set": false, "unset": false}
	for _, c := range cmd.Commands() {
		if _, ok := want[c.Name()]; ok {
			want[c.Name()] = true
		}
	}
	for name, found := range want {
		if !found {
			t.Errorf("subcommand %q not registered under llm", name)
		}
	}
}

func Test_NewLLMCmd_registersShellCompletions(t *testing.T) {
	ios, _, _, _ := iostreams.Test()
	cmd := NewLLMCmd(&cmdutil.Factory{IOStreams: ios})

	byName := make(map[string]*cobra.Command)
	for _, c := range cmd.Commands() {
		byName[c.Name()] = c
	}

	wantFlags := map[string][]string{
		"list":  nil,
		"get":   {"name"},
		"set":   {"name", "env", "provider"},
		"unset": {"name", "env"},
	}
	for subName, flags := range wantFlags {
		sub, ok := byName[subName]
		if !ok {
			t.Fatalf("subcommand %q missing", subName)
		}
		if sub.ValidArgsFunction == nil {
			t.Errorf("llm %s: ValidArgsFunction is nil", subName)
		}
		for _, fl := range flags {
			if _, ok := sub.GetFlagCompletionFunc(fl); !ok {
				t.Errorf("llm %s: missing flag completion for --%s", subName, fl)
			}
		}
	}
}

func Test_NewLLMCmd_cobraCompleteEndToEnd(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/orgs/acme/projects/triage/agents":
			_ = json.NewEncoder(w).Encode(amsvc.AgentListResponse{
				Agents: []amsvc.AgentResponse{
					{Name: "order-bot", DisplayName: "Order", ProjectName: "triage", CreatedAt: time.Now().UTC()},
					{Name: "alpha-bot", DisplayName: "Alpha", ProjectName: "triage", CreatedAt: time.Now().UTC()},
				},
			})
		case "/orgs/acme/environments":
			_ = json.NewEncoder(w).Encode([]amsvc.Environment{
				{Name: "prod", CreatedAt: time.Now().UTC()},
				{Name: "dev", CreatedAt: time.Now().UTC()},
			})
		case "/orgs/acme/llm-providers":
			_ = json.NewEncoder(w).Encode(amsvc.LLMProviderListResponse{
				Providers: []amsvc.LLMProviderListItem{
					{Id: "openai-prod", Name: "OpenAI"},
					{Id: "anthropic-dev", Name: "Anthropic"},
				},
			})
		case "/orgs/acme/projects/triage/agents/order-bot/model-configs":
			_ = json.NewEncoder(w).Encode(amsvc.AgentModelConfigListResponse{
				Configs: []amsvc.AgentModelConfigListItem{
					{Name: "primary-llm", Type: "llm"},
					{Name: "ignored-mcp", Type: "mcp"},
				},
			})
		default:
			t.Errorf("unexpected request path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client, err := amsvc.NewClientWithResponses(srv.URL)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	ios, _, _, _ := iostreams.Test()
	f := &cmdutil.Factory{
		IOStreams: ios,
		Config: func() (*config.Config, error) {
			return &config.Config{
				CurrentInstance: "default",
				Instances:       map[string]config.Instance{"default": {URL: srv.URL, CurrentOrg: "acme"}},
			}, nil
		},
		AgentManager: func(context.Context) (*amsvc.ClientWithResponses, error) { return client, nil },
	}

	tests := []struct {
		name      string
		args      []string
		wantLines []string
	}{
		{
			name:      "set positional agent",
			args:      []string{"__complete", "--project", "triage", "llm", "set", ""},
			wantLines: []string{"alpha-bot", "order-bot", ":4"},
		},
		{
			name:      "set --provider",
			args:      []string{"__complete", "--project", "triage", "llm", "set", "order-bot", "--provider", ""},
			wantLines: []string{"anthropic-dev", "openai-prod", ":4"},
		},
		{
			name:      "set --env",
			args:      []string{"__complete", "--project", "triage", "llm", "set", "order-bot", "--env", ""},
			wantLines: []string{"dev", "prod", ":4"},
		},
		{
			name:      "set --name",
			args:      []string{"__complete", "--project", "triage", "llm", "set", "order-bot", "--name", ""},
			wantLines: []string{"primary-llm", ":4"},
		},
		{
			name:      "unset --name",
			args:      []string{"__complete", "--project", "triage", "llm", "unset", "order-bot", "--name", ""},
			wantLines: []string{"primary-llm", ":4"},
		},
		{
			name:      "unset --env",
			args:      []string{"__complete", "--project", "triage", "llm", "unset", "order-bot", "--env", ""},
			wantLines: []string{"dev", "prod", ":4"},
		},
		{
			name:      "get --name",
			args:      []string{"__complete", "--project", "triage", "llm", "get", "order-bot", "--name", ""},
			wantLines: []string{"primary-llm", ":4"},
		},
		{
			name:      "list positional agent",
			args:      []string{"__complete", "--project", "triage", "llm", "list", ""},
			wantLines: []string{"alpha-bot", "order-bot", ":4"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := &cobra.Command{Use: "amctl"}
			cmdutil.EnableOrgOverride(root, f)
			cmdutil.EnableProjectOverride(root, f)
			root.AddCommand(NewLLMCmd(f))

			var out, errOut bytes.Buffer
			root.SetOut(&out)
			root.SetErr(&errOut)
			root.SetArgs(tt.args)
			if err := root.ExecuteContext(context.Background()); err != nil {
				t.Fatalf("execute %v: %v (stderr: %s)", tt.args, err, errOut.String())
			}
			got := strings.Split(strings.TrimSpace(out.String()), "\n")
			// Cobra also offers unset required flags when toComplete is empty;
			// filter those out so we assert strictly on our completion values
			// and the trailing directive.
			filtered := make([]string, 0, len(got))
			for _, line := range got {
				if !strings.HasPrefix(line, "--") {
					filtered = append(filtered, line)
				}
			}
			if strings.Join(filtered, ",") != strings.Join(tt.wantLines, ",") {
				t.Errorf("completion output = %v (raw: %v), want %v", filtered, got, tt.wantLines)
			}
		})
	}
}
