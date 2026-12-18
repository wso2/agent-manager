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
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/ssrf"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/tests/apitestutils"
	"github.com/wso2/agent-manager/agent-manager-service/wiring"
)

// stubMCPServer is an MCP server on MCP 2026-07-28: it answers server/discover and lists one tool. It keeps the
// Authorization header of the last request.
type stubMCPServer struct {
	mu   sync.Mutex
	auth string
}

func (s *stubMCPServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     int    `json:"id"`
		Method string `json:"method"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	s.mu.Lock()
	s.auth = r.Header.Get("Authorization")
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch req.Method {
	case "server/discover":
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"supportedVersions":["2026-07-28"],`+
			`"_meta":{"io.modelcontextprotocol/serverInfo":{"name":"stub","version":"1.0"}}}}`, req.ID)
	case "tools/list":
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"tools":[{"name":"forecast"}]}}`, req.ID)
	default:
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{}}`, req.ID)
	}
}

func (s *stubMCPServer) lastAuth() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.auth
}

// mcpServersApp is the API with the AI Gateway compiled in and off, whose MCP server probe may call the stub's
// URL, which is on a loopback address, and refuses every other private address. It returns the organization too.
func mcpServersApp(t *testing.T, stubURL string) (http.Handler, string) {
	t.Helper()
	aigateway.SetCurrent(nil)
	org, handle := freshOrg()
	probe := services.NewMCPServerProbeWith(http.DefaultClient, func(ctx context.Context, raw string) error {
		if raw == stubURL {
			return nil
		}
		return ssrf.ValidateURL(ctx, raw)
	})
	app, _ := apitestutils.MakeAppClientOn(t, wiring.TestClients{
		PlatformRepository: repositories.NewPlatformRepo(db.GetDB()),
		SecretMgmtClient:   apitestutils.CreateMockSecretManagementClient(),
		MCPServerProbe:     probe,
	}, signedIn(org, handle, adminScopes()), []string{aigateway.Name}, nil)
	return app, org
}

func mcpServersPath(suffix string) string { return "/api/v2/mcp-servers" + suffix }

// mcpServerDocument is an MCP server document on url, with auth when not nil.
func mcpServerDocument(handle, displayName, url string, auth map[string]any) map[string]any {
	upstream := map[string]any{"url": url}
	if auth != nil {
		upstream["auth"] = auth
	}
	return map[string]any{
		"apiVersion": "ai-control-plane.choreolabs.com/v1",
		"kind":       "McpServer",
		"metadata":   map[string]any{"name": handle},
		"spec": map[string]any{
			"displayName": displayName, "upstream": upstream,
			"mcpSpecVersions": []string{"2025-06-18"},
			"tools":           []any{map[string]any{"name": "forecast"}},
		},
	}
}

func apiKeyAuth(value string) map[string]any {
	return map[string]any{"type": "api-key", "header": "Authorization", "value": value}
}

// mcpServerDoc is the parts of an MCP server document the tests read.
type mcpServerDoc struct {
	Metadata struct {
		Name string `json:"name"`
		UID  string `json:"uid"`
	} `json:"metadata"`
	Spec struct {
		DisplayName string `json:"displayName"`
		Upstream    struct {
			URL  string `json:"url"`
			Auth *struct {
				Type   string  `json:"type"`
				Header string  `json:"header"`
				Value  *string `json:"value"`
			} `json:"auth"`
		} `json:"upstream"`
		MCPSpecVersions []string         `json:"mcpSpecVersions"`
		Tools           []map[string]any `json:"tools"`
	} `json:"spec"`
}

func mcpServerSecrets(t *testing.T, org string) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.GetDB().Raw(`SELECT count(*) FROM secrets WHERE org_id = ? AND owner_kind = 'mcp_server'`, org).
		Scan(&n).Error)
	return n
}

func storedMCPServerSecretID(t *testing.T, org, handle string) string {
	t.Helper()
	var id *string
	require.NoError(t, db.GetDB().Raw(`SELECT secret_id FROM mcp_servers WHERE org_id = ? AND handle = ?`, org, handle).
		Scan(&id).Error)
	if id == nil {
		return ""
	}
	return *id
}

