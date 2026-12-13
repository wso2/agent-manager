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

package export

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	"github.com/wso2/agent-manager/cli/pkg/apply/kinds"
	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
)

// route is one stubbed response keyed by "METHOD /path". A non-empty seq
// replaces it: call n gets seq[n], and the last entry repeats, which serves
// the paging tests.
type route struct {
	status int
	body   any
	seq    []route
}

type fake struct {
	mu      sync.Mutex
	calls   map[string]int
	queries map[string][]string
}

func (f *fake) rawQueries(key string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.queries[key]...)
}

func (f *fake) count(key string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[key]
}

// newFake serves routes; an unrouted request gets a 500 so a stray call fails
// loudly. Only GETs are served: export never writes.
func newFake(t *testing.T, routes map[string]route) (*amsvc.ClientWithResponses, *fake) {
	t.Helper()
	f := &fake{calls: map[string]int{}, queries: map[string][]string{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Method + " " + r.URL.Path
		f.mu.Lock()
		f.calls[key]++
		n := f.calls[key] - 1
		f.queries[key] = append(f.queries[key], r.URL.RawQuery)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		rt, ok := routes[key]
		if !ok || r.Method != http.MethodGet {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": "NOT_STUBBED", "message": key})
			return
		}
		if len(rt.seq) > 0 {
			i := n
			if i >= len(rt.seq) {
				i = len(rt.seq) - 1
			}
			rt = rt.seq[i]
		}
		w.WriteHeader(rt.status)
		if rt.body != nil {
			_ = json.NewEncoder(w).Encode(rt.body)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := amsvc.NewClientWithResponses(srv.URL)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	return c, f
}

func nf() map[string]any { return map[string]any{"code": "NOT_FOUND", "message": "no"} }

const (
	uid1 = "11111111-1111-1111-1111-111111111111"
	uid2 = "22222222-2222-2222-2222-222222222222"
	ts   = "2026-01-02T03:04:05Z"
)

// toYAML renders docs as one multi-document stream, the way the commands
// print them.
func toYAML(t *testing.T, docs []Doc) string {
	t.Helper()
	var sb strings.Builder
	for i, d := range docs {
		b, err := yaml.Marshal(d)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if i > 0 {
			sb.WriteString("---\n")
		}
		sb.Write(b)
	}
	return sb.String()
}

// planAll writes docs to a file, then runs the exact path `apply -f` takes:
// Read, Resolve (every placeholder set to a value), Expand, Validate, and each
// handler's Plan against client. It returns every planned change.
func planAll(t *testing.T, c *amsvc.ClientWithResponses, docs []Doc) []apply.Change {
	t.Helper()
	return planAllEnv(t, c, docs, func(name string) (string, bool) { return "value-of-" + name, true })
}

// planAllEnv is planAll with the variable source chosen by the caller, for
// the tests that set a placeholder to the value the server holds.
func planAllEnv(t *testing.T, c *amsvc.ClientWithResponses, docs []Doc, env apply.Lookup) []apply.Change {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "export.yaml")
	if err := os.WriteFile(path, []byte(toYAML(t, docs)), 0o600); err != nil {
		t.Fatal(err)
	}
	read, err := apply.Read([]string{dir})
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if err := apply.Resolve(read, apply.ResolveOptions{Env: env, Roots: []string{dir}}); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	expanded, err := apply.Expand(read)
	if err != nil {
		t.Fatalf("expand: %v", err)
	}
	if err := apply.Validate(expanded); err != nil {
		t.Fatalf("validate: %v", err)
	}
	reg := kinds.Registry(c)
	var out []apply.Change
	for _, d := range apply.Sort(expanded) {
		ch, err := reg[d.Kind].Plan(context.Background(), d, false)
		if err != nil {
			t.Fatalf("plan %s %s: %v", d.Kind, d.Name, err)
		}
		if ch.Action != apply.Unchanged {
			t.Errorf("%s %s planned %s %v, want unchanged\n%s", d.Kind, d.Name, ch.Action, ch.Fields, toYAML(t, docs))
		}
		out = append(out, ch)
	}
	return out
}
