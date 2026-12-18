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

package aigateway

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/wso2/agent-manager/agent-manager-service/internal/migrate"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/sqlitedialect"
)

// migrated is a scratch SQLite database with the core's baseline and the
// module's migrations.
func migrated(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + filepath.Join(t.TempDir(), "amp.db") + "?_pragma=foreign_keys(1)&_txlock=immediate&_time_format=sqlite"
	g, err := gorm.Open(sqlitedialect.Open(dsn), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	t.Cleanup(func() {
		if sqlDB, err := g.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	require.NoError(t, migrate.ApplyAll(context.Background(), g, "sqlite", []modkit.Module{module{}}))
	return g
}

// TestFinalizeHooksCoverEveryReference is the finalize contract: every
// module table that names an agent or an environment is cleaned by the hook,
// directly or through a foreign key that cascades from a table it cleans, so
// no module row is left pointing at a deleted core row.
func TestFinalizeHooksCoverEveryReference(t *testing.T) {
	g := migrated(t)
	var tables []string
	require.NoError(t, g.Raw(`SELECT name FROM sqlite_master WHERE type = 'table' AND name LIKE 'mod_ai_gateway_%'`).Scan(&tables).Error)
	require.Len(t, tables, 49)
	cascadesFrom := func(table string) []string {
		var fks []struct {
			Table    string `gorm:"column:table"`
			OnDelete string `gorm:"column:on_delete"`
		}
		require.NoError(t, g.Raw(`SELECT "table", on_delete FROM pragma_foreign_key_list(?)`, table).Scan(&fks).Error)
		var out []string
		for _, fk := range fks {
			if fk.OnDelete == "CASCADE" {
				out = append(out, fk.Table)
			}
		}
		return out
	}
	var covered func(table string, cleaned []string) bool
	covered = func(table string, cleaned []string) bool {
		if slices.Contains(cleaned, table) {
			return true
		}
		return slices.ContainsFunc(cascadesFrom(table), func(parent string) bool { return covered(parent, cleaned) })
	}
	for _, table := range tables {
		var columns []string
		require.NoError(t, g.Raw(`SELECT name FROM pragma_table_info(?)`, table).Scan(&columns).Error)
		if slices.Contains(columns, "agent_id") {
			cleaned := append(slices.Clone(gwsvc.FinalizeTables), gwsvc.TeardownTables...)
			assert.True(t, covered(table, cleaned) || table == "mod_ai_gateway_agent_teardowns",
				"%s names an agent but neither the agent finalize hook nor its teardown removes its rows", table)
		}
		if slices.Contains(columns, "environment_id") {
			assert.True(t, covered(table, environmentTables), "%s names an environment but the environment finalize hook leaves its rows", table)
		}
		if slices.Contains(columns, "provider_id") {
			assert.Contains(t, []string{"mod_ai_gateway_llm_providers", "mod_ai_gateway_llm_provider_teardowns", "mod_ai_gateway_llm_proxies", "mod_ai_gateway_llm_proxy_providers"},
				table, "%s names an LLM provider but the provider's delete hooks neither remove nor guard its rows", table)
		}
		if slices.Contains(columns, "mcp_server_id") {
			assert.Equal(t, "mod_ai_gateway_mcp_proxies", table, "%s names an MCP server but the server's delete hooks do not guard its rows", table)
		}
		if slices.Contains(columns, "project_id") {
			assert.True(t,
				slices.ContainsFunc(projectTables, func(p struct{ table, what string }) bool { return p.table == table }),
				"%s names a project but the project finalize hook does not guard it", table)
		}
	}
}

func TestFinalizeHooks(t *testing.T) {
	g := migrated(t)
	ctx := context.Background()
	id := func() string { return uuid.Must(uuid.NewV7()).String() }
	now := time.Now().UTC()
	exec := func(sql string, args ...any) { require.NoError(t, g.Exec(sql, args...).Error) }
	count := func(sql string, args ...any) int64 {
		var n int64
		require.NoError(t, g.Raw(sql, args...).Scan(&n).Error)
		return n
	}
	org, project, agent, env := id(), id(), id(), id()
	exec(`INSERT INTO projects (id, org_id, name, display_name, created_at, updated_at) VALUES (?, ?, 'p', 'P', ?, ?)`, project, org, now, now)
	exec(`INSERT INTO environments (id, org_id, name, display_name, is_production, created_at, updated_at) VALUES (?, ?, 'e', 'E', ?, ?, ?)`, env, org, false, now, now)

	t.Run("agent", func(t *testing.T) {
		exec(`INSERT INTO mod_ai_gateway_agent_gateway_settings (agent_id, org_id, environment_id, api_key_security, oauth_enabled, oauth_issuers,
			oauth_audiences, oauth_header_name, oauth_header_prefix, oauth_forward_token, cors_enabled, cors_allow_origins, cors_allow_methods,
			cors_allow_headers, cors_allow_credentials, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, '[]', '[]', 'h', 'p', ?, ?, '[]', '[]', '[]', ?, ?, ?)`,
			agent, org, env, true, false, false, true, false, now, now)
		require.NoError(t, g.Transaction(func(tx *gorm.DB) error {
			return gwsvc.RecordAgentTeardown(tx, modkit.HookRequest{Tx: tx, OrgID: org, ID: agent, Object: map[string]any{"projectName": "p", "name": "a"}})
		}))
		assert.Zero(t, count(`SELECT COUNT(*) FROM mod_ai_gateway_agent_gateway_settings WHERE agent_id = ?`, agent))
		assert.EqualValues(t, 1, count(`SELECT COUNT(*) FROM mod_ai_gateway_agent_teardowns WHERE agent_id = ? AND org_id = ?`, agent, org),
			"the agent's teardown is recorded by its id")
	})

	t.Run("project", func(t *testing.T) {
		req := modkit.HookRequest{OrgID: org, ID: project, Object: map[string]any{"name": "p"}}
		require.NoError(t, g.Transaction(func(tx *gorm.DB) error { req.Tx = tx; return finalizeProject(ctx, req) }))
		// A proxy of the project refuses the delete, as the foreign key did.
		exec(`PRAGMA foreign_keys = OFF`)
		exec(`INSERT INTO mod_ai_gateway_llm_proxies (id, org_id, project_id, provider_id, status, configuration) VALUES (?, ?, ?, ?, 'CREATED', '{}')`,
			id(), org, project, id())
		exec(`PRAGMA foreign_keys = ON`)
		err := g.Transaction(func(tx *gorm.DB) error { req.Tx = tx; return finalizeProject(ctx, req) })
		var refused *modkit.Error
		require.True(t, errors.As(err, &refused), "%v", err)
		assert.Equal(t, http.StatusConflict, refused.Status)
		assert.Contains(t, refused.Message, "1 LLM proxy(ies)")
	})

	t.Run("LLM provider", func(t *testing.T) {
		provider, gateway, proxy := id(), id(), id()
		exec(`INSERT INTO mod_ai_gateway_gateways (id, org_id, name, display_name, functionality_type, hosting, vhost, is_critical, is_active,
			properties, created_at, updated_at) VALUES (?, ?, 'gw-p', 'GW', 'both', 'managed', 'h', ?, ?, '{}', ?, ?)`, gateway, org, false, true, now, now)
		exec(`INSERT INTO mod_ai_gateway_artifacts (id, org_id, kind, handle, name, version, in_catalog, created_at, updated_at)
			VALUES (?, ?, 'LlmProvider', 'shared', 'shared', 'v1.0', ?, ?, ?)`, provider, org, true, now, now)
		exec(`INSERT INTO mod_ai_gateway_llm_providers (provider_id, org_id, created_at, updated_at) VALUES (?, ?, ?, ?)`, provider, org, now, now)
		// A proxy may share the provider's handle: handles are unique per kind.
		exec(`INSERT INTO mod_ai_gateway_artifacts (id, org_id, kind, handle, name, version, in_catalog, created_at, updated_at)
			VALUES (?, ?, 'LlmProxy', 'shared', 'shared', 'v1.0', ?, ?, ?)`, proxy, org, false, now, now)
		exec(`INSERT INTO mod_ai_gateway_llm_proxies (id, org_id, project_id, provider_id, status, configuration) VALUES (?, ?, ?, ?, 'CREATED', '{}')`,
			proxy, org, project, provider)
		req := modkit.HookRequest{OrgID: org, ID: provider, Object: map[string]any{"handle": "shared"}}

		err := refuseProviderInUse(g, req)
		var refused *modkit.Error
		require.True(t, errors.As(err, &refused), "%v", err)
		assert.Equal(t, http.StatusConflict, refused.Status)
		assert.Contains(t, refused.Message, `LLM provider "shared" is used by 1 LLM proxy(ies): shared`)

		exec(`DELETE FROM mod_ai_gateway_artifacts WHERE id = ?`, proxy)
		require.NoError(t, refuseProviderInUse(g, req))
		require.NoError(t, g.Transaction(func(tx *gorm.DB) error {
			return gwsvc.RecordLLMProviderTeardown(ctx, tx, org, provider)
		}))
		assert.Zero(t, count(`SELECT COUNT(*) FROM mod_ai_gateway_artifacts WHERE id = ?`, provider), "the artifact goes")
		assert.Zero(t, count(`SELECT COUNT(*) FROM mod_ai_gateway_llm_providers WHERE provider_id = ?`, provider), "the gateway config goes with it")
		var gateways string
		require.NoError(t, g.Raw(`SELECT gateways FROM mod_ai_gateway_llm_provider_teardowns WHERE provider_id = ?`, provider).Scan(&gateways).Error)
		assert.Contains(t, gateways, gateway, "the teardown names the gateways to drop it from")
	})

	t.Run("environment", func(t *testing.T) {
		gateway, artifact := id(), id()
		exec(`INSERT INTO mod_ai_gateway_gateways (id, org_id, name, display_name, functionality_type, hosting, vhost, is_critical, is_active,
			properties, created_at, updated_at) VALUES (?, ?, 'gw', 'GW', 'both', 'managed', 'h', ?, ?, '{}', ?, ?)`, gateway, org, false, true, now, now)
		exec(`INSERT INTO mod_ai_gateway_gateway_environments (gateway_id, environment_id, org_id, created_at) VALUES (?, ?, ?, ?)`, gateway, env, org, now)
		exec(`INSERT INTO mod_ai_gateway_artifacts (id, org_id, kind, handle, name, version, in_catalog, created_at, updated_at)
			VALUES (?, ?, 'LlmProvider', 'h', 'n', 'v1', ?, ?, ?)`, artifact, org, false, now, now)
		exec(`INSERT INTO mod_ai_gateway_artifact_gateway_status (artifact_id, gateway_id, org_id, status, status_desired, performed_at, attempt_count, updated_at)
			VALUES (?, ?, ?, 'PENDING', 'DEPLOYED', ?, 0, ?)`, artifact, gateway, org, now, now)
		req := modkit.HookRequest{OrgID: org, ID: env, Object: map[string]any{"name": "e"}}
		err := g.Transaction(func(tx *gorm.DB) error { req.Tx = tx; return finalizeEnvironmentRows(ctx, gwtest.NewSecrets(), req) })
		var refused *modkit.Error
		require.True(t, errors.As(err, &refused), "a gateway of the environment serves an artifact: %v", err)
		assert.Equal(t, http.StatusConflict, refused.Status)

		exec(`DELETE FROM mod_ai_gateway_artifact_gateway_status`)
		require.NoError(t, g.Transaction(func(tx *gorm.DB) error { req.Tx = tx; return finalizeEnvironmentRows(ctx, gwtest.NewSecrets(), req) }))
		assert.Zero(t, count(`SELECT COUNT(*) FROM mod_ai_gateway_gateway_environments WHERE environment_id = ?`, env), "its mappings go")
		assert.EqualValues(t, 1, count(`SELECT COUNT(*) FROM mod_ai_gateway_gateways WHERE id = ?`, gateway), "the gateway stays")
	})
}

// capturedHooks keeps the delete hooks a module registers, by resource and phase.
type capturedHooks struct {
	db    *gorm.DB
	hooks map[string]modkit.HookFunc
}

func captureHooks(db *gorm.DB) *capturedHooks {
	c := &capturedHooks{db: db, hooks: map[string]modkit.HookFunc{}}
	module{}.DeleteHooks(c)
	return c
}

func (c *capturedHooks) OnDelete(resource string, phase modkit.Phase, h modkit.HookFunc) {
	c.hooks[resource+"/"+string(phase)] = h
}
func (c *capturedHooks) DB() *gorm.DB            { return c.db }
func (c *capturedHooks) Secrets() modkit.Secrets { return gwtest.NewSecrets() }
func (c *capturedHooks) Logger() *slog.Logger    { return slog.Default() }

// An MCP server whose proxy agents use is not deleted; one whose proxy nobody uses is, and its proxy goes with it
// (the mcp_server.deleted handler deletes it). Validate refuses, naming the proxy; an agent that takes the proxy up
// after Validate passed is found by Finalize in the delete's transaction, whose refusal rolls the delete back.
func TestMCPServerDeleteHooksRefuseWhileAgentsUseItsProxy(t *testing.T) {
	g := migrated(t)
	ctx := context.Background()
	id := func() string { return uuid.Must(uuid.NewV7()).String() }
	now := time.Now().UTC()
	exec := func(sql string, args ...any) { require.NoError(t, g.Exec(sql, args...).Error) }
	org, server, proxy, agent, config := id(), id(), id(), id(), id()
	exec(`INSERT INTO mcp_servers (id, org_id, handle, display_name, url, created_at, updated_at)
		VALUES (?, ?, 'weather', 'Weather', 'https://mcp.example.com/mcp', ?, ?)`, server, org, now, now)
	exec(`INSERT INTO mod_ai_gateway_artifacts (id, org_id, kind, handle, name, version, in_catalog, created_at, updated_at)
		VALUES (?, ?, 'McpProxy', 'weather', 'weather', 'v1.0', ?, ?, ?)`, proxy, org, true, now, now)
	exec(`INSERT INTO mod_ai_gateway_mcp_proxies (id, org_id, mcp_server_id, status, configuration) VALUES (?, ?, ?, 'CREATED', '{}')`,
		proxy, org, server)
	hooks := captureHooks(g)
	validate := hooks.hooks[modkit.ResourceMCPServer+"/"+string(modkit.Validate)]
	finalize := hooks.hooks[modkit.ResourceMCPServer+"/"+string(modkit.Finalize)]
	require.NotNil(t, validate, "a Validate hook on MCP servers")
	require.NotNil(t, finalize, "a Finalize hook on MCP servers")
	req := modkit.HookRequest{Action: modkit.ActionDelete, OrgID: org, ID: server, Object: map[string]any{"handle": "weather"}}

	require.NoError(t, validate(ctx, req), "a proxy no agent uses does not hold the server")
	// An agent takes the proxy up before the delete's transaction.
	exec(`INSERT INTO mod_ai_gateway_agent_model_configs (id, org_id, agent_id, name, type, created_at, updated_at)
		VALUES (?, ?, ?, 'weather', 'mcp', ?, ?)`, config, org, agent, now, now)
	exec(`INSERT INTO mod_ai_gateway_agent_model_config_mcp (config_id, org_id, mcp_proxy_id, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?)`, config, org, proxy, now, now)

	err := g.Transaction(func(tx *gorm.DB) error {
		req.Tx = tx
		if err := finalize(ctx, req); err != nil {
			return err
		}
		return tx.Exec(`DELETE FROM mcp_servers WHERE id = ?`, server).Error
	})
	var refused *modkit.Error
	require.True(t, errors.As(err, &refused), "%v", err)
	assert.Equal(t, http.StatusConflict, refused.Status)
	assert.Contains(t, refused.Message, `MCP server "weather" has a proxy (weather) that 1 agent MCP connection(s) use`)
	var left int64
	require.NoError(t, g.Raw(`SELECT COUNT(*) FROM mcp_servers WHERE id = ?`, server).Scan(&left).Error)
	assert.EqualValues(t, 1, left, "the delete is rolled back")

	req.Tx = nil
	err = validate(ctx, req)
	require.True(t, errors.As(err, &refused), "%v", err)
	assert.Contains(t, refused.Message, "weather")
}

// eventRuntime keeps the handlers a module subscribes, by event type.
type eventRuntime struct {
	modkit.Runtime
	handlers map[string]modkit.EventHandler
}

func (r *eventRuntime) Subscribe(eventType string, h modkit.EventHandler) {
	r.handlers[eventType] = h
}

type redeployRecorder struct{ calls []string }

func (r *redeployRecorder) RedeployLLMProvider(_ context.Context, _, id string) error {
	r.calls = append(r.calls, id)
	return nil
}

func (r *redeployRecorder) TeardownLLMProvider(context.Context, string) error { return nil }

func (r *redeployRecorder) DeleteServerProxies(context.Context, string, string) error { return nil }

func (r *redeployRecorder) RedeployProxiesOn(_ context.Context, _, id string) error {
	r.calls = append(r.calls, id)
	return nil
}

const (
	importedData = `{"id":"p1","managed":{"manager":"ai-gateway","sourceLabel":"gw"}}`
	otherData    = `{"id":"p1","managed":{"manager":"other-module","sourceLabel":"x"}}`
	userData     = `{"id":"p1"}`
)

func deliver(t *testing.T, eventType string, h modkit.EventHandler, data string) {
	t.Helper()
	require.NoError(t, h(context.Background(), modkit.Event{Type: eventType, OrgID: "org", Data: json.RawMessage(data)}))
}

func TestProviderUpdatedEventFromImportRedeploysNothing(t *testing.T) {
	rec := &redeployRecorder{}
	rt := &eventRuntime{handlers: map[string]modkit.EventHandler{}}
	subscribeLLMProviders(rt, rec, nil)
	h := rt.handlers[modkit.EventLLMProviderUpdated]
	require.NotNil(t, h)

	deliver(t, modkit.EventLLMProviderUpdated, h, importedData)

	assert.Empty(t, rec.calls)
}

func TestProviderUpdatedEventFromUserRedeploys(t *testing.T) {
	rec := &redeployRecorder{}
	rt := &eventRuntime{handlers: map[string]modkit.EventHandler{}}
	subscribeLLMProviders(rt, rec, nil)
	h := rt.handlers[modkit.EventLLMProviderUpdated]

	deliver(t, modkit.EventLLMProviderUpdated, h, userData)
	deliver(t, modkit.EventLLMProviderUpdated, h, otherData)

	assert.Equal(t, []string{"p1", "p1"}, rec.calls, "an unmanaged row and another module's row are redeployed")
}

func TestMCPServerUpdatedEventFromImportRedeploysNothing(t *testing.T) {
	rec := &redeployRecorder{}
	// A server that lists no tools: nothing to prune, so only the redeploy is observed.
	core := pruneRuntime{core: serverWithTools(`[]`), logger: slog.New(slog.DiscardHandler)}
	rt := &eventRuntime{Runtime: core, handlers: map[string]modkit.EventHandler{}}
	subscribeMCPServers(rt, rec, &gwrepomocks.MCPProxyIssuerRepositoryMock{})
	h := rt.handlers[modkit.EventMCPServerUpdated]
	require.NotNil(t, h)

	deliver(t, modkit.EventMCPServerUpdated, h, importedData)
	assert.Empty(t, rec.calls)
	deliver(t, modkit.EventMCPServerUpdated, h, userData)
	assert.Equal(t, []string{"p1"}, rec.calls)
}

// agentRedeployRecorder records the agents whose MCP proxies were redeployed.
type agentRedeployRecorder struct{ agents []string }

func (r *agentRedeployRecorder) RedeployAgentMCPProxies(_ context.Context, _, agentID string) error {
	r.agents = append(r.agents, agentID)
	return nil
}

// Only an agent update that changed its identity redeploys the MCP proxies the agent is connected to.
func TestAgentIdentityChangeRedeploysItsMCPProxies(t *testing.T) {
	rec := &agentRedeployRecorder{}
	rt := &eventRuntime{handlers: map[string]modkit.EventHandler{}}
	subscribeAgentIdentity(rt, rec)
	h := rt.handlers[modkit.EventAgentUpdated]
	require.NotNil(t, h)

	deliver(t, modkit.EventAgentUpdated, h, `{"id":"a1"}`)
	assert.Empty(t, rec.agents, "an update that kept the identity")
	deliver(t, modkit.EventAgentUpdated, h, `{"id":"a2","identityChanged":true}`)
	assert.Equal(t, []string{"a2"}, rec.agents)
	require.Error(t, h(context.Background(), modkit.Event{Type: modkit.EventAgentUpdated, OrgID: "org", Data: json.RawMessage(`not json`)}))
}

func TestFromThisModuleIgnoresMalformedData(t *testing.T) {
	assert.False(t, fromThisModule(modkit.Event{Data: json.RawMessage(`not json`)}))
	assert.False(t, fromThisModule(modkit.Event{}))
}

// The delete hooks forget what the module imported of a row, in the delete's transaction.
// A budget on an imported provider refuses its delete before the import is forgotten.
func TestFinalizeKeepsTheImportOfAProviderABudgetUses(t *testing.T) {
	g := migrated(t)
	ctx := context.Background()
	org, provider, handle := uuid.Must(uuid.NewV7()).String(), uuid.Must(uuid.NewV7()).String(), "openai-gw"
	repo := gwrepo.NewGatewayImportRepo(g)
	require.NoError(t, repo.PutClaim(ctx, nil, gwmodels.ImportClaim{OUID: org, Kind: "llm_provider", Handle: handle, CoreID: provider}))
	budget := gwmodels.Budget{OrgID: org, Configuration: gwmodels.BudgetConfig{
		DisplayName: "Gateway cap", Status: "active",
		Limit:   gwmodels.BudgetLimit{Amount: "50", Period: "month", Action: "allow"},
		Filters: []gwmodels.BudgetFilter{{Type: gwmodels.BudgetFilterLLMProvider, ID: &handle}},
	}}
	require.NoError(t, gwrepo.NewBudgetRepository(g, nil).CreateForControlPlane(ctx, &budget, "gateway-cap"))

	finalize := captureHooks(g).hooks[modkit.ResourceLLMProvider+"/"+string(modkit.Finalize)]
	require.NotNil(t, finalize)
	err := g.Transaction(func(tx *gorm.DB) error {
		return finalize(ctx, modkit.HookRequest{Action: modkit.ActionDelete, OrgID: org, ID: provider, Object: map[string]any{"handle": handle}, Tx: tx})
	})
	var refused *modkit.Error
	require.True(t, errors.As(err, &refused), "%v", err)
	assert.Equal(t, http.StatusConflict, refused.Status)
	assert.Contains(t, refused.Message, "gateway-cap")

	c, err := repo.Claim(ctx, nil, org, "llm_provider", handle)
	require.NoError(t, err)
	require.NotNil(t, c, "the refused delete keeps the import's claim")
	assert.Equal(t, provider, c.CoreID)
}

func TestFinalizeHooksForgetImports(t *testing.T) {
	g := migrated(t)
	ctx := context.Background()
	id := func() string { return uuid.Must(uuid.NewV7()).String() }
	org, provider, server := id(), id(), id()
	repo := gwrepo.NewGatewayImportRepo(g)
	for kind, core := range map[string]string{"llm_provider": provider, "mcp_server": server} {
		require.NoError(t, repo.PutClaim(ctx, nil, gwmodels.ImportClaim{OUID: org, Kind: kind, Handle: "h-" + kind, CoreID: core}))
	}
	require.NoError(t, repo.PutClaim(ctx, nil, gwmodels.ImportClaim{OUID: org, Kind: "llm_provider_template", Handle: "tpl", CoreID: id()}))
	hooks := captureHooks(g)
	run := func(resource, coreID string, obj map[string]any) {
		h := hooks.hooks[resource+"/"+string(modkit.Finalize)]
		require.NotNil(t, h, resource)
		require.NoError(t, g.Transaction(func(tx *gorm.DB) error {
			return h(ctx, modkit.HookRequest{Action: modkit.ActionDelete, OrgID: org, ID: coreID, Object: obj, Tx: tx})
		}))
	}

	run(modkit.ResourceLLMProvider, provider, map[string]any{"handle": "h-llm_provider"})
	run(modkit.ResourceMCPServer, server, map[string]any{"handle": "h-mcp_server"})
	run(modkit.ResourceLLMProviderTemplate, id(), map[string]any{"handle": "tpl"})

	for kind, handle := range map[string]string{"llm_provider": "h-llm_provider", "llm_provider_template": "tpl"} {
		c, err := repo.Claim(ctx, nil, org, kind, handle)
		require.NoError(t, err)
		assert.Nil(t, c, kind)
	}
	// The MCP server's claim outlives its delete: the mcp_server.deleted handler reads it to send the proxy's delete
	// only to the gateways the proxy was sent to, and then forgets it.
	c, err := repo.Claim(ctx, nil, org, "mcp_server", "h-mcp_server")
	require.NoError(t, err)
	assert.NotNil(t, c, "the MCP server's claim is kept for its proxies' delete")
}

// An LLM provider that a budget filters on, and a notification channel a budget sends warnings to, are not
// deleted: the provider's Validate and Finalize hooks and the channel's Validate hook refuse with a 409 naming the
// budget. Another provider, another channel and another organization are not affected.
func TestDeleteHooksRefuseWhileBudgetsUseIt(t *testing.T) {
	g := migrated(t)
	ctx := context.Background()
	org, other := uuid.Must(uuid.NewV7()).String(), uuid.Must(uuid.NewV7()).String()
	provider, exempted, channel := "openai", "mistral", "finance-email"
	cfg := gwmodels.BudgetConfig{
		DisplayName: "Team cap", Status: "active",
		Limit:      gwmodels.BudgetLimit{Amount: "100", Period: "month", Action: "allow"},
		Filters:    []gwmodels.BudgetFilter{{Type: gwmodels.BudgetFilterLLMProvider, ID: &provider}},
		Exemptions: []gwmodels.BudgetExemption{{Type: gwmodels.BudgetFilterLLMProvider, ID: &exempted}},
		Warnings:   &gwmodels.BudgetWarnings{Thresholds: []int32{80}, Channels: []string{channel}},
	}
	budget := gwmodels.Budget{OrgID: org, Configuration: cfg}
	require.NoError(t, gwrepo.NewBudgetRepository(g, nil).CreateForControlPlane(ctx, &budget, "team-cap"))

	hooks := captureHooks(g)
	hook := func(resource string, phase modkit.Phase) modkit.HookFunc {
		h := hooks.hooks[resource+"/"+string(phase)]
		require.NotNil(t, h, "a %s hook on %s", phase, resource)
		return h
	}
	refusedBy := func(t *testing.T, err error) string {
		t.Helper()
		var refused *modkit.Error
		require.True(t, errors.As(err, &refused), "%v", err)
		assert.Equal(t, http.StatusConflict, refused.Status)
		return refused.Message
	}
	providerReq := func(org, handle string) modkit.HookRequest {
		return modkit.HookRequest{
			Action: modkit.ActionDelete, OrgID: org, ID: uuid.Must(uuid.NewV7()).String(),
			Object: map[string]any{"handle": handle},
		}
	}

	t.Run("LLM provider", func(t *testing.T) {
		validate := hook(modkit.ResourceLLMProvider, modkit.Validate)
		assert.Contains(t, refusedBy(t, validate(ctx, providerReq(org, provider))),
			`LLM provider "openai" is used by budget(s) team-cap`)
		require.NoError(t, validate(ctx, providerReq(org, "anthropic")), "no budget filters on it")
		assert.Contains(t, refusedBy(t, validate(ctx, providerReq(org, exempted))), "team-cap", "a budget exempts it")
		require.NoError(t, validate(ctx, providerReq(other, provider)), "the budget is another organization's")

		// A budget created after Validate passed is found by Finalize, in the delete's transaction.
		req := providerReq(org, provider)
		err := g.Transaction(func(tx *gorm.DB) error {
			req.Tx = tx
			return hook(modkit.ResourceLLMProvider, modkit.Finalize)(ctx, req)
		})
		assert.Contains(t, refusedBy(t, err), "team-cap")
	})

	t.Run("notification channel", func(t *testing.T) {
		validate := hook(modkit.ResourceEventDestination, modkit.Validate)
		// The channel's name is the used handle in every request, so only the handle can tell them apart.
		req := func(org, handle string) modkit.HookRequest {
			return modkit.HookRequest{
				Action: modkit.ActionDelete, OrgID: org, ID: uuid.Must(uuid.NewV7()).String(),
				Object: map[string]any{"handle": handle, "name": channel},
			}
		}
		assert.Contains(t, refusedBy(t, validate(ctx, req(org, channel))), "budget(s) team-cap send warnings to it")
		require.NoError(t, validate(ctx, req(org, "ops-email")), "no budget sends to it")
		require.NoError(t, validate(ctx, req(other, channel)), "the budget is another organization's")
	})
}

// A budget a gateway made names the providers of that gateway, which enforces it, so it doesn't stop an LLM provider
// of the handle being deleted; a console budget still does.
func TestProviderDeleteHooksIgnoreImportedBudgets(t *testing.T) {
	g := migrated(t)
	ctx := context.Background()
	org, provider, exempted := uuid.Must(uuid.NewV7()).String(), "openai", "mistral"
	budgets := gwrepo.NewBudgetRepository(g, nil)
	imported := gwmodels.Budget{OrgID: org, Name: "gw-cap", Key: "gw-cap", Configuration: gwmodels.BudgetConfig{
		Status:     "active",
		Limit:      gwmodels.BudgetLimit{Amount: "100", Period: "month", Action: "allow"},
		Filters:    []gwmodels.BudgetFilter{{Type: gwmodels.BudgetFilterLLMProvider, ID: &provider}},
		Exemptions: []gwmodels.BudgetExemption{{Type: gwmodels.BudgetFilterLLMProvider, ID: &exempted}},
	}}
	require.NoError(t, g.Transaction(func(tx *gorm.DB) error {
		return budgets.CreateFromGateway(ctx, tx, &imported)
	}))
	hooks := captureHooks(g)
	validate := hooks.hooks[modkit.ResourceLLMProvider+"/"+string(modkit.Validate)]
	finalize := hooks.hooks[modkit.ResourceLLMProvider+"/"+string(modkit.Finalize)]
	require.NotNil(t, validate)
	require.NotNil(t, finalize)
	providerReq := func(handle string) modkit.HookRequest {
		return modkit.HookRequest{
			Action: modkit.ActionDelete, OrgID: org, ID: uuid.Must(uuid.NewV7()).String(),
			Object: map[string]any{"handle": handle},
		}
	}

	for _, handle := range []string{provider, exempted} {
		require.NoError(t, validate(ctx, providerReq(handle)), "an imported budget names %s", handle)
		req := providerReq(handle)
		require.NoError(t, g.Transaction(func(tx *gorm.DB) error {
			req.Tx = tx
			return finalize(ctx, req)
		}), "an imported budget names %s", handle)
	}

	console := gwmodels.Budget{OrgID: org, Configuration: gwmodels.BudgetConfig{
		DisplayName: "Team cap", Status: "active",
		Limit:   gwmodels.BudgetLimit{Amount: "100", Period: "month", Action: "allow"},
		Filters: []gwmodels.BudgetFilter{{Type: gwmodels.BudgetFilterLLMProvider, ID: &provider}},
	}}
	require.NoError(t, budgets.CreateForControlPlane(ctx, &console, "team-cap"))
	err := validate(ctx, providerReq(provider))
	var refused *modkit.Error
	require.True(t, errors.As(err, &refused), "%v", err)
	assert.Equal(t, http.StatusConflict, refused.Status)
	assert.Equal(t, `LLM provider "openai" is used by budget(s) team-cap; change or delete them first`, refused.Message,
		"only the console budget is named")
}

// pruneRuntime is the part of the module runtime the MCP server handler reads: the core and a logger.
type pruneRuntime struct {
	modkit.Runtime
	core   modkit.CoreAPI
	logger *slog.Logger
}

func (r pruneRuntime) Core() modkit.CoreAPI { return r.core }
func (r pruneRuntime) Logger() *slog.Logger { return r.logger }

type redeployerFunc func(ctx context.Context, orgID, serverID string) error

func (f redeployerFunc) RedeployProxiesOn(ctx context.Context, orgID, serverID string) error {
	return f(ctx, orgID, serverID)
}

func (redeployerFunc) DeleteServerProxies(context.Context, string, string) error { return nil }

// serverCore answers the one core call the handler makes.
type serverCore struct {
	modkit.CoreAPI
	server modkit.MCPServer
	err    error
}

func (c serverCore) GetMCPServerByID(context.Context, string, string) (modkit.MCPServer, error) {
	return c.server, c.err
}

func serverWithTools(tools string) serverCore {
	return serverCore{server: modkit.MCPServer{ID: "srv", Handle: "ledger", Tools: json.RawMessage(tools)}}
}

// The handler always redeploys, then returns the redeploy and cleanup errors together so the dispatcher retries.
func TestMCPServerUpdatedRedeploysAndReturnsBothErrors(t *testing.T) {
	event := modkit.Event{OrgID: "org1", Data: json.RawMessage(`{"id":"srv"}`)}
	readErr, pruneErr, redeployErr := errors.New("core down"), errors.New("db down"), errors.New("queue down")
	prune := func(err error, calls *[]time.Time) *gwrepomocks.MCPProxyIssuerRepositoryMock {
		return &gwrepomocks.MCPProxyIssuerRepositoryMock{
			PruneRulesForServerFunc: func(_ context.Context, _, _ string, keep []string, notAfter time.Time) (int64, error) {
				assert.Equal(t, []string{"a"}, keep)
				*calls = append(*calls, notAfter)
				return 1, err
			},
		}
	}
	discard := slog.New(slog.DiscardHandler)
	var calls []time.Time

	for name, tc := range map[string]struct {
		core       modkit.CoreAPI
		repo       *gwrepomocks.MCPProxyIssuerRepositoryMock
		redeploy   error
		want       []error
		wantPrunes int
	}{
		"all fine":             {serverWithTools(`[{"name":"a"}]`), prune(nil, &calls), nil, nil, 1},
		"server read fails":    {serverCore{err: readErr}, prune(nil, &calls), nil, []error{readErr}, 0},
		"prune fails":          {serverWithTools(`[{"name":"a"}]`), prune(pruneErr, &calls), nil, []error{pruneErr}, 1},
		"redeploy fails":       {serverWithTools(`[{"name":"a"}]`), prune(nil, &calls), redeployErr, []error{redeployErr}, 1},
		"both fail":            {serverWithTools(`[{"name":"a"}]`), prune(pruneErr, &calls), redeployErr, []error{redeployErr, pruneErr}, 1},
		"redeploy after read":  {serverCore{err: readErr}, prune(nil, &calls), redeployErr, []error{redeployErr, readErr}, 0},
		"unparsable tool list": {serverWithTools(`not json`), prune(nil, &calls), nil, nil, 0},
		"no tools listed":      {serverWithTools(`[]`), prune(nil, &calls), nil, nil, 0},
	} {
		calls = nil
		redeployed := 0
		h := mcpServerUpdated(pruneRuntime{core: tc.core, logger: discard},
			redeployerFunc(func(context.Context, string, string) error { redeployed++; return tc.redeploy }), tc.repo)
		before := time.Now().UTC()
		err := h(context.Background(), event)
		assert.Equal(t, 1, redeployed, name+": the redeploy always runs")
		assert.Len(t, calls, tc.wantPrunes, name)
		if tc.wantPrunes > 0 {
			assert.False(t, calls[0].Before(before.Add(-pruneSkewMargin-time.Second)) || calls[0].After(time.Now().UTC().Add(-pruneSkewMargin)),
				name+": the cutoff is the start of the prune minus the skew margin")
		}
		if len(tc.want) == 0 {
			assert.NoError(t, err, name)
		}
		for _, w := range tc.want {
			assert.ErrorIs(t, err, w, name)
		}
	}
}

// A rule saved within the margin of the prune's start is not before the cutoff, so it is not pruned.
func TestPruneCutoffLeavesRulesSavedWithinTheMargin(t *testing.T) {
	start := time.Date(2026, 1, 2, 3, 4, 5, 123456000, time.UTC)
	cutoff := pruneCutoff(start)
	assert.Equal(t, start.Add(-5*time.Second), cutoff)
	for _, saved := range []time.Time{start, start.Add(-time.Second), cutoff} {
		assert.False(t, saved.Before(cutoff), "saved %v is kept", saved)
	}
	assert.True(t, start.Add(-time.Minute).Before(cutoff), "an older rule is pruned")
}

type templateNotices struct {
	sent []string
	err  error
}

func (n *templateNotices) Notify(_ context.Context, ouID, eventType, handle string) error {
	n.sent = append(n.sent, ouID+"/"+eventType+"/"+handle)
	return n.err
}

// Each change of an organization's template goes to its gateways as the gateway event of the same kind, naming the
// template's handle.
func TestTemplateEventsAreSentToTheGateways(t *testing.T) {
	notices := &templateNotices{}
	rt := &eventRuntime{handlers: map[string]modkit.EventHandler{}}
	subscribeLLMProviderTemplates(rt, notices)

	for _, eventType := range []string{
		modkit.EventLLMProviderTemplateCreated, modkit.EventLLMProviderTemplateUpdated, modkit.EventLLMProviderTemplateDeleted,
	} {
		h := rt.handlers[eventType]
		require.NotNil(t, h, eventType)
		deliver(t, eventType, h, `{"id":"t1","handle":"acme-llm"}`)
	}

	assert.Equal(t, []string{
		"org/llmprovidertemplate.created/acme-llm",
		"org/llmprovidertemplate.updated/acme-llm",
		"org/llmprovidertemplate.deleted/acme-llm",
	}, notices.sent)
}

// A delivery the gateways did not all get, or one naming no template, fails so the event is retried or reported.
func TestTemplateEventDeliveryFailures(t *testing.T) {
	notices := &templateNotices{err: errors.New("gateway unreachable")}
	rt := &eventRuntime{handlers: map[string]modkit.EventHandler{}}
	subscribeLLMProviderTemplates(rt, notices)
	h := rt.handlers[modkit.EventLLMProviderTemplateUpdated]

	ev := modkit.Event{Type: modkit.EventLLMProviderTemplateUpdated, OrgID: "org"}
	ev.Data = json.RawMessage(`{"handle":"acme-llm"}`)
	assert.Error(t, h(context.Background(), ev))

	notices.err = nil
	notices.sent = nil
	ev.Data = json.RawMessage(`{"id":"t1"}`)
	assert.Error(t, h(context.Background(), ev))
	ev.Data = json.RawMessage(`not json`)
	assert.Error(t, h(context.Background(), ev))
	assert.Empty(t, notices.sent)
}

// A Model or endpoint a gateway pushed is that gateway's to serve, so its update redeploys nothing; an event that
// can't be read is returned as an error, to be retried. Neither reaches the gateway service.
func TestModelEventsSkipPushedRowsAndRefuseUnreadableOnes(t *testing.T) {
	rt := &eventRuntime{handlers: map[string]modkit.EventHandler{}}
	subscribeModels(rt, nil)
	for _, eventType := range []string{modkit.EventModelUpdated, modkit.EventModelEndpointUpdated} {
		require.NotNil(t, rt.handlers[eventType], eventType)
		deliver(t, eventType, rt.handlers[eventType], importedData)
	}
	for _, eventType := range []string{
		modkit.EventModelUpdated, modkit.EventModelDeleted, modkit.EventModelEndpointUpdated, modkit.EventModelEndpointDeleted,
	} {
		err := rt.handlers[eventType](context.Background(), modkit.Event{Type: eventType, OrgID: "org", Data: json.RawMessage(`"not an object"`)})
		assert.Error(t, err, eventType)
	}
}
