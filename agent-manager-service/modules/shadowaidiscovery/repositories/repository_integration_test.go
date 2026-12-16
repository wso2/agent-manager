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

// These are main's repository tests (repositories/shadow_agent_repository_test.go),
// ported to the module's tables. They run on SQLite, PostgreSQL and SQL
// Server, so the SQL main wrote for PostgreSQL only is replaced by GORM.

package repositories

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

func ptr(s string) *string { return &s }

// str is *s, or "" when s is nil.
func str(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// newOrg is a fresh organization ID, so each test sees only its own rows.
func newOrg(t *testing.T) string {
	t.Helper()
	org := uuid.NewString()
	t.Cleanup(func() { deleteOrgRows(org) })
	return org
}

// deleteOrgRows deletes every row the org has in the module's tables.
func deleteOrgRows(org string) {
	g := db.GetDB()
	for _, table := range []string{
		models.TableFindingSignals, models.TableScanFindings, models.TableActiveScans, models.TableScanConnections,
		models.TableFindings, models.TableScans, models.TableConnections,
	} {
		g.Exec("DELETE FROM "+table+" WHERE org_id = ?", org)
	}
}

func newShadowConnection(t *testing.T, repo ShadowAgentRepository, org, name string) *models.ShadowConnection {
	t.Helper()
	c := &models.ShadowConnection{
		OrgID: org, Name: name, Provider: models.ShadowProviderOpenAI,
		Config:      models.ShadowConnectionConfig{Endpoints: map[string]string{"api": "https://api.openai.com/v1"}},
		SecretHints: map[string]string{},
	}
	require.NoError(t, repo.CreateConnection(context.Background(), c, nil))
	return c
}

// newShadowScan records a finished scan, so evidence and scan links can point at it.
func newShadowScan(t *testing.T, repo ShadowAgentRepository, org string) uuid.UUID {
	t.Helper()
	s := &models.ShadowScan{OrgID: org, Status: models.ShadowScanSucceeded}
	require.NoError(t, repo.CreateScan(context.Background(), s))
	return s.ID
}

// agentInput is an OpenAI agent as a connector reports it, with its evidence.
func agentInput(externalID, name string, at time.Time) ShadowFindingInput {
	return ShadowFindingInput{
		Finding: models.ShadowFinding{
			Provider: models.ShadowProviderOpenAI, Kind: models.ShadowKindPlatformAgent, ExternalID: externalID,
			DisplayName: ptr(name), Scope: ptr("proj_1"), State: ptr("active"), Attributes: map[string]any{"model": "gpt-4.1"},
		},
		Signals: []models.ShadowFindingSignal{{Code: "openai.agent_object", Source: "GET /v1/agents", DetectedAt: at}},
	}
}

// setScan changes columns of a scan directly, as another version or a race
// would have left it.
func setScan(t *testing.T, id uuid.UUID, cols map[string]any) {
	t.Helper()
	require.NoError(t, db.GetDB().Table(models.TableScans).Where("id = ?", id).Updates(cols).Error)
}

// releaseOtherScans puts back the scans a claim took from other tests.
func releaseOtherScans(t *testing.T, got []models.ShadowScan, mine uuid.UUID) {
	t.Helper()
	for _, s := range got {
		if s.ID != mine {
			setScan(t, s.ID, map[string]any{"status": models.ShadowScanQueued, "claimed_until": nil, "claimed_by": nil})
		}
	}
}

func TestShadowApplyConnectionResultIsIdempotent(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	c := newShadowConnection(t, repo, org, "conn")
	scan1 := dbx.Now()
	in := ShadowConnectionApply{
		OrgID: org, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, org), ScanStartedAt: scan1, Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_1", "Bot", scan1), agentInput("agent_2", "Helper", scan1)},
	}
	in.Findings[0].Finding.OwnerHint = models.ShadowOwnerHint{Email: "alice@example.com"}
	n, err := repo.ApplyConnectionResult(ctx, in)
	require.NoError(t, err)
	assert.Equal(t, 2, n)

	// The same scan again: nothing is duplicated.
	_, err = repo.ApplyConnectionResult(ctx, in)
	require.NoError(t, err)
	rows, total, err := repo.ListFindings(ctx, org, ShadowFindingFilter{Limit: 50})
	require.NoError(t, err)
	require.Equal(t, 2, total)
	require.Len(t, rows, 2)
	assert.Equal(t, "Bot", str(rows[0].DisplayName), "seen at the same time, so ordered by name")
	bot := rows[0]
	assert.Equal(t, "conn", bot.ConnectionName)
	assert.True(t, bot.Present)
	assert.Nil(t, bot.LinkedAgentID, "not onboarded")
	assert.Equal(t, "alice@example.com", bot.OwnerHint.Email)
	require.Len(t, bot.FoundBy, 1)
	assert.Equal(t, c.ID.String(), bot.FoundBy[0].ConnectionID)
	assert.Equal(t, bot.ID.String(), bot.FoundBy[0].FindingID)
	signals, err := repo.ListSignals(ctx, org, bot.ID)
	require.NoError(t, err)
	require.Len(t, signals, 1)
	assert.Equal(t, "GET /v1/agents", signals[0].Source)

	// A later scan whose listing has no owner clears it: the owner is only
	// what the listing reports now.
	in2 := in
	in2.ScanID, in2.ScanStartedAt = newShadowScan(t, repo, org), scan1.Add(time.Hour)
	in2.Findings = []ShadowFindingInput{agentInput("agent_1", "Bot", scan1.Add(time.Hour)), agentInput("agent_2", "Helper", scan1.Add(time.Hour))}
	_, err = repo.ApplyConnectionResult(ctx, in2)
	require.NoError(t, err)
	got, err := repo.GetFinding(ctx, org, bot.ID)
	require.NoError(t, err)
	assert.Empty(t, got.OwnerHint.Email)
	assert.True(t, got.LastSeenAt.Equal(scan1.Add(time.Hour)))
	assert.True(t, got.FirstSeenAt.Equal(scan1))

	// Other orgs see nothing.
	_, total, err = repo.ListFindings(ctx, uuid.NewString(), ShadowFindingFilter{Limit: 50})
	require.NoError(t, err)
	assert.Zero(t, total)
	_, err = repo.GetFinding(ctx, uuid.NewString(), bot.ID)
	assert.True(t, IsShadowNotFound(err))
}

// Empty optional text is stored as NULL, never an empty string (schema rule 3).
func TestShadowEmptyTextIsStoredAsNull(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	c := newShadowConnection(t, repo, org, "conn")
	t0 := dbx.Now()
	in := agentInput("agent_1", "", t0)
	in.Finding.Scope, in.Finding.State = ptr(""), nil
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OrgID: org, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, org), ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{in},
	})
	require.NoError(t, err)
	var empty int64
	require.NoError(t, db.GetDB().Model(&models.ShadowFinding{}).
		Where("org_id = ? AND (display_name = '' OR scope = '' OR state = '')", org).Count(&empty).Error)
	assert.Zero(t, empty)
	var nulls int64
	require.NoError(t, db.GetDB().Model(&models.ShadowFinding{}).
		Where("org_id = ? AND display_name IS NULL AND scope IS NULL AND state IS NULL", org).Count(&nulls).Error)
	assert.EqualValues(t, 1, nulls)
}

// The list shows the most recently seen agents first, and agents seen at the
// same time by name, so pages do not overlap.
func TestShadowListFindingsMostRecentlySeenFirst(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	older, newer := newShadowConnection(t, repo, org, "older"), newShadowConnection(t, repo, org, "newer")
	t0 := dbx.Now()
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OrgID: org, ConnectionID: older.ID, ScanID: newShadowScan(t, repo, org), ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_b", "bravo", t0), agentInput("agent_a", "Alpha", t0)},
	})
	require.NoError(t, err)
	t1 := t0.Add(time.Hour)
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OrgID: org, ConnectionID: newer.ID, ScanID: newShadowScan(t, repo, org), ScanStartedAt: t1, Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_z", "Zulu", t1)},
	})
	require.NoError(t, err)

	rows, total, err := repo.ListFindings(ctx, org, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	require.Equal(t, 3, total)
	names := make([]string, 0, len(rows))
	for _, r := range rows {
		names = append(names, str(r.DisplayName))
	}
	assert.Equal(t, []string{"Zulu", "Alpha", "bravo"}, names, "newest first, then by name ignoring case")

	for i, want := range names {
		page, _, err := repo.ListFindings(ctx, org, ShadowFindingFilter{Limit: 1, Offset: i})
		require.NoError(t, err)
		require.Len(t, page, 1)
		assert.Equal(t, want, str(page[0].DisplayName), "page %d", i)
	}
}

// An agent a complete listing no longer returns is marked as no longer
// present, and hidden; an incomplete listing marks nothing; finding the
// agent again brings it back.
func TestShadowPresenceFollowsCompleteListings(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	c := newShadowConnection(t, repo, org, "conn")
	t0 := dbx.Now()
	scan1 := newShadowScan(t, repo, org)
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OrgID: org, ConnectionID: c.ID, ScanID: scan1, ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_1", "Bot", t0), agentInput("agent_2", "Gone", t0)},
	})
	require.NoError(t, err)

	// An incomplete scan that misses agent_2 does not hide it.
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OrgID: org, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, org), ScanStartedAt: t0.Add(time.Hour), Complete: false,
		Findings: []ShadowFindingInput{agentInput("agent_1", "Bot", t0.Add(time.Hour))},
	})
	require.NoError(t, err)
	_, total, err := repo.ListFindings(ctx, org, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, 2, total)

	// A complete scan that misses agent_2 hides it.
	scan3 := newShadowScan(t, repo, org)
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OrgID: org, ConnectionID: c.ID, ScanID: scan3, ScanStartedAt: t0.Add(2 * time.Hour), Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_1", "Bot", t0.Add(2*time.Hour))},
	})
	require.NoError(t, err)
	rows, total, err := repo.ListFindings(ctx, org, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	require.Equal(t, 1, total)
	assert.Equal(t, "agent_1", rows[0].ExternalID)
	sum, err := repo.Summary(ctx, org)
	require.NoError(t, err)
	assert.Equal(t, 1, sum.Total, "the summary counts only agents still listed")

	// The first scan's own list still shows it, as no longer present.
	rows, _, err = repo.ListFindings(ctx, org, ShadowFindingFilter{ScanID: &scan1, Limit: 10})
	require.NoError(t, err)
	require.Len(t, rows, 2)
	for _, r := range rows {
		assert.Equal(t, r.ExternalID == "agent_1", r.Present, r.ExternalID)
	}
	rows, _, err = repo.ListFindings(ctx, org, ShadowFindingFilter{ScanID: &scan3, Limit: 10})
	require.NoError(t, err)
	assert.Len(t, rows, 1)

	// Listed again: present again.
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OrgID: org, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, org), ScanStartedAt: t0.Add(3 * time.Hour), Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_1", "Bot", t0.Add(3*time.Hour)), agentInput("agent_2", "Gone", t0.Add(3*time.Hour))},
	})
	require.NoError(t, err)
	_, total, err = repo.ListFindings(ctx, org, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, 2, total)
}

