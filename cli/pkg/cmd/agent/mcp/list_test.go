// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/clierr"
	"github.com/wso2/agent-manager/cli/pkg/cmd/agent/modelconfig"
)

func mixedListResponse() amsvc.AgentModelConfigListResponse {
	desc := "primary github binding"
	return amsvc.AgentModelConfigListResponse{Configs: []amsvc.AgentModelConfigListItem{
		{Name: "primary", Type: "mcp", Description: &desc, Uuid: mustUUID("11111111-1111-1111-1111-111111111111")},
		{Name: "secondary", Type: "mcp", Uuid: mustUUID("22222222-2222-2222-2222-222222222222")},
		{Name: "model-binding", Type: "llm", Uuid: mustUUID("33333333-3333-3333-3333-333333333333")},
	}}
}

func Test_runList_humanTable_mcpOnly(t *testing.T) {
	io, out, _ := newTestIO(false)
	io.SetTerminal(true, true, true)
	client, cleanup := newClient(t, map[string]route{listPath: okJSON(mixedListResponse())})
	defer cleanup()

	opts := &ListOptions{IO: io, Client: client, Scope: baseScope(), Org: "acme", Proj: "triage", AgentName: "order-bot"}
	if err := runList(context.Background(), opts); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got := out.String()
	for _, want := range []string{"NAME", "DESCRIPTION", "primary", "secondary", "primary github binding"} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "model-binding") {
		t.Errorf("llm config must be filtered out of mcp list, got:\n%s", got)
	}
}

func Test_runList_json_onlyMCP(t *testing.T) {
	io, out, _ := newTestIO(true)
	client, cleanup := newClient(t, map[string]route{listPath: okJSON(mixedListResponse())})
	defer cleanup()

	opts := &ListOptions{IO: io, Client: client, Scope: baseScope(), Org: "acme", Proj: "triage", AgentName: "order-bot"}
	if err := runList(context.Background(), opts); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	data := decodeEnvelope(t, out.String())["data"].(map[string]any)
	configs, ok := data["configs"].([]any)
	if !ok {
		t.Fatalf("data.configs not an array: %v", data["configs"])
	}
	if len(configs) != 2 {
		t.Fatalf("len(configs) = %d, want 2 (mcp only)", len(configs))
	}
	for _, c := range configs {
		if c.(map[string]any)["type"] != "mcp" {
			t.Errorf("non-mcp config leaked into list: %v", c)
		}
	}
}

func Test_runList_serverError(t *testing.T) {
	io, out, _ := newTestIO(true)
	client, cleanup := newClient(t, map[string]route{
		listPath: {status: http.StatusInternalServerError, body: map[string]any{"code": "INTERNAL", "message": "boom"}},
	})
	defer cleanup()

	opts := &ListOptions{IO: io, Client: client, Scope: baseScope(), Org: "acme", Proj: "triage", AgentName: "order-bot"}
	if err := runList(context.Background(), opts); err == nil {
		t.Fatal("expected error")
	}
	if code := decodeEnvelope(t, out.String())["error"].(map[string]any)["status"]; code.(float64) != 500 {
		t.Fatalf("status = %v, want 500", code)
	}
}

func Test_runList_transportError(t *testing.T) {
	io, out, _ := newTestIO(true)
	client, cleanup := newClient(t, map[string]route{listPath: {transportErr: errors.New("refused")}})
	defer cleanup()

	opts := &ListOptions{IO: io, Client: client, Scope: baseScope(), Org: "acme", Proj: "triage", AgentName: "order-bot"}
	if err := runList(context.Background(), opts); err == nil {
		t.Fatal("expected error")
	}
	if code := decodeEnvelope(t, out.String())["error"].(map[string]any)["code"]; code != clierr.Transport {
		t.Fatalf("code = %v, want %s", code, clierr.Transport)
	}
}

// Test_runList_readsPastTheFirstPage covers an agent whose first page holds no
// mcp configuration: the server pages the list, so a single unpaged request
// prints an empty table even though the agent has one further down.
func Test_runList_readsPastTheFirstPage(t *testing.T) {
	const pageSize = modelconfig.ConfigPageSize
	firstPage := make([]amsvc.AgentModelConfigListItem, 0, pageSize)
	for i := 0; i < pageSize; i++ {
		firstPage = append(firstPage, amsvc.AgentModelConfigListItem{
			Name: fmt.Sprintf("model-%03d", i),
			Type: "llm",
			Uuid: mustUUID(fmt.Sprintf("00000000-0000-0000-0000-%012d", i)),
		})
	}
	secondPage := []amsvc.AgentModelConfigListItem{
		{Name: "primary", Type: "mcp", Uuid: mustUUID("11111111-1111-1111-1111-111111111111")},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		var items []amsvc.AgentModelConfigListItem
		switch {
		case offset == 0:
			items = firstPage
		case offset == pageSize:
			items = secondPage
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(amsvc.AgentModelConfigListResponse{Configs: items})
	}))
	defer srv.Close()

	client, err := amsvc.NewClientWithResponses(srv.URL)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	io, out, _ := newTestIO(false)
	io.SetTerminal(true, true, true)
	opts := &ListOptions{IO: io, Client: func(context.Context) (*amsvc.ClientWithResponses, error) { return client, nil },
		Scope: baseScope(), Org: "acme", Proj: "triage", AgentName: "order-bot"}
	if err := runList(context.Background(), opts); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := out.String(); !strings.Contains(got, "primary") {
		t.Errorf("output missing the mcp config from the second page:\n%s", got)
	}
}
