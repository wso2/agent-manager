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

//go:build integration

package gwctl_test

import (
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

const (
	issuerOne    = "https://login.one.example.com/tenant/v2.0"
	issuerTwo    = "https://login.two.example.com"
	secretValue  = "Ledger.TopSecret"
	issuersBase  = "/mcp-proxies/ledger/issuers"
	issuerKind   = "MCPProxyIssuer"
	issuerAPIVer = "ai-control-plane.choreolabs.com/v1"
)

// agTrustIssuer registers an identity provider of the organization with issuer, as an admin does.
func agTrustIssuer(t *testing.T, a *routeAPI, name, issuer string) {
	t.Helper()
	now := time.Now()
	require.NoError(t, a.db.Exec(`INSERT INTO identity_providers (id, org_id, handle, display_name, type, config, created_at, updated_at)
		VALUES (?, ?, ?, ?, 'provision', ?, ?, ?)`, uuid.NewString(), a.org, name, name,
		fmt.Sprintf(`{"tokenEndpoint":%q,"issuer":%q}`, issuer+"/token", issuer), now, now).Error)
}

// agPlatformIssuer makes issuer the platform ThunderID's (thunder.base_url) for the test.
func agPlatformIssuer(t *testing.T, issuer string) {
	t.Helper()
	cfg := config.GetConfig()
	old := cfg.Thunder.BaseURL
	cfg.Thunder.BaseURL = issuer + "/"
	t.Cleanup(func() { cfg.Thunder.BaseURL = old })
}

// agIssuerDoc is an MCPProxyIssuer document.
func agIssuerDoc(name string, spec map[string]any) map[string]any {
	return map[string]any{"apiVersion": issuerAPIVer, "kind": issuerKind, "metadata": map[string]any{"name": name}, "spec": spec}
}

func agRule(tool, claim string, values ...string) map[string]any {
	return map[string]any{"name": tool, "claims": []any{map[string]any{"claim": claim, "values": values}}}
}

func countRows(t *testing.T, a *routeAPI, table string) int64 {
	t.Helper()
	var n int64
	require.NoError(t, a.db.Raw("SELECT COUNT(*) FROM "+table+" WHERE org_id = ?", a.org).Scan(&n).Error)
	return n
}

// agSetAgentIdentity gives the agent an identity from a trusted identity provider, as core stores it.
func agSetAgentIdentity(t *testing.T, a *routeAPI, project, agent, issuer string) {
	t.Helper()
	id := a.agent(project, agent)
	now := time.Now()
	require.NoError(t, a.db.Exec(`INSERT INTO agent_external_identities
		(id, org_id, agent_id, source, issuer, claims, claims_hash, created_at, updated_at) VALUES (?, ?, ?, 'trusted_idp', ?, ?, ?, ?, ?)`,
		uuid.NewString(), a.org, id.String(), issuer, `[{"claim":"sub","value":"agent-1"}]`, uuid.NewString(), now, now).Error)
}

// TestAGRoutesMCPProxyIssuerLifecycle adds an issuer with rules, reads it back through every route, replaces its
// rules, and removes it.
func TestAGRoutesMCPProxyIssuerLifecycle(t *testing.T) {
	a, _ := agSetup(t)
	agCreateToolProxy(t, a, "ledger", true, "get_balance", "transfer")
	agTrustIssuer(t, a, "corp", issuerOne)

	empty := expectInto[apiv1.MCPProxyIssuerListResponse](t, a.do(http.MethodGet, issuersBase, nil), http.StatusOK)
	assert.Empty(t, empty.List)
	require.NotNil(t, empty.ExternalAuthConfigured)
	assert.False(t, *empty.ExternalAuthConfigured)

	created := expectInto[apiv1.McpProxyIssuerDocument](t, a.do(http.MethodPost, issuersBase, agIssuerDoc("ignored", map[string]any{
		"issuer": issuerOne, "tools": []any{agRule("transfer", "roles", "Pay", "Admin")},
	})), http.StatusCreated)
	assert.Equal(t, issuerKind, created.Kind)
	id := created.Metadata.Name
	_, err := uuid.Parse(id)
	require.NoError(t, err, "metadata.name is the issuer id")
	assert.Equal(t, issuerOne, *created.Spec.Issuer)
	assert.Nil(t, created.Spec.Audience.Get(), "no override means the proxy's public URL")
	require.Len(t, created.Spec.Tools, 1)
	assert.Equal(t, []string{"Pay", "Admin"}, created.Spec.Tools[0].Claims[0].Values)
	require.NotNil(t, created.Status)
	require.NotNil(t, created.Status.Revision)
	assert.True(t, *created.Status.Trusted)
	assert.Equal(t, []apiv1.McpProxyIssuerToolAccess{{Name: "get_balance", Access: "open"}, {Name: "transfer", Access: "restricted"}}, created.Status.Tools)
	assert.Empty(t, created.Status.ConnectedAgents)

	got := expectInto[apiv1.McpProxyIssuerDocument](t, a.do(http.MethodGet, issuersBase+"/"+id, nil), http.StatusOK)
	assert.Equal(t, id, got.Metadata.Name)
	list := expectInto[apiv1.MCPProxyIssuerListResponse](t, a.do(http.MethodGet, issuersBase, nil), http.StatusOK)
	require.Len(t, list.List, 1)
	require.NotNil(t, list.ExternalAuthConfigured)
	assert.True(t, *list.ExternalAuthConfigured)
	// An upgraded proxy can have issuer rows without the newer mode marker.
	require.NoError(t, a.db.Exec("DELETE FROM mod_ai_gateway_mcp_proxy_external_auth WHERE org_id = ?", a.org).Error)
	legacyList := expectInto[apiv1.MCPProxyIssuerListResponse](t, a.do(http.MethodGet, issuersBase, nil), http.StatusOK)
	require.NotNil(t, legacyList.ExternalAuthConfigured)
	assert.True(t, *legacyList.ExternalAuthConfigured)

	// PUT replaces the audience and all rules.
	updated := expectInto[apiv1.McpProxyIssuerDocument](t, a.do(http.MethodPut, issuersBase+"/"+id, agIssuerDoc(id, map[string]any{
		"audience": "api://ledger", "tools": []any{agRule("get_balance", "tid", "t-1")},
	}), withHeader("If-Match", `"`+*created.Status.Revision+`"`)), http.StatusOK)
	require.NotNil(t, updated.Status.Revision)
	assert.NotEqual(t, *created.Status.Revision, *updated.Status.Revision)
	expect(t, a.do(http.MethodDelete, issuersBase+"/"+id, nil,
		withHeader("If-Match", `"`+*created.Status.Revision+`"`)), http.StatusConflict)
	expect(t, a.do(http.MethodPut, issuersBase+"/"+id, agIssuerDoc(id, map[string]any{}),
		withHeader("If-Match", `"`+*created.Status.Revision+`"`)), http.StatusConflict)
	assert.Equal(t, "api://ledger", *updated.Spec.Audience.Get())
	require.Len(t, updated.Spec.Tools, 1)
	assert.Equal(t, "get_balance", updated.Spec.Tools[0].Name)
	assert.Equal(t, issuerOne, *updated.Spec.Issuer, "the issuer URL is fixed")
	assert.EqualValues(t, 1, countRows(t, a, "mod_ai_gateway_mcp_proxy_tool_rules"))

	// An empty tool list makes every tool open and removes the rows.
	cleared := expectInto[apiv1.McpProxyIssuerDocument](t, a.do(http.MethodPut, issuersBase+"/"+id, agIssuerDoc(id, map[string]any{})), http.StatusOK)
	assert.Empty(t, cleared.Spec.Tools)
	assert.Nil(t, cleared.Spec.Audience.Get())
	assert.EqualValues(t, 0, countRows(t, a, "mod_ai_gateway_mcp_proxy_tool_rules"))

	rec := a.do(http.MethodDelete, issuersBase+"/"+id, nil)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	assert.EqualValues(t, 0, countRows(t, a, "mod_ai_gateway_mcp_proxy_issuers"))
	afterDelete := expectInto[apiv1.MCPProxyIssuerListResponse](t, a.do(http.MethodGet, issuersBase, nil), http.StatusOK)
	assert.Empty(t, afterDelete.List)
	require.NotNil(t, afterDelete.ExternalAuthConfigured)
	assert.True(t, *afterDelete.ExternalAuthConfigured)
	expect(t, a.do(http.MethodGet, issuersBase+"/"+id, nil), http.StatusNotFound)
}

// TestAGRoutesMCPProxyIssuerRejections pins the refused requests.
func TestAGRoutesMCPProxyIssuerRejections(t *testing.T) {
	// Set before the server starts: background work reads the config.
	agPlatformIssuer(t, issuerTwo)
	a, _ := agSetup(t)
	agCreateToolProxy(t, a, "ledger", true, "get_balance")
	agTrustIssuer(t, a, "corp", issuerOne)
	agTrustIssuer(t, a, "thunder", issuerTwo)
	created := expectInto[apiv1.McpProxyIssuerDocument](t, a.do(http.MethodPost, issuersBase, agIssuerDoc("x", map[string]any{"issuer": issuerOne})), http.StatusCreated)
	id := created.Metadata.Name

	tests := []struct {
		name    string
		method  string
		path    string
		body    any
		status  int
		message string
	}{
		{"malformed json", http.MethodPost, issuersBase, "{", http.StatusBadRequest, "Invalid request body"},
		{"wrong kind", http.MethodPost, issuersBase, map[string]any{"apiVersion": issuerAPIVer, "kind": "McpProxyScope", "metadata": map[string]any{"name": "x"}, "spec": map[string]any{}}, http.StatusBadRequest, "kind must be"},
		{"no issuer", http.MethodPost, issuersBase, agIssuerDoc("x", map[string]any{}), http.StatusBadRequest, "spec.issuer is required"},
		{"untrusted issuer", http.MethodPost, issuersBase, agIssuerDoc("x", map[string]any{"issuer": "https://nobody.example.com"}), http.StatusBadRequest, "not one of the organization's identity providers"},
		{"platform issuer", http.MethodPost, issuersBase, agIssuerDoc("x", map[string]any{"issuer": issuerTwo}), http.StatusBadRequest, "platform identity provider"},
		{"twice", http.MethodPost, issuersBase, agIssuerDoc("x", map[string]any{"issuer": issuerOne}), http.StatusConflict, "already configured"},
		{"reserved claim", http.MethodPut, issuersBase + "/" + id, agIssuerDoc(id, map[string]any{"tools": []any{agRule("get_balance", "aud", "x")}}), http.StatusBadRequest, "cannot be used"},
		{"unknown tool", http.MethodPut, issuersBase + "/" + id, agIssuerDoc(id, map[string]any{"tools": []any{agRule("drop_db", "roles", "x")}}), http.StatusBadRequest, "discovered tools"},
		{"bad audience", http.MethodPut, issuersBase + "/" + id, agIssuerDoc(id, map[string]any{"audience": "relative"}), http.StatusBadRequest, "absolute URI"},
		{"name mismatch", http.MethodPut, issuersBase + "/" + id, agIssuerDoc(uuid.NewString(), map[string]any{}), http.StatusBadRequest, "metadata.name does not match"},
		{"unknown issuer", http.MethodPut, issuersBase + "/" + uuid.NewString(), agIssuerDoc(uuid.NewString(), map[string]any{}), http.StatusBadRequest, "metadata.name does not match"},
		{"get unknown issuer", http.MethodGet, issuersBase + "/" + uuid.NewString(), nil, http.StatusNotFound, "MCP proxy or issuer not found"},
		{"get malformed id", http.MethodGet, issuersBase + "/nope", nil, http.StatusNotFound, "MCP proxy or issuer not found"},
		{"delete unknown issuer", http.MethodDelete, issuersBase + "/" + uuid.NewString(), nil, http.StatusNotFound, "MCP proxy or issuer not found"},
		{"unknown proxy", http.MethodGet, "/mcp-proxies/ghost/issuers", nil, http.StatusNotFound, "MCP proxy or issuer not found"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := a.do(tc.method, tc.path, tc.body)
			require.Equal(t, tc.status, rec.Code, rec.Body.String())
			assert.Contains(t, errorMessage(t, rec), tc.message)
			assert.NotContains(t, rec.Body.String(), "nobody.example.com", "refusals never echo the issuer")
		})
	}

	// Reads need the proxy read permission; writes need its update permission.
	body := agIssuerDoc("x", map[string]any{"issuer": issuerOne})
	assert.Equal(t, http.StatusForbidden, a.do(http.MethodPost, issuersBase, body, withScopes(scope("ai_gateway:mcp_proxy:read"))).Code)
	assert.Equal(t, http.StatusForbidden, a.do(http.MethodDelete, issuersBase+"/"+id, nil, withScopes(scope("ai_gateway:mcp_proxy:read"))).Code)
	assert.Equal(t, http.StatusForbidden, a.do(http.MethodGet, issuersBase, nil, withScopes(scope("ai_gateway:mcp_proxy:update"))).Code)
	assert.Equal(t, http.StatusOK, a.do(http.MethodGet, issuersBase, nil, withScopes(scope("ai_gateway:mcp_proxy:read"))).Code)
}

