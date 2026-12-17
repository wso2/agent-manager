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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/config"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
)

func TestInitCmd_RequiresURL(t *testing.T) {
	io, _, _, _ := iostreams.Test()
	cfg := &config.Config{Path: t.TempDir() + "/config.yaml", Instances: map[string]config.Instance{}}
	cmd := NewInitCmd(cmdutil.NewFactory(cfg, io))
	f := cmd.Flags().Lookup("url")
	if f == nil || len(f.Annotations[cobra.BashCompOneRequiredFlag]) == 0 {
		t.Fatalf("--url must be a required flag: %+v", f)
	}
	if cmd.Flags().Lookup("mcp-server") != nil {
		t.Error("a server's proxy is written in its McpServer file, so init takes no --mcp-server")
	}
}

func TestRunInit_HonoursDir(t *testing.T) {
	io, _, out, _ := iostreams.Test()
	dir := filepath.Join(t.TempDir(), "here")
	if err := runInit(context.Background(), &InitOptions{IO: io, Name: "github-mcp", URL: "https://mcp.example.com/mcp", Project: "shop", Dir: dir}); err != nil {
		t.Fatal(err)
	}
	docs, err := apply.Read([]string{dir})
	if err != nil || len(docs) != 1 || docs[0].Kind != apply.KindMcpProxy || docs[0].Project != "shop" {
		t.Fatalf("docs = %v, err = %v", docs, err)
	}
	if !strings.Contains(out.String(), "amctl apply -f "+cmdutil.ShellArg(dir)+" --dry-run") {
		t.Errorf("output = %q", out.String())
	}
}

// The URL must be http or https and name a host, as the server requires; nothing is written otherwise.
func TestRunInit_RejectsAnURLThatIsNotHTTP(t *testing.T) {
	for _, bad := range []string{"github", "https://", "ftp://mcp.example.com", "http://%zz"} {
		io, _, _, _ := iostreams.Test()
		dir := filepath.Join(t.TempDir(), "d")
		if err := runInit(context.Background(), &InitOptions{IO: io, Name: "p", URL: bad, Dir: dir}); err == nil {
			t.Errorf("%q: want error", bad)
		}
		if _, err := os.Stat(dir); err == nil {
			t.Errorf("%q: the folder was created", bad)
		}
	}
}