// Evidence a complete listing did not see again is removed; correlation
// evidence is kept.
func TestShadowStaleEvidenceRemovedOnCompleteListing(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	c := newShadowConnection(t, repo, org, "conn")
	t0 := dbx.Now()
	first := agentInput("rt", "Runtime", t0)
	first.Finding.Kind = models.ShadowKindRuntime
	first.Signals = append(first.Signals, models.ShadowFindingSignal{
		Code: "bedrock.registry_agent_record", Source: "Agent Registry ListRegistryRecords", DetectedAt: t0,
	})
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OrgID: org, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, org), ScanStartedAt: t0, Complete: true, Findings: []ShadowFindingInput{first},
	})
	require.NoError(t, err)
	rows, _, err := repo.ListFindings(ctx, org, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	id := rows[0].ID
	require.NoError(t, repo.ApplyCorrelation(ctx, org, nil, map[uuid.UUID][]models.ShadowFindingSignal{
		id: {{Code: "foundry.external_possible_duplicate", DetectedAt: t0}},
	}))

	// The registry record is gone: an incomplete scan keeps its evidence.
	again := agentInput("rt", "Runtime", t0.Add(time.Hour))
	again.Finding.Kind = models.ShadowKindRuntime
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OrgID: org, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, org), ScanStartedAt: t0.Add(time.Hour), Complete: false,
		Findings: []ShadowFindingInput{again},
	})
	require.NoError(t, err)
	signals, err := repo.ListSignals(ctx, org, id)
	require.NoError(t, err)
	assert.Len(t, signals, 3)

	// A complete scan removes it, and keeps the correlation evidence.
	again.Signals[0].DetectedAt = t0.Add(2 * time.Hour)
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OrgID: org, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, org), ScanStartedAt: t0.Add(2 * time.Hour), Complete: true,
		Findings: []ShadowFindingInput{again},
	})
	require.NoError(t, err)
	signals, err = repo.ListSignals(ctx, org, id)
	require.NoError(t, err)
	codes := []string{}
	for _, s := range signals {
		codes = append(codes, s.Code)
	}
	assert.ElementsMatch(t, []string{"openai.agent_object", "foundry.external_possible_duplicate"}, codes)
}

// codeAgentInput is a code agent a source code scan found in a repository,
// with its evidence.
func codeAgentInput(externalID, repo string, at time.Time) ShadowFindingInput {
	return ShadowFindingInput{
		Finding: models.ShadowFinding{
			Provider: models.ShadowProviderGitHub, Kind: models.ShadowKindCodeAgent, ExternalID: externalID,
			DisplayName: ptr(externalID), Scope: ptr(repo), Attributes: map[string]any{},
		},
		Signals: []models.ShadowFindingSignal{{Code: "github.d2_agent_import", Source: "agent.py", DetectedAt: at}},
	}
}

// A complete source code scan that could not finish a repository leaves that
// repository's agents present and keeps their evidence; agents of the
// repositories it finished follow the listing as before. An agent with no
// scope is not kept by an unfinished repository.
func TestShadowUnfinishedScopesKeepTheirAgents(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	c := newSourceConnection(t, repo, org, "repos")
	t0 := dbx.Now()
	noScope := codeAgentInput("unscoped", "", t0)
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OrgID: org, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, org), ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{
			codeAgentInput("acme/a:kept", "acme/a", t0), codeAgentInput("acme/a:gone", "acme/a", t0),
			codeAgentInput("acme/b:agent", "acme/b", t0), noScope,
		},
	})
	require.NoError(t, err)

	t1 := t0.Add(time.Hour)
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OrgID: org, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, org), ScanStartedAt: t1, Complete: true,
		Findings:         []ShadowFindingInput{codeAgentInput("acme/a:kept", "acme/a", t1)},
		UnfinishedScopes: []string{"acme/b"},
	})
	require.NoError(t, err)

	rows, _, err := repo.ListFindings(ctx, org, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	present := map[string]ShadowFindingRow{}
	for _, r := range rows {
		present[r.ExternalID] = r
	}
	assert.Len(t, present, 2)
	assert.Contains(t, present, "acme/a:kept", "returned again")
	assert.NotContains(t, present, "acme/a:gone", "a finished repository no longer has it")
	assert.NotContains(t, present, "unscoped", "an agent with no repository is not in the unfinished one")
	require.Contains(t, present, "acme/b:agent", "its repository was not finished")
	signals, err := repo.ListSignals(ctx, org, present["acme/b:agent"].ID)
	require.NoError(t, err)
	assert.Len(t, signals, 1, "the unfinished repository's evidence is kept")
}

// The same agent (provider, kind, external ID) found through two connections
// is one agent: listed once with both connections, counted once, onboarded once.
func TestShadowAgentsAreDeduplicatedAcrossConnections(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	a := newShadowConnection(t, repo, org, "Alpha")
	b := newShadowConnection(t, repo, org, "Beta")
	t0 := dbx.Now()
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OrgID: org, ConnectionID: a.ID, ScanID: newShadowScan(t, repo, org), ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_shared", "Shared", t0), agentInput("agent_a", "Only A", t0)},
	})
	require.NoError(t, err)
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OrgID: org, ConnectionID: b.ID, ScanID: newShadowScan(t, repo, org), ScanStartedAt: t0.Add(time.Minute), Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_shared", "Shared", t0.Add(time.Minute))},
	})
	require.NoError(t, err)

	rows, total, err := repo.ListFindings(ctx, org, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	require.Equal(t, 2, total, "two agents, not three rows")
	require.Len(t, rows, 2)
	var shared ShadowFindingRow
	for _, r := range rows {
		if r.ExternalID == "agent_shared" {
			shared = r
		}
	}
	assert.Equal(t, b.ID, shared.ConnectionID, "the connection that saw it last")
	require.Len(t, shared.FoundBy, 2)
	assert.Equal(t, "Alpha", shared.FoundBy[0].ConnectionName)
	assert.Equal(t, "Beta", shared.FoundBy[1].ConnectionName)
	sum, err := repo.Summary(ctx, org)
	require.NoError(t, err)
	assert.Equal(t, 2, sum.Total)
	assert.Equal(t, 2, sum.ByProvider[models.ShadowProviderOpenAI])
	assert.Equal(t, 2, sum.Connections)

	// Filter by connection: only the connection's own rows, still one per agent.
	rows, total, err = repo.ListFindings(ctx, org, ShadowFindingFilter{ConnectionID: &a.ID, Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, 2, total)
	for _, r := range rows {
		assert.Equal(t, a.ID, r.ConnectionID, "a connection filter lists that connection's own rows")
	}
	_, total, err = repo.ListFindings(ctx, org, ShadowFindingFilter{Provider: models.ShadowProviderBedrock, Limit: 10})
	require.NoError(t, err)
	assert.Zero(t, total)

	// Onboarding links the agent on every connection, whichever row is used.
	at := t0.Add(time.Minute)
	agentID := uuid.New()
	require.NoError(t, repo.OnboardFinding(ctx, org, shared.FoundBy[0].findingUUID(t), agentID, "user-1", at, nil))
	for _, src := range shared.FoundBy {
		got, err := repo.GetFinding(ctx, org, src.findingUUID(t))
		require.NoError(t, err)
		require.NotNil(t, got.LinkedAgentID, src.ConnectionName)
		assert.Equal(t, agentID, *got.LinkedAgentID, src.ConnectionName)
		assert.Equal(t, "user-1", str(got.OnboardedBy))
		require.NotNil(t, got.OnboardedAt)
		assert.True(t, got.OnboardedAt.Equal(at))
		assert.Len(t, got.FoundBy, 2)
	}
	err = repo.OnboardFinding(ctx, org, shared.FoundBy[1].findingUUID(t), uuid.New(), "user-2", at, nil)
	assert.ErrorIs(t, err, models.ErrShadowAlreadyOnboarded, "an agent is onboarded once, through any connection")
	on, off := true, false
	_, total, err = repo.ListFindings(ctx, org, ShadowFindingFilter{Onboarded: &on, Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, 1, total)
	_, total, err = repo.ListFindings(ctx, org, ShadowFindingFilter{Onboarded: &off, Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, 1, total)
	sum, err = repo.Summary(ctx, org)
	require.NoError(t, err)
	assert.Equal(t, 2, sum.Total)
	assert.Equal(t, 1, sum.Onboarded)

	// A third connection that finds the agent later inherits its onboarding.
	c := newShadowConnection(t, repo, org, "Gamma")
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OrgID: org, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, org), ScanStartedAt: t0.Add(2 * time.Minute), Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_shared", "Shared", t0.Add(2*time.Minute))},
	})
	require.NoError(t, err)
	rows, _, err = repo.ListFindings(ctx, org, ShadowFindingFilter{Search: "shared", Limit: 10})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.NotNil(t, rows[0].LinkedAgentID)
	assert.Equal(t, agentID, *rows[0].LinkedAgentID)
	assert.Len(t, rows[0].FoundBy, 3)
	var unlinked int64
	require.NoError(t, db.GetDB().Model(&models.ShadowFinding{}).
		Where("org_id = ? AND external_id = ? AND linked_agent_id IS NULL", org, "agent_shared").Count(&unlinked).Error)
	assert.Zero(t, unlinked, "every connection's row carries the link")

	assert.True(t, IsShadowNotFound(repo.OnboardFinding(ctx, org, uuid.New(), uuid.New(), "u", at, nil)))
}

func (s ShadowFindingSource) findingUUID(t *testing.T) uuid.UUID {
	t.Helper()
	id, err := uuid.Parse(s.FindingID)
	require.NoError(t, err)
	return id
}

func TestShadowScansOneActivePerOrgAndLeases(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	s1 := &models.ShadowScan{OrgID: org, Status: models.ShadowScanQueued}
	require.NoError(t, repo.CreateScan(ctx, s1))
	err := repo.CreateScan(ctx, &models.ShadowScan{OrgID: org, Status: models.ShadowScanQueued})
	assert.ErrorIs(t, err, models.ErrShadowScanInProgress)
	var scans int64
	require.NoError(t, db.GetDB().Model(&models.ShadowScan{}).Where("org_id = ?", org).Count(&scans).Error)
	assert.EqualValues(t, 1, scans, "the refused scan is not recorded")

	now := dbx.Now()
	var claimed []models.ShadowScan
	for i := 0; i < 50 && len(claimed) == 0; i++ {
		got, err := repo.ClaimDueScans(ctx, now, time.Minute, 100)
		require.NoError(t, err)
		releaseOtherScans(t, got, s1.ID)
		for _, s := range got {
			if s.ID == s1.ID {
				claimed = append(claimed, s)
			}
		}
	}
	require.Len(t, claimed, 1)
	assert.Equal(t, models.ShadowScanRunning, claimed[0].Status)
	assert.Equal(t, 1, claimed[0].Attempts)

	again, err := repo.ClaimDueScans(ctx, now, time.Minute, 100)
	require.NoError(t, err)
	releaseOtherScans(t, again, s1.ID)
	for _, s := range again {
		assert.NotEqual(t, s1.ID, s.ID, "a leased scan is not claimed twice")
	}
	expired, err := repo.ClaimDueScans(ctx, now.Add(2*time.Minute), time.Minute, 100)
	require.NoError(t, err)
	releaseOtherScans(t, expired, s1.ID)
	var reclaimed bool
	for _, s := range expired {
		if s.ID == s1.ID {
			reclaimed = true
			assert.Equal(t, 2, s.Attempts)
		}
	}
	assert.True(t, reclaimed, "a scan whose lease ran out is claimed again")

	finished := dbx.Now()
	s1.Status, s1.FinishedAt, s1.Attempts = models.ShadowScanSucceeded, &finished, 2
	s1.Results = []models.ShadowScanConnectionResult{{ConnectionID: "x", Outcome: "ok", Calls: []models.ShadowScanCallResult{}}}
	ok, err := repo.FinishScan(ctx, s1)
	require.NoError(t, err)
	assert.True(t, ok, "a running scan is finished")
	s2 := &models.ShadowScan{OrgID: org, Status: models.ShadowScanQueued, ConnectionIDs: []string{uuid.NewString()}}
	require.NoError(t, repo.CreateScan(ctx, s2), "a new scan can be queued once the last one finished")
	latest, err := repo.LatestScan(ctx, org)
	require.NoError(t, err)
	assert.Equal(t, s2.ID, latest.ID)
}

// A scan keeps its connections in the order they were given, whatever their
// IDs: results and progress are shown in that order.
func TestShadowScanKeepsItsConnectionOrder(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	ids := []string{uuid.NewString(), uuid.NewString(), uuid.NewString()}
	// Not in the order of their IDs.
	order := []string{ids[2], ids[0], ids[1]}
	s := &models.ShadowScan{OrgID: org, Status: models.ShadowScanSucceeded, ConnectionIDs: order}
	require.NoError(t, repo.CreateScan(ctx, s))
	got, err := repo.GetScan(ctx, org, s.ID)
	require.NoError(t, err)
	assert.Equal(t, order, got.ConnectionIDs)
	list, _, err := repo.ListScans(ctx, org, 10, 0)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, order, list[0].ConnectionIDs)
}

