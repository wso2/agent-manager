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

package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/cmd/agent/modelconfig"
)

// Test_findLLMConfigByName_readsPastTheFirstPage covers an agent with more
// configurations than one list response holds: the server pages the list, so a
// single unpaged request sees only the first page and reports a configuration
// that exists as missing.
func Test_findLLMConfigByName_readsPastTheFirstPage(t *testing.T) {
	const targetUUID = "33333333-3333-3333-3333-333333333333"
	const pageSize = modelconfig.ConfigPageSize

	firstPage := make([]amsvc.AgentModelConfigListItem, 0, pageSize)
	for i := 0; i < pageSize; i++ {
		firstPage = append(firstPage, llmItem(fmt.Sprintf("filler-%02d", i),
			fmt.Sprintf("00000000-0000-0000-0000-%012d", i)))
	}
	secondPage := []amsvc.AgentModelConfigListItem{llmItem("primary", targetUUID)}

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
		_ = json.NewEncoder(w).Encode(listResponse(items...))
	}))
	defer srv.Close()

	client, err := amsvc.NewClientWithResponses(srv.URL)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	id, found, err := findLLMConfigByName(context.Background(), client, "acme", "triage", "order-bot", "primary")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !found {
		t.Fatal("found = false, want true: the configuration is on the second page")
	}
	if id != mustUUID(targetUUID) {
		t.Errorf("uuid = %v, want %s", id, targetUUID)
	}
}

// A lookup that has already found the name does not need the rest of the list, and a later page
// that fails must not turn a found configuration into an error.
func Test_findLLMConfigByName_stopsAtTheMatch(t *testing.T) {
	const targetUUID = "44444444-4444-4444-4444-444444444444"
	pageSize := modelconfig.ConfigPageSize

	firstPage := make([]amsvc.AgentModelConfigListItem, 0, pageSize)
	firstPage = append(firstPage, llmItem("primary", targetUUID))
	for i := 1; i < pageSize; i++ {
		firstPage = append(firstPage, llmItem(fmt.Sprintf("filler-%02d", i),
			fmt.Sprintf("00000000-0000-0000-0000-%012d", i)))
	}

	pages := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pages++
		if offset, _ := strconv.Atoi(r.URL.Query().Get("offset")); offset != 0 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(listResponse(firstPage...))
	}))
	defer srv.Close()

	client, err := amsvc.NewClientWithResponses(srv.URL)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	id, found, err := findLLMConfigByName(context.Background(), client, "acme", "triage", "order-bot", "primary")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !found {
		t.Fatal("found = false, want true: the configuration is on the first page")
	}
	if id != mustUUID(targetUUID) {
		t.Errorf("uuid = %v, want %s", id, targetUUID)
	}
	if pages != 1 {
		t.Errorf("read %d pages, want 1: the lookup stops at the page the match is on", pages)
	}
}
