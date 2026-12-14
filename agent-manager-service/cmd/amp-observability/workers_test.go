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

package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/query"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/query/querytest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/store/memory"
)

// workerCore is a core that answers every internal route and counts the calls.
type workerCore struct {
	srv     *httptest.Server
	mu      sync.Mutex
	calls   map[string]int
	reports []obsproto.Report
}

func newWorkerCore(t *testing.T) *workerCore {
	t.Helper()
	c := &workerCore{calls: map[string]int{}}
	c.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.calls[r.URL.Path]++
		switch r.URL.Path {
		case "/hb":
			_ = json.NewEncoder(w).Encode(map[string]any{"token": "workload-token", "endpoints": map[string]string{
				obsproto.EndpointLease: c.srv.URL + obsproto.PathLease, obsproto.EndpointReport: c.srv.URL + "/report",
				obsproto.EndpointRunsLease: c.srv.URL + obsproto.PathRunsLease, obsproto.EndpointRunsReport: c.srv.URL + obsproto.PathRunsReport,
			}})
		case "/report":
			var rep obsproto.Report
			_ = json.NewDecoder(r.Body).Decode(&rep)
			c.reports = append(c.reports, rep)
			w.WriteHeader(http.StatusNoContent)
		case obsproto.PathLease:
			_, _ = w.Write([]byte(`{"tasks":[]}`))
		case obsproto.PathRunsLease:
			_, _ = w.Write([]byte(`{"run":null}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(c.srv.Close)
	return c
}

func (c *workerCore) seen() (map[string]int, []obsproto.Report) {
	c.mu.Lock()
	defer c.mu.Unlock()
	calls := map[string]int{}
	for k, v := range c.calls {
		calls[k] = v
	}
	return calls, append([]obsproto.Report(nil), c.reports...)
}

// TestNoRunnerNoRunLease: without a runner address no run worker starts and
// no run lease is ever asked for, and the report names no runner; with one,
// runs are leased and the report says the runner is connected.
func TestNoRunnerNoRunLease(t *testing.T) {
	runner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ok","customCode":"on"}`))
	}))
	defer runner.Close()
	for name, addr := range map[string]string{"no runner": "", "a runner": runner.URL} {
		t.Run(name, func(t *testing.T) {
			core := newWorkerCore(t)
			client, err := query.CoreClient(core.srv.URL+"/hb", true)
			if err != nil {
				t.Fatal(err)
			}
			log := slog.New(slog.DiscardHandler)
			session := query.NewSession(core.srv.URL+"/hb", "cred-id.secret", "q-1", "test", client, log)
			keysFile := filepath.Join(t.TempDir(), "jwks.json")
			querytest.WriteKeySet(t, keysFile, querytest.NewSigner(t, "k1"))
			keys, err := query.LoadKeys(keysFile)
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := runnerSettings(func(key string) string {
				if key == "query.runner-url" {
					return addr
				}
				return ""
			})
			if err != nil {
				t.Fatal(err)
			}
			traces := memory.New()
			var worker *query.RunWorker
			if cfg.URL != "" {
				if worker, err = query.NewRunWorker(session, traces, cfg, log); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			startWorkers(ctx, session, "memory", traces, traces, keys, nil, worker, log)

			var calls map[string]int
			var reports []obsproto.Report
			for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
				calls, reports = core.seen()
				if len(reports) > 0 && (addr == "" || calls[obsproto.PathRunsLease] > 0) {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("calls = %v, reports = %+v within 10 seconds", calls, reports)
				}
			}
			if addr != "" {
				if reports[0].Runner != obsproto.RunnerConnected {
					t.Errorf("report's runner = %q, want connected", reports[0].Runner)
				}
				return
			}
			// A run worker leases within a second of the first heartbeat.
			time.Sleep(2 * time.Second)
			calls, reports = core.seen()
			if calls[obsproto.PathRunsLease] != 0 || calls[obsproto.PathRunsReport] != 0 {
				t.Errorf("calls = %v, want no run lease or report without a runner", calls)
			}
			if reports[0].Runner != "" {
				t.Errorf("report's runner = %q, want none", reports[0].Runner)
			}
		})
	}
}

// TestRunnerSettings: the runner settings take their defaults, and refuse an
// address or a number out of range, naming the variable.
func TestRunnerSettings(t *testing.T) {
	config := func(values map[string]string) func(string) string {
		return func(k string) string { return values[k] }
	}
	cfg, err := runnerSettings(config(map[string]string{"query.runner-url": "http://evaluation-runner:8080"}))
	if err != nil || cfg.BatchTraces != 20 || cfg.BatchBytes != 8<<20 || cfg.Timeout != 660*time.Second {
		t.Errorf("defaults = %+v, %v; want 20 traces, 8 MiB and 660 s", cfg, err)
	}
	cfg, err = runnerSettings(config(map[string]string{
		"query.runner-url": "http://evaluation-runner:8080", "query.runner-batch-traces": "5",
		"query.runner-batch-mb": "2", "query.runner-timeout-seconds": "900",
	}))
	if err != nil || cfg.BatchTraces != 5 || cfg.BatchBytes != 2<<20 || cfg.Timeout != 900*time.Second {
		t.Errorf("settings = %+v, %v; want 5 traces, 2 MiB and 900 s", cfg, err)
	}
	if cfg, err := runnerSettings(config(map[string]string{"query.runner-batch-traces": "0"})); err != nil || cfg.URL != "" {
		t.Errorf("no runner = %+v, %v; want no runner and no check of the rest", cfg, err)
	}
	for _, bad := range [][2]string{
		{"query.runner-url", "http://u:p@evaluation-runner:8080"},
		{"query.runner-batch-traces", "0"},
		{"query.runner-batch-traces", "21"},
		{"query.runner-batch-mb", "65"},
		{"query.runner-timeout-seconds", "ten"},
	} {
		key, v := bad[0], bad[1]
		values := map[string]string{"query.runner-url": "http://evaluation-runner:8080", key: v}
		_, err := runnerSettings(config(values))
		if err == nil || !strings.Contains(err.Error(), "MODULE_OBSERVABILITY_"+strings.ToUpper(strings.NewReplacer(".", "_", "-", "_").Replace(key))) {
			t.Errorf("%s=%s: %v, want an error naming its variable", key, v, err)
		}
		if err != nil && strings.Contains(err.Error(), "u:p") {
			t.Errorf("the error shows the address's login: %v", err)
		}
	}
}