// A worker whose lease ran out and another worker re-claimed the scan is
// fenced off by the claim's attempts: its renew, progress, apply and finish
// change nothing, and the new holder's finish is recorded.
func TestShadowScanLeaseTakeOverFencesTheOldWorker(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	c := newShadowConnection(t, repo, org, "OpenAI")
	scan := &models.ShadowScan{OrgID: org, Status: models.ShadowScanQueued, ConnectionIDs: []string{c.ID.String()}}
	require.NoError(t, repo.CreateScan(ctx, scan))

	// claim claims the scan at now, releasing other tests' scans.
	claim := func(now time.Time) models.ShadowScan {
		t.Helper()
		for i := 0; i < 50; i++ {
			got, err := repo.ClaimDueScans(ctx, now, time.Minute, 100)
			require.NoError(t, err)
			releaseOtherScans(t, got, scan.ID)
			for j := range got {
				if got[j].ID == scan.ID {
					return got[j]
				}
			}
		}
		require.FailNow(t, "the scan was not claimed")
		return models.ShadowScan{}
	}
	now := dbx.Now()
	old := claim(now)
	require.Equal(t, 1, old.Attempts)
	// The old worker's lease runs out; another worker takes the scan over.
	newer := claim(now.Add(2 * time.Minute))
	require.Equal(t, 2, newer.Attempts)

	renewed, err := repo.RenewScanLease(ctx, scan.ID, old.Attempts, now.Add(time.Hour))
	require.NoError(t, err)
	assert.False(t, renewed, "the old worker cannot renew the lease")
	running, err := repo.ScanRunning(ctx, scan.ID, old.Attempts)
	require.NoError(t, err)
	assert.False(t, running, "the scan no longer runs under the old attempt")
	stale := []models.ShadowScanConnectionResult{{ConnectionID: c.ID.String(), Outcome: "stale", Calls: []models.ShadowScanCallResult{}}}
	ok, err := repo.UpdateScanProgress(ctx, scan.ID, old.Attempts, stale)
	require.NoError(t, err)
	assert.False(t, ok, "the old worker's progress is not written")
	t0 := dbx.Now()
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OrgID: org, ConnectionID: c.ID, ScanID: scan.ID, ScanStartedAt: t0, Complete: true, Attempt: old.Attempts,
		Findings: []ShadowFindingInput{agentInput("agent_stale", "Stale", t0)},
		Result:   &models.ShadowScanConnectionResult{ConnectionID: c.ID.String(), Outcome: "ok", Calls: []models.ShadowScanCallResult{}},
	})
	require.ErrorIs(t, err, models.ErrShadowScanNotRunning)
	_, total, err := repo.ListFindings(ctx, org, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	assert.Zero(t, total, "the old worker's agents are not written")
	finished := dbx.Now()
	oldFinish := old
	oldFinish.Status, oldFinish.FinishedAt, oldFinish.Results = models.ShadowScanFailed, &finished, stale
	ok, err = repo.FinishScan(ctx, &oldFinish)
	require.NoError(t, err)
	assert.False(t, ok, "the old worker cannot record the outcome")
	got, err := repo.GetScan(ctx, org, scan.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanRunning, got.Status)
	assert.Equal(t, 2, got.Attempts)
	assert.Empty(t, got.Results, "nothing the old worker wrote is kept")

	// The new holder renews, saves and finishes.
	renewed, err = repo.RenewScanLease(ctx, scan.ID, newer.Attempts, now.Add(time.Hour))
	require.NoError(t, err)
	assert.True(t, renewed)
	running, err = repo.ScanRunning(ctx, scan.ID, newer.Attempts)
	require.NoError(t, err)
	assert.True(t, running)
	n, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OrgID: org, ConnectionID: c.ID, ScanID: scan.ID, ScanStartedAt: t0, Complete: true, Attempt: newer.Attempts,
		Findings: []ShadowFindingInput{agentInput("agent_new", "New", t0)},
		Result:   &models.ShadowScanConnectionResult{ConnectionID: c.ID.String(), Outcome: "ok", Calls: []models.ShadowScanCallResult{}},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	got, err = repo.GetScan(ctx, org, scan.ID)
	require.NoError(t, err)
	newFinish := newer
	newFinish.Status, newFinish.FinishedAt, newFinish.Results, newFinish.FindingsCount =
		models.ShadowScanSucceeded, &finished, got.Results, 1
	ok, err = repo.FinishScan(ctx, &newFinish)
	require.NoError(t, err)
	assert.True(t, ok, "the new holder records the outcome")
	got, err = repo.GetScan(ctx, org, scan.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanSucceeded, got.Status)
	assert.Equal(t, 1, got.FindingsCount)
	require.NoError(t, repo.CreateScan(ctx, &models.ShadowScan{OrgID: org, Status: models.ShadowScanQueued}),
		"the finished scan freed the org's active scan")
}

// A pending scan waits for its scan command: the worker never claims it, it
// does not block a cloud scan, Clear scans keeps it, and a cancel fails it
// with a result per connection.
func TestShadowPendingScans(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	c := newShadowConnection(t, repo, org, "GitHub repos")
	pending := &models.ShadowScan{
		OrgID: org, Status: models.ShadowScanPending, ConnectionIDs: []string{c.ID.String()},
		Options: models.ShadowScanOptions{AIReview: true},
	}
	require.NoError(t, repo.CreateScan(ctx, pending))
	got, err := repo.GetScan(ctx, org, pending.ID)
	require.NoError(t, err)
	assert.True(t, got.Options.AIReview, "the options are stored")

	queued := &models.ShadowScan{OrgID: org, Status: models.ShadowScanQueued}
	require.NoError(t, repo.CreateScan(ctx, queued), "a pending scan does not block a cloud scan")
	later := &models.ShadowScan{OrgID: org, Status: models.ShadowScanPending}
	require.NoError(t, repo.CreateScan(ctx, later))
	latest, err := repo.LatestScan(ctx, org)
	require.NoError(t, err)
	assert.Equal(t, queued.ID, latest.ID, "a newer pending scan does not hide the cloud scan in progress")
	claimed, err := repo.ClaimDueScans(ctx, dbx.Now(), time.Minute, 100)
	require.NoError(t, err)
	releaseOtherScans(t, claimed, uuid.Nil)
	for _, s := range claimed {
		assert.NotEqual(t, pending.ID, s.ID, "the worker never claims a pending scan")
	}
	setScan(t, queued.ID, map[string]any{"status": models.ShadowScanSucceeded})

	n, err := repo.DeleteFinishedScans(ctx, org)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n, "only the finished scan is cleared")
	_, err = repo.GetScan(ctx, org, pending.ID)
	require.NoError(t, err, "Clear scans keeps a pending scan")

	now := dbx.Now()
	cancelled, err := repo.CancelPendingScan(ctx, uuid.NewString(), pending.ID, now)
	require.NoError(t, err)
	assert.False(t, cancelled, "another org cannot cancel the scan")
	got, err = repo.GetScan(ctx, org, pending.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanPending, got.Status)

	cancelled, err = repo.CancelPendingScan(ctx, org, pending.ID, now)
	require.NoError(t, err)
	assert.True(t, cancelled)
	cancelled, err = repo.CancelPendingScan(ctx, org, pending.ID, now)
	require.NoError(t, err)
	assert.False(t, cancelled, "a scan that is no longer pending is not cancelled again")
	got, err = repo.GetScan(ctx, org, pending.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanFailed, got.Status)
	require.NotNil(t, got.EndReason)
	assert.Equal(t, models.ShadowScanEndCancelled, *got.EndReason)
	require.NotNil(t, got.FinishedAt)
	require.Len(t, got.Results, 1)
	assert.Equal(t, c.ID.String(), got.Results[0].ConnectionID)
	assert.Equal(t, "GitHub repos", got.Results[0].ConnectionName)
	assert.Equal(t, models.ShadowScanFailed, got.Results[0].Outcome)
	assert.Equal(t, models.ShadowScanCancelledMessage, got.Results[0].Message)
	assert.Empty(t, got.Results[0].Calls)
	stillQueued, err := repo.CancelPendingScan(ctx, org, queued.ID, now)
	require.NoError(t, err)
	assert.False(t, stillQueued, "only a pending scan is cancelled")
}