// TestAGRoutesMCPProxyIssuerOrgIsolation keeps one organization's issuers and trust away from another's.
func TestAGRoutesMCPProxyIssuerOrgIsolation(t *testing.T) {
	a, _ := agSetup(t)
	agCreateToolProxy(t, a, "ledger", true, "get_balance")
	agTrustIssuer(t, a, "corp", issuerOne)
	expect(t, a.do(http.MethodPost, issuersBase, agIssuerDoc("x", map[string]any{"issuer": issuerOne})), http.StatusCreated)

	other, _ := agSetup(t)
	agCreateToolProxy(t, other, "ledger", true, "get_balance")
	// The other organization does not trust the issuer, whatever the first registered.
	rec := other.do(http.MethodPost, issuersBase, agIssuerDoc("x", map[string]any{"issuer": issuerOne}))
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Empty(t, expectInto[apiv1.MCPProxyIssuerListResponse](t, other.do(http.MethodGet, issuersBase, nil), http.StatusOK).List)

	agTrustIssuer(t, other, "corp", issuerOne)
	otherDoc := expectInto[apiv1.McpProxyIssuerDocument](t, other.do(http.MethodPost, issuersBase, agIssuerDoc("x", map[string]any{"issuer": issuerOne})), http.StatusCreated)
	// The first organization cannot read or change the other's issuer by its id.
	expect(t, a.do(http.MethodGet, issuersBase+"/"+otherDoc.Metadata.Name, nil), http.StatusNotFound)
	expect(t, a.do(http.MethodDelete, issuersBase+"/"+otherDoc.Metadata.Name, nil), http.StatusNotFound)
	assert.Len(t, expectInto[apiv1.MCPProxyIssuerListResponse](t, a.do(http.MethodGet, issuersBase, nil), http.StatusOK).List, 1)
}

