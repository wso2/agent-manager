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

package llmprovider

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

// exportRun runs the real export command against client and returns its
// stdout and stderr.
func exportRun(t *testing.T, client func(context.Context) (*amsvc.ClientWithResponses, error), args ...string) (string, string, error) {
	t.Helper()
	ios, _, _, _ := iostreams.Test()
	cfg := &config.Config{Path: filepath.Join(t.TempDir(), "config.yaml"), Instances: map[string]config.Instance{}}
	f := cmdutil.NewFactory(cfg, ios)
	f.AIGateway = client
	out, errOut := &strings.Builder{}, &strings.Builder{}
	ios.Out, ios.ErrOut = out, errOut
	group := &cobra.Command{Use: "g"}
	group.AddCommand(NewExportCmd(f))
	group.SetArgs(append([]string{"export"}, args...))
	group.SetOut(&strings.Builder{})
	group.SetErr(&strings.Builder{})
	err := group.Execute()
	return out.String(), errOut.String(), err
}

// planUnchanged writes yaml to a file, reads it back the way apply -f does
// (placeholders set from env) and asserts a dry run against client changes nothing.
func planUnchanged(t *testing.T, client func(context.Context) (*amsvc.ClientWithResponses, error), yaml string, env map[string]string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "x.yaml"), []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	docs, err := apply.Read([]string{dir})
	if err != nil {
		t.Fatal(err)
	}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	if err := apply.Resolve(docs, apply.ResolveOptions{Env: lookup, Roots: []string{dir}}); err != nil {
		t.Fatal(err)
	}
	if docs, err = apply.Expand(docs); err != nil {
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