// With the gateway off, MCP servers are the core's: one is created with a credential, which is sealed and read
// back redacted, changed, listed and deleted. fetch-server-info asks a server for its tools with the caller's
// credential, and refuses a private address.
func TestCoreMCPServersWithGatewayOff(t *testing.T) {
	stub := &stubMCPServer{}
	srv := httptest.NewServer(stub)
	t.Cleanup(srv.Close)
	stubURL := srv.URL + "/mcp"
	app, org := mcpServersApp(t, stubURL)

	created := decodeAs[mcpServerDoc](t, mustCall(t, app, http.StatusCreated, http.MethodPost, mcpServersPath(""),
		mcpServerDocument("weather", "Weather", "https://mcp.example.com/mcp", apiKeyAuth("Bearer mcp-secret"))))
	assert.Equal(t, "weather", created.Metadata.Name)
	assert.NotEmpty(t, created.Metadata.UID)
	secretID := storedMCPServerSecretID(t, org, "weather")
	assert.NotEmpty(t, secretID, "the credential is sealed in the secrets store")
	assert.EqualValues(t, 1, mcpServerSecrets(t, org))
	// Two columns, joined here: SQL Server before 2025 has no || to join them in SQL.
	var row struct {
		URL        string
		AuthHeader *string
	}
	require.NoError(t, db.GetDB().Raw(`SELECT url, auth_header FROM mcp_servers WHERE org_id = ? AND handle = ?`,
		org, "weather").Scan(&row).Error)
	stored := row.URL
	if row.AuthHeader != nil {
		stored += *row.AuthHeader
	}
	assert.NotContains(t, stored, "mcp-secret")

	status, body := call(t, app, http.MethodPost, mcpServersPath(""),
		mcpServerDocument("weather", "Again", "https://mcp.example.com/mcp", nil))
	assert.Equal(t, http.StatusConflict, status, string(body))

	got := decodeAs[mcpServerDoc](t, mustCall(t, app, http.StatusOK, http.MethodGet, mcpServersPath("/weather"), nil))
	assert.Equal(t, "Weather", got.Spec.DisplayName)
	assert.Equal(t, "https://mcp.example.com/mcp", got.Spec.Upstream.URL)
	require.NotNil(t, got.Spec.Upstream.Auth)
	require.NotNil(t, got.Spec.Upstream.Auth.Value)
	assert.Equal(t, "***REDACTED***", *got.Spec.Upstream.Auth.Value)
	assert.Equal(t, []string{"2025-06-18"}, got.Spec.MCPSpecVersions)
	require.Len(t, got.Spec.Tools, 1)
	assert.Equal(t, "forecast", got.Spec.Tools[0]["name"])

	// A PUT that sends the redacted value back keeps the credential.
	updated := decodeAs[mcpServerDoc](t, mustCall(t, app, http.StatusOK, http.MethodPut, mcpServersPath("/weather"),
		mcpServerDocument("weather", "Weather v2", "https://mcp.example.com/v2/mcp", apiKeyAuth("***REDACTED***"))))
	assert.Equal(t, "Weather v2", updated.Spec.DisplayName)
	assert.Equal(t, "https://mcp.example.com/v2/mcp", updated.Spec.Upstream.URL)
	assert.Equal(t, secretID, storedMCPServerSecretID(t, org, "weather"), "the credential was kept")

	status, body = call(t, app, http.MethodPut, mcpServersPath("/weather"),
		mcpServerDocument("renamed", "x", "https://mcp.example.com/mcp", nil))
	assert.Equal(t, http.StatusBadRequest, status, "the handle cannot change: %s", body)
	status, body = call(t, app, http.MethodPost, mcpServersPath(""), mcpServerDocument("no-url", "x", "", nil))
	assert.Equal(t, http.StatusBadRequest, status, "an MCP server needs a URL: %s", body)

	mustCall(t, app, http.StatusCreated, http.MethodPost, mcpServersPath(""),
		mcpServerDocument("open", "Open", "https://open.example.com/mcp", nil))
	list := decodeAs[struct {
		List []mcpServerDoc `json:"list"`
	}](t, mustCall(t, app, http.StatusOK, http.MethodGet, mcpServersPath(""), nil))
	names := []string{}
	for _, s := range list.List {
		names = append(names, s.Metadata.Name)
	}
	assert.ElementsMatch(t, []string{"weather", "open"}, names)

	// fetch-server-info asks the server for its tools with the credential sent.
	info := decodeAs[struct {
		Tools             []map[string]any `json:"tools"`
		ServerInfo        map[string]any   `json:"serverInfo"`
		SupportedVersions []string         `json:"supportedVersions"`
	}](t, mustCall(t, app, http.StatusOK, http.MethodPost, mcpServersPath("/fetch-server-info"),
		map[string]any{"url": stubURL, "auth": apiKeyAuth("Bearer probe-key")}))
	require.Len(t, info.Tools, 1)
	assert.Equal(t, "forecast", info.Tools[0]["name"])
	assert.Equal(t, "stub", info.ServerInfo["name"])
	assert.Equal(t, []string{"2026-07-28"}, info.SupportedVersions)
	assert.Equal(t, "Bearer probe-key", stub.lastAuth())

	// A private address, or no URL at all, is refused as before.
	for _, req := range []map[string]any{
		{"url": "http://127.0.0.1:9/mcp"},
		{"url": "http://10.0.0.1/mcp"},
		{"url": "ftp://example"},
		{},
	} {
		status, body = call(t, app, http.MethodPost, mcpServersPath("/fetch-server-info"), req)
		require.Equal(t, http.StatusBadRequest, status, "%v: %s", req, body)
		assert.Equal(t, "Bad request", errorOf(t, body).Message)
	}

	mustCall(t, app, http.StatusNoContent, http.MethodDelete, mcpServersPath("/weather"), nil)
	status, body = call(t, app, http.MethodGet, mcpServersPath("/weather"), nil)
	assert.Equal(t, http.StatusNotFound, status, string(body))
	assert.Zero(t, mcpServerSecrets(t, org), "the deleted server's credential went with it")
}