// A queued or running cloud scan can be cancelled: it fails at once, so a new
// scan can start, and the worker's progress and finish no longer change it.
func TestShadowCancelActiveScans(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	a := newShadowConnection(t, repo, org, "OpenAI a")
	b := newShadowConnection(t, repo, org, "OpenAI b")
	now := dbx.Now()

	queued := &models.ShadowScan{OrgID: org, Status: models.ShadowScanQueued, ConnectionIDs: []string{a.ID.String(), b.ID.String()}}
	require.NoError(t, repo.CreateScan(ctx, queued))
	cancelled, err := repo.CancelActiveScan(ctx, uuid.NewString(), queued.ID, now)
	require.NoError(t, err)
	assert.False(t, cancelled, "another org cannot cancel the scan")
	cancelled, err = repo.CancelActiveScan(ctx, org, queued.ID, now)
	require.NoError(t, err)
	assert.True(t, cancelled)
	got, err := repo.GetScan(ctx, org, queued.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanFailed, got.Status)
	require.NotNil(t, got.FinishedAt)
	require.Len(t, got.Results, 2)
	for i, c := range []*models.ShadowConnection{a, b} {
		assert.Equal(t, c.ID.String(), got.Results[i].ConnectionID)
		assert.Equal(t, c.Name, got.Results[i].ConnectionName)
		assert.Equal(t, models.ShadowScanFailed, got.Results[i].Outcome)
		assert.Equal(t, models.ShadowConnectionCancelledMessage, got.Results[i].Message)
	}
	cancelled, err = repo.CancelActiveScan(ctx, org, queued.ID, now)
	require.NoError(t, err)
	assert.False(t, cancelled, "a finished scan is not cancelled again")

	running := &models.ShadowScan{OrgID: org, Status: models.ShadowScanRunning, ConnectionIDs: []string{a.ID.String(), b.ID.String()}}
	require.NoError(t, repo.CreateScan(ctx, running), "the cancelled scan no longer blocks a new one")
	pendingCancelled, err := repo.CancelPendingScan(ctx, org, running.ID, now)
	require.NoError(t, err)
	assert.False(t, pendingCancelled, "a running scan is not a pending one")
	started := now.Add(-time.Minute)
	finishedAt := now.Add(-time.Second)
	progress := []models.ShadowScanConnectionResult{
		{
			ConnectionID: a.ID.String(), ConnectionName: a.Name, Provider: a.Provider, Outcome: "ok", FindingsCount: 2,
			Calls: []models.ShadowScanCallResult{{Call: "GET /v1/agents", Outcome: "ok", Items: 2}}, StartedAt: &started, FinishedAt: &finishedAt,
		},
		{
			ConnectionID: b.ID.String(), ConnectionName: b.Name, Provider: b.Provider, Outcome: models.ShadowConnectionRunning,
			Calls: []models.ShadowScanCallResult{{Call: "GET /v1/agents", Outcome: "ok", Items: 1}}, StartedAt: &started,
		},
	}
	ok, err := repo.UpdateScanProgress(ctx, running.ID, 0, progress)
	require.NoError(t, err)
	assert.True(t, ok)
	ok, err = repo.ScanRunning(ctx, running.ID, 0)
	require.NoError(t, err)
	assert.True(t, ok)

	cancelled, err = repo.CancelActiveScan(ctx, org, running.ID, now)
	require.NoError(t, err)
	assert.True(t, cancelled)
	got, err = repo.GetScan(ctx, org, running.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanFailed, got.Status)
	require.Len(t, got.Results, 2)
	assert.Equal(t, "ok", got.Results[0].Outcome, "a finished connection keeps its result")
	assert.Equal(t, 2, got.Results[0].FindingsCount)
	assert.Equal(t, models.ShadowScanFailed, got.Results[1].Outcome)
	assert.Equal(t, models.ShadowConnectionCancelledMessage, got.Results[1].Message)
	assert.Len(t, got.Results[1].Calls, 1, "the calls made so far are kept")
	require.NotNil(t, got.Results[1].StartedAt)
	assert.Nil(t, got.Results[1].FinishedAt)
	assert.Equal(t, 2, got.FindingsCount, "the agents of the connection that finished are counted")

	ok, err = repo.ScanRunning(ctx, running.ID, 0)
	require.NoError(t, err)
	assert.False(t, ok)
	ok, err = repo.UpdateScanProgress(ctx, running.ID, 0, []models.ShadowScanConnectionResult{})
	require.NoError(t, err)
	assert.False(t, ok, "progress no longer changes a cancelled scan")
	ok, err = repo.FinishScan(ctx, &models.ShadowScan{
		ID: running.ID, OrgID: org, Status: models.ShadowScanSucceeded,
		Results: []models.ShadowScanConnectionResult{}, FinishedAt: &now,
	})
	require.NoError(t, err)
	assert.False(t, ok, "the worker does not overwrite a cancelled scan")
	got, err = repo.GetScan(ctx, org, running.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanFailed, got.Status)
	assert.Len(t, got.Results, 2)

	// A connection's agents and final result are saved together.
	done := &models.ShadowScan{OrgID: org, Status: models.ShadowScanRunning, ConnectionIDs: []string{a.ID.String(), b.ID.String()}}
	require.NoError(t, repo.CreateScan(ctx, done))
	n, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OrgID: org, ConnectionID: a.ID, ScanID: done.ID, ScanStartedAt: now,
		Findings:    []ShadowFindingInput{agentInput("agent_a", "A", now)},
		Result:      &models.ShadowScanConnectionResult{ConnectionID: a.ID.String(), Outcome: "ok", Calls: []models.ShadowScanCallResult{}},
		ResultIndex: 0,
	})
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	got, err = repo.GetScan(ctx, org, done.ID)
	require.NoError(t, err)
	require.Len(t, got.Results, 2)
	assert.Equal(t, "ok", got.Results[0].Outcome)
	assert.Equal(t, 1, got.Results[0].FindingsCount)
	assert.Equal(t, models.ShadowConnectionQueued, got.Results[1].Outcome, "a connection with no result yet is queued")
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OrgID: org, ConnectionID: b.ID, ScanID: done.ID, ScanStartedAt: now,
		Result:      &models.ShadowScanConnectionResult{ConnectionID: b.ID.String(), Outcome: "ok", Calls: []models.ShadowScanCallResult{}},
		ResultIndex: 1,
	})
	require.NoError(t, err)
	cancelled, err = repo.CancelActiveScan(ctx, org, done.ID, now)
	require.NoError(t, err)
	assert.False(t, cancelled, "a scan whose connections all finished is left to its worker")
	got, err = repo.GetScan(ctx, org, done.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanRunning, got.Status)
	ok, err = repo.FinishScan(ctx, &models.ShadowScan{
		ID: done.ID, OrgID: org, Status: models.ShadowScanSucceeded, Results: got.Results, FindingsCount: 1, FinishedAt: &now,
	})
	require.NoError(t, err)
	require.True(t, ok)

	// A result saved after the cancel committed writes nothing.
	late := &models.ShadowScan{OrgID: org, Status: models.ShadowScanRunning, ConnectionIDs: []string{b.ID.String()}}
	require.NoError(t, repo.CreateScan(ctx, late))
	cancelled, err = repo.CancelActiveScan(ctx, org, late.ID, now)
	require.NoError(t, err)
	require.True(t, cancelled)
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OrgID: org, ConnectionID: b.ID, ScanID: late.ID, ScanStartedAt: now, Complete: true,
		Findings:    []ShadowFindingInput{agentInput("agent_b", "B", now)},
		Result:      &models.ShadowScanConnectionResult{ConnectionID: b.ID.String(), Outcome: "ok", Calls: []models.ShadowScanCallResult{}},
		ResultIndex: 0,
	})
	require.ErrorIs(t, err, models.ErrShadowScanNotRunning)
	_, total, err := repo.ListFindings(ctx, org, ShadowFindingFilter{ScanID: &late.ID, Limit: 10})
	require.NoError(t, err)
	assert.Zero(t, total, "nothing is applied after the cancel")
	got, err = repo.GetScan(ctx, org, late.ID)
	require.NoError(t, err)
	require.Len(t, got.Results, 1)
	assert.Equal(t, models.ShadowConnectionCancelledMessage, got.Results[0].Message)
	assert.Zero(t, got.FindingsCount)
}

// Clearing deletes only finished scans with their per-scan agent lists;
// the agents and their evidence stay, and nothing points at a deleted scan.
func TestShadowDeleteFinishedScans(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	c := newShadowConnection(t, repo, org, "conn")
	t0 := dbx.Now()
	done := &models.ShadowScan{OrgID: org, Status: models.ShadowScanQueued, ConnectionIDs: []string{c.ID.String()}}
	require.NoError(t, repo.CreateScan(ctx, done))
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OrgID: org, ConnectionID: c.ID, ScanID: done.ID, ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_1", "Bot", t0)},
	})
	require.NoError(t, err)
	setScan(t, done.ID, map[string]any{"status": models.ShadowScanRunning})
	done.Status = models.ShadowScanSucceeded
	ok, err := repo.FinishScan(ctx, done)
	require.NoError(t, err)
	require.True(t, ok)
	running := &models.ShadowScan{OrgID: org, Status: models.ShadowScanRunning}
	require.NoError(t, repo.CreateScan(ctx, running))

	n, err := repo.DeleteFinishedScans(ctx, org)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)
	scans, scanTotal, err := repo.ListScans(ctx, org, 10, 0)
	require.NoError(t, err)
	require.Len(t, scans, 1)
	assert.EqualValues(t, 1, scanTotal)
	assert.Equal(t, running.ID, scans[0].ID, "a running scan is kept")

	rows, total, err := repo.ListFindings(ctx, org, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	require.Equal(t, 1, total, "the agent stays")
	assert.Nil(t, rows[0].LastScanID, "nothing points at a deleted scan")
	signals, err := repo.ListSignals(ctx, org, rows[0].ID)
	require.NoError(t, err)
	require.Len(t, signals, 1)
	assert.Nil(t, signals[0].ScanID)
	_, total, err = repo.ListFindings(ctx, org, ShadowFindingFilter{ScanID: &done.ID, Limit: 10})
	require.NoError(t, err)
	assert.Zero(t, total, "the per-scan list went with the scan")
	var links int64
	require.NoError(t, db.GetDB().Model(&models.ShadowScanConnection{}).Where("scan_id = ?", done.ID).Count(&links).Error)
	assert.Zero(t, links, "the scan's connections list went with it")

	other, err := repo.DeleteFinishedScans(ctx, uuid.NewString())
	require.NoError(t, err)
	assert.Zero(t, other)
}

// Deleting one scan removes it with its per-scan agent list like clearing
// does; the agents and their evidence stay. A scan that is not finished is
// refused, and another org's scan is not found.
func TestShadowDeleteScan(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	c := newShadowConnection(t, repo, org, "conn")
	t0 := dbx.Now()
	done := newShadowScan(t, repo, org)
	kept := newShadowScan(t, repo, org)
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OrgID: org, ConnectionID: c.ID, ScanID: done, ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_1", "Bot", t0)},
	})
	require.NoError(t, err)
	running := &models.ShadowScan{OrgID: org, Status: models.ShadowScanRunning}
	require.NoError(t, repo.CreateScan(ctx, running))
	pending := &models.ShadowScan{OrgID: org, Status: models.ShadowScanPending}
	require.NoError(t, repo.CreateScan(ctx, pending))

	require.ErrorIs(t, repo.DeleteScan(ctx, uuid.NewString(), done), gorm.ErrRecordNotFound,
		"another org's scan is not found")
	require.NoError(t, repo.DeleteScan(ctx, org, done))
	require.ErrorIs(t, repo.DeleteScan(ctx, org, done), gorm.ErrRecordNotFound, "a deleted scan is gone")
	require.ErrorIs(t, repo.DeleteScan(ctx, org, running.ID), models.ErrShadowScanActive)
	require.ErrorIs(t, repo.DeleteScan(ctx, org, pending.ID), models.ErrShadowScanActive)

	scans, scanTotal, err := repo.ListScans(ctx, org, 10, 0)
	require.NoError(t, err)
	assert.EqualValues(t, 3, scanTotal)
	ids := make([]uuid.UUID, 0, len(scans))
	for _, sc := range scans {
		ids = append(ids, sc.ID)
	}
	assert.ElementsMatch(t, []uuid.UUID{kept, running.ID, pending.ID}, ids, "only the deleted scan went")

	rows, total, err := repo.ListFindings(ctx, org, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	require.Equal(t, 1, total, "the agent stays")
	assert.Nil(t, rows[0].LastScanID, "nothing points at the deleted scan")
	signals, err := repo.ListSignals(ctx, org, rows[0].ID)
	require.NoError(t, err)
	require.Len(t, signals, 1)
	assert.Nil(t, signals[0].ScanID)
	_, total, err = repo.ListFindings(ctx, org, ShadowFindingFilter{ScanID: &done, Limit: 10})
	require.NoError(t, err)
	assert.Zero(t, total, "the per-scan list went with the scan")
}

// The scan list pages newest first with no overlap, even when scans share a
// creation time, and counts all the org's scans.
func TestShadowListScansPages(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	for range 5 {
		newShadowScan(t, repo, org)
	}
	// Two scans with the same creation time are ordered by id.
	var firstTwo []uuid.UUID
	require.NoError(t, db.GetDB().Model(&models.ShadowScan{}).Where("org_id = ?", org).
		Order("created_at, id").Limit(2).Pluck("id", &firstTwo).Error)
	same := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, id := range firstTwo {
		setScan(t, id, map[string]any{"created_at": same})
	}

	all, total, err := repo.ListScans(ctx, org, 10, 0)
	require.NoError(t, err)
	assert.EqualValues(t, 5, total)
	require.Len(t, all, 5)
	for i := 1; i < len(all); i++ {
		assert.False(t, all[i].CreatedAt.After(all[i-1].CreatedAt), "newest first")
	}

	seen := map[uuid.UUID]bool{}
	for offset := 0; offset < 5; offset += 2 {
		page, total, err := repo.ListScans(ctx, org, 2, offset)
		require.NoError(t, err)
		assert.EqualValues(t, 5, total, "the total counts every scan")
		for i, sc := range page {
			assert.Equal(t, all[offset+i].ID, sc.ID)
			assert.False(t, seen[sc.ID], "pages do not overlap")
			seen[sc.ID] = true
		}
	}
	assert.Len(t, seen, 5)

	page, total, err := repo.ListScans(ctx, org, 2, 10)
	require.NoError(t, err)
	assert.Empty(t, page)
	assert.EqualValues(t, 5, total)

	_, total, err = repo.ListScans(ctx, uuid.NewString(), 2, 0)
	require.NoError(t, err)
	assert.Zero(t, total)
}

func TestShadowSearchAndConnectionCascade(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	c := newShadowConnection(t, repo, org, "conn")
	t0 := dbx.Now()
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OrgID: org, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, org), ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_k", "50%_off agent", t0)},
	})
	require.NoError(t, err)

	// Search treats % and _ literally, and also matches the platform ID and scope.
	for q, want := range map[string]int{"50%_off": 1, "%_": 1, "OFF AGENT": 1, "agent_k": 1, "proj_1": 1, "5_%": 0, "k%t": 0} {
		got, _, err := repo.ListFindings(ctx, org, ShadowFindingFilter{Search: q, Limit: 10})
		require.NoError(t, err)
		assert.Len(t, got, want, q)
	}

	deleted, err := repo.DeleteConnection(ctx, org, c.ID, nil)
	require.NoError(t, err)
	assert.True(t, deleted)
	_, total, err := repo.ListFindings(ctx, org, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	assert.Zero(t, total, "agents are deleted with their connection")
	var signals int64
	require.NoError(t, db.GetDB().Model(&models.ShadowFindingSignal{}).Where("org_id = ?", org).Count(&signals).Error)
	assert.Zero(t, signals, "and their evidence")
}

