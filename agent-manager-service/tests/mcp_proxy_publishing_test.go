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
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/tests/apitestutils"
	"github.com/wso2/agent-manager/agent-manager-service/wiring"
)

// With the real AI Gateway and AI Hub on, a draft holds only what was sent, and deleting the MCP proxy
// removes its listing records, by the AI Gateway's event.
func TestDeletingAnMCPProxyRemovesItsListings(t *testing.T) {
	app, _ := apitestutils.MakeAppClientWithWorkers(t, wiring.TestClients{
		PlatformRepository: apitestutils.CreateMockPlatformRepository(),
		SecretMgmtClient:   apitestutils.CreateMockSecretManagementClient(),
	}, jwtassertion.NewMockMiddleware(t), aihub.Name)
	call := func(method, path string, body any, want int) []byte {
		t.Helper()
		var raw []byte
		if body != nil {
			var err error
			raw, err = json.Marshal(body)
			require.NoError(t, err)
		}
		req := httptest.NewRequest(method, "/api/v2"+path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		app.ServeHTTP(rr, req)
		require.Equal(t, want, rr.Code, "%s %s: %s", method, path, rr.Body.String())
		return rr.Body.Bytes()
	}
	ctx, org := context.Background(), jwtassertion.MockOUID
	_, err := repositories.EnsureOrg(ctx, db.GetDB(), org)
	require.NoError(t, err)
	env := uuid.MustParse(apitestutils.DefaultEnvironmentUUID)
	dbtest.EnvironmentNamed(t, db.GetDB(), org, env, "default-"+env.String()[:8])
	gw := gwtest.GatewayIn(t, db.GetDB(), org, gwmodels.GatewayRoleEgress, env)

	suffix := uuid.NewString()[:8]
	// A server's proxy is named after it.
	server, portal := "pub-server-"+suffix, "pub-portal-"+suffix
	proxy := server
	require.NoError(t, aihub.NewPortalRepository(db.GetDB()).Create(ctx, &aihub.Portal{
		OrgID: org, Handle: portal, DisplayName: portal, URL: "https://" + portal + ".example.com",
		Status: aihub.PortalStatusActive,
	}, nil))
	call(http.MethodPost, "/mcp-servers", map[string]any{
		"apiVersion": "ai-control-plane.choreolabs.com/v1", "kind": "McpServer",
		"metadata": map[string]any{"name": server},
		"spec": map[string]any{
			"displayName": "Server", "upstream": map[string]any{"url": "https://1.1.1.1/mcp"},
			"tools": []any{map[string]any{"name": "forecast"}},
		},
	}, http.StatusCreated)
	call(http.MethodPost, "/mcp-proxies", map[string]any{
		"apiVersion": "ai-control-plane.choreolabs.com/v1", "kind": "McpProxy",
		"metadata": map[string]any{"name": proxy},
		"spec": map[string]any{
			"displayName": "Proxy", "version": "v1.0", "context": "/" + proxy, "mcpServer": server,
			"gateways": []string{gw.Name},
		},
	}, http.StatusCreated)

	base := "/ai-hubs/" + portal + "/mcp-proxies/" + proxy
	call(http.MethodPut, base+"/draft", map[string]any{"displayName": "Weather", "version": "v1.0"}, http.StatusOK)
	call(http.MethodGet, base+"/draft/definition", nil, http.StatusNotFound)

	// Two editors from the same revision: the first saves, the second is refused and changes nothing.
	save := func(header, revision, version string, want int) string {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"displayName": "Weather", "version": version})
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPut, "/api/v2"+base+"/draft", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(header, revision)
		rr := httptest.NewRecorder()
		app.ServeHTTP(rr, req)
		require.Equal(t, want, rr.Code, rr.Body.String())
		return rr.Header().Get("ETag")
	}
	save("If-None-Match", "*", "v1.1", http.StatusPreconditionFailed)
	var read struct {
		UpdatedAt string `json:"updatedAt"`
		Version   string `json:"version"`
	}
	require.NoError(t, json.Unmarshal(call(http.MethodGet, base+"/draft", nil, http.StatusOK), &read))
	// The revision is the updatedAt the API shows, in quotes.
	next := save("If-Match", `"`+read.UpdatedAt+`"`, "v1.1", http.StatusOK)
	save("If-Match", `"`+read.UpdatedAt+`"`, "v9.9", http.StatusPreconditionFailed)
	require.NoError(t, json.Unmarshal(call(http.MethodGet, base+"/draft", nil, http.StatusOK), &read))
	assert.Equal(t, "v1.1", read.Version)
	save("If-Match", next, "v1.2", http.StatusOK)

	listings := func() int64 {
		var n int64
		require.NoError(t, db.GetDB().Model(&aihub.Publication{}).Where("org_id = ?", org).Count(&n).Error)
		return n
	}
	require.EqualValues(t, 1, listings())
	// The proxy goes with its server, from the server's delete event.
	call(http.MethodDelete, "/mcp-servers/"+server, nil, http.StatusNoContent)
	assert.Eventually(t, func() bool { return listings() == 0 }, 15*time.Second, 100*time.Millisecond)
}