// A PUT that leaves the auth block out removes the credential and releases its secret.
func TestMCPServerUpdateWithoutAuthRemovesTheCredential(t *testing.T) {
	app, org := mcpServersApp(t, "")
	mustCall(t, app, http.StatusCreated, http.MethodPost, mcpServersPath(""),
		mcpServerDocument("drop-auth", "Drop auth", "https://mcp.example.com/mcp", apiKeyAuth("Bearer x")))
	require.EqualValues(t, 1, mcpServerSecrets(t, org))

	got := decodeAs[mcpServerDoc](t, mustCall(t, app, http.StatusOK, http.MethodPut, mcpServersPath("/drop-auth"),
		mcpServerDocument("drop-auth", "Drop auth", "https://mcp.example.com/mcp", nil)))
	assert.Nil(t, got.Spec.Upstream.Auth)
	assert.Zero(t, mcpServerSecrets(t, org), "the secret is released")
	assert.Empty(t, storedMCPServerSecretID(t, org, "drop-auth"))
}

// seedMCPProxyInUse writes the gateway's rows of an org MCP proxy with the handle that fronts the server, as the gateway
// would, and an agent MCP connection that uses it: its tables exist, and its delete hooks run, whether it is on or off.
func seedMCPProxyInUse(t *testing.T, org, serverID, handle string) {
	t.Helper()
	gdb := db.GetDB()
	id, config := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	now := time.Now().UTC()
	require.NoError(t, gdb.Exec(`INSERT INTO mod_ai_gateway_artifacts (id, org_id, kind, handle, name, version, in_catalog,
		created_at, updated_at) VALUES (?, ?, 'McpProxy', ?, ?, 'v1.0', ?, ?, ?)`, id, org, handle, handle, true, now, now).Error)
	require.NoError(t, gdb.Exec(`INSERT INTO mod_ai_gateway_mcp_proxies (id, org_id, mcp_server_id, status, configuration)
		VALUES (?, ?, ?, 'CREATED', '{}')`, id, org, serverID).Error)
	require.NoError(t, gdb.Exec(`INSERT INTO mod_ai_gateway_agent_model_configs (id, org_id, agent_id, name, type, created_at,
		updated_at) VALUES (?, ?, ?, 'weather', 'mcp', ?, ?)`, config, org, uuid.Must(uuid.NewV7()), now, now).Error)
	require.NoError(t, gdb.Exec(`INSERT INTO mod_ai_gateway_agent_model_config_mcp (config_id, org_id, mcp_proxy_id, created_at,
		updated_at) VALUES (?, ?, ?, ?, ?)`, config, org, id, now, now).Error)
}

// With the gateway off, an MCP server whose proxy an agent uses cannot be deleted: the gateway's delete hooks run
// whether it is on or off, and the refusal names the proxy. (A proxy no agent uses is deleted with its server.)
func TestServerInUseRefusesDeleteWhenGatewayOff(t *testing.T) {
	app, org := mcpServersApp(t, "")
	created := decodeAs[mcpServerDoc](t, mustCall(t, app, http.StatusCreated, http.MethodPost, mcpServersPath(""),
		mcpServerDocument("in-use", "In use", "https://mcp.example.com/mcp", apiKeyAuth("Bearer x"))))
	seedMCPProxyInUse(t, org, created.Metadata.UID, "fronting-mcp-proxy")

	status, body := call(t, app, http.MethodDelete, mcpServersPath("/in-use"), nil)
	require.Equal(t, http.StatusConflict, status, string(body))
	assert.Contains(t, string(body), "fronting-mcp-proxy")
	mustCall(t, app, http.StatusOK, http.MethodGet, mcpServersPath("/in-use"), nil)
	assert.EqualValues(t, 1, mcpServerSecrets(t, org), "the server keeps its credential")
}