// TestAGRoutesMCPProxyDeleteRemovesIssuers shows the proxy's issuers and rules go with it.
func TestAGRoutesMCPProxyDeleteRemovesIssuers(t *testing.T) {
	a, _ := agSetup(t)
	agCreateToolProxy(t, a, "ledger", true, "get_balance")
	agTrustIssuer(t, a, "corp", issuerOne)
	expect(t, a.do(http.MethodPost, issuersBase, agIssuerDoc("x", map[string]any{
		"issuer": issuerOne, "tools": []any{agRule("get_balance", "roles", secretValue)},
	})), http.StatusCreated)
	require.EqualValues(t, 1, countRows(t, a, "mod_ai_gateway_mcp_proxy_issuers"))
	require.EqualValues(t, 1, countRows(t, a, "mod_ai_gateway_mcp_proxy_tool_rules"))
	require.EqualValues(t, 1, countRows(t, a, "mod_ai_gateway_mcp_proxy_external_auth"))

	agDeleteServerAndProxy(t, a, "ledger")
	assert.EqualValues(t, 0, countRows(t, a, "mod_ai_gateway_mcp_proxy_issuers"))
	assert.EqualValues(t, 0, countRows(t, a, "mod_ai_gateway_mcp_proxy_tool_rules"))
	assert.EqualValues(t, 0, countRows(t, a, "mod_ai_gateway_mcp_proxy_external_auth"))
}

