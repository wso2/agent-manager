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

package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	"github.com/wso2/agent-manager/cli/pkg/apply/kinds"
	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/config"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
)

const v1 = "ai-control-plane.choreolabs.com/v1"

type stubResp struct {
	status int
	body   any
}

func listBody(docs ...map[string]any) map[string]any {
	l := make([]any, len(docs))
	for i, d := range docs {
		l[i] = d
	}
	return map[string]any{"list": l, "count": len(docs), "pagination": map[string]any{"limit": 100, "offset": 0, "total": len(docs)}}
}

func agentRoutes() map[string]stubResp {
	return map[string]stubResp{
		"GET /agents/triage-bot": {200, map[string]any{
			"apiVersion": v1, "kind": "Agent",
			"metadata": map[string]any{"name": "triage-bot", "uid": "11111111-1111-1111-1111-111111111111",
				"creationTimestamp": "2026-01-02T03:04:05Z",
				"annotations":       map[string]any{apply.AnnotationProject: "support"}},
			"spec": map[string]any{"displayName": "Triage Bot",
				"provisioning": map[string]any{"type": "external"},
				"agentType":    map[string]any{"type": "agent-api"}},
			"status": map[string]any{"state": "ACTIVE"},
		}},
		"GET /agents/triage-bot/configurations": {404, map[string]any{"code": "NOT_FOUND", "message": "no"}},
		"GET /agents/triage-bot/model-configs": {200, listBody(map[string]any{
			"apiVersion": v1, "kind": "AgentModelConfig",
			"metadata": map[string]any{"name": "fast", "uid": "22222222-2222-2222-2222-222222222222"},
			"spec":     map[string]any{"providerName": "openai-main"},
			"status":   map[string]any{"url": "https://gw/fast"},
		})},
		"GET /agents/triage-bot/mcp-configs": {200, listBody()},
		"GET /agents/triage-bot/agent-card":  {404, map[string]any{"code": "NOT_FOUND", "message": "no"}},
	}
}

// serve answers from routes; an unrouted request gets 500 so a stray call fails.
func serve(t *testing.T, routes map[string]stubResp) func(context.Context) (*amsvc.ClientWithResponses, error) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		rt, ok := routes[r.Method+" "+r.URL.Path]
		if !ok {
			w.WriteHeader(500)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": "NOT_STUBBED", "message": r.URL.Path})
			return
		}
		w.WriteHeader(rt.status)
		_ = json.NewEncoder(w).Encode(rt.body)
	}))
	t.Cleanup(srv.Close)
	c, err := amsvc.NewClientWithResponses(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return func(context.Context) (*amsvc.ClientWithResponses, error) { return c, nil }
}

// exportCmd builds the real "agent export" under a group with --project.
func exportCmd(t *testing.T, client func(context.Context) (*amsvc.ClientWithResponses, error), args ...string) (*cobra.Command, *iostreams.IOStreams, *strings.Builder, *strings.Builder) {
	t.Helper()
	ios, _, _, _ := iostreams.Test()
	cfg := &config.Config{Path: filepath.Join(t.TempDir(), "config.yaml"), Instances: map[string]config.Instance{}}
	f := cmdutil.NewFactory(cfg, ios)
	f.AIGateway = client
	group := &cobra.Command{Use: "agent"}
	cmdutil.EnableProjectOverride(group, f)
	group.AddCommand(NewExportCmd(f))
	group.SetArgs(append([]string{"export"}, args...))
	group.SetOut(&strings.Builder{})
	group.SetErr(&strings.Builder{})
	o, e := &strings.Builder{}, &strings.Builder{}
	ios.Out, ios.ErrOut = o, e
	return group, ios, o, e
}

func TestExportCmd_PrintsApplyDocumentWithProject(t *testing.T) {
	group, _, out, _ := exportCmd(t, serve(t, agentRoutes()), "triage-bot", "--project", "support")
	if err := group.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "apiVersion: "+v1+"\nkind: Agent\nmetadata:\n") {
		t.Errorf("stdout = %q", out.String())
	}
	if !strings.Contains(out.String(), apply.AnnotationProject+": support") {
		t.Errorf("project annotation missing:\n%s", out.String())
	}
	if strings.Contains(out.String(), "status:") || strings.Contains(out.String(), "uid:") {
		t.Errorf("server-only fields leaked:\n%s", out.String())
	}
}

func TestExportCmd_NeedsProject(t *testing.T) {
	group, _, out, errOut := exportCmd(t, serve(t, agentRoutes()), "triage-bot")
	if err := group.Execute(); err == nil {
		t.Fatal("want an error without a project")
	}
	if out.String() != "" || !strings.Contains(errOut.String(), "no project") {
		t.Errorf("stdout = %q, stderr = %q", out.String(), errOut.String())
	}
}

func TestExportCmd_NotFoundNamesAgent(t *testing.T) {
	routes := map[string]stubResp{"GET /agents/ghost": {404, map[string]any{"code": "AGENT_NOT_FOUND", "message": "x"}}}
	group, _, _, errOut := exportCmd(t, serve(t, routes), "ghost", "--project", "support")
	if err := group.Execute(); err == nil {
		t.Fatal("want error")
	}
	if !strings.Contains(errOut.String(), `agent "ghost" not found`) {
		t.Errorf("stderr = %q", errOut.String())
	}
}

// TestExportCmd_RoundTripsThroughApply writes the printed YAML to a file and
// plans it with the apply engine against the same server: nothing changes.
func TestExportCmd_RoundTripsThroughApply(t *testing.T) {
	client := serve(t, agentRoutes())
	group, _, out, _ := exportCmd(t, client, "triage-bot", "--project", "support")
	if err := group.Execute(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "agent.yaml"), []byte(out.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	docs, err := apply.Read([]string{dir})
	if err != nil {
		t.Fatal(err)
	}
	if err := apply.Resolve(docs, apply.ResolveOptions{Env: func(string) (string, bool) { return "", false }, Roots: []string{dir}}); err != nil {
		t.Fatal(err)
	}
	docs, err = apply.Expand(docs)
	if err != nil {
		t.Fatal(err)
	}
	if err := apply.Validate(docs); err != nil {
		t.Fatal(err)
	}
	c, _ := client(context.Background())
	rep := apply.Apply(context.Background(), docs, kinds.Registry(c), apply.Options{DryRun: true})
	if len(rep.Rows) == 0 {
		t.Fatal("no rows")
	}
	for _, r := range rep.Rows {
		if r.Action != apply.Unchanged {
			t.Errorf("%s %s = %s %s, want unchanged", r.Kind, r.Name, r.Action, r.Detail)
		}
	}
}
