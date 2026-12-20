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

package model

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/cmdutil"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
	"github.com/wso2/agent-manager/cli/pkg/render"
)

// reply is one stubbed response keyed by "METHOD /path".
type reply struct {
	status int
	body   any
}

// recorder keeps every call and the decoded body of each write.
type recorder struct {
	mu     sync.Mutex
	calls  []string
	bodies map[string]map[string]any
	query  map[string]string
}

func (r *recorder) body(key string) map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.bodies[key]
}

func (r *recorder) list() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.calls...)
}

// newServer serves routes; an unrouted request gets a 500 so a stray call
// fails loudly.
func newServer(t *testing.T, routes map[string]reply) (clientFn, *recorder) {
	t.Helper()
	rec := &recorder{bodies: map[string]map[string]any{}, query: map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Method + " " + r.URL.Path
		raw, _ := io.ReadAll(r.Body)
		rec.mu.Lock()
		rec.calls = append(rec.calls, key)
		rec.query[key] = r.URL.RawQuery
		if len(raw) > 0 {
			m := map[string]any{}
			_ = json.Unmarshal(raw, &m)
			rec.bodies[key] = m
		}
		rec.mu.Unlock()
		rt, ok := routes[key]
		w.Header().Set("Content-Type", "application/json")
		if !ok {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": "NOT_STUBBED", "message": key})
			return
		}
		w.WriteHeader(rt.status)
		if rt.body != nil {
			_ = json.NewEncoder(w).Encode(rt.body)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := amsvc.NewClientWithResponses(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return func(context.Context) (*amsvc.ClientWithResponses, error) { return c, nil }, rec
}

func noClient(context.Context) (*amsvc.ClientWithResponses, error) {
	return nil, errors.New("client should not be constructed")
}

// failingClient is a client whose server is gone, for the transport errors.
func failingClient(t *testing.T) clientFn {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := srv.URL
	srv.Close()
	c, err := amsvc.NewClientWithResponses(url)
	if err != nil {
		t.Fatal(err)
	}
	return func(context.Context) (*amsvc.ClientWithResponses, error) { return c, nil }
}

type fakePrompter struct {
	deletionErr error
	confirmOK   bool
	confirmErr  error
	calls       int
}

func (p *fakePrompter) ConfirmDeletion(string) error { p.calls++; return p.deletionErr }
func (p *fakePrompter) Confirm(string) (bool, error) { p.calls++; return p.confirmOK, p.confirmErr }

// testIO returns streams in JSON or text mode, with or without a terminal.
func testIO(jsonMode, tty bool) (*iostreams.IOStreams, *bytes.Buffer, *bytes.Buffer) {
	ios, _, out, errOut := iostreams.Test()
	ios.SetTerminal(tty, tty, tty)
	ios.JSON = jsonMode
	return ios, out, errOut
}

func scope() render.Scope { return render.Scope{Instance: "default", Org: "acme"} }

// envelope decodes a JSON envelope.
func envelope(t *testing.T, raw string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("decode envelope: %v\n%s", err, raw)
	}
	return m
}

// errCode is the error code of a JSON error envelope.
func errCode(t *testing.T, raw string) string {
	t.Helper()
	e, _ := envelope(t, raw)["error"].(map[string]any)
	code, _ := e["code"].(string)
	return code
}

// data is the data of a JSON success envelope.
func data(t *testing.T, raw string) map[string]any {
	t.Helper()
	d, _ := envelope(t, raw)["data"].(map[string]any)
	return d
}

func errBody(code, msg string) map[string]any { return map[string]any{"code": code, "message": msg} }

const (
	ts   = "2026-01-02T03:04:05Z"
	uid1 = "11111111-1111-1111-1111-111111111111"
)

func modelDoc() map[string]any {
	return map[string]any{
		"apiVersion": apiVersion, "kind": "Model",
		"metadata": map[string]any{"name": "chat", "creationTimestamp": ts},
		"spec": map[string]any{
			"displayName": "Chat", "version": "v1.0", "modelName": "chat-standard", "description": "d",
			"targets": []any{
				map[string]any{"provider": "openai-main", "name": "gpt-4o-mini"},
				map[string]any{"provider": "azure", "name": "gpt-4o-mini", "alias": "az"},
			},
			"routing": map[string]any{"policy": map[string]any{"name": "model-weighted-round-robin", "version": "v1"},
				"params": map[string]any{"models": []any{map[string]any{"model": "az", "weight": 1}}}},
		},
		"status": map[string]any{"managed": map[string]any{"manager": "ai-gateway", "managerDisplayName": "AI Gateway",
			"managerActive": true, "sourceLabel": "blue", "editableFields": []any{"description"}}},
	}
}

func endpointDoc(name string, builtIn bool) map[string]any {
	return map[string]any{
		"apiVersion": apiVersion, "kind": "ModelEndpoint",
		"metadata": map[string]any{"name": name, "creationTimestamp": ts},
		"spec":     map[string]any{"displayName": "Partners", "version": "v1.0", "context": "/partners/v1", "description": "d"},
		"status": map[string]any{"builtIn": builtIn, "modelCount": 2,
			"managed": map[string]any{"manager": "ai-gateway", "managerActive": true, "editableFields": []any{}}},
	}
}

func modelGateway() map[string]any {
	return map[string]any{
		"gateways": []any{"blue", "green"},
		"deployments": []any{map[string]any{"gatewayId": uid1, "gatewayName": "blue", "status": "FAILED",
			"reason": "MODEL_VALIDATION_FAILED"}},
		"policies": []any{map[string]any{"name": "guard", "version": "v1"}},
	}
}

func endpointGateway() map[string]any {
	return map[string]any{
		"gateways":     []any{"blue"},
		"deployments":  []any{map[string]any{"gatewayId": uid1, "gatewayName": "blue", "status": "DEPLOYED"}},
		"baseUrls":     []any{map[string]any{"gatewayId": uid1, "gatewayName": "blue", "url": "https://blue/partners/v1"}, map[string]any{"gatewayId": uid1, "url": "https://x"}},
		"security":     map[string]any{"enabled": true},
		"transformers": []any{map[string]any{"template": "anthropic", "type": "openai-to-anthropic", "version": "v0"}},
	}
}

var moduleOff = reply{status: 501, body: map[string]any{"code": "MODULE_DISABLED", "message": "off", "module": "ai-gateway"}}

// page50 is what the --limit and --offset defaults parse to.
var page50 = cmdutil.Page{Limit: cmdutil.DefaultPageLimit}
