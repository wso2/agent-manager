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

package gwrepo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
)

func issuerRule(tool string) gwmodels.MCPProxyToolRule {
	return gwmodels.MCPProxyToolRule{ToolName: tool, Claims: `[{"claim":"roles","values":["r"]}]`}
}

func issuerFixtureProxy(t *testing.T, handle string) (string, *gwmodels.MCPProxy) {
	t.Helper()
	ou := newOrg(t)
	database := db.GetDB()
	return ou, createMCPProxyForTest(t, NewMCPProxyRepo(database, repositories.NewCoreReadAPI(database, nil, nil)), ou, handle, nil, nil, nil)
}

func TestMCPProxyIssuerStoresDistinctTrailingSpaceToolNames(t *testing.T) {
	ou, proxy := issuerFixtureProxy(t, "issuer-exact-tools")
	repo := NewMCPProxyIssuerRepository(db.GetDB())
	issuer := &gwmodels.MCPProxyIssuer{
		OrgID: ou, MCPProxyUUID: proxy.UUID, Issuer: "https://exact.example.com",
		Rules: []gwmodels.MCPProxyToolRule{issuerRule("search"), issuerRule("search ")},
	}
	require.NoError(t, repo.Create(context.Background(), issuer))
	got, err := repo.Get(context.Background(), ou, proxy.UUID, issuer.UUID)
	require.NoError(t, err)
	require.Len(t, got.Rules, 2)
	assert.Equal(t, []string{"search", "search "}, []string{got.Rules[0].ToolName, got.Rules[1].ToolName})
}

// ListByProxy and Get read the issuers and their rules in one statement, so both come from one snapshot, ordered
// by creation then id for issuers and by tool name for rules.
func TestMCPProxyIssuerReadsAreOneStatement(t *testing.T) {
	ctx := context.Background()
	ou, proxy := issuerFixtureProxy(t, "issuer-read")
	var logs bytes.Buffer
	logged := db.GetDB().Session(&gorm.Session{Logger: logger.New(log.New(&logs, "", 0), logger.Config{LogLevel: logger.Info})})
	repo := NewMCPProxyIssuerRepository(logged)

	aud := "api://ledger"
	first := &gwmodels.MCPProxyIssuer{
		OrgID: ou, MCPProxyUUID: proxy.UUID, Issuer: "https://one.example.com", Audience: &aud,
		Rules: []gwmodels.MCPProxyToolRule{issuerRule("zeta"), issuerRule("alpha"), issuerRule("mid")},
	}
	second := &gwmodels.MCPProxyIssuer{OrgID: ou, MCPProxyUUID: proxy.UUID, Issuer: "https://two.example.com"}
	require.NoError(t, repo.Create(ctx, first))
	require.NoError(t, repo.Create(ctx, second))

	statements := func() int { return strings.Count(logs.String(), "[statement omitted]") }
	logs.Reset()
	list, err := repo.ListByProxy(ctx, ou, proxy.UUID)
	require.NoError(t, err)
	assert.Equal(t, 1, statements(), "issuers and rules come from one statement")
	require.Len(t, list, 2)
	assert.Equal(t, []uuid.UUID{first.UUID, second.UUID}, []uuid.UUID{list[0].UUID, list[1].UUID}, "oldest issuer first")
	assert.Equal(t, "https://one.example.com", list[0].Issuer)
	assert.Equal(t, &aud, list[0].Audience)
	assert.Nil(t, list[1].Audience)
	var tools []string
	for _, r := range list[0].Rules {
		tools = append(tools, r.ToolName)
		assert.Equal(t, first.UUID, r.IssuerUUID)
		assert.Equal(t, ou, r.OrgID)
		assert.False(t, r.CreatedAt.IsZero())
	}
	assert.Equal(t, []string{"alpha", "mid", "zeta"}, tools, "rules ordered by tool name")
	assert.NotNil(t, list[1].Rules, "an issuer without rules has an empty, not nil, slice")
	assert.Empty(t, list[1].Rules)
	assert.False(t, list[0].CreatedAt.IsZero())

	logs.Reset()
	got, err := repo.Get(ctx, ou, proxy.UUID, first.UUID)
	require.NoError(t, err)
	assert.Equal(t, 1, statements())
	assert.Len(t, got.Rules, 3)
	assert.Equal(t, list[0].CreatedAt, got.CreatedAt)

	otherOrg := uuid.NewString()
	logs.Reset()
	_, err = repo.Get(ctx, ou, proxy.UUID, uuid.New())
	require.True(t, errors.Is(err, gorm.ErrRecordNotFound), "an unknown issuer is gorm.ErrRecordNotFound")
	_, err = repo.Get(ctx, otherOrg, proxy.UUID, first.UUID)
	require.True(t, errors.Is(err, gorm.ErrRecordNotFound), "every read filters by org")
	other, err := repo.ListByProxy(ctx, otherOrg, proxy.UUID)
	require.NoError(t, err)
	assert.Empty(t, other)
	assert.NotContains(t, logs.String(), "one.example.com")
}

