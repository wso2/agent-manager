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
	"path/filepath"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/config"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
)

func TestInitCmd_RequiresMCPServer(t *testing.T) {
	io, _, _, _ := iostreams.Test()
	cfg := &config.Config{Path: t.TempDir() + "/config.yaml", Instances: map[string]config.Instance{}}
	cmd := NewInitCmd(cmdutil.NewFactory(cfg, io))
	cmd.SetArgs([]string{"x", "--dir", filepath.Join(t.TempDir(), "x")})
	cmd.SetOut(&strings.Builder{})
	cmd.SetErr(&strings.Builder{})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "mcp-server") {
		t.Fatalf("err = %v, want a required-flag error", err)
	}
}

func TestInitCmd_HonoursDir(t *testing.T) {
	io, _, out, _ := iostreams.Test()
	cfg := &config.Config{Path: t.TempDir() + "/config.yaml", Instances: map[string]config.Instance{}}
	dir := filepath.Join(t.TempDir(), "here")
	cmd := NewInitCmd(cmdutil.NewFactory(cfg, io))
	cmd.SetArgs([]string{"github-mcp", "--mcp-server", "github", "--dir", dir})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	docs, err := apply.Read([]string{dir})
	if err != nil || len(docs) != 1 || docs[0].Kind != apply.KindMcpProxy {
		t.Fatalf("docs = %v, err = %v", docs, err)
	}
	if !strings.Contains(out.String(), "amctl apply -f "+dir+" --dry-run") {
		t.Errorf("output = %q", out.String())
	}
}

func TestRunInit_RejectsBadServerHandle(t *testing.T) {
	io, _, _, _ := iostreams.Test()
	if err := runInit(&InitOptions{IO: io, Name: "p", MCPServer: "Bad/Server", Dir: filepath.Join(t.TempDir(), "d")}); err == nil {
		t.Fatal("want error")
	}
}