// TestAGRoutesMCPConfigIdentityChecks covers the connect-time refusals and the connected agents of an issuer.
func TestAGRoutesMCPConfigIdentityChecks(t *testing.T) {
	a, _ := agSetup(t)
	agCreateToolProxy(t, a, "ledger", true, "get_balance")
	agCreateToolProxy(t, a, "plain", false, "get_balance")
	agTrustIssuer(t, a, "corp", issuerOne)
	agSetAgentIdentity(t, a, agProject, agAgent, issuerOne)

	// The owner has not configured the issuer yet.
	rec := a.do(http.MethodPost, agAgentPath("/mcp-configs"), agMCPConfigBody("c1", "ledger"))
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Contains(t, errorMessage(t, rec), "ask its owner to add it")
	assert.NotContains(t, rec.Body.String(), issuerOne)

	issuer := expectInto[apiv1.McpProxyIssuerDocument](t, a.do(http.MethodPost, issuersBase, agIssuerDoc("x", map[string]any{"issuer": issuerOne})), http.StatusCreated)
	id := issuer.Metadata.Name

	// An endpoint without OAuth cannot take the identity, even with the issuer configured on it.
	agTrustIssuer(t, a, "corp2", issuerOne)
	expect(t, a.do(http.MethodPost, "/mcp-proxies/plain/issuers", agIssuerDoc("x", map[string]any{"issuer": issuerOne})), http.StatusCreated)
	rec = a.do(http.MethodPost, agAgentPath("/mcp-configs"), agMCPConfigBody("c2", "plain"))
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Contains(t, errorMessage(t, rec), "does not use OAuth")

	cfg := expect(t, a.do(http.MethodPost, agAgentPath("/mcp-configs"), agMCPConfigBody("c1", "ledger")), http.StatusCreated)
	connected := expectInto[apiv1.McpProxyIssuerDocument](t, a.do(http.MethodGet, issuersBase+"/"+id, nil), http.StatusOK)
	require.Len(t, connected.Status.ConnectedAgents, 1)
	assert.Equal(t, agAgent, connected.Status.ConnectedAgents[0].Name)
	assert.Equal(t, agProject, *connected.Status.ConnectedAgents[0].Project)

	rec = a.do(http.MethodDelete, issuersBase+"/"+id, nil)
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	assert.Contains(t, errorMessage(t, rec), "1 connected agents")

	// Disconnecting the agent frees the issuer.
	expect(t, a.do(http.MethodDelete, agAgentPath("/mcp-configs/"+agUID(t, cfg)), nil), http.StatusNoContent)
	rec = a.do(http.MethodDelete, issuersBase+"/"+id, nil)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
}

