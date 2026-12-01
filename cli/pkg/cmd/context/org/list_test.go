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

package org

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/config"
	"github.com/wso2/agent-manager/cli/pkg/iostreams"
)

func newTestIO() (*iostreams.IOStreams, *bytes.Buffer) {
	io, _, out, _ := iostreams.Test()
	io.JSON = true
	return io, out
}

func decodeEnvelope(t *testing.T, raw string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("decode envelope: %v\nbody=%q", err, raw)
	}
	return m
}

func writeConfig(t *testing.T, cfg *config.Config) func() (*config.Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config")
	cfg.Path = path
	if err := cfg.Save(); err != nil {
		t.Fatalf("save config: %v", err)
	}
	return func() (*config.Config, error) { return config.Load(path) }
}

func newTestClient(t *testing.T, status int, body any) (func(context.Context) (*amsvc.ClientWithResponses, error), func()) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if body != nil {
			if err := json.NewEncoder(w).Encode(body); err != nil {
				t.Errorf("encode response: %v", err)
			}
		}
	}))
	client, err := amsvc.NewClientWithResponses(server.URL)
	if err != nil {
		server.Close()
		t.Fatalf("new client: %v", err)
	}
	return func(context.Context) (*amsvc.ClientWithResponses, error) { return client, nil }, server.Close
}

func TestList_Success(t *testing.T) {
	io, out := newTestIO()
	cfgFn := writeConfig(t, &config.Config{
		CurrentInstance: "prod",
		Instances: map[string]config.Instance{
			"prod": {URL: "https://prod.example.com"},
		},
	})
	clientFn, closeFn := newTestClient(t, http.StatusOK, amsvc.OrganizationListResponse{
		Limit:  20,
		Offset: 0,
		Total:  2,
		Organizations: []amsvc.OrganizationListItem{
			{Name: "acme"},
			{Name: "globex"},
		},
	})
	defer closeFn()

	err := runList(context.Background(), &ListOptions{IO: io, Config: cfgFn, Client: clientFn})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	env := decodeEnvelope(t, out.String())
	data := env["data"].(map[string]any)
	orgs := data["organizations"].([]any)
	if len(orgs) != 2 {
		t.Errorf("len(organizations) = %d, want 2", len(orgs))
	}
	if env["instance"] != "prod" {
		t.Errorf("instance = %v, want prod", env["instance"])
	}
}

func TestList_ServerError(t *testing.T) {
	io, out := newTestIO()
	cfgFn := writeConfig(t, &config.Config{
		CurrentInstance: "prod",
		Instances: map[string]config.Instance{
			"prod": {URL: "https://prod.example.com"},
		},
	})
	clientFn, closeFn := newTestClient(t, http.StatusInternalServerError, amsvc.ErrorResponse{
		Code:    "INTERNAL",
		Message: "something broke",
	})
	defer closeFn()

	err := runList(context.Background(), &ListOptions{IO: io, Config: cfgFn, Client: clientFn})
	if err == nil {
		t.Fatal("expected error for 500")
	}
	env := decodeEnvelope(t, out.String())
	errBody := env["error"].(map[string]any)
	if errBody["code"] != "INTERNAL" {
		t.Errorf("code = %v, want INTERNAL", errBody["code"])
	}
}

func TestList_NoInstance(t *testing.T) {
	io, out := newTestIO()
	cfgFn := writeConfig(t, &config.Config{})
	clientFn, closeFn := newTestClient(t, http.StatusOK, nil)
	defer closeFn()

	err := runList(context.Background(), &ListOptions{IO: io, Config: cfgFn, Client: clientFn})
	if err == nil {
		t.Fatal("expected error when no instance configured")
	}
	env := decodeEnvelope(t, out.String())
	errBody := env["error"].(map[string]any)
	if errBody["code"] != clierr.NoInstance {
		t.Errorf("code = %v, want %s", errBody["code"], clierr.NoInstance)
	}
}

// The server records no creation date for an organization, so the table shows none rather than a zero date.
func TestList_TableWithoutCreatedAt(t *testing.T) {
	io, _, out, _ := iostreams.Test()
	cfgFn := writeConfig(t, &config.Config{
		CurrentInstance: "prod",
		Instances:       map[string]config.Instance{"prod": {URL: "https://prod.example.com"}},
	})
	clientFn, closeFn := newTestClient(t, http.StatusOK, map[string]any{
		"limit": 20, "offset": 0, "total": 1,
		"organizations": []map[string]any{{"name": "acme", "displayName": "acme"}},
	})
	defer closeFn()

	if err := runList(context.Background(), &ListOptions{IO: io, Config: cfgFn, Client: clientFn}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := out.String(); !strings.Contains(got, "acme") || strings.Contains(got, "0001-01-01") {
		t.Errorf("table = %q, want acme and no zero date", got)
	}
}