// A rule saved at or after notAfter survives the prune even for a tool missing from keep.
func TestPruneRulesForServerKeepsRulesSavedAfterNotAfter(t *testing.T) {
	ctx := context.Background()
	ou, proxy := issuerFixtureProxy(t, "issuer-prune")
	serverID := uuid.NewString()
	require.NoError(t, db.GetDB().Exec("UPDATE mod_ai_gateway_mcp_proxies SET mcp_server_id = ? WHERE org_id = ? AND id = ?",
		serverID, ou, proxy.UUID).Error)
	repo := NewMCPProxyIssuerRepository(db.GetDB())
	issuer := &gwmodels.MCPProxyIssuer{
		OrgID: ou, MCPProxyUUID: proxy.UUID, Issuer: "https://one.example.com",
		Rules: []gwmodels.MCPProxyToolRule{issuerRule("kept"), issuerRule("stale"), issuerRule("saved_during_prune")},
	}
	require.NoError(t, repo.Create(ctx, issuer))
	notAfter := time.Now().UTC().Truncate(time.Microsecond)
	require.NoError(t, db.GetDB().Exec("UPDATE mod_ai_gateway_mcp_proxy_tool_rules SET updated_at = ? WHERE org_id = ? AND tool_name = ?",
		notAfter.Add(time.Minute), ou, "saved_during_prune").Error)
	require.NoError(t, db.GetDB().Exec("UPDATE mod_ai_gateway_mcp_proxy_tool_rules SET updated_at = ? WHERE org_id = ? AND tool_name <> ?",
		notAfter.Add(-time.Minute), ou, "saved_during_prune").Error)

	// Another server's proxies are untouched.
	n, err := repo.PruneRulesForServer(ctx, ou, uuid.NewString(), []string{"kept"}, notAfter)
	require.NoError(t, err)
	assert.Zero(t, n)
	before, err := repo.Get(ctx, ou, proxy.UUID, issuer.UUID)
	require.NoError(t, err)
	assert.True(t, issuer.UpdatedAt.Equal(before.UpdatedAt), "a no-op prune keeps the revision")

	n, err = repo.PruneRulesForServer(ctx, ou, serverID, []string{"kept"}, notAfter)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n, "only the older rule of the tool missing from keep is removed")
	got, err := repo.Get(ctx, ou, proxy.UUID, issuer.UUID)
	require.NoError(t, err)
	assert.True(t, got.UpdatedAt.After(before.UpdatedAt), "pruning changes the issuer revision")
	var tools []string
	for _, r := range got.Rules {
		tools = append(tools, r.ToolName)
	}
	assert.Equal(t, []string{"kept", "saved_during_prune"}, tools)
	n, err = repo.PruneRulesForServer(ctx, ou, serverID, []string{"kept"}, notAfter)
	require.NoError(t, err)
	assert.Zero(t, n)
	unchanged, err := repo.Get(ctx, ou, proxy.UUID, issuer.UUID)
	require.NoError(t, err)
	assert.True(t, got.UpdatedAt.Equal(unchanged.UpdatedAt), "a repeated no-op prune keeps the revision")
}

