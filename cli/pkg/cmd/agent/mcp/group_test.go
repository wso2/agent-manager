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

package mcp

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

func Test_NewMCPCmd_registersSubcommands(t *testing.T) {
	ios, _, _, _ := iostreams.Test()
	cmd := NewMCPCmd(&cmdutil.Factory{IOStreams: ios})

	if cmd.Use != "mcp" {
		t.Errorf("Use = %q, want mcp", cmd.Use)
	}
	want := map[string]bool{"list": false, "get": false, "set": false, "unset": false}
	for _, c := range cmd.Commands() {
		if _, ok := want[c.Name()]; ok {
			want[c.Name()] = true
		}
	}
	for name, found := range want {
		if !found {
			t.Errorf("subcommand %q not registered under mcp", name)
		}
	}
}

func Test_NewMCPCmd_registersShellCompletions(t *testing.T) {
	ios, _, _, _ := iostreams.Test()
	cmd := NewMCPCmd(&cmdutil.Factory{IOStreams: ios})

	byName := make(map[string]*cobra.Command)
	for _, c := range cmd.Commands() {
		byName[c.Name()] = c
	}

	wantFlags := map[string][]string{
		"list":  nil,
		"get":   {"name"},
		"set":   {"name", "env", "proxy"},
		"unset": {"name", "env"},
	}
	for subName, flags := range wantFlags {
		sub, ok := byName[subName]
		if !ok {
			t.Fatalf("subcommand %q missing", subName)
		}
		if sub.ValidArgsFunction == nil {
			t.Errorf("mcp %s: ValidArgsFunction is nil", subName)
		}
		for _, fl := range flags {
			if _, ok := sub.GetFlagCompletionFunc(fl); !ok {
				t.Errorf("mcp %s: missing flag completion for --%s", subName, fl)
			}
		}
	}
}

func Test_NewMCPCmd_cobraCompleteEndToEnd(t *testing.T) {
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
		case "/orgs/acme/mcp-proxies":
			if got := r.URL.Query().Get("project"); got != "triage" {
				t.Errorf("mcp-proxies query project = %q, want triage", got)
			}
			w1, b1 := "weather-mcp", "billing-mcp"
			_ = json.NewEncoder(w).Encode(amsvc.MCPProxyListResponse{
				Count: 2,
				List:  []amsvc.MCPProxyListItem{{Id: &w1}, {Id: &b1}},
			})
		case "/orgs/acme/projects/triage/agents/order-bot/mcp-configs":
			_ = json.NewEncoder(w).Encode(amsvc.AgentModelConfigListResponse{
				Configs: []amsvc.AgentModelConfigListItem{
					{Name: "crm-tools", Type: "mcp"},
					{Name: "ignored-llm", Type: "llm"},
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
			args:      []string{"__complete", "--project", "triage", "mcp", "set", ""},
			wantLines: []string{"alpha-bot", "order-bot", ":4"},
		},
		{
			name:      "set --proxy",
			args:      []string{"__complete", "--project", "triage", "mcp", "set", "order-bot", "--proxy", ""},
			wantLines: []string{"billing-mcp", "weather-mcp", ":4"},
		},
		{
			name:      "set --env",
			args:      []string{"__complete", "--project", "triage", "mcp", "set", "order-bot", "--env", ""},
			wantLines: []string{"dev", "prod", ":4"},
		},
		{
			name:      "set --name",
			args:      []string{"__complete", "--project", "triage", "mcp", "set", "order-bot", "--name", ""},
			wantLines: []string{"crm-tools", ":4"},
		},
		{
			name:      "unset --name",
			args:      []string{"__complete", "--project", "triage", "mcp", "unset", "order-bot", "--name", ""},
			wantLines: []string{"crm-tools", ":4"},
		},
		{
			name:      "unset --env",
			args:      []string{"__complete", "--project", "triage", "mcp", "unset", "order-bot", "--env", ""},
			wantLines: []string{"dev", "prod", ":4"},
		},
		{
			name:      "get --name",
			args:      []string{"__complete", "--project", "triage", "mcp", "get", "order-bot", "--name", ""},
			wantLines: []string{"crm-tools", ":4"},
		},
		{
			name:      "list positional agent",
			args:      []string{"__complete", "--project", "triage", "mcp", "list", ""},
			wantLines: []string{"alpha-bot", "order-bot", ":4"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := &cobra.Command{Use: "amctl"}
			cmdutil.EnableOrgOverride(root, f)
			cmdutil.EnableProjectOverride(root, f)
			root.AddCommand(NewMCPCmd(f))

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
