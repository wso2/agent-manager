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
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/cli/pkg/apply"
	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
)

// newFailingClient returns a client whose server answers every request with
// status and a JSON ErrorResponse, project or not.
func newFailingClient(t *testing.T, status int) *amsvc.ClientWithResponses {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": "BOOM", "message": "server said no"})
	}))
	t.Cleanup(srv.Close)
	c, err := amsvc.NewClientWithResponses(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// TestEveryOperationSurfacesServerErrors answers every request with a 500 and
// a JSON ErrorResponse (the fake server's reply to an unrouted request), then
// runs each handler's operations. Whatever fails must carry the server's own
// message as a CLIError, so no error branch swallows it or hides it behind a
// generic text.
func TestEveryOperationSurfacesServerErrors(t *testing.T) {
	mcpCfg := modelDoc(map[string]any{"providerName": "openai"})
	mcpCfg.Kind = apply.KindAgentMcpConfig
	a2aProxy := a2aDoc(map[string]any{"cardUrl": a2aURL, "proxy": map[string]any{
		"upstreamAuth": map[string]any{"header": "X-Key", "value": "upstream-secret"}}})

	cases := []struct {
		name  string
		build func(*testing.T) (apply.Handler, apply.Doc)
		// state is the plan state Apply needs when it cannot come from a
		// Plan that fails (AgentA2A steps).
		state any
	}{
		{"McpServer", func(t *testing.T) (apply.Handler, apply.Doc) {
			c := newFailingClient(t, 500)
			return NewMcpServer(c), mcpServerDoc(mcpServerSpec("tok-value"))
		}, nil},
		{"McpProxy", func(t *testing.T) (apply.Handler, apply.Doc) {
			c := newFailingClient(t, 500)
			return NewMcpProxy(c), mcpProxyDoc(mcpProxySpec())
		}, nil},
		{"McpProxyScope", func(t *testing.T) (apply.Handler, apply.Doc) {
			c := newFailingClient(t, 500)
			return NewMcpProxyScope(c), mcpScopeDoc("tool-a")
		}, nil},
		{"LlmProvider", func(t *testing.T) (apply.Handler, apply.Doc) {
			c := newFailingClient(t, 500)
			return NewLlmProvider(c), providerDoc(providerSpec("key-value"))
		}, nil},
		{"LlmProviderGatewayConfig", func(t *testing.T) (apply.Handler, apply.Doc) {
			c := newFailingClient(t, 500)
			return NewLlmProviderGatewayConfig(c), gwConfigDoc(map[string]any{"context": "/x", "gateways": []any{"blue"}})
		}, nil},
		{"Agent", func(t *testing.T) (apply.Handler, apply.Doc) {
			c := newFailingClient(t, 500)
			return NewAgent(c), agentDocFor(agentSpec(map[string]any{"team": "a"}))
		}, nil},
		{"AgentGatewaySettings", func(t *testing.T) (apply.Handler, apply.Doc) {
			c := newFailingClient(t, 500)
			return NewGatewaySettings(c), settingsDoc(map[string]any{"enableApiKeySecurity": true})
		}, nil},
		{"AgentA2A card", func(t *testing.T) (apply.Handler, apply.Doc) {
			c := newFailingClient(t, 500)
			return NewA2A(c), a2aDoc(map[string]any{"cardUrl": a2aURL})
		}, &a2aState{writeCard: true}},
		{"AgentA2A proxy", func(t *testing.T) (apply.Handler, apply.Doc) {
			c := newFailingClient(t, 500)
			return NewA2A(c), a2aProxy
		}, &a2aState{writeProxy: true}},
		{"AgentA2A proxy removal", func(t *testing.T) (apply.Handler, apply.Doc) {
			c := newFailingClient(t, 500)
			return NewA2A(c), a2aDoc(map[string]any{"cardUrl": a2aURL})
		}, &a2aState{deleteProxy: true}},
		{"AgentModelConfig", func(t *testing.T) (apply.Handler, apply.Doc) {
			c := newFailingClient(t, 500)
			return NewModelConfig(c), modelDoc(map[string]any{"providerName": "openai"})
		}, nil},
		{"AgentMcpConfig", func(t *testing.T) (apply.Handler, apply.Doc) {
			c := newFailingClient(t, 500)
			return NewMcpConfig(c), mcpCfg
		}, nil},
		{"AgentModelConfigSet", func(t *testing.T) (apply.Handler, apply.Doc) {
			c := newFailingClient(t, 500)
			return NewModelConfigSet(c), setDoc(apply.KindAgentModelConfigSet, []any{"keep"})
		}, nil},
		{"AgentMcpConfigSet", func(t *testing.T) (apply.Handler, apply.Doc) {
			c := newFailingClient(t, 500)
			return NewMcpConfigSet(c), setDoc(apply.KindAgentMcpConfigSet, []any{"keep"})
		}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, d := tc.build(t)
			ctx := context.Background()
			state := tc.state
			if state == nil {
				state = cfgUID
			}
			ops := map[string]func() error{
				"plan":          func() error { _, err := h.Plan(ctx, d, false); return err },
				"plan resend":   func() error { _, err := h.Plan(ctx, d, true); return err },
				"apply create":  func() error { _, err := h.Apply(ctx, d, apply.Change{Action: apply.Created, State: state}); return err },
				"apply update":  func() error { _, err := h.Apply(ctx, d, apply.Change{Action: apply.Updated, State: state}); return err },
				"delete dryrun": func() error { _, err := h.Delete(ctx, d, true); return err },
				"delete":        func() error { _, err := h.Delete(ctx, d, false); return err },
				"settle":        func() error { _, err := h.Settle(ctx, d); return err },
			}
			if tc.state == nil {
				ops["apply refind"] = func() error { _, err := h.Apply(ctx, d, apply.Change{Action: apply.Updated}); return err }
			}
			failed := 0
			for name, op := range ops {
				err := op()
				if err == nil {
					continue
				}
				failed++
				var ce clierr.CLIError
				// The API spec declares no 500 for the scope routes, so the
				// generated client cannot decode its body; the error must
				// still be a CLIError naming the status.
				if tc.name == "McpProxyScope" {
					if !asCLI(err, &ce) || ce.Status != 500 {
						t.Errorf("%s: error %v is not a CLIError with status 500", name, err)
					}
					continue
				}
				if !asCLI(err, &ce) || ce.Code != "BOOM" || ce.Status != 500 || !strings.Contains(ce.Message, "server said no") {
					t.Errorf("%s: error %v is not the server's own 500 message", name, err)
				}
			}
			if failed == 0 {
				t.Fatal("no operation reached the server; the table is not testing anything")
			}
		})
	}
}
