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

package kinds

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

// route is one stubbed response keyed by "METHOD /path".
type route struct {
	status int
	body   any
	// capture, when non-nil, receives the decoded request body.
	capture *map[string]any
	// noProject exempts the route from the ?project= check, for operations
	// whose API takes no project.
	noProject bool
	// seq, when non-empty, replaces the route's own response: call n gets
	// seq[n], and the last entry repeats. It serves paging and Settle polling.
	seq []route
}

// server records how often each route was hit.
type server struct {
	mu      sync.Mutex
	calls   map[string]int
	queries map[string][]string
	order   []string
}

// rawQueries returns the raw query string of every call to key, in order.
func (s *server) rawQueries(key string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.queries[key]...)
}

// writes returns every non-GET request key in the order the server saw them.
func (s *server) writes() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, k := range s.order {
		if !strings.HasPrefix(k, "GET ") {
			out = append(out, k)
		}
	}
	return out
}

func (s *server) count(key string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[key]
}

// newServer serves routes; unrouted requests get a 500 so a stray call fails
// loudly. Every request must carry ?project=triage.
func newServer(t *testing.T, routes map[string]route) (*amsvc.ClientWithResponses, *server) {
	t.Helper()
	s := &server{calls: map[string]int{}, queries: map[string][]string{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Method + " " + r.URL.Path
		s.mu.Lock()
		s.calls[key]++
		n := s.calls[key] - 1
		s.queries[key] = append(s.queries[key], r.URL.RawQuery)
		s.order = append(s.order, key)
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if got := r.URL.Query().Get("project"); got != "triage" && r.Method != http.MethodPost && !routes[key].noProject {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": "NO_PROJECT", "message": "project = " + got})
			return
		}
		rt, ok := routes[key]
		if !ok {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": "NOT_STUBBED", "message": key})
			return
		}
		if len(rt.seq) > 0 {
			i := n
			if i >= len(rt.seq) {
				i = len(rt.seq) - 1
			}
			capture := rt.capture
			rt = rt.seq[i]
			if rt.capture == nil {
				rt.capture = capture
			}
		}
		if rt.capture != nil {
			raw, _ := io.ReadAll(r.Body)
			m := map[string]any{}
			_ = json.Unmarshal(raw, &m)
			*rt.capture = m
		}
		w.WriteHeader(rt.status)
		if rt.body != nil {
			_ = json.NewEncoder(w).Encode(rt.body)
		}
	}))
	t.Cleanup(srv.Close)
	client, err := amsvc.NewClientWithResponses(srv.URL)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	return client, s
}

// asCLI unwraps err into a clierr.CLIError.
func asCLI(err error, out *clierr.CLIError) bool { return errors.As(err, out) }