func TestShadowCorrelationReplacesItsRelations(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	c := newShadowConnection(t, repo, org, "conn")
	t0 := dbx.Now()
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OrgID: org, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, org), ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{agentInput("x", "External", t0), agentInput("y", "Other", t0)},
	})
	require.NoError(t, err)
	all, err := repo.ListOrgFindings(ctx, org)
	require.NoError(t, err)
	require.Len(t, all, 2)
	xID, yID := all[0].ID, all[1].ID
	if all[0].ExternalID != "x" {
		xID, yID = yID, xID
	}

	apply := func() {
		require.NoError(t, repo.ApplyCorrelation(ctx, org,
			map[uuid.UUID][]models.ShadowFindingRelation{xID: {{FindingID: yID.String(), Relation: "possible_duplicate"}}},
			map[uuid.UUID][]models.ShadowFindingSignal{xID: {{Code: "foundry.external_possible_duplicate", DetectedAt: t0}}}))
	}
	apply()
	apply()
	got, err := repo.GetFinding(ctx, org, xID)
	require.NoError(t, err)
	require.Len(t, got.Related, 1, "applied twice, kept once")
	assert.Equal(t, "possible_duplicate", got.Related[0].Relation)
	assert.Equal(t, ShadowCorrelationSource, got.Related[0].Source)
	signals, err := repo.ListSignals(ctx, org, xID)
	require.NoError(t, err)
	assert.Len(t, signals, 2)

	require.NoError(t, repo.ApplyCorrelation(ctx, org, nil, nil))
	got, err = repo.GetFinding(ctx, org, xID)
	require.NoError(t, err)
	assert.Empty(t, got.Related)
	signals, err = repo.ListSignals(ctx, org, xID)
	require.NoError(t, err)
	assert.Len(t, signals, 1, "only the listing's own evidence stays")
}

// Deleting an agent removes it on every connection that found it, with its
// evidence and per-scan links; deleting all keeps connections and scans.
func TestShadowDeleteAgents(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	other := newOrg(t)
	a := newShadowConnection(t, repo, org, "Alpha")
	b := newShadowConnection(t, repo, org, "Beta")
	o := newShadowConnection(t, repo, other, "Other org")
	t0 := dbx.Now()
	scanA := newShadowScan(t, repo, org)
	apply := func(orgID string, c *models.ShadowConnection, scanID uuid.UUID, ids ...string) {
		t.Helper()
		in := ShadowConnectionApply{OrgID: orgID, ConnectionID: c.ID, ScanID: scanID, ScanStartedAt: t0, Complete: true}
		for _, id := range ids {
			in.Findings = append(in.Findings, agentInput(id, "Agent "+id, t0))
		}
		_, err := repo.ApplyConnectionResult(ctx, in)
		require.NoError(t, err)
	}
	apply(org, a, scanA, "shared", "only_a")
	apply(org, b, newShadowScan(t, repo, org), "shared")
	apply(other, o, newShadowScan(t, repo, other), "shared")

	rows, total, err := repo.ListFindings(ctx, org, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	require.Equal(t, 2, total)
	var shared ShadowFindingRow
	for _, r := range rows {
		if r.ExternalID == "shared" {
			shared = r
		}
	}
	require.Len(t, shared.FoundBy, 2)

	// Another org cannot delete it, and an unknown ID deletes nothing.
	found, err := repo.DeleteFinding(ctx, other, shared.ID)
	require.NoError(t, err)
	assert.False(t, found)
	found, err = repo.DeleteFinding(ctx, org, uuid.New())
	require.NoError(t, err)
	assert.False(t, found)

	// One delete removes both connections' rows of the agent.
	found, err = repo.DeleteFinding(ctx, org, shared.ID)
	require.NoError(t, err)
	assert.True(t, found)
	var left int64
	require.NoError(t, db.GetDB().Model(&models.ShadowFinding{}).
		Where("org_id = ? AND external_id = ?", org, "shared").Count(&left).Error)
	assert.Zero(t, left, "every row of the agent is deleted")
	for _, src := range shared.FoundBy {
		require.NoError(t, db.GetDB().Model(&models.ShadowFindingSignal{}).
			Where("finding_id = ?", src.findingUUID(t)).Count(&left).Error)
		assert.Zero(t, left)
	}
	_, total, err = repo.ListFindings(ctx, org, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, 1, total)
	_, total, err = repo.ListFindings(ctx, other, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, 1, total, "the other org's agent is kept")

	// Delete all: the org's agents go, its connections and scans stay.
	n, err := repo.DeleteFindings(ctx, org)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)
	_, total, err = repo.ListFindings(ctx, org, ShadowFindingFilter{ScanID: &scanA, Limit: 10})
	require.NoError(t, err)
	assert.Zero(t, total)
	conns, err := repo.ListConnections(ctx, org)
	require.NoError(t, err)
	assert.Len(t, conns, 2)
	_, err = repo.GetScan(ctx, org, scanA)
	require.NoError(t, err, "scans are kept")
	n, err = repo.DeleteFindings(ctx, org)
	require.NoError(t, err)
	assert.Zero(t, n)
	_, total, err = repo.ListFindings(ctx, other, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, 1, total, "the other org's agent is still kept")
}

// Connection names are unique in an org whatever their case; another org may
// use the same name. A rename to a taken name is refused too.
func TestShadowConnectionNamesAreUniqueIgnoringCase(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	newShadowConnection(t, repo, org, "Prod OpenAI")
	dup := &models.ShadowConnection{OrgID: org, Name: "prod openai", Provider: models.ShadowProviderOpenAI}
	assert.ErrorIs(t, repo.CreateConnection(ctx, dup, nil), models.ErrShadowConnectionNameTaken)
	newShadowConnection(t, repo, newOrg(t), "Prod OpenAI")

	second := newShadowConnection(t, repo, org, "Staging")
	second.Name = "PROD OPENAI"
	assert.ErrorIs(t, repo.UpdateConnection(ctx, second, nil), models.ErrShadowConnectionNameTaken)
	second.Name = "Staging EU"
	second.Config.Endpoints = map[string]string{"api": "https://eu.api.openai.com/v1"}
	require.NoError(t, repo.UpdateConnection(ctx, second, nil))
	got, err := repo.GetConnection(ctx, org, second.ID)
	require.NoError(t, err)
	assert.Equal(t, "Staging EU", got.Name)
	assert.Equal(t, "staging eu", got.NameKey)
	assert.Equal(t, "https://eu.api.openai.com/v1", got.Config.Endpoints["api"])

	conns, err := repo.ListConnections(ctx, org)
	require.NoError(t, err)
	require.Len(t, conns, 2)
	assert.Equal(t, "Prod OpenAI", conns[0].Name, "ordered by name ignoring case")

	gone := &models.ShadowConnection{ID: uuid.New(), OrgID: org, Name: "gone"}
	assert.True(t, IsShadowNotFound(repo.UpdateConnection(ctx, gone, nil)))
}

// The step a connection write runs (storing or deleting its secret) is part
// of its transaction: when the step fails, the row is not changed either.
func TestShadowConnectionStepRollsBackTheRow(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	failed := errors.New("the secret store failed")
	fail := func(*gorm.DB) error { return failed }

	c := &models.ShadowConnection{OrgID: org, Name: "conn", Provider: models.ShadowProviderOpenAI}
	require.ErrorIs(t, repo.CreateConnection(ctx, c, fail), failed)
	conns, err := repo.ListConnections(ctx, org)
	require.NoError(t, err)
	assert.Empty(t, conns, "no row without its secret")

	c = newShadowConnection(t, repo, org, "conn")
	c.Name = "renamed"
	require.ErrorIs(t, repo.UpdateConnection(ctx, c, fail), failed)
	got, err := repo.GetConnection(ctx, org, c.ID)
	require.NoError(t, err)
	assert.Equal(t, "conn", got.Name, "the rename rolled back with the secret")

	_, err = repo.DeleteConnection(ctx, org, c.ID, fail)
	require.ErrorIs(t, err, failed)
	_, err = repo.GetConnection(ctx, org, c.ID)
	require.NoError(t, err, "the delete rolled back with the secret")

	var ran bool
	deleted, err := repo.DeleteConnection(ctx, org, c.ID, func(*gorm.DB) error { ran = true; return nil })
	require.NoError(t, err)
	assert.True(t, deleted)
	assert.True(t, ran)
}

// newSourceConnection records a GitHub connection, which stores no secret.
func newSourceConnection(t *testing.T, repo ShadowAgentRepository, org, name string) *models.ShadowConnection {
	t.Helper()
	c := &models.ShadowConnection{
		OrgID: org, Name: name, Provider: models.ShadowProviderGitHub,
		Config:      models.ShadowConnectionConfig{Endpoints: map[string]string{"api": "https://api.github.com"}},
		SecretHints: map[string]string{},
	}
	require.NoError(t, repo.CreateConnection(context.Background(), c, nil))
	return c
}

// newPendingScan records a pending source code scan of one connection.
func newPendingScan(t *testing.T, repo ShadowAgentRepository, org string, connID uuid.UUID) *models.ShadowScan {
	t.Helper()
	s := &models.ShadowScan{OrgID: org, Status: models.ShadowScanPending, ConnectionIDs: []string{connID.String()}}
	require.NoError(t, repo.CreatePendingScan(context.Background(), s))
	return s
}

// scanPublish is what a scan command publishes for a pending scan: findings,
// the repositories it scanned and those it failed on.
func scanPublish(s *models.ShadowScan, c *models.ShadowConnection, findings []ShadowFindingInput,
	scanned []string, failed []string,
) ShadowScanPublish {
	result := models.ShadowScanConnectionResult{
		ConnectionID: c.ID.String(), ConnectionName: c.Name, Provider: c.Provider, Outcome: "ok",
		Calls: []models.ShadowScanCallResult{}, ScannedRepositories: scanned,
	}
	status := models.ShadowScanSucceeded
	for _, f := range failed {
		result.FailedRepositories = append(result.FailedRepositories, models.ShadowScanFailedRepository{Name: f, Message: "clone failed"})
		result.Outcome, status = "partial", models.ShadowScanPartial
	}
	return ShadowScanPublish{
		Apply: ShadowConnectionApply{
			OrgID: s.OrgID, ConnectionID: c.ID, ScanID: s.ID, ScanStartedAt: s.CreatedAt, Complete: true,
			Findings: findings, UnfinishedScopes: failed,
		},
		Status: status, Result: result, FinishedAt: dbx.Now(),
	}
}

// A publish finishes its pending scan with the results and saves the agents
// in one transaction, marking gone only agents of repositories it finished;
// the scan then takes no second publish.
func TestShadowPublishScanResultsFinishesThePendingScan(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	c := newSourceConnection(t, repo, org, "repos")
	t0 := dbx.Now().Add(-time.Hour)
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OrgID: org, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, org), ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{
			codeAgentInput("a:kept", "a", t0), codeAgentInput("a:gone", "a", t0), codeAgentInput("b:agent", "b", t0),
		},
	})
	require.NoError(t, err)

	pending := newPendingScan(t, repo, org, c.ID)
	now := dbx.Now()
	in := scanPublish(pending, c, []ShadowFindingInput{codeAgentInput("a:kept", "a", now)}, []string{"a"}, []string{"b"})
	bodySum := sha256.Sum256([]byte("publish body"))
	in.BodySHA256 = bodySum[:]
	n, err := repo.PublishScanResults(ctx, in)
	require.NoError(t, err)
	assert.Equal(t, 1, n)

	got, err := repo.GetScan(ctx, org, pending.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanPartial, got.Status)
	assert.Equal(t, bodySum[:], got.PublishBodySHA256, "the publish's body hash is stored with the scan")
	assert.Equal(t, 1, got.FindingsCount)
	require.NotNil(t, got.StartedAt)
	assert.True(t, got.StartedAt.Equal(got.CreatedAt), "a pending scan started when it was created")
	require.NotNil(t, got.FinishedAt)
	require.Len(t, got.Results, 1)
	assert.Equal(t, 1, got.Results[0].FindingsCount)
	assert.Equal(t, []string{"a"}, got.Results[0].ScannedRepositories)
	assert.Equal(t, []models.ShadowScanFailedRepository{{Name: "b", Message: "clone failed"}}, got.Results[0].FailedRepositories)

	rows, _, err := repo.ListFindings(ctx, org, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	present := map[string]bool{}
	for _, r := range rows {
		present[r.ExternalID] = true
	}
	assert.Equal(t, map[string]bool{"a:kept": true, "b:agent": true}, present,
		"the scanned repository's missing agent is gone, the failed repository's agent stays")
	rows, _, err = repo.ListFindings(ctx, org, ShadowFindingFilter{ScanID: &pending.ID, Limit: 10})
	require.NoError(t, err)
	assert.Len(t, rows, 1, "the scan lists the agent it published")

	_, err = repo.PublishScanResults(ctx, in)
	require.ErrorIs(t, err, models.ErrShadowScanNotPending)
	assert.Contains(t, err.Error(), "already published")

	missing := in
	missing.Apply.ScanID = uuid.New()
	_, err = repo.PublishScanResults(ctx, missing)
	assert.True(t, IsShadowNotFound(err), "an unknown scan")
	otherOrg := in
	otherOrg.Apply.OrgID = uuid.NewString()
	_, err = repo.PublishScanResults(ctx, otherOrg)
	assert.True(t, IsShadowNotFound(err), "another org's scan")
}