// A prune whose transaction fails before it commits reports no deletions: the rules are still there.
func TestPruneRulesForServerCountsOnlyCommittedDeletions(t *testing.T) {
	ou, proxy := issuerFixtureProxy(t, "issuer-prune-rollback")
	serverID := uuid.NewString()
	require.NoError(t, db.GetDB().Exec("UPDATE mod_ai_gateway_mcp_proxies SET mcp_server_id = ? WHERE org_id = ? AND id = ?",
		serverID, ou, proxy.UUID).Error)
	repo := NewMCPProxyIssuerRepository(db.GetDB())
	issuer := &gwmodels.MCPProxyIssuer{
		OrgID: ou, MCPProxyUUID: proxy.UUID, Issuer: "https://one.example.com",
		Rules: []gwmodels.MCPProxyToolRule{issuerRule("kept"), issuerRule("stale")},
	}
	require.NoError(t, repo.Create(context.Background(), issuer))

	// Failing the prune's last statement, after the rules are deleted, rolls the transaction back. An error, not a
	// cancelled context: SQL Server's driver hands a connection back to the pool while it still reads the reply to a
	// rollback the cancellation started, and the next query on it races that read.
	errInjected := errors.New("injected failure after the revision advance")
	const cbName = "test:fail_after_revision_advance"
	require.NoError(t, db.GetDB().Callback().Update().After("gorm:update").Register(cbName, func(tx *gorm.DB) {
		if tx.Statement.Table == (gwmodels.MCPProxyIssuer{}).TableName() {
			_ = tx.AddError(errInjected)
		}
	}))
	defer func() { _ = db.GetDB().Callback().Update().Remove(cbName) }()

	n, err := repo.PruneRulesForServer(context.Background(), ou, serverID, []string{"kept"}, time.Now().UTC().Add(time.Minute))
	require.ErrorIs(t, err, errInjected)
	assert.Zero(t, n, "rolled-back deletions are not counted")
	got, err := repo.Get(context.Background(), ou, proxy.UUID, issuer.UUID)
	require.NoError(t, err)
	assert.Len(t, got.Rules, 2, "the rollback keeps the rules")
}

// WithProxyLock serializes the callers of one proxy: no two run fn at once. Methods called with fn's ctx use its
// transaction, so a failed fn rolls the writes back.
func TestWithProxyLockSerializesAndRollsBack(t *testing.T) {
	ctx := context.Background()
	ou, proxy := issuerFixtureProxy(t, "issuer-lock")
	repo := NewMCPProxyIssuerRepository(db.GetDB())

	var mu sync.Mutex
	running, maxRunning := 0, 0
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = repo.WithProxyLock(ctx, ou, proxy.UUID, func(context.Context) error {
				mu.Lock()
				running++
				maxRunning = max(maxRunning, running)
				mu.Unlock()
				time.Sleep(50 * time.Millisecond)
				mu.Lock()
				running--
				mu.Unlock()
				return nil
			})
		}()
	}
	wg.Wait()
	for _, err := range errs {
		require.NoError(t, err)
	}
	assert.Equal(t, 1, maxRunning, "the callers of one proxy run one at a time")

	boom := errors.New("boom")
	err := repo.WithProxyLock(ctx, ou, proxy.UUID, func(ctx context.Context) error {
		require.NoError(t, repo.Create(ctx, &gwmodels.MCPProxyIssuer{OrgID: ou, MCPProxyUUID: proxy.UUID, Issuer: "https://one.example.com"}))
		inside, err := repo.ListByProxy(ctx, ou, proxy.UUID)
		require.NoError(t, err)
		assert.Len(t, inside, 1, "a method sees the lock's own writes")
		return boom
	})
	require.ErrorIs(t, err, boom)
	after, err := repo.ListByProxy(ctx, ou, proxy.UUID)
	require.NoError(t, err)
	assert.Empty(t, after, "the write rolled back with the failed fn")

	err = repo.WithProxyLock(ctx, ou, uuid.New(), func(context.Context) error { return nil })
	require.True(t, errors.Is(err, gorm.ErrRecordNotFound), "a missing proxy is gorm.ErrRecordNotFound")
}

