//go:build integration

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

package tests

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/tests/modules/testmod"
)

// A module that subscribes to mcp_server.updated gets one delivery for each
// update of an MCP server, carrying the server's id.
func TestMCPServerEventsReachModules(t *testing.T) {
	w := newModuleWorld(t).restart(testmod.Name)
	created := decodeAs[mcpServerDoc](t, mustCall(t, w.full, http.StatusCreated, http.MethodPost, mcpServersPath(""),
		mcpServerDocument("evented", "Evented", "https://mcp.example.com/mcp", nil)))
	require.NotEmpty(t, created.Metadata.UID)

	for _, name := range []string{"Evented v2", "Evented v3"} {
		mustCall(t, w.full, http.StatusOK, http.MethodPut, mcpServersPath("/evented"),
			mcpServerDocument("evented", name, "https://mcp.example.com/mcp", nil))
	}

	updates := func() []string {
		var received []struct {
			EventType string  `json:"eventType"`
			Subject   *string `json:"subject"`
		}
		_, body := w.call(t, w.full, http.MethodGet, "/api/v1/received", nil)
		_ = json.Unmarshal(body, &received)
		var ids []string
		for _, r := range received {
			if r.EventType == modkit.EventMCPServerUpdated && r.Subject != nil {
				ids = append(ids, *r.Subject)
			}
		}
		return ids
	}
	eventually(t, "two MCP server updates", func() bool { return len(updates()) >= 2 })
	assert.Equal(t, []string{created.Metadata.UID, created.Metadata.UID}, updates(), "one delivery per update, with the server id")
}

// A module reads an MCP server's credential through the core, which returns
// the value and records one credential read naming the module.
func TestMCPServerReadCredentialIsAudited(t *testing.T) {
	records := &auditRecords{}
	w := newModuleWorldWith(t, records).restart(testmod.Name)
	mustCall(t, w.full, http.StatusCreated, http.MethodPost, mcpServersPath(""),
		mcpServerDocument("audited", "Audited", "https://mcp.example.com/mcp", apiKeyAuth("Bearer mcp-read-me")))

	got := decodeAs[struct {
		Value string `json:"value"`
	}](t, mustCall(t, w.full, http.StatusOK, http.MethodGet, "/api/v1/mcp-credentials/audited", nil))
	assert.Equal(t, "Bearer mcp-read-me", got.Value)

	reads := records.of("mcp_server:credential_read")
	require.Len(t, reads, 1, "one record per read")
	assert.Equal(t, audit.ClassCredential, reads[0].Action.Class())
	assert.Equal(t, testmod.Name, reads[0].Details["module"])
	assert.Equal(t, "audited", reads[0].ResourceName)
}