// A cancelled or superseded scan, or one an earlier version expired, takes
// no publish, and does not stop an older pending scan of the same connection
// from publishing.
func TestShadowPublishScanResultsRefusesACancelledOrExpiredScan(t *testing.T) {
	ends := map[string]string{
		models.ShadowScanCancelledMessage:  models.ShadowScanEndCancelled,
		models.ShadowScanExpiredMessage:    models.ShadowScanEndExpired,
		models.ShadowScanSupersededMessage: models.ShadowScanEndSuperseded,
	}
	for msg, reason := range ends {
		t.Run(msg, func(t *testing.T) {
			ctx := context.Background()
			repo := NewShadowAgentRepository(db.GetDB())
			org := newOrg(t)
			c := newSourceConnection(t, repo, org, "repos")
			ended := newPendingScan(t, repo, org, c.ID)
			now := dbx.Now()
			cancelled, err := repo.CancelPendingScan(ctx, org, ended.ID, now)
			require.NoError(t, err)
			require.True(t, cancelled)
			if msg != models.ShadowScanCancelledMessage {
				// As the scan worker of an earlier version, or a newer publish, left it.
				got, err := repo.GetScan(ctx, org, ended.ID)
				require.NoError(t, err)
				got.Results[0].Message = msg
				setScan(t, ended.ID, map[string]any{"results": dbx.JSON(got.Results), "end_reason": reason})
			}

			_, err = repo.PublishScanResults(ctx, scanPublish(ended, c, nil, []string{"a"}, nil))
			if msg == models.ShadowScanSupersededMessage {
				require.ErrorIs(t, err, models.ErrShadowScanSuperseded)
			} else {
				require.ErrorIs(t, err, models.ErrShadowScanNotPending)
				assert.Contains(t, err.Error(), msg)
			}
			got, err := repo.GetScan(ctx, org, ended.ID)
			require.NoError(t, err)
			assert.Equal(t, models.ShadowScanFailed, got.Status, "the result is kept")

			older := newPendingScan(t, repo, org, c.ID)
			older.CreatedAt = got.CreatedAt.Add(-time.Minute)
			setScan(t, older.ID, map[string]any{"created_at": older.CreatedAt})
			n, err := repo.PublishScanResults(ctx, scanPublish(older, c, []ShadowFindingInput{codeAgentInput("a:1", "a", now)},
				[]string{"a"}, nil))
			require.NoError(t, err, "a newer scan that ended without results published nothing")
			assert.Equal(t, 1, n)
		})
	}
}

// An older scan cannot publish after a newer scan of the same connection
// did: the newer publish fails it as superseded, and a publish of it writes
// nothing.
func TestShadowPublishScanResultsRefusesAfterANewerScan(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	c := newSourceConnection(t, repo, org, "repos")
	other := newSourceConnection(t, repo, org, "other repos")
	older := newPendingScan(t, repo, org, c.ID)
	otherScan := newPendingScan(t, repo, org, other.ID)
	newer := newPendingScan(t, repo, org, c.ID)
	// Created a microsecond apart at least, so "newer" is newer on every database.
	setScan(t, newer.ID, map[string]any{"created_at": older.CreatedAt.Add(time.Second)})
	newer.CreatedAt = older.CreatedAt.Add(time.Second)
	now := dbx.Now()

	_, err := repo.PublishScanResults(ctx, scanPublish(newer, c, []ShadowFindingInput{codeAgentInput("a:new", "a", now)},
		[]string{"a"}, nil))
	require.NoError(t, err)

	_, err = repo.PublishScanResults(ctx, scanPublish(older, c, []ShadowFindingInput{codeAgentInput("a:old", "a", now)},
		[]string{"a"}, nil))
	require.ErrorIs(t, err, models.ErrShadowScanSuperseded)
	got, err := repo.GetScan(ctx, org, older.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanFailed, got.Status)

	// The newer-scan rule refuses it too while it is still pending (a scan
	// recorded after the newer publish with an older time).
	setScan(t, older.ID, map[string]any{
		"status": models.ShadowScanPending, "results": dbx.JSON([]models.ShadowScanConnectionResult{}),
		"finished_at": nil, "end_reason": nil,
	})
	_, err = repo.PublishScanResults(ctx, scanPublish(older, c, []ShadowFindingInput{codeAgentInput("a:old", "a", now)},
		[]string{"a"}, nil))
	require.ErrorIs(t, err, models.ErrShadowScanSuperseded)
	got, err = repo.GetScan(ctx, org, older.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanPending, got.Status, "a refused publish changes nothing")
	rows, _, err := repo.ListFindings(ctx, org, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "a:new", rows[0].ExternalID, "the refused publish wrote nothing")

	_, err = repo.PublishScanResults(ctx, scanPublish(otherScan, other, nil, []string{"x"}, nil))
	require.NoError(t, err, "a newer scan of another connection does not count")
}

// A publish fails every older pending scan of its connection as superseded,
// in the same transaction: their own publish would be refused. A newer
// pending scan and other connections' scans keep waiting.
func TestShadowPublishScanResultsSupersedesOlderPendingScans(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	c := newSourceConnection(t, repo, org, "repos")
	other := newSourceConnection(t, repo, org, "other repos")
	oldest := newPendingScan(t, repo, org, c.ID)
	older := newPendingScan(t, repo, org, c.ID)
	otherScan := newPendingScan(t, repo, org, other.ID)
	publishing := newPendingScan(t, repo, org, c.ID)
	newer := newPendingScan(t, repo, org, c.ID)
	base := dbx.Now().Add(-time.Hour)
	for i, s := range []*models.ShadowScan{oldest, older, otherScan, publishing, newer} {
		s.CreatedAt = base.Add(time.Duration(i) * time.Minute)
		setScan(t, s.ID, map[string]any{"created_at": s.CreatedAt})
	}

	in := scanPublish(publishing, c, nil, []string{"a"}, nil)
	_, err := repo.PublishScanResults(ctx, in)
	require.NoError(t, err)

	for _, s := range []*models.ShadowScan{oldest, older} {
		got, err := repo.GetScan(ctx, org, s.ID)
		require.NoError(t, err)
		assert.Equal(t, models.ShadowScanFailed, got.Status)
		require.NotNil(t, got.EndReason)
		assert.Equal(t, models.ShadowScanEndSuperseded, *got.EndReason)
		require.NotNil(t, got.FinishedAt)
		assert.True(t, got.FinishedAt.Equal(in.FinishedAt), "it ended when the newer scan published")
		require.Len(t, got.Results, 1)
		assert.Equal(t, models.ShadowScanConnectionResult{
			ConnectionID: c.ID.String(), ConnectionName: "repos", Provider: models.ShadowProviderGitHub,
			Outcome: models.ShadowScanFailed, Message: models.ShadowScanSupersededMessage,
			Calls: []models.ShadowScanCallResult{},
		}, got.Results[0])

		_, err = repo.PublishScanResults(ctx, scanPublish(s, c, nil, []string{"a"}, nil))
		require.ErrorIs(t, err, models.ErrShadowScanSuperseded)
		cancelled, err := repo.CancelPendingScan(ctx, org, s.ID, dbx.Now())
		require.NoError(t, err)
		assert.False(t, cancelled, "it is no longer pending")
	}
	for _, s := range []*models.ShadowScan{otherScan, newer} {
		got, err := repo.GetScan(ctx, org, s.ID)
		require.NoError(t, err)
		assert.Equal(t, models.ShadowScanPending, got.Status)
	}
	_, err = repo.PublishScanResults(ctx, scanPublish(newer, c, nil, []string{"a"}, nil))
	require.NoError(t, err, "a superseded scan does not stop a newer one")
}

// Deleting a connection fails its pending scans, which could never get
// results; the result keeps the connection's name. Its finished scans and
// other connections' pending scans are not changed.
func TestShadowDeleteConnectionEndsItsPendingScans(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	c := newSourceConnection(t, repo, org, "repos")
	other := newSourceConnection(t, repo, org, "other repos")
	published := newPendingScan(t, repo, org, c.ID)
	_, err := repo.PublishScanResults(ctx, scanPublish(published, c, nil, []string{"a"}, nil))
	require.NoError(t, err)
	pending := newPendingScan(t, repo, org, c.ID)
	otherScan := newPendingScan(t, repo, org, other.ID)

	deleted, err := repo.DeleteConnection(ctx, org, c.ID, nil)
	require.NoError(t, err)
	require.True(t, deleted)

	got, err := repo.GetScan(ctx, org, pending.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanFailed, got.Status)
	require.NotNil(t, got.FinishedAt)
	require.Len(t, got.Results, 1)
	assert.Equal(t, models.ShadowScanConnectionResult{
		ConnectionID: c.ID.String(), ConnectionName: "repos", Provider: models.ShadowProviderGitHub,
		Outcome: models.ShadowScanFailed, Message: models.ShadowScanPlatformDeletedMessage,
		Calls: []models.ShadowScanCallResult{},
	}, got.Results[0])
	assert.Equal(t, []string{c.ID.String()}, got.ConnectionIDs, "the scan still names the deleted connection")
	got, err = repo.GetScan(ctx, org, published.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanSucceeded, got.Status, "a finished scan keeps its result")
	got, err = repo.GetScan(ctx, org, otherScan.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanPending, got.Status)

	// A publish that reaches the repository after the delete is told the
	// scan ended, not that it is unknown.
	_, err = repo.PublishScanResults(ctx, scanPublish(pending, c, nil, []string{"a"}, nil))
	require.ErrorIs(t, err, models.ErrShadowScanNotPending)
	assert.Contains(t, err.Error(), models.ShadowScanPlatformDeletedMessage)
	unknown := scanPublish(pending, c, nil, []string{"a"}, nil)
	unknown.Apply.ScanID = uuid.New()
	_, err = repo.PublishScanResults(ctx, unknown)
	assert.True(t, IsShadowNotFound(err), "an unknown scan of a deleted connection")

	deleted, err = repo.DeleteConnection(ctx, org, c.ID, nil)
	require.NoError(t, err)
	assert.False(t, deleted, "deleted already")
	deleted, err = repo.DeleteConnection(ctx, uuid.NewString(), other.ID, nil)
	require.NoError(t, err)
	assert.False(t, deleted, "another org's connection")
	got, err = repo.GetScan(ctx, org, otherScan.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanPending, got.Status)
}

