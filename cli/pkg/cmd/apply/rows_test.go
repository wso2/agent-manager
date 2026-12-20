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
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	applypkg "github.com/wso2/agent-manager/cli/pkg/apply"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/render"
)

func renderWith(t *testing.T, rep applypkg.Report, asJSON, hints bool) (string, string, error) {
	t.Helper()
	ios, _, out, errOut := iostreams.Test()
	ios.JSON = asJSON
	err := renderReport(ios, render.Scope{Instance: "default"}, rep, "", hints)
	return out.String(), errOut.String(), err
}

func TestNextHintsPointAtShowCommands(t *testing.T) {
	rep := applypkg.Report{Rows: []applypkg.Row{
		{Kind: applypkg.KindLlmProvider, Name: "openai", Action: applypkg.Created},
		{Kind: applypkg.KindLlmProviderGatewayConfig, Name: "openai", Owner: "openai", Action: applypkg.Updated},
		{Kind: applypkg.KindMcpServer, Name: "github", Action: applypkg.Unchanged},
		{Kind: applypkg.KindMcpProxy, Name: "gh-proxy", Action: applypkg.Updated},
		{Kind: applypkg.KindAgent, Name: "bot", Project: "default", Action: applypkg.Unchanged},
		{Kind: applypkg.KindAgentMcpConfig, Name: "gh", Project: "default", Owner: "bot", Action: applypkg.Created},
		{Kind: applypkg.KindAgentModelConfig, Name: "llm", Project: "default", Owner: "bot", Action: applypkg.Updated},
		{Kind: applypkg.KindAgentMcpConfig, Name: "old", Project: "default", Owner: "bot", Action: applypkg.Deleted},
	}}
	_, errOut, err := renderWith(t, rep, false, true)
	if err != nil {
		t.Fatal(err)
	}
	want := "\nNext:\n" +
		"  amctl llm-provider show openai\n" +
		"  amctl mcp-proxy show gh-proxy\n" +
		"  amctl agent show bot --project default\n"
	if errOut != want {
		t.Fatalf("stderr = %q, want %q", errOut, want)
	}
}

func TestNextHintsCapAtFive(t *testing.T) {
	var rows []applypkg.Row
	for i := range 7 {
		rows = append(rows, applypkg.Row{Kind: applypkg.KindMcpServer, Name: fmt.Sprintf("s%d", i), Action: applypkg.Created})
	}
	_, errOut, err := renderWith(t, applypkg.Report{Rows: rows}, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errOut, "  amctl mcp-server show s4\n  and 2 more\n") || strings.Contains(errOut, "s5") {
		t.Fatalf("stderr = %q", errOut)
	}
}

func TestNoNextHints(t *testing.T) {
	created := applypkg.Row{Kind: applypkg.KindMcpServer, Name: "github", Action: applypkg.Created}
	cases := map[string]struct {
		rep   applypkg.Report
		hints bool
	}{
		"dry run":   {applypkg.Report{Rows: []applypkg.Row{created}, DryRun: true}, true},
		"unchanged": {applypkg.Report{Rows: []applypkg.Row{{Kind: applypkg.KindMcpServer, Name: "github", Action: applypkg.Unchanged}}}, true},
		"failed run": {applypkg.Report{Rows: []applypkg.Row{created,
			{Kind: applypkg.KindMcpProxy, Name: "p", Action: applypkg.Failed, Err: errors.New("boom")}}}, true},
		"delete": {applypkg.Report{Rows: []applypkg.Row{created}}, false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, errOut, _ := renderWith(t, c.rep, false, c.hints)
			if strings.Contains(errOut, "Next:") {
				t.Fatalf("stderr = %q", errOut)
			}
		})
	}
}

func TestNextInJSONRows(t *testing.T) {
	rep := applypkg.Report{Rows: []applypkg.Row{
		{Kind: applypkg.KindMcpServer, Name: "github", Action: applypkg.Created},
		{Kind: applypkg.KindMcpProxy, Name: "p", Action: applypkg.Unchanged},
	}}
	out, errOut, err := renderWith(t, rep, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if errOut != "" {
		t.Fatalf("JSON mode wrote to stderr: %q", errOut)
	}
	var env struct {
		Data reportJSON `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatal(err)
	}
	if env.Data.Rows[0].Next != "amctl mcp-server show github" || env.Data.Rows[1].Next != "" {
		t.Fatalf("rows = %+v", env.Data.Rows)
	}
}

// A failed run carries no next field in JSON either.
func TestNoNextInJSONOnFailedRun(t *testing.T) {
	rep := applypkg.Report{Rows: []applypkg.Row{
		{Kind: applypkg.KindMcpServer, Name: "github", Action: applypkg.Created},
		{Kind: applypkg.KindMcpProxy, Name: "p", Action: applypkg.Failed, Err: errors.New("boom")},
	}}
	out, _, err := renderWith(t, rep, true, true)
	if err == nil {
		t.Fatal("want the row failure as the error")
	}
	var env struct {
		Data reportJSON `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatal(err)
	}
	if !env.Data.Failed || env.Data.Rows[0].Next != "" {
		t.Fatalf("data = %+v, want failed and no next", env.Data)
	}
}

func TestNextHintsForModels(t *testing.T) {
	rep := applypkg.Report{Rows: []applypkg.Row{
		{Kind: applypkg.KindModelEndpoint, Name: "partners", Action: applypkg.Created},
		{Kind: applypkg.KindModelEndpointGatewayConfig, Name: "partners", Action: applypkg.Updated},
		{Kind: applypkg.KindModel, Name: "chat", Action: applypkg.Unchanged},
		{Kind: applypkg.KindModelGatewayConfig, Name: "chat", Action: applypkg.Updated},
	}}
	_, errOut, err := renderWith(t, rep, false, true)
	if err != nil {
		t.Fatal(err)
	}
	want := "\nNext:\n  amctl model-endpoint show partners\n  amctl model show chat\n"
	if errOut != want {
		t.Fatalf("stderr = %q, want %q", errOut, want)
	}
}