// TestAGRoutesMCPProxyIssuerTrustIsTheOrgIdentityProviders accepts only issuers of the organization's identity
// providers, and flags an issuer whose identity provider is deleted.
func TestAGRoutesMCPProxyIssuerTrustIsTheOrgIdentityProviders(t *testing.T) {
	a, _ := agSetup(t)
	agCreateToolProxy(t, a, "ledger", true, "get_balance")
	other, _ := agSetup(t)
	agTrustIssuer(t, other, "corp", issuerOne)

	rec := a.do(http.MethodPost, issuersBase, agIssuerDoc("x", map[string]any{"issuer": issuerOne}))
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Contains(t, errorMessage(t, rec), "not one of the organization's identity providers",
		"another organization's identity provider is not trusted")

	agTrustIssuer(t, a, "corp", issuerOne)
	created := expectInto[apiv1.McpProxyIssuerDocument](t, a.do(http.MethodPost, issuersBase, agIssuerDoc("x", map[string]any{"issuer": issuerOne})), http.StatusCreated)
	assert.True(t, created.Status.GetTrusted())

	require.NoError(t, a.db.Exec("DELETE FROM identity_providers WHERE org_id = ?", a.org).Error)
	got := expectInto[apiv1.McpProxyIssuerDocument](t, a.do(http.MethodGet, issuersBase+"/"+created.Metadata.Name, nil), http.StatusOK)
	assert.False(t, got.Status.GetTrusted(), "an issuer whose identity provider is deleted is no longer trusted")
}