// A pending scan older than the life of its token takes no publish with a
// scan token, and stays pending for a console upload.
func TestShadowPublishScanResultsRefusesAScanPastItsTokenLife(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	c := newSourceConnection(t, repo, org, "repos")
	pending := newPendingScan(t, repo, org, c.ID)
	got, err := repo.GetScan(ctx, org, pending.ID)
	require.NoError(t, err)

	in := scanPublish(got, c, nil, []string{"a"}, nil)
	in.TokenExpiredCreatedBy = got.CreatedAt
	_, err = repo.PublishScanResults(ctx, in)
	require.ErrorIs(t, err, models.ErrShadowScanTokenExpired)
	got, err = repo.GetScan(ctx, org, pending.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanPending, got.Status, "the scan keeps waiting for an upload")

	in.TokenExpiredCreatedBy = got.CreatedAt.Add(-time.Microsecond)
	_, err = repo.PublishScanResults(ctx, in)
	require.NoError(t, err, "a scan created after the cut-off can still be published")
}

// Evidence a publish saves is dated when its scan was created, so a newer
// scan of the connection removes what it no longer sees even when the older
// scan published last before it.
func TestShadowPublishedEvidenceIsDatedByItsScan(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	c := newSourceConnection(t, repo, org, "repos")
	older := newPendingScan(t, repo, org, c.ID)
	newer := newPendingScan(t, repo, org, c.ID)
	newer.CreatedAt = older.CreatedAt.Add(time.Second)
	setScan(t, newer.ID, map[string]any{"created_at": newer.CreatedAt})

	agent := codeAgentInput("a:agent", "a", older.CreatedAt)
	agent.Signals = []models.ShadowFindingSignal{
		{Code: "github.d1_agent_dependency", Source: "requirements.txt", DetectedAt: older.CreatedAt},
		{Code: "github.d2_agent_import", Source: "agent.py", DetectedAt: older.CreatedAt},
	}
	_, err := repo.PublishScanResults(ctx, scanPublish(older, c, []ShadowFindingInput{agent}, []string{"a"}, nil))
	require.NoError(t, err, "the older scan publishes first")

	again := codeAgentInput("a:agent", "a", newer.CreatedAt)
	_, err = repo.PublishScanResults(ctx, scanPublish(newer, c, []ShadowFindingInput{again}, []string{"a"}, nil))
	require.NoError(t, err)

	rows, _, err := repo.ListFindings(ctx, org, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	signals, err := repo.ListSignals(ctx, org, rows[0].ID)
	require.NoError(t, err)
	require.Len(t, signals, 1, "evidence the newer scan did not see again is removed")
	assert.Equal(t, "github.d2_agent_import", signals[0].Code)
}

// Deleting the agent a finding was onboarded as unlinks it on every
// connection, so it is unmanaged and listed again (issue #2720). The unlink
// runs in the agent delete's transaction.
func TestShadowUnlinkAgent(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org, otherOrg := newOrg(t), newOrg(t)
	a := newShadowConnection(t, repo, org, "Alpha")
	b := newShadowConnection(t, repo, org, "Beta")
	other := newShadowConnection(t, repo, otherOrg, "Other")
	t0 := dbx.Now()
	apply := func(orgID string, c *models.ShadowConnection, at time.Time, ids ...string) {
		t.Helper()
		in := ShadowConnectionApply{OrgID: orgID, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, orgID), ScanStartedAt: at, Complete: true}
		for _, id := range ids {
			in.Findings = append(in.Findings, agentInput(id, "Agent "+id, at))
		}
		_, err := repo.ApplyConnectionResult(ctx, in)
		require.NoError(t, err)
	}
	findingID := func(orgID, externalID string) uuid.UUID {
		t.Helper()
		rows, _, err := repo.ListFindings(ctx, orgID, ShadowFindingFilter{Search: externalID, Limit: 10})
		require.NoError(t, err)
		require.Len(t, rows, 1)
		return rows[0].ID
	}
	apply(org, a, t0, "agent_deleted", "agent_kept")
	apply(org, b, t0.Add(time.Minute), "agent_deleted")
	apply(otherOrg, other, t0, "agent_deleted")
	myAgent, keptAgent := uuid.New(), uuid.New()
	require.NoError(t, repo.OnboardFinding(ctx, org, findingID(org, "agent_deleted"), myAgent, "user-1", t0, nil))
	require.NoError(t, repo.OnboardFinding(ctx, org, findingID(org, "agent_kept"), keptAgent, "user-1", t0, nil))
	require.NoError(t, repo.OnboardFinding(ctx, otherOrg, findingID(otherOrg, "agent_deleted"), myAgent, "user-1", t0, nil))
	sum, err := repo.Summary(ctx, org)
	require.NoError(t, err)
	require.Equal(t, 2, sum.Onboarded)

	n, err := repo.UnlinkAgent(ctx, db.GetDB(), org, uuid.New())
	require.NoError(t, err)
	assert.Zero(t, n, "another agent's delete unlinks nothing")

	// Rolled back with the delete: the link stays.
	tx := db.GetDB().Begin()
	require.NoError(t, tx.Error)
	n, err = repo.UnlinkAgent(ctx, tx, org, myAgent)
	require.NoError(t, err)
	assert.EqualValues(t, 2, n)
	require.NoError(t, tx.Rollback().Error)
	sum, err = repo.Summary(ctx, org)
	require.NoError(t, err)
	assert.Equal(t, 2, sum.Onboarded, "a delete that rolled back keeps the link")

	n, err = repo.UnlinkAgent(ctx, db.GetDB(), org, myAgent)
	require.NoError(t, err)
	assert.Equal(t, int64(2), n, "the agent's row on each connection")
	var stale int64
	require.NoError(t, db.GetDB().Model(&models.ShadowFinding{}).
		Where("org_id = ? AND external_id = ? AND (linked_agent_id IS NOT NULL OR onboarded_at IS NOT NULL OR onboarded_by IS NOT NULL)",
			org, "agent_deleted").Count(&stale).Error)
	assert.Zero(t, stale, "every connection's row is unlinked and listed again")

	off := false
	rows, _, err := repo.ListFindings(ctx, org, ShadowFindingFilter{Onboarded: &off, Limit: 10})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "agent_deleted", rows[0].ExternalID, "back in the unmanaged list")
	kept, err := repo.GetFinding(ctx, org, findingID(org, "agent_kept"))
	require.NoError(t, err)
	require.NotNil(t, kept.LinkedAgentID)
	assert.Equal(t, keptAgent, *kept.LinkedAgentID, "another agent's link is left alone")
	otherFinding, err := repo.GetFinding(ctx, otherOrg, findingID(otherOrg, "agent_deleted"))
	require.NoError(t, err)
	require.NotNil(t, otherFinding.LinkedAgentID)
	assert.Equal(t, myAgent, *otherFinding.LinkedAgentID, "another org's link is left alone")
	sum, err = repo.Summary(ctx, org)
	require.NoError(t, err)
	assert.Equal(t, 2, sum.Total)
	assert.Equal(t, 1, sum.Onboarded)

	// A connection that finds the agent later does not bring the link back.
	c := newShadowConnection(t, repo, org, "Gamma")
	apply(org, c, t0.Add(2*time.Minute), "agent_deleted")
	require.NoError(t, db.GetDB().Model(&models.ShadowFinding{}).
		Where("org_id = ? AND external_id = ? AND linked_agent_id IS NOT NULL", org, "agent_deleted").Count(&stale).Error)
	assert.Zero(t, stale)

	n, err = repo.UnlinkAgent(ctx, db.GetDB(), org, myAgent)
	require.NoError(t, err)
	assert.Zero(t, n, "unlinking again changes nothing")
}

// uploadedScan is a finished scan of one connection made from an inventory
// file, as the service builds it.
func uploadedScan(org string, c *models.ShadowConnection, at time.Time) *models.ShadowScan {
	return &models.ShadowScan{
		ID: uuid.New(), OrgID: org, Status: models.ShadowScanSucceeded, ConnectionIDs: []string{c.ID.String()},
		Options: models.ShadowScanOptions{InventoryUpload: true},
		Results: []models.ShadowScanConnectionResult{{
			ConnectionID: c.ID.String(), ConnectionName: c.Name, Provider: c.Provider, Outcome: "ok",
			Calls: []models.ShadowScanCallResult{{Call: "Uploaded CSV file", Outcome: models.ShadowCallOK}},
		}},
		StartedAt: &at, FinishedAt: &at, CreatedAt: at,
	}
}