// ConnectedAgentIDs counts a bound environment, and a connection with the proxy reference but no environment
// mapping yet, once per agent; it does not count excluded environments.
func TestConnectedAgentIDsIncludesPendingConnections(t *testing.T) {
	ctx := context.Background()
	ou, proxy := issuerFixtureProxy(t, "issuer-agents")
	repo := NewMCPProxyIssuerRepository(db.GetDB())
	env := envOf(t, ou, "dev")
	now := time.Now().UTC()
	config := func(agent string) string {
		id := uuid.NewString()
		require.NoError(t, db.GetDB().Exec(`INSERT INTO mod_ai_gateway_agent_model_configs (id, org_id, agent_id, name, type, created_at, updated_at)
			VALUES (?, ?, ?, ?, 'mcp', ?, ?)`, id, ou, agent, uuid.NewString(), now, now).Error)
		return id
	}
	ref := func(cfg string) {
		require.NoError(t, db.GetDB().Exec(`INSERT INTO mod_ai_gateway_agent_model_config_mcp (config_id, org_id, mcp_proxy_id, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?)`, cfg, ou, proxy.UUID, now, now).Error)
	}
	envRow := func(cfg string, excluded bool) {
		require.NoError(t, db.GetDB().Exec(`INSERT INTO mod_ai_gateway_agent_model_config_mcp_envs (config_id, environment_id, org_id, mcp_proxy_id, excluded, created_at)
			VALUES (?, ?, ?, ?, ?, ?)`, cfg, env, ou, proxy.UUID, excluded, now).Error)
	}
	bound, pending, excluded, both := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	c := config(bound)
	ref(c)
	envRow(c, false)
	ref(config(pending))
	c = config(excluded)
	ref(c)
	envRow(c, true)
	c = config(both) // bound and also pending through a second configuration: one agent
	ref(c)
	envRow(c, false)
	ref(config(both))

	got, err := repo.ConnectedAgentIDs(ctx, ou, proxy.UUID)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{bound, pending, both}, got)
}

// Pruning with more names than a database accepts in one list keeps the same rules.
func TestPruneRulesForServerWithManyKeepNames(t *testing.T) {
	ctx := context.Background()
	ou, proxy := issuerFixtureProxy(t, "issuer-prune-many")
	serverID := uuid.NewString()
	require.NoError(t, db.GetDB().Exec("UPDATE mod_ai_gateway_mcp_proxies SET mcp_server_id = ? WHERE org_id = ? AND id = ?",
		serverID, ou, proxy.UUID).Error)
	repo := NewMCPProxyIssuerRepository(db.GetDB())
	keep := make([]string, 0, 2500)
	for i := range 2500 {
		keep = append(keep, fmt.Sprintf("tool_%d", i))
	}
	issuer := &gwmodels.MCPProxyIssuer{
		OrgID: ou, MCPProxyUUID: proxy.UUID, Issuer: "https://one.example.com",
		Rules: []gwmodels.MCPProxyToolRule{issuerRule("tool_1"), issuerRule("tool_2499"), issuerRule("gone_a"), issuerRule("gone_b")},
	}
	require.NoError(t, repo.Create(ctx, issuer))

	n, err := repo.PruneRulesForServer(ctx, ou, serverID, keep, time.Now().UTC().Add(time.Minute))
	require.NoError(t, err)
	assert.EqualValues(t, 2, n)
	got, err := repo.Get(ctx, ou, proxy.UUID, issuer.UUID)
	require.NoError(t, err)
	var tools []string
	for _, r := range got.Rules {
		tools = append(tools, r.ToolName)
	}
	assert.Equal(t, []string{"tool_1", "tool_2499"}, tools)

	// An empty keep list removes every rule in scope.
	n, err = repo.PruneRulesForServer(ctx, ou, serverID, nil, time.Now().UTC().Add(time.Minute))
	require.NoError(t, err)
	assert.EqualValues(t, 2, n)
}