// TestAGRoutesMCPProxyIssuerToolCap refuses more than 500 tools per issuer, whether or not the tools are known.
func TestAGRoutesMCPProxyIssuerToolCap(t *testing.T) {
	a, _ := agSetup(t)
	agCreateToolProxy(t, a, "ledger", true) // no discovered tools
	agTrustIssuer(t, a, "corp", issuerOne)
	tools := func(n int) []any {
		out := make([]any, n)
		for i := range out {
			out[i] = agRule(fmt.Sprintf("tool_%03d", i), "roles", "r")
		}
		return out
	}
	rec := a.do(http.MethodPost, issuersBase, agIssuerDoc("x", map[string]any{"issuer": issuerOne, "tools": tools(501)}))
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Contains(t, errorMessage(t, rec), "at most 500")
	doc := expectInto[apiv1.McpProxyIssuerDocument](t, a.do(http.MethodPost, issuersBase, agIssuerDoc("x", map[string]any{"issuer": issuerOne, "tools": tools(500)})), http.StatusCreated)
	assert.Len(t, doc.Spec.Tools, 500)
	assert.EqualValues(t, 500, countRows(t, a, "mod_ai_gateway_mcp_proxy_tool_rules"))
}

// TestAGRoutesMCPConfigUpdateRefusedLeavesNothingApplied checks the identity check runs before the update writes.
func TestAGRoutesMCPConfigUpdateRefusedLeavesNothingApplied(t *testing.T) {
	a, _ := agSetup(t)
	agCreateToolProxy(t, a, "ledger", true, "get_balance")
	cfg := expect(t, a.do(http.MethodPost, agAgentPath("/mcp-configs"), agMCPConfigBody("c1", "ledger")), http.StatusCreated)
	id := agUID(t, cfg)
	before := agPart(t, cfg, "spec")["description"]

	// The agent gets an identity whose issuer the proxy owner has not configured.
	agSetAgentIdentity(t, a, agProject, agAgent, issuerOne)
	body := agMCPConfigBody("c1", "ledger")
	body["spec"].(map[string]any)["description"] = "changed"
	rec := a.do(http.MethodPut, agAgentPath("/mcp-configs/"+id), body)
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Contains(t, errorMessage(t, rec), "ask its owner to add it")

	got := expect(t, a.do(http.MethodGet, agAgentPath("/mcp-configs/"+id), nil), http.StatusOK)
	assert.Equal(t, before, agPart(t, got, "spec")["description"], "a refused update changes nothing")
}