// An uploaded inventory is saved as a finished scan in one go, and is the
// complete inventory: the connection's agents not in it are gone.
func TestShadowSaveUploadedScan(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	c := newShadowConnection(t, repo, org, "inventory")
	t0 := dbx.Now().Add(-time.Hour)
	first := uploadedScan(org, c, t0)
	n, err := repo.SaveUploadedScan(ctx, first, ShadowConnectionApply{
		OrgID: org, ConnectionID: c.ID, ScanID: first.ID, ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{agentInput("kept", "Kept", t0), agentInput("gone", "Gone", t0)},
	})
	require.NoError(t, err)
	assert.Equal(t, 2, n)

	now := dbx.Now()
	second := uploadedScan(org, c, now)
	n, err = repo.SaveUploadedScan(ctx, second, ShadowConnectionApply{
		OrgID: org, ConnectionID: c.ID, ScanID: second.ID, ScanStartedAt: now, Complete: true,
		Findings: []ShadowFindingInput{agentInput("kept", "Kept", now)},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.Equal(t, 1, second.FindingsCount)

	got, err := repo.GetScan(ctx, org, second.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanSucceeded, got.Status)
	assert.Equal(t, 1, got.FindingsCount)
	require.Len(t, got.Results, 1)
	assert.Equal(t, 1, got.Results[0].FindingsCount)
	assert.Equal(t, "Uploaded CSV file", got.Results[0].Calls[0].Call)
	require.NotNil(t, got.FinishedAt)
	assert.True(t, got.Options.InventoryUpload)
	assert.True(t, got.InventoryUpload, "the column a query filters on is set too")
	conn, err := repo.GetConnection(ctx, org, c.ID)
	require.NoError(t, err)
	require.NotNil(t, conn.LastUploadAt, "the connection records its last upload")
	assert.True(t, second.FinishedAt.Equal(*conn.LastUploadAt))

	// An upload is never the latest scan: it would hide a cloud scan that is
	// queued or running.
	_, err = repo.LatestScan(ctx, org)
	assert.True(t, IsShadowNotFound(err), "uploads only")
	running := &models.ShadowScan{
		OrgID: org, Status: models.ShadowScanRunning, ConnectionIDs: []string{uuid.NewString()},
		CreatedAt: now.Add(-time.Second), UpdatedAt: now.Add(-time.Second),
	}
	require.NoError(t, insertScan(db.GetDB(), running), "created before the upload")
	latest, err := repo.LatestScan(ctx, org)
	require.NoError(t, err)
	assert.Equal(t, running.ID, latest.ID, "the running scan, though the upload is newer")

	rows, _, err := repo.ListFindings(ctx, org, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	require.Len(t, rows, 1, "the agent not in the newest file is gone")
	assert.Equal(t, "kept", rows[0].ExternalID)
	rows, _, err = repo.ListFindings(ctx, org, ShadowFindingFilter{ScanID: &second.ID, Limit: 10})
	require.NoError(t, err)
	assert.Len(t, rows, 1, "the scan lists its agents")

	// An upload that started before the newest one finished is refused.
	stale := uploadedScan(org, c, now.Add(-time.Minute))
	_, err = repo.SaveUploadedScan(ctx, stale, ShadowConnectionApply{
		OrgID: org, ConnectionID: c.ID, ScanID: stale.ID, ScanStartedAt: now.Add(-time.Minute), Complete: true,
	})
	require.ErrorIs(t, err, models.ErrShadowScanSuperseded)
	_, err = repo.GetScan(ctx, org, stale.ID)
	assert.True(t, IsShadowNotFound(err), "nothing of a refused upload is kept")
	conn, err = repo.GetConnection(ctx, org, c.ID)
	require.NoError(t, err)
	assert.True(t, second.FinishedAt.Equal(*conn.LastUploadAt), "a refused upload leaves the time")

	// A newer scan of the connection that was cancelled or expired saved
	// nothing, so it does not refuse an older upload.
	cancelledAt := now.Add(time.Minute)
	for msg, reason := range map[string]string{
		models.ShadowScanCancelledMessage: models.ShadowScanEndCancelled,
		models.ShadowScanExpiredMessage:   models.ShadowScanEndExpired,
	} {
		require.NoError(t, insertScan(db.GetDB(), &models.ShadowScan{
			OrgID: org, Status: models.ShadowScanFailed, ConnectionIDs: []string{c.ID.String()},
			Results: []models.ShadowScanConnectionResult{{
				ConnectionID: c.ID.String(), Outcome: models.ShadowScanFailed, Message: msg,
				Calls: []models.ShadowScanCallResult{},
			}},
			EndReason:  ptr(reason),
			FinishedAt: &cancelledAt, CreatedAt: cancelledAt, UpdatedAt: cancelledAt,
		}))
	}
	older := uploadedScan(org, c, now.Add(30*time.Second))
	_, err = repo.SaveUploadedScan(ctx, older, ShadowConnectionApply{
		OrgID: org, ConnectionID: c.ID, ScanID: older.ID, ScanStartedAt: now.Add(30 * time.Second), Complete: true,
		Findings: []ShadowFindingInput{agentInput("kept", "Kept", now.Add(30*time.Second))},
	})
	require.NoError(t, err)

	otherOrg := uploadedScan(uuid.NewString(), c, dbx.Now())
	_, err = repo.SaveUploadedScan(ctx, otherOrg, ShadowConnectionApply{
		OrgID: otherOrg.OrgID, ConnectionID: c.ID, ScanID: otherOrg.ID, ScanStartedAt: dbx.Now(), Complete: true,
	})
	assert.True(t, IsShadowNotFound(err), "another org's connection")
}

// Two uploads saved in the same microsecond: the second still marks as gone
// the agent it does not list, and keeps the evidence of the one it does.
func TestShadowSaveUploadedScanSameMicrosecond(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	c := newShadowConnection(t, repo, org, "inventory")
	at := dbx.Now()
	first := uploadedScan(org, c, at)
	_, err := repo.SaveUploadedScan(ctx, first, ShadowConnectionApply{
		OrgID: org, ConnectionID: c.ID, ScanID: first.ID, ScanStartedAt: at, Complete: true,
		Findings: []ShadowFindingInput{agentInput("kept", "Kept", at), agentInput("gone", "Gone", at)},
	})
	require.NoError(t, err)

	second := uploadedScan(org, c, at)
	_, err = repo.SaveUploadedScan(ctx, second, ShadowConnectionApply{
		OrgID: org, ConnectionID: c.ID, ScanID: second.ID, ScanStartedAt: at, Complete: true,
		Findings: []ShadowFindingInput{agentInput("kept", "Kept", at)},
	})
	require.NoError(t, err)
	assert.True(t, second.CreatedAt.After(at), "moved after the first upload")

	rows, _, err := repo.ListFindings(ctx, org, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	require.Len(t, rows, 1, "the agent not in the second file is gone")
	assert.Equal(t, "kept", rows[0].ExternalID)
	var signals int64
	require.NoError(t, db.GetDB().Model(&models.ShadowFindingSignal{}).
		Where("org_id = ? AND finding_id = ?", org, rows[0].ID).Count(&signals).Error)
	assert.Equal(t, int64(1), signals, "the kept agent keeps its evidence")
}

// A pending scan is created only while its connection exists. One created
// while a delete of the connection holds it waits for the delete, and then
// finds no connection, so no pending scan is left for a deleted platform.
func TestShadowCreatePendingScan(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	c := newSourceConnection(t, repo, org, "repos")

	s := newPendingScan(t, repo, org, c.ID)
	got, err := repo.GetScan(ctx, org, s.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanPending, got.Status)
	assert.False(t, got.CreatedAt.IsZero())
	assert.Empty(t, got.ScanTokenSHA256, "a scan created without a token has no token hash")

	hash := sha256.Sum256([]byte("scan-token"))
	withToken := &models.ShadowScan{
		OrgID: org, Status: models.ShadowScanPending,
		ConnectionIDs: []string{c.ID.String()}, ScanTokenSHA256: hash[:],
	}
	require.NoError(t, repo.CreatePendingScan(ctx, withToken))
	got, err = repo.GetScan(ctx, org, withToken.ID)
	require.NoError(t, err)
	assert.Equal(t, hash[:], got.ScanTokenSHA256, "the token hash is stored with the scan")

	other := &models.ShadowScan{
		OrgID: uuid.NewString(), Status: models.ShadowScanPending,
		ConnectionIDs: []string{c.ID.String()},
	}
	assert.True(t, IsShadowNotFound(repo.CreatePendingScan(ctx, other)), "another org's connection")
	missing := &models.ShadowScan{
		OrgID: org, Status: models.ShadowScanPending,
		ConnectionIDs: []string{uuid.NewString()},
	}
	assert.True(t, IsShadowNotFound(repo.CreatePendingScan(ctx, missing)), "an unknown connection")

	// A delete holds the connection, as DeleteConnection does.
	tx := db.GetDB().Begin()
	require.NoError(t, tx.Error)
	defer tx.Rollback()
	require.NoError(t, dbx.LockRow(tx, models.TableConnections, "updated_at", "id = ?", c.ID))
	racing := &models.ShadowScan{
		OrgID: org, Status: models.ShadowScanPending,
		ConnectionIDs: []string{c.ID.String()},
	}
	done := make(chan error, 1)
	go func() { done <- repo.CreatePendingScan(ctx, racing) }()
	select {
	case err := <-done:
		t.Fatalf("the create did not wait for the delete: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	require.NoError(t, tx.Where("id = ?", c.ID).Delete(&models.ShadowConnection{}).Error)
	require.NoError(t, tx.Commit().Error)
	select {
	case err := <-done:
		assert.True(t, IsShadowNotFound(err), "the connection was deleted meanwhile: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the create never finished")
	}
	var left int64
	require.NoError(t, db.GetDB().Model(&models.ShadowScan{}).Where("org_id = ? AND id = ?", org, racing.ID).Count(&left).Error)
	assert.Zero(t, left, "no pending scan was left")
}

// statementCounter is a gorm logger that counts the statements it sees.
type statementCounter struct {
	logger.Interface
	n atomic.Int64
}

func (c *statementCounter) Trace(context.Context, time.Time, func() (string, int64), error) {
	c.n.Add(1)
}

// A large publish is written in batches: every agent, its evidence and its
// link to the scan, in a few hundred statements rather than one per row.
// SQL Server takes at most 2,100 parameters a statement, which sets the
// batch sizes: 50,000 pieces of evidence take 200 statements.
func TestShadowPublishScanResultsWritesALargeScanInBatches(t *testing.T) {
	ctx := context.Background()
	counter := &statementCounter{Interface: logger.Discard}
	repo := NewShadowAgentRepository(db.GetDB().Session(&gorm.Session{Logger: counter}))
	org := newOrg(t)
	c := newSourceConnection(t, repo, org, "repos")
	pending := newPendingScan(t, repo, org, c.ID)
	now := dbx.Now()
	const agents, evidence = 1000, 50
	findings := make([]ShadowFindingInput, 0, agents)
	for i := range agents {
		f := codeAgentInput(fmt.Sprintf("repo:agent_%d", i), "repo", now)
		f.Signals = make([]models.ShadowFindingSignal, 0, evidence)
		for j := range evidence {
			f.Signals = append(f.Signals, models.ShadowFindingSignal{
				Code: fmt.Sprintf("github.signal_%d", j), Source: "agent.py", DetectedAt: now,
				Observed: map[string]any{"line": j},
			})
		}
		findings = append(findings, f)
	}
	counter.n.Store(0)
	n, err := repo.PublishScanResults(ctx, scanPublish(pending, c, findings, []string{"repo"}, nil))
	require.NoError(t, err)
	assert.Equal(t, agents, n)
	assert.Less(t, counter.n.Load(), int64(300), "statements")
	t.Logf("%d agents with %d evidence each written in %d statements", agents, evidence, counter.n.Load())

	count := func(q *gorm.DB) int64 {
		t.Helper()
		var n int64
		require.NoError(t, q.Count(&n).Error)
		return n
	}
	findingsOf := db.GetDB().Model(&models.ShadowFinding{}).Where("org_id = ? AND connection_id = ?", org, c.ID)
	assert.EqualValues(t, agents, count(findingsOf.Session(&gorm.Session{}).Where("present = ?", true)))
	assert.EqualValues(t, agents, count(findingsOf.Session(&gorm.Session{})))
	assert.EqualValues(t, agents*evidence, count(db.GetDB().Model(&models.ShadowFindingSignal{}).Where("org_id = ?", org)))
	assert.EqualValues(t, agents, count(db.GetDB().Model(&models.ShadowScanFinding{}).Where("org_id = ? AND scan_id = ?", org, pending.ID)))
	got, err := repo.GetScan(ctx, org, pending.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanSucceeded, got.Status)
	require.NotNil(t, got.FinishedAt)
	assert.Equal(t, agents, got.FindingsCount)
}

// An agent listed twice in one scan, and evidence listed twice for an agent,
// are written once with the later values, as writing them one after another
// would; an onboarded agent another connection finds keeps its link.
func TestShadowApplyConnectionResultDuplicates(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	org := newOrg(t)
	a := newShadowConnection(t, repo, org, "Alpha")
	b := newShadowConnection(t, repo, org, "Beta")
	t0 := dbx.Now()
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OrgID: org, ConnectionID: a.ID, ScanID: newShadowScan(t, repo, org), ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_dup", "Dup", t0)},
	})
	require.NoError(t, err)
	rows, _, err := repo.ListFindings(ctx, org, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	agentID := uuid.New()
	require.NoError(t, repo.OnboardFinding(ctx, org, rows[0].ID, agentID, "user-1", t0, nil))

	t1 := t0.Add(time.Minute)
	first, second := agentInput("agent_dup", "First name", t1), agentInput("agent_dup", "Second name", t1)
	// A second upsert kept the first listing's creation time when it had none.
	created := t0.Add(-time.Hour)
	first.Finding.ProviderCreatedAt, second.Finding.ProviderCreatedAt = &created, nil
	first.Signals[0].Observed = map[string]any{"seen": "first"}
	first.Signals = append(first.Signals, models.ShadowFindingSignal{Code: "openai.extra", Source: "GET /v1/agents", DetectedAt: t1})
	second.Signals[0].Observed = map[string]any{"seen": "second"}
	second.Signals = append(second.Signals,
		models.ShadowFindingSignal{Code: "openai.agent_object", Source: "GET /v1/agents", DetectedAt: t1, Observed: map[string]any{"seen": "third"}})
	n, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OrgID: org, ConnectionID: b.ID, ScanID: newShadowScan(t, repo, org), ScanStartedAt: t1, Complete: true,
		Findings: []ShadowFindingInput{first, agentInput("agent_other", "Other", t1), second},
	})
	require.NoError(t, err)
	assert.Equal(t, 3, n, "every agent listed counts, as before")

	var got []models.ShadowFinding
	require.NoError(t, db.GetDB().Where("org_id = ? AND connection_id = ?", org, b.ID).Order("external_id").Find(&got).Error)
	require.Len(t, got, 2)
	dup := got[0]
	assert.Equal(t, "agent_dup", dup.ExternalID)
	assert.Equal(t, "Second name", str(dup.DisplayName), "the later listing wins")
	require.NotNil(t, dup.ProviderCreatedAt)
	assert.True(t, created.Equal(*dup.ProviderCreatedAt), "a later listing without a creation time keeps the earlier one")
	require.NotNil(t, dup.LinkedAgentID, "the agent onboarded through another connection stays onboarded")
	assert.Equal(t, agentID, *dup.LinkedAgentID)
	assert.Equal(t, "user-1", str(dup.OnboardedBy))
	assert.Nil(t, got[1].LinkedAgentID)
	signals, err := repo.ListSignals(ctx, org, dup.ID)
	require.NoError(t, err)
	observed := map[string]any{}
	for _, s := range signals {
		observed[s.Code] = s.Observed["seen"]
	}
	assert.Equal(t, map[string]any{"openai.agent_object": "third", "openai.extra": nil}, observed,
		"both listings' evidence, the later of the same code and source winning")
}
