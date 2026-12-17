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

package mcpproxy

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/config"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
)

func TestGroupHasInitAndExport(t *testing.T) {
	io, _, _, _ := iostreams.Test()
	cfg := &config.Config{Path: filepath.Join(t.TempDir(), "config.yaml"), Instances: map[string]config.Instance{}}
	g := NewMCPProxyCmd(cmdutil.NewFactory(cfg, io))
	if g.Use != "mcp-proxy" {
		t.Errorf("Use = %q", g.Use)
	}
	for _, name := range []string{"init", "export"} {
		if c, _, err := g.Find([]string{name}); err != nil || c.Name() != name {
			t.Errorf("subcommand %q missing: %v", name, err)
		}
	}
}

func TestRunInitRunsOffline(t *testing.T) {
	io, _, out, _ := iostreams.Test()
	dir := filepath.Join(t.TempDir(), "d")
	if err := runInit(context.Background(), &InitOptions{IO: io, Name: "x", URL: "https://mcp.example.com/mcp", Dir: dir}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), dir) {
		t.Errorf("out = %q", out.String())
	}
}

// show completes a name for its one argument and nothing after it; without a
// configured org the completion is empty rather than an error.
func TestShowCompletesNames(t *testing.T) {
	io, _, _, _ := iostreams.Test()
	cfg := &config.Config{Path: filepath.Join(t.TempDir(), "config.yaml"), Instances: map[string]config.Instance{}}
	cmd := NewShowCmd(cmdutil.NewFactory(cfg, io))
	cmd.SetContext(context.Background())
	for _, args := range [][]string{nil, {"x"}} {
		got, dir := cmd.ValidArgsFunction(cmd, args, "")
		if got != nil || dir != cobra.ShellCompDirectiveNoFileComp {
			t.Errorf("args %v: got %v, %v", args, got, dir)
		}
	}
}
