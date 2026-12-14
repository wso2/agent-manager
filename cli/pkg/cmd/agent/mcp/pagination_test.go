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
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	amsvc "github.com/wso2/agent-manager/cli/pkg/clients/amsvc/gen"
	"github.com/wso2/agent-manager/cli/pkg/cmd/agent/modelconfig"
)

// Test_findMCPConfigByName_readsPastTheFirstPage covers an agent with more
// configurations than one list response holds: the server pages the list, so a
// single unpaged request sees only the first page and reports a configuration
// that exists as missing.
func Test_findMCPConfigByName_readsPastTheFirstPage(t *testing.T) {
	const targetUUID = "44444444-4444-4444-4444-444444444444"
	const pageSize = modelconfig.ConfigPageSize

	firstPage := make([]amsvc.AgentModelConfigListItem, 0, pageSize)
	for i := 0; i < pageSize; i++ {
		firstPage = append(firstPage, amsvc.AgentModelConfigListItem{
			Name: fmt.Sprintf("filler-%02d", i),
			Type: "mcp",
			Uuid: mustUUID(fmt.Sprintf("00000000-0000-0000-0000-%012d", i)),
		})
	}
	secondPage := []amsvc.AgentModelConfigListItem{{
		Name: "primary",
		Type: "mcp",
		Uuid: mustUUID(targetUUID),
	}}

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

	id, found, err := findMCPConfigByName(context.Background(), client, "acme", "triage", "order-bot", "primary")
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