// TestAGRoutesServerUpdatePrunesRulesOfRemovedTools drops the rules of a tool the server stopped listing.
func TestAGRoutesServerUpdatePrunesRulesOfRemovedTools(t *testing.T) {
	a, _ := agSetup(t)
	agCreateToolProxy(t, a, "ledger", true, "get_balance", "transfer")
	agTrustIssuer(t, a, "corp", issuerOne)
	created := expectInto[apiv1.McpProxyIssuerDocument](t, a.do(http.MethodPost, issuersBase, agIssuerDoc("x", map[string]any{
		"issuer": issuerOne, "tools": []any{agRule("get_balance", "roles", "r"), agRule("transfer", "roles", "r")},
	})), http.StatusCreated)
	require.EqualValues(t, 2, countRows(t, a, "mod_ai_gateway_mcp_proxy_tool_rules"))
	// Rules saved within the prune's skew margin are left for the next prune, so these are made older.
	require.NoError(t, a.db.Exec("UPDATE mod_ai_gateway_mcp_proxy_tool_rules SET updated_at = ? WHERE org_id = ?",
		time.Now().UTC().Add(-time.Minute), a.org).Error)
	// The gateway reports the policies issuer authorization needs, so the redeploy below renders a deployment.
	require.NoError(t, a.db.Exec("UPDATE mod_ai_gateway_gateways SET manifest = ? WHERE org_id = ?",
		`{"policies":[{"name":"mcp-auth","version":"v1.4.0"},{"name":"mcp-authz","version":"v1.3.0"}]}`, a.org).Error)
	deployments := countRows(t, a, "mod_ai_gateway_artifact_deployments")

	expect(t, a.do(http.MethodPut, "/mcp-servers/ledger", map[string]any{
		"apiVersion": "ai-control-plane.choreolabs.com/v1", "kind": "McpServer", "metadata": map[string]any{"name": "ledger"},
		"spec": map[string]any{
			"displayName": "Server ledger", "upstream": map[string]any{"url": agPublicURL},
			"tools": []any{map[string]any{"name": "get_balance"}},
		},
	}), http.StatusOK)

	require.Eventually(t, func() bool { return countRows(t, a, "mod_ai_gateway_mcp_proxy_tool_rules") == 1 },
		15*time.Second, 100*time.Millisecond, "the rule of the removed tool is dropped")
	// The same hook then redeploys the proxy. Wait for it: a redeploy still in its transaction when the test ends is
	// rolled back as the server stops, and go-mssqldb races that rollback with the next test's use of the connection.
	require.Eventually(t, func() bool { return countRows(t, a, "mod_ai_gateway_artifact_deployments") > deployments },
		15*time.Second, 100*time.Millisecond, "the proxy is redeployed for the new tool list")
	got := expectInto[apiv1.McpProxyIssuerDocument](t, a.do(http.MethodGet, issuersBase+"/"+created.Metadata.Name, nil), http.StatusOK)
	require.Len(t, got.Spec.Tools, 1)
	assert.Equal(t, "get_balance", got.Spec.Tools[0].Name)
}

// Two creates for different issuers with different audiences, sent together, cannot both succeed: the audience
// check and the write run under the proxy's lock.
func TestAGRoutesMCPProxyIssuerConcurrentAudienceCreates(t *testing.T) {
	a, _ := agSetup(t)
	agCreateToolProxy(t, a, "ledger", true, "get_balance", "transfer")
	agTrustIssuer(t, a, "corp", issuerOne)
	agTrustIssuer(t, a, "other", issuerTwo)

	for round := 0; round < 3; round++ {
		codes := make([]int, 2)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i, issuer := range []string{issuerOne, issuerTwo} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				codes[i] = a.do(http.MethodPost, issuersBase, agIssuerDoc("x", map[string]any{
					"issuer": issuer, "audience": fmt.Sprintf("api://ledger-%d", i),
				})).Code
			}()
		}
		close(start)
		wg.Wait()
		assert.ElementsMatch(t, []int{http.StatusCreated, http.StatusBadRequest}, codes, "round %d: exactly one create succeeds", round)

		list := expectInto[apiv1.MCPProxyIssuerListResponse](t, a.do(http.MethodGet, issuersBase, nil), http.StatusOK)
		require.Len(t, list.List, 1)
		expect(t, a.do(http.MethodDelete, issuersBase+"/"+list.List[0].Metadata.Name, nil), http.StatusNoContent)
	}
}

