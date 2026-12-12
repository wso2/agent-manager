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

package mcpserver

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
)

func TestRunInit_WritesFolder(t *testing.T) {
	io, _, out, _ := iostreams.Test()
	dir := filepath.Join(t.TempDir(), "github")
	if err := runInit(context.Background(), &InitOptions{IO: io, Name: "github", Dir: dir}); err != nil {
		t.Fatal(err)
	}
	docs, err := apply.Read([]string{dir})
	if err != nil || len(docs) != 1 || docs[0].Kind != apply.KindMcpServer {
		t.Fatalf("docs = %v, err = %v", docs, err)
	}
	if !strings.Contains(out.String(), "amctl apply -f "+cmdutil.ShellArg(dir)+" --dry-run") {
		t.Errorf("output = %q", out.String())
	}
}

func TestRunInit_JSON(t *testing.T) {
	io, _, out, _ := iostreams.Test()
	io.JSON = true
	if err := runInit(context.Background(), &InitOptions{IO: io, Name: "github", Dir: filepath.Join(t.TempDir(), "g")}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "\"mcp-server.yaml\"") {
		t.Errorf("json = %s", out.String())
	}
}

func TestRunInit_RejectsBadName(t *testing.T) {
	io, _, _, _ := iostreams.Test()
	if err := runInit(context.Background(), &InitOptions{IO: io, Name: "../x", Dir: filepath.Join(t.TempDir(), "d")}); err == nil {
		t.Fatal("want error")
	}
}