// A rule saved exactly at notAfter survives; older ones for tools missing from keep are removed.
func TestPruneRulesForServerKeepsRulesSavedAtNotAfter(t *testing.T) {
	ctx := context.Background()
	ou, proxy := issuerFixtureProxy(t, "issuer-prune-equal")
	serverID := uuid.NewString()
	require.NoError(t, db.GetDB().Exec("UPDATE mod_ai_gateway_mcp_proxies SET mcp_server_id = ? WHERE org_id = ? AND id = ?",
		serverID, ou, proxy.UUID).Error)
	repo := NewMCPProxyIssuerRepository(db.GetDB())
	issuer := &gwmodels.MCPProxyIssuer{
		OrgID: ou, MCPProxyUUID: proxy.UUID, Issuer: "https://one.example.com",
		Rules: []gwmodels.MCPProxyToolRule{issuerRule("at_cutoff"), issuerRule("older")},
	}
	require.NoError(t, repo.Create(ctx, issuer))
	notAfter := time.Now().UTC().Truncate(time.Microsecond)
	require.NoError(t, db.GetDB().Exec("UPDATE mod_ai_gateway_mcp_proxy_tool_rules SET updated_at = ? WHERE org_id = ? AND tool_name = ?",
		notAfter, ou, "at_cutoff").Error)
	require.NoError(t, db.GetDB().Exec("UPDATE mod_ai_gateway_mcp_proxy_tool_rules SET updated_at = ? WHERE org_id = ? AND tool_name = ?",
		notAfter.Add(-time.Microsecond), ou, "older").Error)

	n, err := repo.PruneRulesForServer(ctx, ou, serverID, []string{"other"}, notAfter)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)
	got, err := repo.Get(ctx, ou, proxy.UUID, issuer.UUID)
	require.NoError(t, err)
	require.Len(t, got.Rules, 1)
	assert.Equal(t, "at_cutoff", got.Rules[0].ToolName)
}

// Names are exact on every database: "tool" and "tool " are different tools, so a rule is kept only when its own name
// is listed, and a genuinely stale name is removed. Rules are deleted by id.
func TestPruneRulesForServerNamesAreExact(t *testing.T) {
	ctx := context.Background()
	ou, proxy := issuerFixtureProxy(t, "issuer-prune-space")
	serverID := uuid.NewString()
	require.NoError(t, db.GetDB().Exec("UPDATE mod_ai_gateway_mcp_proxies SET mcp_server_id = ? WHERE org_id = ? AND id = ?",
		serverID, ou, proxy.UUID).Error)
	repo := NewMCPProxyIssuerRepository(db.GetDB())
	issuer := &gwmodels.MCPProxyIssuer{
		OrgID: ou, MCPProxyUUID: proxy.UUID, Issuer: "https://one.example.com",
		Rules: []gwmodels.MCPProxyToolRule{issuerRule("search "), issuerRule("kept"), issuerRule("stale")},
	}
	require.NoError(t, repo.Create(ctx, issuer))

	// The server now lists "search" (no trailing space) and "kept": the rule for "search " is stale.
	n, err := repo.PruneRulesForServer(ctx, ou, serverID, []string{"search", "kept"}, time.Now().UTC().Add(time.Minute))
	require.NoError(t, err)
	assert.EqualValues(t, 2, n, `"search " and "stale" are not listed as they are`)
	got, err := repo.Get(ctx, ou, proxy.UUID, issuer.UUID)
	require.NoError(t, err)
	require.Len(t, got.Rules, 1)
	assert.Equal(t, "kept", got.Rules[0].ToolName)
}