// agPendingMCPConnection is a connection that holds its proxy reference but has no environment mapping yet.
func agPendingMCPConnection(t *testing.T, a *routeAPI, project, agent, proxyHandle string) {
	t.Helper()
	var proxyID string
	require.NoError(t, a.db.Raw("SELECT id FROM mod_ai_gateway_artifacts WHERE org_id = ? AND handle = ? AND kind = 'McpProxy'", a.org, proxyHandle).Scan(&proxyID).Error)
	require.NotEmpty(t, proxyID)
	cfgID := uuid.NewString()
	now := time.Now()
	require.NoError(t, a.db.Exec(`INSERT INTO mod_ai_gateway_agent_model_configs (id, org_id, agent_id, name, type, created_at, updated_at)
		VALUES (?, ?, ?, 'pending', 'mcp', ?, ?)`, cfgID, a.org, a.agent(project, agent).String(), now, now).Error)
	require.NoError(t, a.db.Exec(`INSERT INTO mod_ai_gateway_agent_model_config_mcp (config_id, org_id, mcp_proxy_id, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?)`, cfgID, a.org, proxyID, now, now).Error)
}

// A connection with the proxy reference but no environment mapping yet still blocks deleting an issuer its agent
// uses and adding an external issuer beside platform-identity agents.
func TestAGRoutesPendingMCPConnectionGuardsIssuers(t *testing.T) {
	a, _ := agSetup(t)
	agCreateToolProxy(t, a, "ledger", true, "get_balance")
	agCreateToolProxy(t, a, "other", true, "get_balance")
	agTrustIssuer(t, a, "corp", issuerOne)

	// An agent without an external identity, connected to "other" only through its pending connection.
	agPendingMCPConnection(t, a, agProject, agAgent, "other")
	rec := a.do(http.MethodPost, "/mcp-proxies/other/issuers", agIssuerDoc("x", map[string]any{"issuer": issuerOne}))
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	assert.Contains(t, errorMessage(t, rec), "platform identity")

	// An agent with an external identity, connected to "ledger" only through its pending connection.
	created := expectInto[apiv1.McpProxyIssuerDocument](t, a.do(http.MethodPost, issuersBase, agIssuerDoc("x", map[string]any{"issuer": issuerOne})), http.StatusCreated)
	agSetAgentIdentity(t, a, agProject, agAgent, issuerOne)
	require.NoError(t, a.db.Exec("DELETE FROM mod_ai_gateway_agent_model_configs WHERE org_id = ?", a.org).Error)
	agPendingMCPConnection(t, a, agProject, agAgent, "ledger")
	rec = a.do(http.MethodDelete, issuersBase+"/"+created.Metadata.Name, nil)
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	assert.Contains(t, errorMessage(t, rec), "1 connected agents")
}

// The create document requires spec.issuer; one without it is a 400, while an update keeps the stored issuer.
func TestAGRoutesMCPProxyIssuerCreateRequiresIssuer(t *testing.T) {
	a, _ := agSetup(t)
	agCreateToolProxy(t, a, "ledger", true, "get_balance")
	agTrustIssuer(t, a, "corp", issuerOne)
	for name, spec := range map[string]map[string]any{"empty spec": {}, "audience only": {"audience": "api://ledger"}} {
		rec := a.do(http.MethodPost, issuersBase, agIssuerDoc("x", spec))
		require.Equal(t, http.StatusBadRequest, rec.Code, name+": "+rec.Body.String())
		assert.Contains(t, errorMessage(t, rec), "spec.issuer is required", name)
	}
	assert.EqualValues(t, 0, countRows(t, a, "mod_ai_gateway_mcp_proxy_issuers"))
}
