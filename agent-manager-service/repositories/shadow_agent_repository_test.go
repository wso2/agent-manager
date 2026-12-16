//go:build integration

// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

func newShadowConnection(t *testing.T, repo ShadowAgentRepository, ouID, name string) *models.ShadowConnection {
	t.Helper()
	c := &models.ShadowConnection{
		ID: uuid.New(), OUID: ouID, Name: name, Provider: models.ShadowProviderOpenAI,
		Config:          models.ShadowConnectionConfig{Endpoints: map[string]string{"api": "https://api.openai.com/v1"}},
		SecretEncrypted: []byte("ciphertext"), SecretHints: map[string]string{},
	}
	require.NoError(t, repo.CreateConnection(context.Background(), c))
	t.Cleanup(func() { _, _ = repo.DeleteConnection(context.Background(), ouID, c.ID) })
	return c
}

// newShadowScan records a finished scan, so evidence and scan links can point at it.
func newShadowScan(t *testing.T, repo ShadowAgentRepository, ouID string) uuid.UUID {
	t.Helper()
	s := &models.ShadowScan{ID: uuid.New(), OUID: ouID, Status: models.ShadowScanSucceeded, ConnectionIDs: []string{}}
	require.NoError(t, repo.CreateScan(context.Background(), s))
	t.Cleanup(func() { db.GetDB().Exec("DELETE FROM shadow_scans WHERE id = ?", s.ID) })
	return s.ID
}

// agentInput is an OpenAI agent as a connector reports it, with its evidence.
func agentInput(externalID, name string, at time.Time) ShadowFindingInput {
	return ShadowFindingInput{
		Finding: models.ShadowFinding{
			Provider: models.ShadowProviderOpenAI, Kind: models.ShadowKindPlatformAgent, ExternalID: externalID,
			DisplayName: name, Scope: "proj_1", State: "active", Attributes: map[string]any{"model": "gpt-4.1"},
		},
		Signals: []models.ShadowFindingSignal{{Code: "openai.agent_object", Source: "GET /v1/agents", DetectedAt: at}},
	}
}

func TestShadowApplyConnectionResultIsIdempotent(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	c := newShadowConnection(t, repo, ou, "conn")
	scan1 := time.Now().UTC().Truncate(time.Microsecond)
	in := ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: scan1, Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_1", "Bot", scan1), agentInput("agent_2", "Helper", scan1)},
	}
	in.Findings[0].Finding.OwnerHint = models.ShadowOwnerHint{Email: "alice@example.com"}
	n, err := repo.ApplyConnectionResult(ctx, in)
	require.NoError(t, err)
	assert.Equal(t, 2, n)

	// The same scan again: nothing is duplicated.
	_, err = repo.ApplyConnectionResult(ctx, in)
	require.NoError(t, err)
	rows, total, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{Limit: 50})
	require.NoError(t, err)
	require.Equal(t, 2, total)
	require.Len(t, rows, 2)
	assert.Equal(t, "Bot", rows[0].DisplayName, "seen at the same time, so ordered by name")
	bot := rows[0]
	assert.Equal(t, "conn", bot.ConnectionName)
	assert.True(t, bot.Present)
	assert.Empty(t, bot.LinkedAgent, "not onboarded")
	assert.Equal(t, "alice@example.com", bot.OwnerHint.Email)
	require.Len(t, bot.FoundBy, 1)
	assert.Equal(t, c.ID.String(), bot.FoundBy[0].ConnectionID)
	assert.Equal(t, bot.ID.String(), bot.FoundBy[0].FindingID)
	signals, err := repo.ListSignals(ctx, ou, bot.ID)
	require.NoError(t, err)
	require.Len(t, signals, 1)
	assert.Equal(t, "GET /v1/agents", signals[0].Source)

	// A later scan whose listing has no owner clears it: the owner is only
	// what the listing reports now.
	in2 := in
	in2.ScanID, in2.ScanStartedAt = newShadowScan(t, repo, ou), scan1.Add(time.Hour)
	in2.Findings = []ShadowFindingInput{agentInput("agent_1", "Bot", scan1.Add(time.Hour)), agentInput("agent_2", "Helper", scan1.Add(time.Hour))}
	_, err = repo.ApplyConnectionResult(ctx, in2)
	require.NoError(t, err)
	got, err := repo.GetFinding(ctx, ou, bot.ID)
	require.NoError(t, err)
	assert.Empty(t, got.OwnerHint.Email)
	assert.True(t, got.LastSeenAt.Equal(scan1.Add(time.Hour)))
	assert.True(t, got.FirstSeenAt.Equal(scan1))

	// Other orgs see nothing.
	_, total, err = repo.ListFindings(ctx, "ou-"+uuid.NewString(), ShadowFindingFilter{Limit: 50})
	require.NoError(t, err)
	assert.Zero(t, total)
	_, err = repo.GetFinding(ctx, "ou-"+uuid.NewString(), bot.ID)
	assert.True(t, IsShadowNotFound(err))
}

// The list shows the most recently seen agents first, and agents seen at the
// same time by name, so pages do not overlap.
func TestShadowListFindingsMostRecentlySeenFirst(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	older, newer := newShadowConnection(t, repo, ou, "older"), newShadowConnection(t, repo, ou, "newer")
	t0 := time.Now().UTC().Truncate(time.Microsecond)
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: older.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_b", "bravo", t0), agentInput("agent_a", "Alpha", t0)},
	})
	require.NoError(t, err)
	t1 := t0.Add(time.Hour)
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: newer.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t1, Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_z", "Zulu", t1)},
	})
	require.NoError(t, err)

	rows, total, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	require.Equal(t, 3, total)
	names := make([]string, 0, len(rows))
	for _, r := range rows {
		names = append(names, r.DisplayName)
	}
	assert.Equal(t, []string{"Zulu", "Alpha", "bravo"}, names, "newest first, then by name ignoring case")

	for i, want := range names {
		page, _, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{Limit: 1, Offset: i})
		require.NoError(t, err)
		require.Len(t, page, 1)
		assert.Equal(t, want, page[0].DisplayName, "page %d", i)
	}
}

// An agent a complete listing no longer returns is marked as no longer
// present, and hidden; an incomplete listing marks nothing; finding the
// agent again brings it back.
func TestShadowPresenceFollowsCompleteListings(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	c := newShadowConnection(t, repo, ou, "conn")
	t0 := time.Now().UTC().Truncate(time.Microsecond)
	scan1 := newShadowScan(t, repo, ou)
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: scan1, ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_1", "Bot", t0), agentInput("agent_2", "Gone", t0)},
	})
	require.NoError(t, err)

	// An incomplete scan that misses agent_2 does not hide it.
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0.Add(time.Hour), Complete: false,
		Findings: []ShadowFindingInput{agentInput("agent_1", "Bot", t0.Add(time.Hour))},
	})
	require.NoError(t, err)
	_, total, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, 2, total)

	// A complete scan that misses agent_2 hides it.
	scan3 := newShadowScan(t, repo, ou)
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: scan3, ScanStartedAt: t0.Add(2 * time.Hour), Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_1", "Bot", t0.Add(2*time.Hour))},
	})
	require.NoError(t, err)
	rows, total, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	require.Equal(t, 1, total)
	assert.Equal(t, "agent_1", rows[0].ExternalID)
	sum, err := repo.Summary(ctx, ou)
	require.NoError(t, err)
	assert.Equal(t, 1, sum.Total, "the summary counts only agents still listed")

	// The first scan's own list still shows it, as no longer present.
	rows, _, err = repo.ListFindings(ctx, ou, ShadowFindingFilter{ScanID: &scan1, Limit: 10})
	require.NoError(t, err)
	require.Len(t, rows, 2)
	for _, r := range rows {
		assert.Equal(t, r.ExternalID == "agent_1", r.Present, r.ExternalID)
	}
	rows, _, err = repo.ListFindings(ctx, ou, ShadowFindingFilter{ScanID: &scan3, Limit: 10})
	require.NoError(t, err)
	assert.Len(t, rows, 1)

	// Listed again: present again.
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0.Add(3 * time.Hour), Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_1", "Bot", t0.Add(3*time.Hour)), agentInput("agent_2", "Gone", t0.Add(3*time.Hour))},
	})
	require.NoError(t, err)
	_, total, err = repo.ListFindings(ctx, ou, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, 2, total)
}

// Evidence a complete listing did not see again is removed; correlation
// evidence is kept.
func TestShadowStaleEvidenceRemovedOnCompleteListing(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	c := newShadowConnection(t, repo, ou, "conn")
	t0 := time.Now().UTC().Truncate(time.Microsecond)
	first := agentInput("rt", "Runtime", t0)
	first.Finding.Kind = models.ShadowKindRuntime
	first.Signals = append(first.Signals, models.ShadowFindingSignal{
		Code: "bedrock.registry_agent_record", Source: "Agent Registry ListRegistryRecords", DetectedAt: t0,
	})
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0, Complete: true, Findings: []ShadowFindingInput{first},
	})
	require.NoError(t, err)
	rows, _, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	id := rows[0].ID
	require.NoError(t, repo.ApplyCorrelation(ctx, ou, nil, map[uuid.UUID][]models.ShadowFindingSignal{
		id: {{Code: "foundry.external_possible_duplicate", DetectedAt: t0}},
	}))

	// The registry record is gone: an incomplete scan keeps its evidence.
	again := agentInput("rt", "Runtime", t0.Add(time.Hour))
	again.Finding.Kind = models.ShadowKindRuntime
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0.Add(time.Hour), Complete: false,
		Findings: []ShadowFindingInput{again},
	})
	require.NoError(t, err)
	signals, err := repo.ListSignals(ctx, ou, id)
	require.NoError(t, err)
	assert.Len(t, signals, 3)

	// A complete scan removes it, and keeps the correlation evidence.
	again.Signals[0].DetectedAt = t0.Add(2 * time.Hour)
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0.Add(2 * time.Hour), Complete: true,
		Findings: []ShadowFindingInput{again},
	})
	require.NoError(t, err)
	signals, err = repo.ListSignals(ctx, ou, id)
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
			DisplayName: externalID, Scope: repo, Attributes: map[string]any{},
		},
		Signals: []models.ShadowFindingSignal{{Code: "github.d2_agent_import", Source: "agent.py", DetectedAt: at}},
	}
}

// A complete source code scan that could not finish a repository leaves that
// repository's agents present and keeps their evidence; agents of the
// repositories it finished follow the listing as before.
func TestShadowUnfinishedScopesKeepTheirAgents(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	c := &models.ShadowConnection{
		ID: uuid.New(), OUID: ou, Name: "repos", Provider: models.ShadowProviderGitHub,
		Config:          models.ShadowConnectionConfig{Endpoints: map[string]string{"api": "https://api.github.com"}},
		SecretEncrypted: []byte("ciphertext"), SecretHints: map[string]string{},
	}
	require.NoError(t, repo.CreateConnection(ctx, c))
	t.Cleanup(func() { _, _ = repo.DeleteConnection(context.Background(), ou, c.ID) })
	t0 := time.Now().UTC().Truncate(time.Microsecond)
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{
			codeAgentInput("acme/a:kept", "acme/a", t0), codeAgentInput("acme/a:gone", "acme/a", t0),
			codeAgentInput("acme/b:agent", "acme/b", t0),
		},
	})
	require.NoError(t, err)

	t1 := t0.Add(time.Hour)
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t1, Complete: true,
		Findings:         []ShadowFindingInput{codeAgentInput("acme/a:kept", "acme/a", t1)},
		UnfinishedScopes: []string{"acme/b"},
	})
	require.NoError(t, err)

	rows, _, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	present := map[string]ShadowFindingRow{}
	for _, r := range rows {
		present[r.ExternalID] = r
	}
	assert.Len(t, present, 2)
	assert.Contains(t, present, "acme/a:kept", "returned again")
	assert.NotContains(t, present, "acme/a:gone", "a finished repository no longer has it")
	require.Contains(t, present, "acme/b:agent", "its repository was not finished")
	signals, err := repo.ListSignals(ctx, ou, present["acme/b:agent"].ID)
	require.NoError(t, err)
	assert.Len(t, signals, 1, "the unfinished repository's evidence is kept")
}

// The same agent (provider, kind, external ID) found through two connections
// is one agent: listed once with both connections, counted once, onboarded once.
func TestShadowAgentsAreDeduplicatedAcrossConnections(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	a := newShadowConnection(t, repo, ou, "Alpha")
	b := newShadowConnection(t, repo, ou, "Beta")
	t0 := time.Now().UTC().Truncate(time.Microsecond)
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: a.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_shared", "Shared", t0), agentInput("agent_a", "Only A", t0)},
	})
	require.NoError(t, err)
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: b.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0.Add(time.Minute), Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_shared", "Shared", t0.Add(time.Minute))},
	})
	require.NoError(t, err)

	rows, total, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{Limit: 10})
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
	sum, err := repo.Summary(ctx, ou)
	require.NoError(t, err)
	assert.Equal(t, 2, sum.Total)
	assert.Equal(t, 2, sum.ByProvider[models.ShadowProviderOpenAI])
	assert.Equal(t, 2, sum.Connections)

	// Filter by connection: only the connection's own rows, still one per agent.
	rows, total, err = repo.ListFindings(ctx, ou, ShadowFindingFilter{ConnectionID: &a.ID, Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, 2, total)
	for _, r := range rows {
		assert.Equal(t, a.ID, r.ConnectionID, "a connection filter lists that connection's own rows")
	}
	_, total, err = repo.ListFindings(ctx, ou, ShadowFindingFilter{Provider: models.ShadowProviderBedrock, Limit: 10})
	require.NoError(t, err)
	assert.Zero(t, total)

	// Onboarding links the agent on every connection, whichever row is used.
	at := t0.Add(time.Minute)
	require.NoError(t, repo.OnboardFinding(ctx, ou, shared.FoundBy[0].findingUUID(t), "default", "shared-agent", "user-1", at))
	for _, src := range shared.FoundBy {
		got, err := repo.GetFinding(ctx, ou, src.findingUUID(t))
		require.NoError(t, err)
		assert.Equal(t, "default", got.LinkedProject, src.ConnectionName)
		assert.Equal(t, "shared-agent", got.LinkedAgent, src.ConnectionName)
		assert.Equal(t, "user-1", got.OnboardedBy)
		require.NotNil(t, got.OnboardedAt)
		assert.True(t, got.OnboardedAt.Equal(at))
		assert.Len(t, got.FoundBy, 2)
	}
	err = repo.OnboardFinding(ctx, ou, shared.FoundBy[1].findingUUID(t), "default", "other", "user-2", at)
	assert.ErrorIs(t, err, utils.ErrShadowAlreadyOnboarded, "an agent is onboarded once, through any connection")
	on, off := true, false
	_, total, err = repo.ListFindings(ctx, ou, ShadowFindingFilter{Onboarded: &on, Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, 1, total)
	_, total, err = repo.ListFindings(ctx, ou, ShadowFindingFilter{Onboarded: &off, Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, 1, total)
	sum, err = repo.Summary(ctx, ou)
	require.NoError(t, err)
	assert.Equal(t, 2, sum.Total)
	assert.Equal(t, 1, sum.Onboarded)

	// A third connection that finds the agent later inherits its onboarding.
	c := newShadowConnection(t, repo, ou, "Gamma")
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0.Add(2 * time.Minute), Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_shared", "Shared", t0.Add(2*time.Minute))},
	})
	require.NoError(t, err)
	rows, _, err = repo.ListFindings(ctx, ou, ShadowFindingFilter{Search: "shared", Limit: 10})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "shared-agent", rows[0].LinkedAgent)
	assert.Len(t, rows[0].FoundBy, 3)
	var unlinked int64
	require.NoError(t, db.GetDB().Raw(`SELECT COUNT(*) FROM shadow_findings WHERE ou_id = ? AND external_id = 'agent_shared' AND linked_agent = ''`, ou).Scan(&unlinked).Error)
	assert.Zero(t, unlinked, "every connection's row carries the link")

	assert.True(t, IsShadowNotFound(repo.OnboardFinding(ctx, ou, uuid.New(), "default", "x", "u", at)))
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
	ou := "ou-" + uuid.NewString()
	s1 := &models.ShadowScan{ID: uuid.New(), OUID: ou, Status: models.ShadowScanQueued, ConnectionIDs: []string{}}
	require.NoError(t, repo.CreateScan(ctx, s1))
	t.Cleanup(func() { db.GetDB().Exec("DELETE FROM shadow_scans WHERE ou_id = ?", ou) })
	err := repo.CreateScan(ctx, &models.ShadowScan{ID: uuid.New(), OUID: ou, Status: models.ShadowScanQueued, ConnectionIDs: []string{}})
	assert.ErrorIs(t, err, utils.ErrShadowScanInProgress)

	now := time.Now().UTC()
	var claimed []models.ShadowScan
	for i := 0; i < 50 && len(claimed) == 0; i++ {
		got, err := repo.ClaimDueScans(ctx, now, time.Minute, 100)
		require.NoError(t, err)
		for _, s := range got {
			if s.ID == s1.ID {
				claimed = append(claimed, s)
			} else {
				// Another test's scan: release it.
				db.GetDB().Exec("UPDATE shadow_scans SET status = 'queued', claimed_until = NULL WHERE id = ?", s.ID)
			}
		}
	}
	require.Len(t, claimed, 1)
	assert.Equal(t, models.ShadowScanRunning, claimed[0].Status)
	assert.Equal(t, 1, claimed[0].Attempts)

	again, err := repo.ClaimDueScans(ctx, now, time.Minute, 100)
	require.NoError(t, err)
	for _, s := range again {
		assert.NotEqual(t, s1.ID, s.ID, "a leased scan is not claimed twice")
	}
	expired, err := repo.ClaimDueScans(ctx, now.Add(2*time.Minute), time.Minute, 100)
	require.NoError(t, err)
	var reclaimed bool
	for _, s := range expired {
		if s.ID == s1.ID {
			reclaimed = true
			assert.Equal(t, 2, s.Attempts)
		}
	}
	assert.True(t, reclaimed, "a scan whose lease ran out is claimed again")

	finished := time.Now().UTC()
	s1.Status, s1.FinishedAt, s1.Attempts = models.ShadowScanSucceeded, &finished, 2
	s1.Results = []models.ShadowScanConnectionResult{{ConnectionID: "x", Outcome: "ok", Calls: []models.ShadowScanCallResult{}}}
	ok, err := repo.FinishScan(ctx, s1)
	require.NoError(t, err)
	assert.True(t, ok, "a running scan is finished")
	s2 := &models.ShadowScan{ID: uuid.New(), OUID: ou, Status: models.ShadowScanQueued, ConnectionIDs: []string{}}
	require.NoError(t, repo.CreateScan(ctx, s2), "a new scan can be queued once the last one finished")
	latest, err := repo.LatestScan(ctx, ou)
	require.NoError(t, err)
	assert.Equal(t, s2.ID, latest.ID)
}

// A worker whose lease ran out and another worker re-claimed the scan is
// fenced off by the claim's attempts: its renew, progress, apply and finish
// change nothing, and the new holder's finish is recorded.
func TestShadowScanLeaseTakeOverFencesTheOldWorker(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	c := newShadowConnection(t, repo, ou, "OpenAI")
	t.Cleanup(func() { db.GetDB().Exec("DELETE FROM shadow_scans WHERE ou_id = ?", ou) })
	scan := &models.ShadowScan{ID: uuid.New(), OUID: ou, Status: models.ShadowScanQueued, ConnectionIDs: []string{c.ID.String()}}
	require.NoError(t, repo.CreateScan(ctx, scan))

	// claim claims the scan at now, releasing other tests' scans.
	claim := func(now time.Time) models.ShadowScan {
		t.Helper()
		for i := 0; i < 50; i++ {
			got, err := repo.ClaimDueScans(ctx, now, time.Minute, 100)
			require.NoError(t, err)
			var mine *models.ShadowScan
			for j := range got {
				if got[j].ID == scan.ID {
					mine = &got[j]
				} else {
					db.GetDB().Exec("UPDATE shadow_scans SET status = 'queued', claimed_until = NULL WHERE id = ?", got[j].ID)
				}
			}
			if mine != nil {
				return *mine
			}
		}
		require.FailNow(t, "the scan was not claimed")
		return models.ShadowScan{}
	}
	now := time.Now().UTC()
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
	t0 := time.Now().UTC().Truncate(time.Microsecond)
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: scan.ID, ScanStartedAt: t0, Complete: true, Attempt: old.Attempts,
		Findings: []ShadowFindingInput{agentInput("agent_stale", "Stale", t0)},
		Result:   &models.ShadowScanConnectionResult{ConnectionID: c.ID.String(), Outcome: "ok", Calls: []models.ShadowScanCallResult{}},
	})
	require.ErrorIs(t, err, utils.ErrShadowScanNotRunning)
	_, total, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	assert.Zero(t, total, "the old worker's agents are not written")
	finished := time.Now().UTC()
	oldFinish := old
	oldFinish.Status, oldFinish.FinishedAt, oldFinish.Results = models.ShadowScanFailed, &finished, stale
	ok, err = repo.FinishScan(ctx, &oldFinish)
	require.NoError(t, err)
	assert.False(t, ok, "the old worker cannot record the outcome")
	got, err := repo.GetScan(ctx, ou, scan.ID)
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
		OUID: ou, ConnectionID: c.ID, ScanID: scan.ID, ScanStartedAt: t0, Complete: true, Attempt: newer.Attempts,
		Findings: []ShadowFindingInput{agentInput("agent_new", "New", t0)},
		Result:   &models.ShadowScanConnectionResult{ConnectionID: c.ID.String(), Outcome: "ok", Calls: []models.ShadowScanCallResult{}},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	got, err = repo.GetScan(ctx, ou, scan.ID)
	require.NoError(t, err)
	newFinish := newer
	newFinish.Status, newFinish.FinishedAt, newFinish.Results, newFinish.FindingsCount =
		models.ShadowScanSucceeded, &finished, got.Results, 1
	ok, err = repo.FinishScan(ctx, &newFinish)
	require.NoError(t, err)
	assert.True(t, ok, "the new holder records the outcome")
	got, err = repo.GetScan(ctx, ou, scan.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanSucceeded, got.Status)
	assert.Equal(t, 1, got.FindingsCount)
}

// A pending scan waits for its scan command: the worker never claims it, it
// does not block a cloud scan, Clear scans keeps it, and after an hour it
// fails with a result per connection.
func TestShadowPendingScans(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	c := newShadowConnection(t, repo, ou, "GitHub repos")
	t.Cleanup(func() { db.GetDB().Exec("DELETE FROM shadow_scans WHERE ou_id = ?", ou) })
	pending := &models.ShadowScan{
		ID: uuid.New(), OUID: ou, Status: models.ShadowScanPending, ConnectionIDs: []string{c.ID.String()},
		Options: models.ShadowScanOptions{AIReview: true},
	}
	require.NoError(t, repo.CreateScan(ctx, pending))
	got, err := repo.GetScan(ctx, ou, pending.ID)
	require.NoError(t, err)
	assert.True(t, got.Options.AIReview, "the options are stored")

	queued := &models.ShadowScan{ID: uuid.New(), OUID: ou, Status: models.ShadowScanQueued, ConnectionIDs: []string{}}
	require.NoError(t, repo.CreateScan(ctx, queued), "a pending scan does not block a cloud scan")
	later := &models.ShadowScan{ID: uuid.New(), OUID: ou, Status: models.ShadowScanPending, ConnectionIDs: []string{}}
	require.NoError(t, repo.CreateScan(ctx, later))
	latest, err := repo.LatestScan(ctx, ou)
	require.NoError(t, err)
	assert.Equal(t, queued.ID, latest.ID, "a newer pending scan does not hide the cloud scan in progress")
	claimed, err := repo.ClaimDueScans(ctx, time.Now().UTC(), time.Minute, 100)
	require.NoError(t, err)
	for _, s := range claimed {
		assert.NotEqual(t, pending.ID, s.ID, "the worker never claims a pending scan")
	}
	db.GetDB().Exec("UPDATE shadow_scans SET status = 'succeeded' WHERE id = ?", queued.ID)

	n, err := repo.DeleteFinishedScans(ctx, ou)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n, "only the finished scan is cleared")
	_, err = repo.GetScan(ctx, ou, pending.ID)
	require.NoError(t, err, "Clear scans keeps a pending scan")

	now := time.Now().UTC().Truncate(time.Microsecond)
	cancelled, err := repo.CancelPendingScan(ctx, "ou-"+uuid.NewString(), pending.ID, now)
	require.NoError(t, err)
	assert.False(t, cancelled, "another org cannot cancel the scan")
	got, err = repo.GetScan(ctx, ou, pending.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanPending, got.Status)

	cancelled, err = repo.CancelPendingScan(ctx, ou, pending.ID, now)
	require.NoError(t, err)
	assert.True(t, cancelled)
	cancelled, err = repo.CancelPendingScan(ctx, ou, pending.ID, now)
	require.NoError(t, err)
	assert.False(t, cancelled, "a scan that is no longer pending is not cancelled again")
	got, err = repo.GetScan(ctx, ou, pending.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanFailed, got.Status)
	require.NotNil(t, got.FinishedAt)
	require.Len(t, got.Results, 1)
	assert.Equal(t, c.ID.String(), got.Results[0].ConnectionID)
	assert.Equal(t, "GitHub repos", got.Results[0].ConnectionName)
	assert.Equal(t, models.ShadowScanFailed, got.Results[0].Outcome)
	assert.Equal(t, models.ShadowScanCancelledMessage, got.Results[0].Message)
	assert.Empty(t, got.Results[0].Calls)
	stillQueued, err := repo.CancelPendingScan(ctx, ou, queued.ID, now)
	require.NoError(t, err)
	assert.False(t, stillQueued, "only a pending scan is cancelled")
}

// A queued or running cloud scan can be cancelled: it fails at once, so a new
// scan can start, and the worker's progress and finish no longer change it.
func TestShadowCancelActiveScans(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	a := newShadowConnection(t, repo, ou, "OpenAI a")
	b := newShadowConnection(t, repo, ou, "OpenAI b")
	t.Cleanup(func() { db.GetDB().Exec("DELETE FROM shadow_scans WHERE ou_id = ?", ou) })
	now := time.Now().UTC().Truncate(time.Microsecond)

	queued := &models.ShadowScan{ID: uuid.New(), OUID: ou, Status: models.ShadowScanQueued, ConnectionIDs: []string{a.ID.String(), b.ID.String()}}
	require.NoError(t, repo.CreateScan(ctx, queued))
	cancelled, err := repo.CancelActiveScan(ctx, "ou-"+uuid.NewString(), queued.ID, now)
	require.NoError(t, err)
	assert.False(t, cancelled, "another org cannot cancel the scan")
	cancelled, err = repo.CancelActiveScan(ctx, ou, queued.ID, now)
	require.NoError(t, err)
	assert.True(t, cancelled)
	got, err := repo.GetScan(ctx, ou, queued.ID)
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
	cancelled, err = repo.CancelActiveScan(ctx, ou, queued.ID, now)
	require.NoError(t, err)
	assert.False(t, cancelled, "a finished scan is not cancelled again")

	running := &models.ShadowScan{ID: uuid.New(), OUID: ou, Status: models.ShadowScanRunning, ConnectionIDs: []string{a.ID.String(), b.ID.String()}}
	require.NoError(t, repo.CreateScan(ctx, running), "the cancelled scan no longer blocks a new one")
	pendingCancelled, err := repo.CancelPendingScan(ctx, ou, running.ID, now)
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

	cancelled, err = repo.CancelActiveScan(ctx, ou, running.ID, now)
	require.NoError(t, err)
	assert.True(t, cancelled)
	got, err = repo.GetScan(ctx, ou, running.ID)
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
		ID: running.ID, OUID: ou, Status: models.ShadowScanSucceeded,
		Results: []models.ShadowScanConnectionResult{}, FinishedAt: &now,
	})
	require.NoError(t, err)
	assert.False(t, ok, "the worker does not overwrite a cancelled scan")
	got, err = repo.GetScan(ctx, ou, running.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanFailed, got.Status)
	assert.Len(t, got.Results, 2)

	// A connection's agents and final result are saved together.
	done := &models.ShadowScan{ID: uuid.New(), OUID: ou, Status: models.ShadowScanRunning, ConnectionIDs: []string{a.ID.String(), b.ID.String()}}
	require.NoError(t, repo.CreateScan(ctx, done))
	n, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: a.ID, ScanID: done.ID, ScanStartedAt: now,
		Findings:    []ShadowFindingInput{agentInput("agent_a", "A", now)},
		Result:      &models.ShadowScanConnectionResult{ConnectionID: a.ID.String(), Outcome: "ok", Calls: []models.ShadowScanCallResult{}},
		ResultIndex: 0,
	})
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	got, err = repo.GetScan(ctx, ou, done.ID)
	require.NoError(t, err)
	require.Len(t, got.Results, 2)
	assert.Equal(t, "ok", got.Results[0].Outcome)
	assert.Equal(t, 1, got.Results[0].FindingsCount)
	assert.Equal(t, models.ShadowConnectionQueued, got.Results[1].Outcome, "a connection with no result yet is queued")
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: b.ID, ScanID: done.ID, ScanStartedAt: now,
		Result:      &models.ShadowScanConnectionResult{ConnectionID: b.ID.String(), Outcome: "ok", Calls: []models.ShadowScanCallResult{}},
		ResultIndex: 1,
	})
	require.NoError(t, err)
	cancelled, err = repo.CancelActiveScan(ctx, ou, done.ID, now)
	require.NoError(t, err)
	assert.False(t, cancelled, "a scan whose connections all finished is left to its worker")
	got, err = repo.GetScan(ctx, ou, done.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanRunning, got.Status)
	ok, err = repo.FinishScan(ctx, &models.ShadowScan{
		ID: done.ID, OUID: ou, Status: models.ShadowScanSucceeded, Results: got.Results, FindingsCount: 1, FinishedAt: &now,
	})
	require.NoError(t, err)
	require.True(t, ok)

	// A result saved after the cancel committed writes nothing.
	late := &models.ShadowScan{ID: uuid.New(), OUID: ou, Status: models.ShadowScanRunning, ConnectionIDs: []string{b.ID.String()}}
	require.NoError(t, repo.CreateScan(ctx, late))
	cancelled, err = repo.CancelActiveScan(ctx, ou, late.ID, now)
	require.NoError(t, err)
	require.True(t, cancelled)
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: b.ID, ScanID: late.ID, ScanStartedAt: now, Complete: true,
		Findings:    []ShadowFindingInput{agentInput("agent_b", "B", now)},
		Result:      &models.ShadowScanConnectionResult{ConnectionID: b.ID.String(), Outcome: "ok", Calls: []models.ShadowScanCallResult{}},
		ResultIndex: 0,
	})
	require.ErrorIs(t, err, utils.ErrShadowScanNotRunning)
	_, total, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{ScanID: &late.ID, Limit: 10})
	require.NoError(t, err)
	assert.Zero(t, total, "nothing is applied after the cancel")
	got, err = repo.GetScan(ctx, ou, late.ID)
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
	ou := "ou-" + uuid.NewString()
	c := newShadowConnection(t, repo, ou, "conn")
	t.Cleanup(func() { db.GetDB().Exec("DELETE FROM shadow_scans WHERE ou_id = ?", ou) })
	t0 := time.Now().UTC().Truncate(time.Microsecond)
	done := &models.ShadowScan{ID: uuid.New(), OUID: ou, Status: models.ShadowScanQueued, ConnectionIDs: []string{c.ID.String()}}
	require.NoError(t, repo.CreateScan(ctx, done))
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: done.ID, ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_1", "Bot", t0)},
	})
	require.NoError(t, err)
	require.NoError(t, db.GetDB().Exec("UPDATE shadow_scans SET status = 'running' WHERE id = ?", done.ID).Error)
	done.Status = models.ShadowScanSucceeded
	ok, err := repo.FinishScan(ctx, done)
	require.NoError(t, err)
	require.True(t, ok)
	running := &models.ShadowScan{ID: uuid.New(), OUID: ou, Status: models.ShadowScanRunning, ConnectionIDs: []string{}}
	require.NoError(t, repo.CreateScan(ctx, running))

	n, err := repo.DeleteFinishedScans(ctx, ou)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)
	scans, scanTotal, err := repo.ListScans(ctx, ou, 10, 0)
	require.NoError(t, err)
	require.Len(t, scans, 1)
	assert.EqualValues(t, 1, scanTotal)
	assert.Equal(t, running.ID, scans[0].ID, "a running scan is kept")

	rows, total, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	require.Equal(t, 1, total, "the agent stays")
	assert.Nil(t, rows[0].LastScanID, "nothing points at a deleted scan")
	signals, err := repo.ListSignals(ctx, ou, rows[0].ID)
	require.NoError(t, err)
	require.Len(t, signals, 1)
	assert.Nil(t, signals[0].ScanID)
	_, total, err = repo.ListFindings(ctx, ou, ShadowFindingFilter{ScanID: &done.ID, Limit: 10})
	require.NoError(t, err)
	assert.Zero(t, total, "the per-scan list went with the scan")

	other, err := repo.DeleteFinishedScans(ctx, "ou-"+uuid.NewString())
	require.NoError(t, err)
	assert.Zero(t, other)
}

// Deleting one scan removes it with its per-scan agent list like clearing
// does; the agents and their evidence stay. A scan that is not finished is
// refused, and another org's scan is not found.
func TestShadowDeleteScan(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	c := newShadowConnection(t, repo, ou, "conn")
	t.Cleanup(func() { db.GetDB().Exec("DELETE FROM shadow_scans WHERE ou_id = ?", ou) })
	t0 := time.Now().UTC().Truncate(time.Microsecond)
	done := newShadowScan(t, repo, ou)
	kept := newShadowScan(t, repo, ou)
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: done, ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_1", "Bot", t0)},
	})
	require.NoError(t, err)
	running := &models.ShadowScan{ID: uuid.New(), OUID: ou, Status: models.ShadowScanRunning, ConnectionIDs: []string{}}
	require.NoError(t, repo.CreateScan(ctx, running))
	pending := &models.ShadowScan{ID: uuid.New(), OUID: ou, Status: models.ShadowScanPending, ConnectionIDs: []string{}}
	require.NoError(t, repo.CreateScan(ctx, pending))

	require.ErrorIs(t, repo.DeleteScan(ctx, "ou-"+uuid.NewString(), done), gorm.ErrRecordNotFound,
		"another org's scan is not found")
	require.NoError(t, repo.DeleteScan(ctx, ou, done))
	require.ErrorIs(t, repo.DeleteScan(ctx, ou, done), gorm.ErrRecordNotFound, "a deleted scan is gone")
	require.ErrorIs(t, repo.DeleteScan(ctx, ou, running.ID), utils.ErrShadowScanActive)
	require.ErrorIs(t, repo.DeleteScan(ctx, ou, pending.ID), utils.ErrShadowScanActive)

	scans, scanTotal, err := repo.ListScans(ctx, ou, 10, 0)
	require.NoError(t, err)
	assert.EqualValues(t, 3, scanTotal)
	ids := make([]uuid.UUID, 0, len(scans))
	for _, sc := range scans {
		ids = append(ids, sc.ID)
	}
	assert.ElementsMatch(t, []uuid.UUID{kept, running.ID, pending.ID}, ids, "only the deleted scan went")

	rows, total, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	require.Equal(t, 1, total, "the agent stays")
	assert.Nil(t, rows[0].LastScanID, "nothing points at the deleted scan")
	signals, err := repo.ListSignals(ctx, ou, rows[0].ID)
	require.NoError(t, err)
	require.Len(t, signals, 1)
	assert.Nil(t, signals[0].ScanID)
	_, total, err = repo.ListFindings(ctx, ou, ShadowFindingFilter{ScanID: &done, Limit: 10})
	require.NoError(t, err)
	assert.Zero(t, total, "the per-scan list went with the scan")
}

// The scan list pages newest first with no overlap, even when scans share a
// creation time, and counts all the org's scans.
func TestShadowListScansPages(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	for range 5 {
		newShadowScan(t, repo, ou)
	}
	// Two scans with the same creation time are ordered by id.
	require.NoError(t, db.GetDB().Exec(`UPDATE shadow_scans SET created_at = '2026-01-01T00:00:00Z'
		WHERE id IN (SELECT id FROM shadow_scans WHERE ou_id = ? ORDER BY created_at LIMIT 2)`, ou).Error)

	all, total, err := repo.ListScans(ctx, ou, 10, 0)
	require.NoError(t, err)
	assert.EqualValues(t, 5, total)
	require.Len(t, all, 5)
	for i := 1; i < len(all); i++ {
		assert.False(t, all[i].CreatedAt.After(all[i-1].CreatedAt), "newest first")
	}

	seen := map[uuid.UUID]bool{}
	for offset := 0; offset < 5; offset += 2 {
		page, total, err := repo.ListScans(ctx, ou, 2, offset)
		require.NoError(t, err)
		assert.EqualValues(t, 5, total, "the total counts every scan")
		for i, sc := range page {
			assert.Equal(t, all[offset+i].ID, sc.ID)
			assert.False(t, seen[sc.ID], "pages do not overlap")
			seen[sc.ID] = true
		}
	}
	assert.Len(t, seen, 5)

	page, total, err := repo.ListScans(ctx, ou, 2, 10)
	require.NoError(t, err)
	assert.Empty(t, page)
	assert.EqualValues(t, 5, total)

	_, total, err = repo.ListScans(ctx, "ou-"+uuid.NewString(), 2, 0)
	require.NoError(t, err)
	assert.Zero(t, total)
}

func TestShadowSearchAndConnectionCascade(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	c := newShadowConnection(t, repo, ou, "conn")
	t0 := time.Now().UTC()
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_k", "50%_off agent", t0)},
	})
	require.NoError(t, err)

	// Search treats % and _ literally, and also matches the platform ID and scope.
	for q, want := range map[string]int{"50%_off": 1, "%_": 1, "OFF AGENT": 1, "agent_k": 1, "proj_1": 1, "5_%": 0, "k%t": 0} {
		got, _, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{Search: q, Limit: 10})
		require.NoError(t, err)
		assert.Len(t, got, want, q)
	}

	deleted, err := repo.DeleteConnection(ctx, ou, c.ID)
	require.NoError(t, err)
	assert.True(t, deleted)
	_, total, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	assert.Zero(t, total, "agents are deleted with their connection")
}

func TestShadowSearchMatchesConnectionAndPlatformNames(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	sales := newShadowConnection(t, repo, ou, "Sales team")
	ops := newShadowConnection(t, repo, ou, "Ops")
	t0 := time.Now().UTC().Truncate(time.Microsecond)
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: sales.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_billing", "Billing", t0), agentInput("agent_shared", "Shared", t0)},
	})
	require.NoError(t, err)
	// Ops saw the shared agent last, so its row is Ops' finding.
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: ops.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0.Add(time.Minute), Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_router", "Router", t0), agentInput("agent_shared", "Shared", t0)},
	})
	require.NoError(t, err)

	names := func(rows []ShadowFindingRow) []string {
		out := make([]string, 0, len(rows))
		for _, r := range rows {
			out = append(out, r.DisplayName)
		}
		return out
	}
	// A connection's name finds every agent it found, also one another connection saw last.
	rows, total, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{Search: "SALES", Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, 2, total)
	assert.ElementsMatch(t, []string{"Billing", "Shared"}, names(rows))

	// A platform's name matches through the platforms the service maps it to.
	rows, total, err = repo.ListFindings(ctx, ou, ShadowFindingFilter{
		Search: "openai", SearchProviders: []string{models.ShadowProviderOpenAI}, Limit: 10,
	})
	require.NoError(t, err)
	assert.Equal(t, 3, total)
	assert.ElementsMatch(t, []string{"Billing", "Router", "Shared"}, names(rows))
	_, total, err = repo.ListFindings(ctx, ou, ShadowFindingFilter{Search: "openai", Limit: 10})
	require.NoError(t, err)
	assert.Zero(t, total, "nothing else has the platform's name")
	_, total, err = repo.ListFindings(ctx, ou, ShadowFindingFilter{
		Search: "anthropic", SearchProviders: []string{models.ShadowProviderAnthropic}, Limit: 10,
	})
	require.NoError(t, err)
	assert.Zero(t, total, "another platform's agents do not match")
}

func TestShadowCorrelationReplacesItsRelations(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	c := newShadowConnection(t, repo, ou, "conn")
	t0 := time.Now().UTC()
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{agentInput("x", "External", t0), agentInput("y", "Other", t0)},
	})
	require.NoError(t, err)
	all, err := repo.ListOrgFindings(ctx, ou)
	require.NoError(t, err)
	require.Len(t, all, 2)
	xID, yID := all[0].ID, all[1].ID
	if all[0].ExternalID != "x" {
		xID, yID = yID, xID
	}

	apply := func() {
		require.NoError(t, repo.ApplyCorrelation(ctx, ou,
			map[uuid.UUID][]models.ShadowFindingRelation{xID: {{FindingID: yID.String(), Relation: "possible_duplicate"}}},
			map[uuid.UUID][]models.ShadowFindingSignal{xID: {{Code: "foundry.external_possible_duplicate", DetectedAt: t0}}}))
	}
	apply()
	apply()
	got, err := repo.GetFinding(ctx, ou, xID)
	require.NoError(t, err)
	require.Len(t, got.Related, 1, "applied twice, kept once")
	assert.Equal(t, "possible_duplicate", got.Related[0].Relation)
	assert.Equal(t, ShadowCorrelationSource, got.Related[0].Source)
	signals, err := repo.ListSignals(ctx, ou, xID)
	require.NoError(t, err)
	assert.Len(t, signals, 2)

	require.NoError(t, repo.ApplyCorrelation(ctx, ou, nil, nil))
	got, err = repo.GetFinding(ctx, ou, xID)
	require.NoError(t, err)
	assert.Empty(t, got.Related)
	signals, err = repo.ListSignals(ctx, ou, xID)
	require.NoError(t, err)
	assert.Len(t, signals, 1, "only the listing's own evidence stays")
}

// Deleting an agent removes it on every connection that found it, with its
// evidence and per-scan links; deleting all keeps connections and scans.
func TestShadowDeleteAgents(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	other := "ou-" + uuid.NewString()
	a := newShadowConnection(t, repo, ou, "Alpha")
	b := newShadowConnection(t, repo, ou, "Beta")
	o := newShadowConnection(t, repo, other, "Other org")
	t0 := time.Now().UTC().Truncate(time.Microsecond)
	scanA := newShadowScan(t, repo, ou)
	apply := func(ouID string, c *models.ShadowConnection, scanID uuid.UUID, ids ...string) {
		t.Helper()
		in := ShadowConnectionApply{OUID: ouID, ConnectionID: c.ID, ScanID: scanID, ScanStartedAt: t0, Complete: true}
		for _, id := range ids {
			in.Findings = append(in.Findings, agentInput(id, "Agent "+id, t0))
		}
		_, err := repo.ApplyConnectionResult(ctx, in)
		require.NoError(t, err)
	}
	apply(ou, a, scanA, "shared", "only_a")
	apply(ou, b, newShadowScan(t, repo, ou), "shared")
	apply(other, o, newShadowScan(t, repo, other), "shared")

	rows, total, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{Limit: 10})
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
	found, err = repo.DeleteFinding(ctx, ou, uuid.New())
	require.NoError(t, err)
	assert.False(t, found)

	// One delete deletes both connections' rows of the agent. Scans list
	// both, so both stay for those scans' pages, deleted and with no evidence.
	found, err = repo.DeleteFinding(ctx, ou, shared.ID)
	require.NoError(t, err)
	assert.True(t, found)
	var left int64
	require.NoError(t, db.GetDB().Raw(`SELECT COUNT(*) FROM shadow_findings WHERE ou_id = ? AND external_id = 'shared'
		AND deleted_at IS NOT NULL AND NOT present`, ou).Scan(&left).Error)
	assert.EqualValues(t, 2, left, "every row of the agent is deleted")
	require.NoError(t, db.GetDB().Raw(`SELECT COUNT(*) FROM shadow_finding_signals s JOIN shadow_findings f ON f.id = s.finding_id
		WHERE f.ou_id = ? AND f.external_id = 'shared'`, ou).Scan(&left).Error)
	assert.Zero(t, left)
	_, total, err = repo.ListFindings(ctx, ou, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, 1, total)
	_, err = repo.GetFinding(ctx, ou, shared.ID)
	assert.True(t, IsShadowNotFound(err), "a deleted agent cannot be opened")
	found, err = repo.DeleteFinding(ctx, ou, shared.ID)
	require.NoError(t, err)
	assert.False(t, found, "a deleted agent is not found again")
	_, total, err = repo.ListFindings(ctx, other, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, 1, total, "the other org's agent is kept")

	// Delete all: the org's agents are deleted, its connections and scans
	// stay. The scan's page still lists both agents, as deleted.
	n, err := repo.DeleteFindings(ctx, ou)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n, "the agent deleted already is not counted again")
	_, total, err = repo.ListFindings(ctx, ou, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	assert.Zero(t, total)
	rows, total, err = repo.ListFindings(ctx, ou, ShadowFindingFilter{ScanID: &scanA, Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, 2, total)
	for _, r := range rows {
		assert.NotNil(t, r.DeletedAt, r.ExternalID)
		assert.False(t, r.Present, r.ExternalID)
		assert.Empty(t, r.FoundBy, "no connection lists a deleted agent")
	}
	conns, err := repo.ListConnections(ctx, ou)
	require.NoError(t, err)
	assert.Len(t, conns, 2)
	_, err = repo.GetScan(ctx, ou, scanA)
	require.NoError(t, err, "scans are kept")
	n, err = repo.DeleteFindings(ctx, ou)
	require.NoError(t, err)
	assert.Zero(t, n)
	_, total, err = repo.ListFindings(ctx, other, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, 1, total, "the other org's agent is still kept")
}

// newSourceConnection records a GitHub connection, which stores no secret.
func newSourceConnection(t *testing.T, repo ShadowAgentRepository, ouID, name string) *models.ShadowConnection {
	t.Helper()
	c := &models.ShadowConnection{
		ID: uuid.New(), OUID: ouID, Name: name, Provider: models.ShadowProviderGitHub,
		Config:      models.ShadowConnectionConfig{Endpoints: map[string]string{"api": "https://api.github.com"}},
		SecretHints: map[string]string{},
	}
	require.NoError(t, repo.CreateConnection(context.Background(), c))
	t.Cleanup(func() { _, _ = repo.DeleteConnection(context.Background(), ouID, c.ID) })
	return c
}

// newPendingScan records a pending source code scan of one connection.
func newPendingScan(t *testing.T, repo ShadowAgentRepository, ouID string, connID uuid.UUID) *models.ShadowScan {
	t.Helper()
	s := &models.ShadowScan{
		ID: uuid.New(), OUID: ouID, Status: models.ShadowScanPending, ConnectionIDs: []string{connID.String()},
	}
	require.NoError(t, repo.CreatePendingScan(context.Background(), s))
	t.Cleanup(func() { db.GetDB().Exec("DELETE FROM shadow_scans WHERE id = ?", s.ID) })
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
			OUID: s.OUID, ConnectionID: c.ID, ScanID: s.ID, ScanStartedAt: s.CreatedAt, Complete: true,
			Findings: findings, UnfinishedScopes: failed,
		},
		Status: status, Result: result, FinishedAt: time.Now().UTC().Truncate(time.Microsecond),
	}
}

// A publish finishes its pending scan with the results and saves the agents
// in one transaction, marking gone only agents of repositories it finished;
// the scan then takes no second publish.
func TestShadowPublishScanResultsFinishesThePendingScan(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	c := newSourceConnection(t, repo, ou, "repos")
	t0 := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{
			codeAgentInput("a:kept", "a", t0), codeAgentInput("a:gone", "a", t0), codeAgentInput("b:agent", "b", t0),
		},
	})
	require.NoError(t, err)

	pending := newPendingScan(t, repo, ou, c.ID)
	now := time.Now().UTC()
	in := scanPublish(pending, c, []ShadowFindingInput{codeAgentInput("a:kept", "a", now)}, []string{"a"}, []string{"b"})
	bodySum := sha256.Sum256([]byte("publish body"))
	in.BodySHA256 = bodySum[:]
	n, err := repo.PublishScanResults(ctx, in)
	require.NoError(t, err)
	assert.Equal(t, 1, n)

	got, err := repo.GetScan(ctx, ou, pending.ID)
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

	rows, _, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	present := map[string]bool{}
	for _, r := range rows {
		present[r.ExternalID] = true
	}
	assert.Equal(t, map[string]bool{"a:kept": true, "b:agent": true}, present,
		"the scanned repository's missing agent is gone, the failed repository's agent stays")
	rows, _, err = repo.ListFindings(ctx, ou, ShadowFindingFilter{ScanID: &pending.ID, Limit: 10})
	require.NoError(t, err)
	assert.Len(t, rows, 1, "the scan lists the agent it published")

	_, err = repo.PublishScanResults(ctx, in)
	require.ErrorIs(t, err, utils.ErrShadowScanNotPending)
	assert.Contains(t, err.Error(), "already published")

	missing := in
	missing.Apply.ScanID = uuid.New()
	_, err = repo.PublishScanResults(ctx, missing)
	assert.True(t, IsShadowNotFound(err), "an unknown scan")
	otherOrg := in
	otherOrg.Apply.OUID = "ou-" + uuid.NewString()
	_, err = repo.PublishScanResults(ctx, otherOrg)
	assert.True(t, IsShadowNotFound(err), "another org's scan")
}

// A cancelled or superseded scan, or one an earlier version expired, takes
// no publish, and does not stop an older pending scan of the same connection
// from publishing.
func TestShadowPublishScanResultsRefusesACancelledOrExpiredScan(t *testing.T) {
	for _, msg := range []string{
		models.ShadowScanCancelledMessage, models.ShadowScanExpiredMessage,
		models.ShadowScanSupersededMessage,
	} {
		t.Run(msg, func(t *testing.T) {
			ctx := context.Background()
			repo := NewShadowAgentRepository(db.GetDB())
			ou := "ou-" + uuid.NewString()
			c := newSourceConnection(t, repo, ou, "repos")
			ended := newPendingScan(t, repo, ou, c.ID)
			now := time.Now().UTC().Truncate(time.Microsecond)
			cancelled, err := repo.CancelPendingScan(ctx, ou, ended.ID, now)
			require.NoError(t, err)
			require.True(t, cancelled)
			if msg != models.ShadowScanCancelledMessage {
				// As the scan worker of an earlier version, or a newer publish, left it.
				require.NoError(t, db.GetDB().Exec(`UPDATE shadow_scans SET results = jsonb_set(results, '{0,message}', to_jsonb(?::text))
					WHERE id = ?`, msg, ended.ID).Error)
			}

			_, err = repo.PublishScanResults(ctx, scanPublish(ended, c, nil, []string{"a"}, nil))
			if msg == models.ShadowScanSupersededMessage {
				require.ErrorIs(t, err, utils.ErrShadowScanSuperseded)
			} else {
				require.ErrorIs(t, err, utils.ErrShadowScanNotPending)
				assert.Contains(t, err.Error(), msg)
			}
			got, err := repo.GetScan(ctx, ou, ended.ID)
			require.NoError(t, err)
			assert.Equal(t, models.ShadowScanFailed, got.Status, "the result is kept")

			older := newPendingScan(t, repo, ou, c.ID)
			require.NoError(t, db.GetDB().Exec("UPDATE shadow_scans SET created_at = ? WHERE id = ?",
				got.CreatedAt.Add(-time.Minute), older.ID).Error)
			older.CreatedAt = got.CreatedAt.Add(-time.Minute)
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
	ou := "ou-" + uuid.NewString()
	c := newSourceConnection(t, repo, ou, "repos")
	other := newSourceConnection(t, repo, ou, "other repos")
	older := newPendingScan(t, repo, ou, c.ID)
	otherScan := newPendingScan(t, repo, ou, other.ID)
	newer := newPendingScan(t, repo, ou, c.ID)
	now := time.Now().UTC()

	_, err := repo.PublishScanResults(ctx, scanPublish(newer, c, []ShadowFindingInput{codeAgentInput("a:new", "a", now)},
		[]string{"a"}, nil))
	require.NoError(t, err)

	_, err = repo.PublishScanResults(ctx, scanPublish(older, c, []ShadowFindingInput{codeAgentInput("a:old", "a", now)},
		[]string{"a"}, nil))
	require.ErrorIs(t, err, utils.ErrShadowScanSuperseded)
	got, err := repo.GetScan(ctx, ou, older.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanFailed, got.Status)

	// The newer-scan rule refuses it too while it is still pending (a scan
	// recorded after the newer publish with an older time).
	require.NoError(t, db.GetDB().Exec(`UPDATE shadow_scans SET status = ?, results = '[]'::jsonb, finished_at = NULL
		WHERE id = ?`, models.ShadowScanPending, older.ID).Error)
	_, err = repo.PublishScanResults(ctx, scanPublish(older, c, []ShadowFindingInput{codeAgentInput("a:old", "a", now)},
		[]string{"a"}, nil))
	require.ErrorIs(t, err, utils.ErrShadowScanSuperseded)
	got, err = repo.GetScan(ctx, ou, older.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanPending, got.Status, "a refused publish changes nothing")
	rows, _, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{Limit: 10})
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
	ou := "ou-" + uuid.NewString()
	c := newSourceConnection(t, repo, ou, "repos")
	other := newSourceConnection(t, repo, ou, "other repos")
	oldest := newPendingScan(t, repo, ou, c.ID)
	older := newPendingScan(t, repo, ou, c.ID)
	otherScan := newPendingScan(t, repo, ou, other.ID)
	publishing := newPendingScan(t, repo, ou, c.ID)
	newer := newPendingScan(t, repo, ou, c.ID)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	for i, s := range []*models.ShadowScan{oldest, older, otherScan, publishing, newer} {
		s.CreatedAt = base.Add(time.Duration(i) * time.Minute)
		require.NoError(t, db.GetDB().Exec("UPDATE shadow_scans SET created_at = ? WHERE id = ?", s.CreatedAt, s.ID).Error)
	}

	in := scanPublish(publishing, c, nil, []string{"a"}, nil)
	_, err := repo.PublishScanResults(ctx, in)
	require.NoError(t, err)

	for _, s := range []*models.ShadowScan{oldest, older} {
		got, err := repo.GetScan(ctx, ou, s.ID)
		require.NoError(t, err)
		assert.Equal(t, models.ShadowScanFailed, got.Status)
		require.NotNil(t, got.FinishedAt)
		assert.True(t, got.FinishedAt.Equal(in.FinishedAt), "it ended when the newer scan published")
		require.Len(t, got.Results, 1)
		assert.Equal(t, models.ShadowScanConnectionResult{
			ConnectionID: c.ID.String(), ConnectionName: "repos", Provider: models.ShadowProviderGitHub,
			Outcome: models.ShadowScanFailed, Message: models.ShadowScanSupersededMessage,
			Calls: []models.ShadowScanCallResult{},
		}, got.Results[0])

		_, err = repo.PublishScanResults(ctx, scanPublish(s, c, nil, []string{"a"}, nil))
		require.ErrorIs(t, err, utils.ErrShadowScanSuperseded)
		cancelled, err := repo.CancelPendingScan(ctx, ou, s.ID, time.Now().UTC())
		require.NoError(t, err)
		assert.False(t, cancelled, "it is no longer pending")
	}
	for _, s := range []*models.ShadowScan{otherScan, newer} {
		got, err := repo.GetScan(ctx, ou, s.ID)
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
	ou := "ou-" + uuid.NewString()
	c := newSourceConnection(t, repo, ou, "repos")
	other := newSourceConnection(t, repo, ou, "other repos")
	published := newPendingScan(t, repo, ou, c.ID)
	_, err := repo.PublishScanResults(ctx, scanPublish(published, c, nil, []string{"a"}, nil))
	require.NoError(t, err)
	pending := newPendingScan(t, repo, ou, c.ID)
	otherScan := newPendingScan(t, repo, ou, other.ID)

	deleted, err := repo.DeleteConnection(ctx, ou, c.ID)
	require.NoError(t, err)
	require.True(t, deleted)

	got, err := repo.GetScan(ctx, ou, pending.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanFailed, got.Status)
	require.NotNil(t, got.FinishedAt)
	require.Len(t, got.Results, 1)
	assert.Equal(t, models.ShadowScanConnectionResult{
		ConnectionID: c.ID.String(), ConnectionName: "repos", Provider: models.ShadowProviderGitHub,
		Outcome: models.ShadowScanFailed, Message: models.ShadowScanPlatformDeletedMessage,
		Calls: []models.ShadowScanCallResult{},
	}, got.Results[0])
	got, err = repo.GetScan(ctx, ou, published.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanSucceeded, got.Status, "a finished scan keeps its result")
	got, err = repo.GetScan(ctx, ou, otherScan.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanPending, got.Status)

	// A publish that reaches the repository after the delete is told the
	// scan ended, not that it is unknown.
	_, err = repo.PublishScanResults(ctx, scanPublish(pending, c, nil, []string{"a"}, nil))
	require.ErrorIs(t, err, utils.ErrShadowScanNotPending)
	assert.Contains(t, err.Error(), models.ShadowScanPlatformDeletedMessage)
	unknown := scanPublish(pending, c, nil, []string{"a"}, nil)
	unknown.Apply.ScanID = uuid.New()
	_, err = repo.PublishScanResults(ctx, unknown)
	assert.True(t, IsShadowNotFound(err), "an unknown scan of a deleted connection")

	deleted, err = repo.DeleteConnection(ctx, ou, c.ID)
	require.NoError(t, err)
	assert.False(t, deleted, "deleted already")
	deleted, err = repo.DeleteConnection(ctx, "ou-"+uuid.NewString(), other.ID)
	require.NoError(t, err)
	assert.False(t, deleted, "another org's connection")
	got, err = repo.GetScan(ctx, ou, otherScan.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanPending, got.Status)
}

func TestShadowCreateScanRefusesAConnectionThatNoLongerExists(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	c := newShadowConnection(t, repo, ou, "OpenAI")
	gone := newShadowConnection(t, repo, ou, "Anthropic")
	deleted, err := repo.DeleteConnection(ctx, ou, gone.ID)
	require.NoError(t, err)
	require.True(t, deleted)

	s := &models.ShadowScan{
		ID: uuid.New(), OUID: ou, Status: models.ShadowScanQueued,
		ConnectionIDs: []string{c.ID.String(), gone.ID.String()},
	}
	err = repo.CreateScan(ctx, s)
	require.ErrorIs(t, err, utils.ErrInvalidInput)
	var n int64
	require.NoError(t, db.GetDB().Model(&models.ShadowScan{}).Where("ou_id = ?", ou).Count(&n).Error)
	assert.Zero(t, n, "no scan is saved")

	// Another org's connection counts as missing too.
	other := &models.ShadowScan{
		ID: uuid.New(), OUID: "ou-" + uuid.NewString(), Status: models.ShadowScanQueued,
		ConnectionIDs: []string{c.ID.String()},
	}
	require.ErrorIs(t, repo.CreateScan(ctx, other), utils.ErrInvalidInput)
}

// newCloudScan records a scan of the connections with status, removed when
// the test ends, before the connections are.
func newCloudScan(t *testing.T, repo ShadowAgentRepository, ouID, status string, connIDs ...uuid.UUID) uuid.UUID {
	t.Helper()
	ids := make([]string, 0, len(connIDs))
	for _, id := range connIDs {
		ids = append(ids, id.String())
	}
	s := &models.ShadowScan{ID: uuid.New(), OUID: ouID, Status: status, ConnectionIDs: ids}
	require.NoError(t, repo.CreateScan(context.Background(), s))
	t.Cleanup(func() { db.GetDB().Exec("DELETE FROM shadow_scans WHERE id = ?", s.ID) })
	return s.ID
}

// A queued or running scan may hold a connection's credential, so the
// connection cannot be deleted, nor its credential or endpoints changed,
// until the scan ends. A finished scan, a scan of other connections and a
// pending source code scan do not stop either.
func TestShadowConnectionLockedWhileScanned(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())

	for _, status := range []string{models.ShadowScanQueued, models.ShadowScanRunning} {
		t.Run(status+" scan blocks", func(t *testing.T) {
			ou := "ou-" + uuid.NewString()
			c := newShadowConnection(t, repo, ou, "OpenAI")
			other := newShadowConnection(t, repo, ou, "Anthropic")
			newCloudScan(t, repo, ou, status, other.ID, c.ID)

			deleted, err := repo.DeleteConnection(ctx, ou, c.ID)
			require.ErrorIs(t, err, utils.ErrShadowConnectionScanActive)
			assert.False(t, deleted)
			_, err = repo.GetConnection(ctx, ou, c.ID)
			require.NoError(t, err, "the connection is kept")

			_, err = repo.UpdateConnection(ctx, ou, c.ID, setSecret([]byte("new ciphertext")))
			require.ErrorIs(t, err, utils.ErrShadowConnectionCredentialScanActive)
			got, err := repo.GetConnection(ctx, ou, c.ID)
			require.NoError(t, err)
			assert.Equal(t, []byte("ciphertext"), got.SecretEncrypted, "the credential is kept")

			_, err = repo.UpdateConnection(ctx, ou, c.ID, rename("OpenAI renamed"))
			require.NoError(t, err, "a rename is not refused")
			got, err = repo.GetConnection(ctx, ou, c.ID)
			require.NoError(t, err)
			assert.Equal(t, "OpenAI renamed", got.Name)
		})
	}

	t.Run("a finished scan or another connection's scan does not block", func(t *testing.T) {
		ou := "ou-" + uuid.NewString()
		c := newShadowConnection(t, repo, ou, "OpenAI")
		other := newShadowConnection(t, repo, ou, "Anthropic")
		newCloudScan(t, repo, ou, models.ShadowScanSucceeded, c.ID)
		newCloudScan(t, repo, ou, models.ShadowScanFailed, c.ID)
		newCloudScan(t, repo, ou, models.ShadowScanRunning, other.ID)
		// Another org's running scan naming the same connection ID, written
		// directly: CreateScan refuses a connection of another org.
		foreign := &models.ShadowScan{
			ID: uuid.New(), OUID: "ou-" + uuid.NewString(),
			Status: models.ShadowScanRunning, ConnectionIDs: []string{c.ID.String()},
			Results: []models.ShadowScanConnectionResult{},
		}
		require.NoError(t, db.GetDB().Create(foreign).Error)
		t.Cleanup(func() { db.GetDB().Exec("DELETE FROM shadow_scans WHERE id = ?", foreign.ID) })

		_, err := repo.UpdateConnection(ctx, ou, c.ID, setSecret([]byte("new ciphertext")))
		require.NoError(t, err)
		got, err := repo.GetConnection(ctx, ou, c.ID)
		require.NoError(t, err)
		assert.Equal(t, []byte("new ciphertext"), got.SecretEncrypted)

		deleted, err := repo.DeleteConnection(ctx, ou, c.ID)
		require.NoError(t, err)
		assert.True(t, deleted)
	})

	t.Run("a pending source code scan does not block, and is failed by the delete", func(t *testing.T) {
		ou := "ou-" + uuid.NewString()
		c := newSourceConnection(t, repo, ou, "repos")
		pending := newPendingScan(t, repo, ou, c.ID)

		_, err := repo.UpdateConnection(ctx, ou, c.ID, func(u *models.ShadowConnection) (bool, error) {
			u.Config.Endpoints = map[string]string{"api": "https://api.github.com/v2"}
			return true, nil
		})
		require.NoError(t, err)

		deleted, err := repo.DeleteConnection(ctx, ou, c.ID)
		require.NoError(t, err)
		assert.True(t, deleted)
		got, err := repo.GetScan(ctx, ou, pending.ID)
		require.NoError(t, err)
		assert.Equal(t, models.ShadowScanFailed, got.Status)
		require.Len(t, got.Results, 1)
		assert.Equal(t, models.ShadowScanPlatformDeletedMessage, got.Results[0].Message)
	})

	t.Run("an update of a missing connection is not found", func(t *testing.T) {
		_, err := repo.UpdateConnection(ctx, "ou-"+uuid.NewString(), uuid.New(), setSecret([]byte("x")))
		assert.True(t, IsShadowNotFound(err))
		_, err = repo.UpdateConnection(ctx, "ou-"+uuid.NewString(), uuid.New(), rename("gone"))
		assert.True(t, IsShadowNotFound(err))
	})
}

// setSecret is an update that replaces a connection's stored secret.
func setSecret(secret []byte) func(*models.ShadowConnection) (bool, error) {
	return func(c *models.ShadowConnection) (bool, error) {
		c.SecretEncrypted = secret
		return true, nil
	}
}

// rename is an update that renames a connection.
func rename(name string) func(*models.ShadowConnection) (bool, error) {
	return func(c *models.ShadowConnection) (bool, error) {
		c.Name = name
		return false, nil
	}
}

// An update reads the connection in its own transaction, after any update
// of the connection in flight: a rename that waits for a key change starts
// from the new key and keeps it. A refused change saves nothing.
func TestShadowUpdateConnectionStartsFromTheStoredConnection(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	c := newShadowConnection(t, repo, ou, "OpenAI")

	keyRead, keyGo := make(chan struct{}), make(chan struct{})
	keyDone := make(chan error)
	go func() {
		_, err := repo.UpdateConnection(ctx, ou, c.ID, func(u *models.ShadowConnection) (bool, error) {
			close(keyRead)
			<-keyGo
			u.SecretEncrypted = []byte("new ciphertext")
			return true, nil
		})
		keyDone <- err
	}()
	<-keyRead

	var renameRead []byte
	renameDone := make(chan error)
	go func() {
		_, err := repo.UpdateConnection(ctx, ou, c.ID, func(u *models.ShadowConnection) (bool, error) {
			renameRead = u.SecretEncrypted
			u.Name = "OpenAI renamed"
			return false, nil
		})
		renameDone <- err
	}()
	select {
	case err := <-renameDone:
		t.Fatalf("the rename did not wait for the key change: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	close(keyGo)
	require.NoError(t, <-keyDone)
	require.NoError(t, <-renameDone)
	assert.Equal(t, []byte("new ciphertext"), renameRead, "the rename read the new key")

	got, err := repo.GetConnection(ctx, ou, c.ID)
	require.NoError(t, err)
	assert.Equal(t, "OpenAI renamed", got.Name)
	assert.Equal(t, []byte("new ciphertext"), got.SecretEncrypted, "the new key is kept")

	refused := errors.New("refused")
	_, err = repo.UpdateConnection(ctx, ou, c.ID, func(u *models.ShadowConnection) (bool, error) {
		u.Name = "not saved"
		return false, refused
	})
	require.ErrorIs(t, err, refused)
	got, err = repo.GetConnection(ctx, ou, c.ID)
	require.NoError(t, err)
	assert.Equal(t, "OpenAI renamed", got.Name)
}

// A pending scan older than the life of its token takes no publish with a
// scan token, and stays pending for a console upload.
func TestShadowPublishScanResultsRefusesAScanPastItsTokenLife(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	c := newSourceConnection(t, repo, ou, "repos")
	pending := newPendingScan(t, repo, ou, c.ID)
	got, err := repo.GetScan(ctx, ou, pending.ID)
	require.NoError(t, err)

	in := scanPublish(got, c, nil, []string{"a"}, nil)
	in.TokenExpiredCreatedBy = got.CreatedAt
	_, err = repo.PublishScanResults(ctx, in)
	require.ErrorIs(t, err, utils.ErrShadowScanTokenExpired)
	got, err = repo.GetScan(ctx, ou, pending.ID)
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
	ou := "ou-" + uuid.NewString()
	c := newSourceConnection(t, repo, ou, "repos")
	older := newPendingScan(t, repo, ou, c.ID)
	newer := newPendingScan(t, repo, ou, c.ID)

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

	rows, _, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	signals, err := repo.ListSignals(ctx, ou, rows[0].ID)
	require.NoError(t, err)
	require.Len(t, signals, 1, "evidence the newer scan did not see again is removed")
	assert.Equal(t, "github.d2_agent_import", signals[0].Code)
}

// Deleting the agent a finding was onboarded as unlinks it on every
// connection, so it is unmanaged and listed again (issue #2720).
func TestShadowUnlinkAgent(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou, otherOU := "ou-"+uuid.NewString(), "ou-"+uuid.NewString()
	a := newShadowConnection(t, repo, ou, "Alpha")
	b := newShadowConnection(t, repo, ou, "Beta")
	other := newShadowConnection(t, repo, otherOU, "Other")
	t0 := time.Now().UTC().Truncate(time.Microsecond)
	apply := func(org string, c *models.ShadowConnection, at time.Time, ids ...string) {
		t.Helper()
		in := ShadowConnectionApply{OUID: org, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, org), ScanStartedAt: at, Complete: true}
		for _, id := range ids {
			in.Findings = append(in.Findings, agentInput(id, "Agent "+id, at))
		}
		_, err := repo.ApplyConnectionResult(ctx, in)
		require.NoError(t, err)
	}
	findingID := func(org, externalID string) uuid.UUID {
		t.Helper()
		rows, _, err := repo.ListFindings(ctx, org, ShadowFindingFilter{Search: externalID, Limit: 10})
		require.NoError(t, err)
		require.Len(t, rows, 1)
		return rows[0].ID
	}
	apply(ou, a, t0, "agent_deleted", "agent_kept")
	apply(ou, b, t0.Add(time.Minute), "agent_deleted")
	apply(otherOU, other, t0, "agent_deleted")
	require.NoError(t, repo.OnboardFinding(ctx, ou, findingID(ou, "agent_deleted"), "default", "my-agent", "user-1", t0))
	require.NoError(t, repo.OnboardFinding(ctx, ou, findingID(ou, "agent_kept"), "default", "kept-agent", "user-1", t0))
	require.NoError(t, repo.OnboardFinding(ctx, otherOU, findingID(otherOU, "agent_deleted"), "default", "my-agent", "user-1", t0))
	sum, err := repo.Summary(ctx, ou)
	require.NoError(t, err)
	require.Equal(t, 2, sum.Onboarded)

	n, err := repo.UnlinkAgent(ctx, ou, "other-project", "my-agent")
	require.NoError(t, err)
	assert.Zero(t, n, "a link names the project too")

	n, err = repo.UnlinkAgent(ctx, ou, "default", "my-agent")
	require.NoError(t, err)
	assert.Equal(t, int64(2), n, "the agent's row on each connection")
	var stale int64
	require.NoError(t, db.GetDB().Raw(`SELECT COUNT(*) FROM shadow_findings WHERE ou_id = ? AND external_id = 'agent_deleted'
		AND (linked_project <> '' OR linked_agent <> '' OR onboarded_at IS NOT NULL OR onboarded_by <> '')`, ou).Scan(&stale).Error)
	assert.Zero(t, stale, "every connection's row is unlinked and listed again")

	off := false
	rows, _, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{Onboarded: &off, Limit: 10})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "agent_deleted", rows[0].ExternalID, "back in the unmanaged list")
	kept, err := repo.GetFinding(ctx, ou, findingID(ou, "agent_kept"))
	require.NoError(t, err)
	assert.Equal(t, "kept-agent", kept.LinkedAgent, "another agent's link is left alone")
	otherFinding, err := repo.GetFinding(ctx, otherOU, findingID(otherOU, "agent_deleted"))
	require.NoError(t, err)
	assert.Equal(t, "my-agent", otherFinding.LinkedAgent, "another org's link is left alone")
	sum, err = repo.Summary(ctx, ou)
	require.NoError(t, err)
	assert.Equal(t, 2, sum.Total)
	assert.Equal(t, 1, sum.Onboarded)

	// A connection that finds the agent later does not bring the link back.
	c := newShadowConnection(t, repo, ou, "Gamma")
	apply(ou, c, t0.Add(2*time.Minute), "agent_deleted")
	require.NoError(t, db.GetDB().Raw(`SELECT COUNT(*) FROM shadow_findings WHERE ou_id = ? AND external_id = 'agent_deleted'
		AND linked_agent <> ''`, ou).Scan(&stale).Error)
	assert.Zero(t, stale)

	n, err = repo.UnlinkAgent(ctx, ou, "default", "my-agent")
	require.NoError(t, err)
	assert.Zero(t, n, "unlinking again changes nothing")
}

// Unlinking an onboarded agent that is no longer found and that no scan lists
// removes it: nothing would show it any more.
func TestShadowUnlinkRemovesAgentNoScanLists(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	st := newShadowScanStates(t, repo)
	require.NoError(t, repo.DeleteScan(ctx, st.ou, st.scan1))
	require.NotNil(t, shadowRow(t, st.linked), "the onboarding link keeps it")

	n, err := repo.UnlinkAgent(ctx, st.ou, "default", "linked-agent")
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)
	assert.Nil(t, shadowRow(t, st.linked))
	assert.NotNil(t, shadowRow(t, st.live), "a live agent is kept")
}

// uploadedScan is a finished scan of one connection made from an inventory
// file, as the service builds it.
func uploadedScan(ou string, c *models.ShadowConnection, at time.Time) *models.ShadowScan {
	return &models.ShadowScan{
		ID: uuid.New(), OUID: ou, Status: models.ShadowScanSucceeded, ConnectionIDs: []string{c.ID.String()},
		Options: models.ShadowScanOptions{InventoryUpload: true},
		Results: []models.ShadowScanConnectionResult{{
			ConnectionID: c.ID.String(), ConnectionName: c.Name, Provider: c.Provider, Outcome: "ok",
			Calls: []models.ShadowScanCallResult{{Call: "Uploaded CSV file", Outcome: models.ShadowCallOK}},
		}},
		StartedAt: &at, FinishedAt: &at, CreatedAt: at,
	}
}

// shadowAgentsByID returns the org's present agents by external ID.
func shadowAgentsByID(t *testing.T, repo ShadowAgentRepository, ou string) map[string]models.ShadowFinding {
	t.Helper()
	rows, _, err := repo.ListFindings(context.Background(), ou, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	out := make(map[string]models.ShadowFinding, len(rows))
	for _, r := range rows {
		out[r.ExternalID] = r.ShadowFinding
	}
	return out
}

// shadowSignalCount counts the evidence of the finding id.
func shadowSignalCount(t *testing.T, ou string, id uuid.UUID) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.GetDB().Table("shadow_finding_signals").
		Where("ou_id = ? AND finding_id = ?", ou, id).Count(&n).Error)
	return n
}

// An uploaded inventory is saved as a finished scan in one go, and adds to
// the inventory, as the service saves it (never complete): an agent with a
// stored id is updated, a new id is added, and the connection's agents not in
// the file are kept with their evidence.
func TestShadowSaveUploadedScan(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	c := newShadowConnection(t, repo, ou, "inventory")
	t0 := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	first := uploadedScan(ou, c, t0)
	n, err := repo.SaveUploadedScan(ctx, first, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: first.ID, ScanStartedAt: t0, Complete: false,
		Findings: []ShadowFindingInput{agentInput("kept", "Kept", t0), agentInput("other", "Other", t0)},
	})
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	t.Cleanup(func() { db.GetDB().Exec("DELETE FROM shadow_scans WHERE ou_id = ?", ou) })

	now := time.Now().UTC().Truncate(time.Microsecond)
	second := uploadedScan(ou, c, now)
	n, err = repo.SaveUploadedScan(ctx, second, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: second.ID, ScanStartedAt: now, Complete: false,
		Findings: []ShadowFindingInput{agentInput("kept", "Kept renamed", now), agentInput("new", "New", now)},
	})
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	assert.Equal(t, 2, second.FindingsCount)

	got, err := repo.GetScan(ctx, ou, second.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanSucceeded, got.Status)
	assert.Equal(t, 2, got.FindingsCount)
	require.Len(t, got.Results, 1)
	assert.Equal(t, 2, got.Results[0].FindingsCount)
	assert.Equal(t, "Uploaded CSV file", got.Results[0].Calls[0].Call)
	require.NotNil(t, got.FinishedAt)
	assert.True(t, got.Options.InventoryUpload)
	conn, err := repo.GetConnection(ctx, ou, c.ID)
	require.NoError(t, err)
	require.NotNil(t, conn.LastUploadAt, "the connection records its last upload")
	assert.True(t, second.FinishedAt.Equal(*conn.LastUploadAt))

	// An upload is never the latest scan: it would hide a cloud scan that is
	// queued or running.
	_, err = repo.LatestScan(ctx, ou)
	assert.True(t, IsShadowNotFound(err), "uploads only")
	running := &models.ShadowScan{
		ID: uuid.New(), OUID: ou, Status: models.ShadowScanRunning, ConnectionIDs: []string{uuid.NewString()},
		Results: []models.ShadowScanConnectionResult{}, CreatedAt: now.Add(-time.Second),
		UpdatedAt: now.Add(-time.Second),
	}
	require.NoError(t, db.GetDB().Create(running).Error, "created before the upload")
	latest, err := repo.LatestScan(ctx, ou)
	require.NoError(t, err)
	assert.Equal(t, running.ID, latest.ID, "the running scan, though the upload is newer")

	agents := shadowAgentsByID(t, repo, ou)
	require.Len(t, agents, 3, "the agent not in the newest file is kept")
	assert.Equal(t, "Kept renamed", agents["kept"].DisplayName, "the same id is updated in place")
	assert.True(t, agents["kept"].LastSeenAt.Equal(now))
	assert.Equal(t, "New", agents["new"].DisplayName, "a new id is added")
	assert.Equal(t, "Other", agents["other"].DisplayName)
	assert.True(t, agents["other"].LastSeenAt.Equal(t0), "the agent not in the file is left as it was")
	assert.Equal(t, int64(1), shadowSignalCount(t, ou, agents["other"].ID), "and keeps its evidence")
	rows, _, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{ScanID: &second.ID, Limit: 10})
	require.NoError(t, err)
	assert.Len(t, rows, 2, "the scan lists its agents")

	// An upload that started before the newest one finished, but locked the
	// connection after it, is saved too: it is moved after the newest one,
	// and both files' agents are present.
	stale := uploadedScan(ou, c, now.Add(-time.Minute))
	_, err = repo.SaveUploadedScan(ctx, stale, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: stale.ID, ScanStartedAt: now.Add(-time.Minute), Complete: false,
		Findings: []ShadowFindingInput{agentInput("late", "Late", now.Add(-time.Minute))},
	})
	require.NoError(t, err)
	assert.True(t, stale.CreatedAt.After(now), "moved after the newest upload")
	_, err = repo.GetScan(ctx, ou, stale.ID)
	require.NoError(t, err)
	agents = shadowAgentsByID(t, repo, ou)
	assert.Len(t, agents, 4, "the agents of both files, and the one only the first listed")
	for _, id := range []string{"kept", "new", "late"} {
		assert.Contains(t, agents, id)
	}
	conn, err = repo.GetConnection(ctx, ou, c.ID)
	require.NoError(t, err)
	assert.True(t, stale.FinishedAt.Equal(*conn.LastUploadAt), "the upload saved last sets the time")

	// An agent an earlier upload (before uploads added to the inventory)
	// marked as gone is listed again when a file has its id.
	require.NoError(t, db.GetDB().Exec(`UPDATE shadow_findings SET present = FALSE
		WHERE ou_id = ? AND external_id = 'other'`, ou).Error)
	require.NotContains(t, shadowAgentsByID(t, repo, ou), "other")
	older := uploadedScan(ou, c, now.Add(30*time.Second))
	_, err = repo.SaveUploadedScan(ctx, older, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: older.ID, ScanStartedAt: now.Add(30 * time.Second), Complete: false,
		Findings: []ShadowFindingInput{agentInput("other", "Other", now.Add(30*time.Second))},
	})
	require.NoError(t, err)
	assert.Len(t, shadowAgentsByID(t, repo, ou), 4, "the gone agent is back, and none is marked as gone")

	otherOrg := uploadedScan("ou-"+uuid.NewString(), c, time.Now().UTC())
	_, err = repo.SaveUploadedScan(ctx, otherOrg, ShadowConnectionApply{
		OUID: otherOrg.OUID, ConnectionID: c.ID, ScanID: otherOrg.ID, ScanStartedAt: time.Now().UTC(), Complete: false,
	})
	assert.True(t, IsShadowNotFound(err), "another org's connection")
}

// Two uploads saved in the same microsecond: the second is moved after the
// first, updates the agent it lists, and keeps the one it does not, each
// with its evidence.
func TestShadowSaveUploadedScanSameMicrosecond(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	c := newShadowConnection(t, repo, ou, "inventory")
	t.Cleanup(func() { db.GetDB().Exec("DELETE FROM shadow_scans WHERE ou_id = ?", ou) })
	at := time.Now().UTC().Truncate(time.Microsecond)
	first := uploadedScan(ou, c, at)
	_, err := repo.SaveUploadedScan(ctx, first, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: first.ID, ScanStartedAt: at, Complete: false,
		Findings: []ShadowFindingInput{agentInput("kept", "Kept", at), agentInput("other", "Other", at)},
	})
	require.NoError(t, err)

	second := uploadedScan(ou, c, at)
	_, err = repo.SaveUploadedScan(ctx, second, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: second.ID, ScanStartedAt: at, Complete: false,
		Findings: []ShadowFindingInput{agentInput("kept", "Kept renamed", at)},
	})
	require.NoError(t, err)
	assert.True(t, second.CreatedAt.After(at), "moved after the first upload")

	agents := shadowAgentsByID(t, repo, ou)
	require.Len(t, agents, 2, "the agent not in the second file is kept")
	assert.Equal(t, "Kept renamed", agents["kept"].DisplayName)
	assert.True(t, agents["kept"].LastSeenAt.After(at), "seen after the first upload")
	for id, a := range agents {
		assert.Equal(t, int64(1), shadowSignalCount(t, ou, a.ID), "%s keeps its evidence", id)
	}
}

// inventoryInput is an agent of an uploaded file in the format named by
// source, e.g. "Uploaded CSV file".
func inventoryInput(externalID, name, source string, at time.Time, attrs map[string]any) ShadowFindingInput {
	in := agentInput(externalID, name, at)
	in.Finding.Attributes = attrs
	in.Signals = []models.ShadowFindingSignal{{Code: "custom.agent", Source: source, DetectedAt: at}}
	return in
}

// An agent a CSV file listed and a JSON file lists again keeps only the JSON
// file's evidence (and its correlation evidence); an agent only the first
// file listed keeps its own.
func TestShadowSaveUploadedScanReplacesListedAgentsEvidence(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	c := newShadowConnection(t, repo, ou, "inventory")
	t.Cleanup(func() { db.GetDB().Exec("DELETE FROM shadow_scans WHERE ou_id = ?", ou) })
	t0 := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	csvScan := uploadedScan(ou, c, t0)
	_, err := repo.SaveUploadedScan(ctx, csvScan, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: csvScan.ID, ScanStartedAt: t0, Complete: false,
		Findings: []ShadowFindingInput{
			inventoryInput("a", "A", "Uploaded CSV file", t0, map[string]any{"description": "Answers questions."}),
			inventoryInput("b", "B", "Uploaded CSV file", t0, nil),
		},
	})
	require.NoError(t, err)
	agents := shadowAgentsByID(t, repo, ou)
	require.Len(t, agents, 2)
	require.NoError(t, db.GetDB().Exec(`INSERT INTO shadow_finding_signals
		(ou_id, finding_id, code, source, detected_at) VALUES (?, ?, 'foundry.external_possible_duplicate', ?, ?)`,
		ou, agents["a"].ID, ShadowCorrelationSource, t0).Error)
	assert.Equal(t, "Answers questions.", agents["a"].Attributes["description"])

	now := time.Now().UTC().Truncate(time.Microsecond)
	jsonScan := uploadedScan(ou, c, now)
	_, err = repo.SaveUploadedScan(ctx, jsonScan, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: jsonScan.ID, ScanStartedAt: now, Complete: false,
		Findings: []ShadowFindingInput{inventoryInput("a", "A", "Uploaded JSON file", now, nil)},
	})
	require.NoError(t, err)

	var sources []string
	require.NoError(t, db.GetDB().Table("shadow_finding_signals").
		Where("ou_id = ? AND finding_id = ? AND source <> ?", ou, agents["a"].ID, ShadowCorrelationSource).
		Pluck("source", &sources).Error)
	assert.Equal(t, []string{"Uploaded JSON file"}, sources, "only the newest file's evidence")
	assert.Equal(t, int64(2), shadowSignalCount(t, ou, agents["a"].ID), "the correlation evidence is kept")
	assert.Equal(t, int64(1), shadowSignalCount(t, ou, agents["b"].ID), "an agent not in the file keeps its evidence")

	// A file that lists the agent without a description clears it: the
	// stored fields are the newest file's.
	agents = shadowAgentsByID(t, repo, ou)
	require.Len(t, agents, 2)
	assert.NotContains(t, agents["a"].Attributes, "description")
}

// A pending scan is created only while its connection exists. One created
// while a delete of the connection holds it waits for the delete, and then
// finds no connection, so no pending scan is left for a deleted platform.
func TestShadowCreatePendingScan(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	c := newSourceConnection(t, repo, ou, "repos")

	s := newPendingScan(t, repo, ou, c.ID)
	got, err := repo.GetScan(ctx, ou, s.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanPending, got.Status)
	assert.False(t, got.CreatedAt.IsZero())
	assert.Empty(t, got.ScanTokenSHA256, "a scan created without a token has no token hash")

	hash := sha256.Sum256([]byte("scan-token"))
	withToken := &models.ShadowScan{
		ID: uuid.New(), OUID: ou, Status: models.ShadowScanPending,
		ConnectionIDs: []string{c.ID.String()}, ScanTokenSHA256: hash[:],
	}
	require.NoError(t, repo.CreatePendingScan(ctx, withToken))
	got, err = repo.GetScan(ctx, ou, withToken.ID)
	require.NoError(t, err)
	assert.Equal(t, hash[:], got.ScanTokenSHA256, "the token hash is stored with the scan")
	sum, err := repo.GetScanTokenSHA256(ctx, ou, withToken.ID)
	require.NoError(t, err)
	assert.Equal(t, hash[:], sum, "the token hash alone is read")
	sum, err = repo.GetScanTokenSHA256(ctx, ou, s.ID)
	require.NoError(t, err)
	assert.Empty(t, sum)
	_, err = repo.GetScanTokenSHA256(ctx, "ou-"+uuid.NewString(), withToken.ID)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound, "the scan of another org")
	_, err = repo.GetScanTokenSHA256(ctx, ou, uuid.New())
	require.ErrorIs(t, err, gorm.ErrRecordNotFound, "an unknown scan")

	other := &models.ShadowScan{
		ID: uuid.New(), OUID: "ou-" + uuid.NewString(), Status: models.ShadowScanPending,
		ConnectionIDs: []string{c.ID.String()},
	}
	assert.True(t, IsShadowNotFound(repo.CreatePendingScan(ctx, other)), "another org's connection")
	missing := &models.ShadowScan{
		ID: uuid.New(), OUID: ou, Status: models.ShadowScanPending,
		ConnectionIDs: []string{uuid.NewString()},
	}
	assert.True(t, IsShadowNotFound(repo.CreatePendingScan(ctx, missing)), "an unknown connection")

	// A delete holds the connection, as DeleteConnection does.
	tx := db.GetDB().Begin()
	require.NoError(t, tx.Error)
	defer tx.Rollback()
	require.NoError(t, tx.Exec(`SELECT 1 FROM shadow_connections WHERE id = ? FOR UPDATE`, c.ID).Error)
	racing := &models.ShadowScan{
		ID: uuid.New(), OUID: ou, Status: models.ShadowScanPending,
		ConnectionIDs: []string{c.ID.String()},
	}
	done := make(chan error, 1)
	go func() { done <- repo.CreatePendingScan(ctx, racing) }()
	select {
	case err := <-done:
		t.Fatalf("the create did not wait for the delete: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	require.NoError(t, tx.Exec(`DELETE FROM shadow_connections WHERE id = ?`, c.ID).Error)
	require.NoError(t, tx.Commit().Error)
	select {
	case err := <-done:
		assert.True(t, IsShadowNotFound(err), "the connection was deleted meanwhile: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the create never finished")
	}
	_, err = repo.GetScan(ctx, ou, racing.ID)
	assert.True(t, IsShadowNotFound(err), "no pending scan was left")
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
// link to the scan, in a few statements.
func TestShadowPublishScanResultsWritesALargeScanInBatches(t *testing.T) {
	ctx := context.Background()
	counter := &statementCounter{Interface: logger.Discard}
	repo := NewShadowAgentRepository(db.GetDB().Session(&gorm.Session{Logger: counter}))
	ou := "ou-" + uuid.NewString()
	c := newSourceConnection(t, repo, ou, "repos")
	pending := newPendingScan(t, repo, ou, c.ID)
	now := time.Now().UTC().Truncate(time.Microsecond)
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
	assert.Less(t, counter.n.Load(), int64(200), "statements")
	t.Logf("%d agents with %d evidence each written in %d statements", agents, evidence, counter.n.Load())

	count := func(query string, args ...any) int64 {
		t.Helper()
		var n int64
		require.NoError(t, db.GetDB().Raw(query, args...).Scan(&n).Error)
		return n
	}
	assert.EqualValues(t, agents, count(`SELECT COUNT(*) FROM shadow_findings WHERE ou_id = ? AND connection_id = ? AND present`, ou, c.ID))
	assert.EqualValues(t, agents, count(`SELECT COUNT(*) FROM shadow_findings WHERE ou_id = ? AND connection_id = ?`, ou, c.ID))
	assert.EqualValues(t, agents*evidence, count(`SELECT COUNT(*) FROM shadow_finding_signals s JOIN shadow_findings f ON f.id = s.finding_id
		WHERE f.ou_id = ? AND f.connection_id = ?`, ou, c.ID))
	assert.EqualValues(t, agents, count(`SELECT COUNT(*) FROM shadow_scan_findings WHERE ou_id = ? AND scan_id = ?`, ou, pending.ID))
	got, err := repo.GetScan(ctx, ou, pending.ID)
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
	ou := "ou-" + uuid.NewString()
	a := newShadowConnection(t, repo, ou, "Alpha")
	b := newShadowConnection(t, repo, ou, "Beta")
	t0 := time.Now().UTC().Truncate(time.Microsecond)
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: a.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_dup", "Dup", t0)},
	})
	require.NoError(t, err)
	rows, _, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.NoError(t, repo.OnboardFinding(ctx, ou, rows[0].ID, "default", "dup-agent", "user-1", t0))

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
		OUID: ou, ConnectionID: b.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t1, Complete: true,
		Findings: []ShadowFindingInput{first, agentInput("agent_other", "Other", t1), second},
	})
	require.NoError(t, err)
	assert.Equal(t, 3, n, "every agent listed counts, as before")

	var got []models.ShadowFinding
	require.NoError(t, db.GetDB().Where("ou_id = ? AND connection_id = ?", ou, b.ID).Order("external_id").Find(&got).Error)
	require.Len(t, got, 2)
	dup := got[0]
	assert.Equal(t, "agent_dup", dup.ExternalID)
	assert.Equal(t, "Second name", dup.DisplayName, "the later listing wins")
	require.NotNil(t, dup.ProviderCreatedAt)
	assert.True(t, created.Equal(*dup.ProviderCreatedAt), "a later listing without a creation time keeps the earlier one")
	assert.Equal(t, "dup-agent", dup.LinkedAgent, "the agent onboarded through another connection stays onboarded")
	assert.Equal(t, "user-1", dup.OnboardedBy)
	assert.Empty(t, got[1].LinkedAgent)
	signals, err := repo.ListSignals(ctx, ou, dup.ID)
	require.NoError(t, err)
	observed := map[string]any{}
	for _, s := range signals {
		observed[s.Code] = s.Observed["seen"]
	}
	assert.Equal(t, map[string]any{"openai.agent_object": "third", "openai.extra": nil}, observed,
		"both listings' evidence, the later of the same code and source winning")
}

// partPublish is part n of parts of the run "run-1" of a scan command's
// results for s: findings in repository a, the same coverage in every part,
// and body naming the request body.
func partPublish(s *models.ShadowScan, c *models.ShadowConnection, findings []ShadowFindingInput,
	n, parts int, body string,
) ShadowScanPublish {
	in := scanPublish(s, c, findings, []string{"a"}, nil)
	bodySum, coverage := sha256.Sum256([]byte(body)), sha256.Sum256([]byte("coverage"))
	in.Part = &ShadowScanPartPublish{
		Part: n, Parts: parts, ResultsID: "run-1", CoverageSHA256: coverage[:], BodySHA256: bodySum[:],
	}
	return in
}

// shadowScanPartCount counts the parts the scan id has received.
func shadowScanPartCount(t *testing.T, id uuid.UUID) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.GetDB().Table("shadow_scan_parts").Where("scan_id = ?", id).Count(&n).Error)
	return n
}

// Results in parts are saved part by part, in any order, and the scan
// finishes with its last part: only then are agents marked as gone. The
// agents earlier parts saved are kept, and an agent no part listed is gone.
func TestShadowPublishScanResultsInParts(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	c := newSourceConnection(t, repo, ou, "repos")
	t0 := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{codeAgentInput("a:old", "a", t0), codeAgentInput("a:1", "a", t0)},
	})
	require.NoError(t, err)

	// The scan as stored: its creation time is when its agents were seen,
	// as the service dates them.
	pending, err := repo.GetScan(ctx, ou, newPendingScan(t, repo, ou, c.ID).ID)
	require.NoError(t, err)
	at := pending.CreatedAt
	part := func(n int, ids ...string) ShadowScanPublish {
		var findings []ShadowFindingInput
		for _, id := range ids {
			findings = append(findings, codeAgentInput(id, "a", at))
		}
		return partPublish(pending, c, findings, n, 3, fmt.Sprintf("body-%d", n))
	}

	n, err := repo.PublishScanResults(ctx, part(2, "a:2", "a:2b"))
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	got, err := repo.GetScan(ctx, ou, pending.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanPending, got.Status, "the scan waits for its other parts")
	assert.Equal(t, 1, got.PartsReceived)
	require.NotNil(t, got.PartsTotal)
	assert.Equal(t, 3, *got.PartsTotal)
	require.NotNil(t, got.ResultsID)
	assert.Equal(t, "run-1", *got.ResultsID)
	assert.Equal(t, 2, got.FindingsCount)
	assert.Nil(t, got.FinishedAt)
	assert.Contains(t, shadowAgentsByID(t, repo, ou), "a:old", "no agent is marked gone while parts are missing")

	// A repeat writes nothing; another body for the part, or a part of
	// another run, is refused.
	n, err = repo.PublishScanResults(ctx, part(2, "a:2", "a:2b"))
	require.NoError(t, err)
	assert.Zero(t, n)
	changed := part(2, "a:2")
	changed.Part.BodySHA256 = []byte("another body hash, 32 bytes long")
	_, err = repo.PublishScanResults(ctx, changed)
	require.ErrorIs(t, err, utils.ErrShadowScanPartConflict)
	otherRun := part(1, "a:1")
	otherRun.Part.ResultsID = "run-2"
	_, err = repo.PublishScanResults(ctx, otherRun)
	require.ErrorIs(t, err, utils.ErrShadowScanPartMismatch)
	_, err = repo.PublishScanResults(ctx, scanPublish(pending, c, nil, []string{"a"}, nil))
	require.ErrorIs(t, err, utils.ErrShadowScanPartMismatch, "results in one body do not mix with parts")

	_, err = repo.PublishScanResults(ctx, part(1, "a:1"))
	require.NoError(t, err)
	got, err = repo.GetScan(ctx, ou, pending.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanPending, got.Status)
	assert.Equal(t, 2, got.PartsReceived)
	assert.Equal(t, 3, got.FindingsCount)

	_, err = repo.PublishScanResults(ctx, part(3, "a:3"))
	require.NoError(t, err)
	got, err = repo.GetScan(ctx, ou, pending.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanSucceeded, got.Status, "the last part finishes the scan")
	assert.Equal(t, 3, got.PartsReceived)
	assert.Equal(t, 4, got.FindingsCount)
	require.NotNil(t, got.FinishedAt)
	require.Len(t, got.Results, 1)
	assert.Equal(t, 4, got.Results[0].FindingsCount)
	assert.Nil(t, got.PublishBodySHA256)

	agents := shadowAgentsByID(t, repo, ou)
	assert.NotContains(t, agents, "a:old", "an agent no part listed is gone")
	for _, id := range []string{"a:1", "a:2", "a:2b", "a:3"} {
		require.Contains(t, agents, id, "the agents of every part are kept")
		assert.Equal(t, int64(1), shadowSignalCount(t, ou, agents[id].ID), "and so is their evidence")
	}
	rows, _, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{ScanID: &pending.ID, Limit: 10})
	require.NoError(t, err)
	assert.Len(t, rows, 4, "the scan lists every part's agents")

	// A repeat of a part after the scan finished writes nothing.
	n, err = repo.PublishScanResults(ctx, part(1, "a:1"))
	require.NoError(t, err)
	assert.Zero(t, n)
	_, err = repo.PublishScanResults(ctx, scanPublish(pending, c, nil, []string{"a"}, nil))
	require.ErrorIs(t, err, utils.ErrShadowScanNotPending)

	list, _, err := repo.ListScans(ctx, ou, 10, 0)
	require.NoError(t, err)
	for _, s := range list {
		if s.ID == pending.ID {
			assert.Equal(t, 3, s.PartsReceived, "the scan list counts the parts")
		}
	}
	part3, err := repo.GetScanPart(ctx, ou, pending.ID, 3)
	require.NoError(t, err)
	assert.Equal(t, 1, part3.FindingsCount)
	_, err = repo.GetScanPart(ctx, ou, pending.ID, 4)
	assert.True(t, IsShadowNotFound(err))

	require.NoError(t, repo.DeleteScan(ctx, ou, pending.ID))
	assert.Zero(t, shadowScanPartCount(t, pending.ID), "parts go with their scan")
}

// A scan missing a part marks nothing as gone, and cancelling it keeps every
// agent. Deleting its connection deletes its parts.
func TestShadowPublishScanResultsMissingPartMarksNothing(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	c := newSourceConnection(t, repo, ou, "repos")
	t0 := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{codeAgentInput("a:old", "a", t0)},
	})
	require.NoError(t, err)
	pending, err := repo.GetScan(ctx, ou, newPendingScan(t, repo, ou, c.ID).ID)
	require.NoError(t, err)

	_, err = repo.PublishScanResults(ctx,
		partPublish(pending, c, []ShadowFindingInput{codeAgentInput("a:1", "a", pending.CreatedAt)}, 1, 2, "body-1"))
	require.NoError(t, err)
	cancelled, err := repo.CancelPendingScan(ctx, ou, pending.ID, time.Now().UTC())
	require.NoError(t, err)
	require.True(t, cancelled)
	agents := shadowAgentsByID(t, repo, ou)
	assert.Contains(t, agents, "a:old", "a scan missing a part marks nothing as gone")
	assert.Contains(t, agents, "a:1")
	_, err = repo.PublishScanResults(ctx,
		partPublish(pending, c, []ShadowFindingInput{codeAgentInput("a:2", "a", pending.CreatedAt)}, 2, 2, "body-2"))
	require.ErrorIs(t, err, utils.ErrShadowScanNotPending, "a cancelled scan takes no more parts")

	assert.EqualValues(t, 1, shadowScanPartCount(t, pending.ID))
	deleted, err := repo.DeleteConnection(ctx, ou, c.ID)
	require.NoError(t, err)
	require.True(t, deleted)
	assert.Zero(t, shadowScanPartCount(t, pending.ID), "the parts go with the connection")
}

// The stored agents count every finding row of the organization: one per
// connection that found an agent, present or not, and none of another
// organization's.
func TestShadowCountStoredFindings(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou, other := "ou-"+uuid.NewString(), "ou-"+uuid.NewString()

	n, err := repo.CountStoredFindings(ctx, ou)
	require.NoError(t, err)
	assert.Zero(t, n, "an organization with no agents")

	a := newShadowConnection(t, repo, ou, "a")
	b := newShadowConnection(t, repo, ou, "b")
	t0 := time.Now().UTC().Truncate(time.Microsecond)
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: a.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_1", "Bot", t0), agentInput("agent_2", "Helper", t0)},
	})
	require.NoError(t, err)
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: b.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_1", "Bot", t0)},
	})
	require.NoError(t, err)
	c := newShadowConnection(t, repo, other, "c")
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: other, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, other), ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_9", "Other", t0)},
	})
	require.NoError(t, err)

	n, err = repo.CountStoredFindings(ctx, ou)
	require.NoError(t, err)
	assert.EqualValues(t, 3, n, "agent_1 is stored once for each connection that found it")

	// A complete listing without agent_2 marks it gone; it is still stored.
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: a.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0.Add(time.Hour),
		Complete: true, Findings: []ShadowFindingInput{agentInput("agent_1", "Bot", t0.Add(time.Hour))},
	})
	require.NoError(t, err)
	_, total, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	require.Equal(t, 1, total, "agent_2 is no longer listed")
	n, err = repo.CountStoredFindings(ctx, ou)
	require.NoError(t, err)
	assert.EqualValues(t, 3, n, "a gone agent still counts")

	n, err = repo.CountStoredFindings(ctx, other)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)

	// Deleted agents the scans still list keep a short record, which still
	// counts. Clearing the scans removes them and frees the room.
	_, err = repo.DeleteFindings(ctx, ou)
	require.NoError(t, err)
	n, err = repo.CountStoredFindings(ctx, ou)
	require.NoError(t, err)
	assert.EqualValues(t, 3, n, "a deleted agent a scan lists still counts")
	_, err = repo.DeleteFinishedScans(ctx, ou)
	require.NoError(t, err)
	n, err = repo.CountStoredFindings(ctx, ou)
	require.NoError(t, err)
	assert.Zero(t, n)

	// The count runs on an index that starts with ou_id.
	var onOrg int64
	require.NoError(t, db.GetDB().Raw(`SELECT COUNT(*) FROM pg_indexes
		WHERE tablename = 'shadow_findings' AND indexdef LIKE '%(ou_id, %'`).Scan(&onOrg).Error)
	assert.Positive(t, onOrg)
}

// finishedScan records a scan of the connections with status, finished at
// done, whose result for each connection has outcome.
func finishedScan(t *testing.T, ou, status, outcome string, done time.Time, connIDs ...uuid.UUID) uuid.UUID {
	t.Helper()
	s := &models.ShadowScan{
		ID: uuid.New(), OUID: ou, Status: status, Options: models.ShadowScanOptions{},
		CreatedAt: done.Add(-time.Minute), UpdatedAt: done, FinishedAt: &done,
	}
	for _, id := range connIDs {
		s.ConnectionIDs = append(s.ConnectionIDs, id.String())
		s.Results = append(s.Results, models.ShadowScanConnectionResult{
			ConnectionID: id.String(), Outcome: outcome, Calls: []models.ShadowScanCallResult{},
		})
	}
	if status == models.ShadowScanPending || status == models.ShadowScanRunning {
		s.FinishedAt = nil
	}
	require.NoError(t, db.GetDB().Create(s).Error)
	return s.ID
}

func shadowScanIDs(t *testing.T, ou string) []uuid.UUID {
	t.Helper()
	var ids []uuid.UUID
	require.NoError(t, db.GetDB().Raw(`SELECT id FROM shadow_scans WHERE ou_id = ?`, ou).Scan(&ids).Error)
	return ids
}

// PruneScans keeps the newest finished scans of each connection, the
// connection's newest complete scan, a scan still among the newest of
// another connection it lists, and every scan that has not finished. What it
// deletes goes with its per-scan agent list and parts; live agents stay, and
// no agent points at a deleted scan.
func TestShadowPruneScans(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	a := newShadowConnection(t, repo, ou, "a")
	b := newShadowConnection(t, repo, ou, "b")
	c := newShadowConnection(t, repo, ou, "c")
	t.Cleanup(func() { db.GetDB().Exec("DELETE FROM shadow_scans WHERE ou_id = ?", ou) })
	t0 := time.Now().UTC().Truncate(time.Microsecond).Add(-24 * time.Hour)
	at := func(h int) time.Time { return t0.Add(time.Duration(h) * time.Hour) }
	const ok, failed = models.ShadowCallOK, models.ShadowScanFailed

	completeOld := finishedScan(t, ou, models.ShadowScanSucceeded, ok, at(1), a.ID)
	lastSeen := finishedScan(t, ou, models.ShadowScanFailed, failed, at(2), a.ID)
	oldest := finishedScan(t, ou, models.ShadowScanFailed, failed, at(3), a.ID)
	shared := finishedScan(t, ou, models.ShadowScanPartial, failed, at(4), a.ID, b.ID)
	newer := finishedScan(t, ou, models.ShadowScanFailed, failed, at(5), a.ID)
	newest := finishedScan(t, ou, models.ShadowScanFailed, failed, at(6), a.ID)
	pending := finishedScan(t, ou, models.ShadowScanPending, "", at(0), a.ID)
	running := finishedScan(t, ou, models.ShadowScanRunning, "", at(0), a.ID)
	var otherSource []uuid.UUID
	for h := 1; h <= 4; h++ {
		otherSource = append(otherSource, finishedScan(t, ou, models.ShadowScanFailed, failed, at(h), c.ID))
	}
	otherOrg := "ou-" + uuid.NewString()
	t.Cleanup(func() { db.GetDB().Exec("DELETE FROM shadow_scans WHERE ou_id = ?", otherOrg) })
	otherOrgScans := []uuid.UUID{
		finishedScan(t, otherOrg, models.ShadowScanFailed, failed, at(1), a.ID),
		finishedScan(t, otherOrg, models.ShadowScanFailed, failed, at(2), a.ID),
		finishedScan(t, otherOrg, models.ShadowScanFailed, failed, at(3), a.ID),
	}

	// agent_1 was seen by oldest, then by newer; agent_2 last by lastSeen.
	apply := func(scanID uuid.UUID, h int, id string) {
		t.Helper()
		_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
			OUID: ou, ConnectionID: a.ID, ScanID: scanID, ScanStartedAt: at(h),
			Findings: []ShadowFindingInput{agentInput(id, id, at(h))},
		})
		require.NoError(t, err)
	}
	apply(lastSeen, 2, "agent_2")
	apply(oldest, 3, "agent_1")
	apply(newer, 5, "agent_1")
	require.NoError(t, db.GetDB().Create(&models.ShadowScanPart{
		OUID: ou, ScanID: oldest, Part: 1, BodySHA256: []byte("sum"), ReceivedAt: at(3),
	}).Error)
	before, _, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)

	n, err := repo.PruneScans(ctx, ou, []uuid.UUID{a.ID}, 2)
	require.NoError(t, err)
	assert.EqualValues(t, 2, n)
	assert.ElementsMatch(t, append([]uuid.UUID{
		completeOld, shared, newer, newest, pending, running,
	}, otherSource...), shadowScanIDs(t, ou), "only the oldest scans went")
	assert.ElementsMatch(t, otherOrgScans, shadowScanIDs(t, otherOrg), "another org's scans stay")

	var links, parts int64
	require.NoError(t, db.GetDB().Raw(`SELECT COUNT(*) FROM shadow_scan_findings WHERE scan_id = ?`, oldest).
		Scan(&links).Error)
	require.NoError(t, db.GetDB().Raw(`SELECT COUNT(*) FROM shadow_scan_parts WHERE scan_id = ?`, oldest).
		Scan(&parts).Error)
	assert.Zero(t, links, "the per-scan agent list went with the scan")
	assert.Zero(t, parts, "the parts went with the scan")
	for i := range before {
		if before[i].LastScanID != nil && *before[i].LastScanID == lastSeen {
			before[i].LastScanID = nil
		}
	}
	after, _, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, before, after, "the agents stay, and none points at a deleted scan")

	n, err = repo.PruneScans(ctx, ou, []uuid.UUID{a.ID}, 2)
	require.NoError(t, err)
	assert.Zero(t, n, "nothing more to delete")

	// Once b has newer scans, the shared scan is past b's newest too.
	finishedScan(t, ou, models.ShadowScanFailed, failed, at(7), b.ID)
	finishedScan(t, ou, models.ShadowScanFailed, failed, at(8), b.ID)
	n, err = repo.PruneScans(ctx, ou, []uuid.UUID{a.ID}, 2)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)
	assert.NotContains(t, shadowScanIDs(t, ou), shared)
	assert.Contains(t, shadowScanIDs(t, ou), completeOld, "the newest complete scan of a stays")

	// A newer complete scan of a lets the old one go, with newer, now past
	// the newest two.
	finishedScan(t, ou, models.ShadowScanSucceeded, ok, at(9), a.ID)
	n, err = repo.PruneScans(ctx, ou, []uuid.UUID{a.ID}, 2)
	require.NoError(t, err)
	assert.EqualValues(t, 2, n)
	assert.NotContains(t, shadowScanIDs(t, ou), completeOld)
	assert.NotContains(t, shadowScanIDs(t, ou), newer)
	assert.Contains(t, shadowAgentsByID(t, repo, ou), "agent_1", "a live agent stays")
	assert.Nil(t, shadowAgentsByID(t, repo, ou)["agent_1"].LastScanID, "nothing points at a deleted scan")
	assert.Contains(t, shadowScanIDs(t, ou), pending, "a pending scan is never deleted")
	assert.Contains(t, shadowScanIDs(t, ou), running, "a running scan is never deleted")
	for _, id := range otherSource {
		assert.Contains(t, shadowScanIDs(t, ou), id, "only the scans of the connections named go")
	}
}

// One PruneScans call deletes at most shadowPruneBatch scans; the next call
// deletes more.
func TestShadowPruneScansDeletesABatchAtATime(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	a := newShadowConnection(t, repo, ou, "a")
	t.Cleanup(func() { db.GetDB().Exec("DELETE FROM shadow_scans WHERE ou_id = ?", ou) })
	t0 := time.Now().UTC().Truncate(time.Microsecond).Add(-24 * time.Hour)
	for h := 0; h < shadowPruneBatch+3; h++ {
		finishedScan(t, ou, models.ShadowScanFailed, models.ShadowScanFailed, t0.Add(time.Duration(h)*time.Minute), a.ID)
	}
	n, err := repo.PruneScans(ctx, ou, []uuid.UUID{a.ID}, 1)
	require.NoError(t, err)
	assert.EqualValues(t, shadowPruneBatch, n)
	n, err = repo.PruneScans(ctx, ou, []uuid.UUID{a.ID}, 1)
	require.NoError(t, err)
	assert.EqualValues(t, 2, n)
	assert.Len(t, shadowScanIDs(t, ou), 1, "the newest scan is kept")
}

// shadowRow reads the finding id as stored, whatever its state, or nil when
// it was removed.
func shadowRow(t *testing.T, id uuid.UUID) *models.ShadowFinding {
	t.Helper()
	var rows []models.ShadowFinding
	require.NoError(t, db.GetDB().Where("id = ?", id).Find(&rows).Error)
	if len(rows) == 0 {
		return nil
	}
	return &rows[0]
}

// assertShadowMinimal checks that a finding that is no longer live keeps only
// its identity, name, scope, sightings and reviewedBy attribute, and no
// evidence.
func assertShadowMinimal(t *testing.T, ou string, f *models.ShadowFinding) {
	t.Helper()
	require.NotNil(t, f)
	assert.False(t, f.Present)
	assert.NotEmpty(t, f.DisplayName, "the name is kept")
	assert.NotEmpty(t, f.Scope, "the scope is kept")
	assert.Empty(t, f.State)
	assert.Equal(t, models.ShadowOwnerHint{}, f.OwnerHint)
	for k := range f.Attributes {
		assert.Equal(t, "reviewedBy", k, "only reviewedBy is kept")
	}
	assert.Empty(t, f.Related)
	assert.Nil(t, f.ProviderCreatedAt)
	assert.Zero(t, shadowSignalCount(t, ou, f.ID), "no evidence")
}

// richAgentInput is an agent with an owner, a creation time and attributes.
func richAgentInput(externalID, name string, at time.Time) ShadowFindingInput {
	in := agentInput(externalID, name, at)
	created := at.Add(-24 * time.Hour)
	in.Finding.ProviderCreatedAt = &created
	in.Finding.OwnerHint = models.ShadowOwnerHint{Name: "Ann", Email: "ann@example.com"}
	return in
}

// An agent a complete listing no longer returns keeps only its name, scope,
// sightings and onboarding link, and loses its evidence (correlation's too).
// Listed again, it keeps its first sighting and gets its data and evidence
// back.
func TestShadowGoneAgentKeepsOnlyItsName(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	c := newShadowConnection(t, repo, ou, "conn")
	t0 := time.Now().UTC().Truncate(time.Microsecond)
	scan1 := newShadowScan(t, repo, ou)
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: scan1, ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{richAgentInput("kept", "Kept", t0), richAgentInput("gone", "Gone", t0)},
	})
	require.NoError(t, err)
	agents := shadowAgentsByID(t, repo, ou)
	gone := agents["gone"].ID
	require.NoError(t, repo.ApplyCorrelation(ctx, ou,
		map[uuid.UUID][]models.ShadowFindingRelation{gone: {{FindingID: agents["kept"].ID.String(), Relation: "same_name"}}},
		map[uuid.UUID][]models.ShadowFindingSignal{gone: {{Code: "foundry.external_possible_duplicate", DetectedAt: t0}}}))
	require.NoError(t, repo.OnboardFinding(ctx, ou, gone, "default", "gone-agent", "user-1", t0))

	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0.Add(time.Hour), Complete: true,
		Findings: []ShadowFindingInput{richAgentInput("kept", "Kept", t0.Add(time.Hour))},
	})
	require.NoError(t, err)
	row := shadowRow(t, gone)
	assertShadowMinimal(t, ou, row)
	assert.Nil(t, row.DeletedAt)
	assert.Equal(t, "gone-agent", row.LinkedAgent, "the onboarding link is kept")
	assert.NotNil(t, row.OnboardedAt)
	assert.True(t, row.FirstSeenAt.Equal(t0))
	kept := shadowRow(t, agents["kept"].ID)
	assert.Equal(t, "active", kept.State, "a live agent keeps its data")
	assert.NotNil(t, kept.ProviderCreatedAt)
	assert.EqualValues(t, 1, shadowSignalCount(t, ou, kept.ID))
	got, err := repo.GetFinding(ctx, ou, gone)
	require.NoError(t, err, "a gone agent can still be opened")
	assert.False(t, got.Present)
	rows, _, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{ScanID: &scan1, Limit: 10})
	require.NoError(t, err)
	assert.Len(t, rows, 2, "the first scan still lists it")

	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0.Add(2 * time.Hour), Complete: true,
		Findings: []ShadowFindingInput{
			richAgentInput("kept", "Kept", t0.Add(2*time.Hour)), richAgentInput("gone", "Gone", t0.Add(2*time.Hour)),
		},
	})
	require.NoError(t, err)
	row = shadowRow(t, gone)
	assert.True(t, row.Present)
	assert.True(t, row.FirstSeenAt.Equal(t0), "a gone agent found again keeps its first sighting")
	assert.Equal(t, "gone-agent", row.LinkedAgent)
	assert.Equal(t, "active", row.State)
	assert.Equal(t, "gpt-4.1", row.Attributes["model"])
	assert.Equal(t, "Ann", row.OwnerHint.Name)
	assert.NotNil(t, row.ProviderCreatedAt)
	assert.EqualValues(t, 1, shadowSignalCount(t, ou, gone), "its evidence is back")
}

// Deleting an agent that no scan lists removes it.
func TestShadowDeleteAgentNoScanListsRemovesIt(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	c := newShadowConnection(t, repo, ou, "conn")
	t0 := time.Now().UTC().Truncate(time.Microsecond)
	scan := newShadowScan(t, repo, ou)
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: scan, ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_1", "Bot", t0)},
	})
	require.NoError(t, err)
	id := shadowAgentsByID(t, repo, ou)["agent_1"].ID
	require.NoError(t, repo.DeleteScan(ctx, ou, scan))
	require.NotNil(t, shadowRow(t, id), "a live agent stays when its scan is deleted")

	found, err := repo.DeleteFinding(ctx, ou, id)
	require.NoError(t, err)
	assert.True(t, found)
	assert.Nil(t, shadowRow(t, id), "no scan lists it, so it is removed")
	assert.Zero(t, shadowSignalCount(t, ou, id))
}

// shadowScanStates sets up a connection's agents in every state, for the scan
// deletes: live (listed by scan1 and scan2), gone (scan1 only), goneOnOther
// (gone, also listed by other), linked (gone and onboarded, scan1 only) and
// deleted (scan1 only).
type shadowScanStates struct {
	ou                                          string
	scan1, scan2, other                         uuid.UUID
	live, gone, goneOnOther, linked, deletedRow uuid.UUID
}

func newShadowScanStates(t *testing.T, repo ShadowAgentRepository) shadowScanStates {
	t.Helper()
	ctx := context.Background()
	st := shadowScanStates{ou: "ou-" + uuid.NewString()}
	c := newShadowConnection(t, repo, st.ou, "conn")
	t.Cleanup(func() { db.GetDB().Exec("DELETE FROM shadow_scans WHERE ou_id = ?", st.ou) })
	t0 := time.Now().UTC().Truncate(time.Microsecond)
	st.scan1, st.other, st.scan2 = newShadowScan(t, repo, st.ou), newShadowScan(t, repo, st.ou), newShadowScan(t, repo, st.ou)
	apply := func(scan uuid.UUID, at time.Time, complete bool, ids ...string) {
		t.Helper()
		in := ShadowConnectionApply{OUID: st.ou, ConnectionID: c.ID, ScanID: scan, ScanStartedAt: at, Complete: complete}
		for _, id := range ids {
			in.Findings = append(in.Findings, agentInput(id, "Agent "+id, at))
		}
		_, err := repo.ApplyConnectionResult(ctx, in)
		require.NoError(t, err)
	}
	apply(st.scan1, t0, true, "live", "gone", "gone_on_other", "linked", "deleted")
	apply(st.other, t0.Add(time.Minute), false, "gone_on_other")
	agents := shadowAgentsByID(t, repo, st.ou)
	st.live, st.gone, st.goneOnOther = agents["live"].ID, agents["gone"].ID, agents["gone_on_other"].ID
	st.linked, st.deletedRow = agents["linked"].ID, agents["deleted"].ID
	require.NoError(t, repo.OnboardFinding(ctx, st.ou, st.linked, "default", "linked-agent", "user-1", t0))
	apply(st.scan2, t0.Add(time.Hour), true, "live", "deleted")
	found, err := repo.DeleteFinding(ctx, st.ou, st.deletedRow)
	require.NoError(t, err)
	require.True(t, found)
	require.NotNil(t, shadowRow(t, st.deletedRow).DeletedAt)
	return st
}

// Deleting a scan removes the agents that are gone or deleted, not onboarded,
// and listed by no scan left. Live agents stay, listed or not.
func TestShadowDeleteScanRemovesAgentsNoScanLists(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	st := newShadowScanStates(t, repo)

	require.NoError(t, repo.DeleteScan(ctx, st.ou, st.scan1))
	assert.NotNil(t, shadowRow(t, st.live))
	assert.Nil(t, shadowRow(t, st.gone), "a gone agent no scan lists is removed")
	assert.NotNil(t, shadowRow(t, st.goneOnOther), "another scan still lists it")
	assert.NotNil(t, shadowRow(t, st.linked), "an onboarded agent keeps its link")
	assert.NotNil(t, shadowRow(t, st.deletedRow), "scan2 still lists the deleted agent")

	require.NoError(t, repo.DeleteScan(ctx, st.ou, st.scan2))
	assert.NotNil(t, shadowRow(t, st.live), "a live agent no scan lists stays")
	assert.Nil(t, shadowRow(t, st.deletedRow), "a deleted agent no scan lists is removed")
	assert.NotNil(t, shadowRow(t, st.goneOnOther))
	rows, total, err := repo.ListFindings(ctx, st.ou, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	require.Equal(t, 1, total)
	assert.Equal(t, st.live, rows[0].ID)
}

// Clearing the scans removes every agent that is gone or deleted and not
// onboarded: no scan is left to list it.
func TestShadowClearScansRemovesAgentsNoScanLists(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	st := newShadowScanStates(t, repo)

	n, err := repo.DeleteFinishedScans(ctx, st.ou)
	require.NoError(t, err)
	assert.EqualValues(t, 3, n)
	assert.NotNil(t, shadowRow(t, st.live))
	assert.NotNil(t, shadowRow(t, st.linked), "an onboarded agent keeps its link")
	for _, id := range []uuid.UUID{st.gone, st.goneOnOther, st.deletedRow} {
		assert.Nil(t, shadowRow(t, id))
	}
}

// A live agent whose scans were all cleared is removed when a later complete
// scan does not list it: no scan would list it once it is gone. An onboarded
// agent keeps its link.
func TestShadowAgentGoneAfterClearIsRemoved(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	st := newShadowScanStates(t, repo)
	_, err := repo.DeleteFinishedScans(ctx, st.ou)
	require.NoError(t, err)
	require.NotNil(t, shadowRow(t, st.live))

	connID := shadowRow(t, st.live).ConnectionID
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: st.ou, ConnectionID: connID, ScanID: newShadowScan(t, repo, st.ou),
		ScanStartedAt: time.Now().UTC().Add(2 * time.Hour), Complete: true,
	})
	require.NoError(t, err)
	assert.Nil(t, shadowRow(t, st.live), "a gone agent no scan lists is removed")
	assert.NotNil(t, shadowRow(t, st.linked), "an onboarded agent keeps its link")
}

// A deleted agent a later scan lists comes back as a new agent: first seen
// then, with its data and evidence, and with the onboarding link a new
// finding of it would get from another connection.
func TestShadowDeletedAgentComesBackAsNew(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	a := newShadowConnection(t, repo, ou, "Alpha")
	b := newShadowConnection(t, repo, ou, "Beta")
	t0 := time.Now().UTC().Truncate(time.Microsecond)
	apply := func(c *models.ShadowConnection, at time.Time) {
		t.Helper()
		_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
			OUID: ou, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: at, Complete: true,
			Findings: []ShadowFindingInput{richAgentInput("agent_1", "Bot", at)},
		})
		require.NoError(t, err)
	}
	apply(a, t0)
	apply(b, t0)
	rows, _, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Len(t, rows[0].FoundBy, 2)
	byConn := map[string]uuid.UUID{}
	for _, src := range rows[0].FoundBy {
		byConn[src.ConnectionName] = uuid.MustParse(src.FindingID)
	}
	require.NoError(t, repo.OnboardFinding(ctx, ou, byConn["Alpha"], "default", "bot", "user-1", t0))
	found, err := repo.DeleteFinding(ctx, ou, byConn["Alpha"])
	require.NoError(t, err)
	require.True(t, found, "an onboarded agent can be deleted")
	for _, id := range byConn {
		row := shadowRow(t, id)
		assertShadowMinimal(t, ou, row)
		require.NotNil(t, row.DeletedAt)
		assert.Empty(t, row.LinkedAgent, "a deleted agent has no onboarding link")
		assert.Nil(t, row.OnboardedAt)
	}
	assert.True(t, IsShadowNotFound(repo.OnboardFinding(ctx, ou, byConn["Alpha"], "default", "bot", "user-1", t0)))
	sum, err := repo.Summary(ctx, ou)
	require.NoError(t, err)
	assert.Zero(t, sum.Total)

	// Beta lists it again: a new agent, not onboarded.
	t1 := t0.Add(time.Hour)
	apply(b, t1)
	row := shadowRow(t, byConn["Beta"])
	assert.Nil(t, row.DeletedAt)
	assert.True(t, row.Present)
	assert.True(t, row.FirstSeenAt.Equal(t1), "first seen again")
	assert.Equal(t, "active", row.State)
	assert.NotNil(t, row.ProviderCreatedAt)
	assert.EqualValues(t, 1, shadowSignalCount(t, ou, row.ID))
	assert.Empty(t, row.LinkedAgent)
	got, err := repo.GetFinding(ctx, ou, byConn["Beta"])
	require.NoError(t, err)
	require.Len(t, got.FoundBy, 1, "Alpha's row is still deleted")
	_, err = repo.GetFinding(ctx, ou, byConn["Alpha"])
	assert.True(t, IsShadowNotFound(err))

	// Onboarded through Beta, then Alpha lists it again: Alpha's row comes
	// back with Beta's link, as a new finding of an onboarded agent does.
	require.NoError(t, repo.OnboardFinding(ctx, ou, byConn["Beta"], "default", "bot", "user-1", t1))
	t2 := t0.Add(2 * time.Hour)
	apply(a, t2)
	row = shadowRow(t, byConn["Alpha"])
	assert.Nil(t, row.DeletedAt)
	assert.True(t, row.FirstSeenAt.Equal(t2))
	assert.Equal(t, "bot", row.LinkedAgent)
	sum, err = repo.Summary(ctx, ou)
	require.NoError(t, err)
	assert.Equal(t, 1, sum.Total)
	assert.Equal(t, 1, sum.Onboarded)
}

// An inventory file that lists a deleted agent's id adds it again as new.
func TestShadowInventoryUploadBringsBackADeletedAgent(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	c := newShadowConnection(t, repo, ou, "inventory")
	t.Cleanup(func() { db.GetDB().Exec("DELETE FROM shadow_scans WHERE ou_id = ?", ou) })
	t0 := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	upload := func(at time.Time, ids ...string) *models.ShadowScan {
		t.Helper()
		s := uploadedScan(ou, c, at)
		in := ShadowConnectionApply{OUID: ou, ConnectionID: c.ID, ScanID: s.ID, ScanStartedAt: at}
		for _, id := range ids {
			in.Findings = append(in.Findings, agentInput(id, "Agent "+id, at))
		}
		_, err := repo.SaveUploadedScan(ctx, s, in)
		require.NoError(t, err)
		return s
	}
	first := upload(t0, "inv_1", "inv_2")
	id := shadowAgentsByID(t, repo, ou)["inv_1"].ID
	found, err := repo.DeleteFinding(ctx, ou, id)
	require.NoError(t, err)
	require.True(t, found)
	rows, _, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{ScanID: &first.ID, Limit: 10})
	require.NoError(t, err)
	assert.Len(t, rows, 2, "the upload still lists the deleted agent")
	assert.NotContains(t, shadowAgentsByID(t, repo, ou), "inv_1")

	now := time.Now().UTC().Truncate(time.Microsecond)
	upload(now, "inv_1")
	agents := shadowAgentsByID(t, repo, ou)
	require.Contains(t, agents, "inv_1")
	assert.Equal(t, id, agents["inv_1"].ID, "the same row comes back")
	assert.Nil(t, agents["inv_1"].DeletedAt)
	assert.True(t, agents["inv_1"].FirstSeenAt.Equal(now), "as a new agent")
	assert.EqualValues(t, 1, shadowSignalCount(t, ou, id))
	assert.Contains(t, agents, "inv_2", "an upload never marks an agent gone")
}

// A code agent that is no longer found, or deleted, keeps who confirmed it,
// so a scan's list still marks the agents AI review confirmed. Its other
// attributes are removed.
func TestShadowReviewedBySurvivesThePurge(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	c := newSourceConnection(t, repo, ou, "repos")
	t0 := time.Now().UTC().Truncate(time.Microsecond)
	agent := func(id, reviewedBy string, at time.Time) ShadowFindingInput {
		in := codeAgentInput(id, "repo", at)
		in.Finding.Attributes = map[string]any{"framework": "langgraph"}
		if reviewedBy != "" {
			in.Finding.Attributes["reviewedBy"] = reviewedBy
		}
		return in
	}
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{
			agent("repo:a.py:A", "ai_review", t0), agent("repo:b.py:B", "", t0), agent("repo:c.py:C", "ai_review", t0),
		},
	})
	require.NoError(t, err)
	agents := shadowAgentsByID(t, repo, ou)
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0.Add(time.Hour), Complete: true,
		Findings: []ShadowFindingInput{agent("repo:c.py:C", "ai_review", t0.Add(time.Hour))},
	})
	require.NoError(t, err)

	gone := shadowRow(t, agents["repo:a.py:A"].ID)
	assertShadowMinimal(t, ou, gone)
	assert.Equal(t, map[string]any{"reviewedBy": "ai_review"}, gone.Attributes)
	rules := shadowRow(t, agents["repo:b.py:B"].ID)
	assertShadowMinimal(t, ou, rules)
	assert.Empty(t, rules.Attributes, "an agent the rules proved has no reviewedBy to keep")

	found, err := repo.DeleteFinding(ctx, ou, agents["repo:c.py:C"].ID)
	require.NoError(t, err)
	require.True(t, found)
	deleted := shadowRow(t, agents["repo:c.py:C"].ID)
	require.NotNil(t, deleted.DeletedAt)
	assertShadowMinimal(t, ou, deleted)
	assert.Equal(t, map[string]any{"reviewedBy": "ai_review"}, deleted.Attributes)
}

// Correlation writes no evidence or relations to an agent that is no longer
// live, even one it was handed.
func TestShadowCorrelationSkipsAgentsNoLongerLive(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	c := newShadowConnection(t, repo, ou, "conn")
	t0 := time.Now().UTC().Truncate(time.Microsecond)
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{agentInput("live", "Live", t0), agentInput("gone", "Gone", t0)},
	})
	require.NoError(t, err)
	agents := shadowAgentsByID(t, repo, ou)
	live, gone := agents["live"].ID, agents["gone"].ID
	_, err = repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0.Add(time.Hour), Complete: true,
		Findings: []ShadowFindingInput{agentInput("live", "Live", t0.Add(time.Hour))},
	})
	require.NoError(t, err)

	duplicate := func() []models.ShadowFindingSignal {
		return []models.ShadowFindingSignal{{Code: "foundry.external_possible_duplicate", DetectedAt: t0}}
	}
	require.NoError(t, repo.ApplyCorrelation(ctx, ou,
		map[uuid.UUID][]models.ShadowFindingRelation{
			live: {{FindingID: gone.String(), Relation: "same_name"}},
			gone: {{FindingID: live.String(), Relation: "same_name"}},
		},
		map[uuid.UUID][]models.ShadowFindingSignal{live: duplicate(), gone: duplicate()}))
	assertShadowMinimal(t, ou, shadowRow(t, gone))
	row := shadowRow(t, live)
	assert.Len(t, row.Related, 1, "a live agent gets its relations")
	assert.EqualValues(t, 2, shadowSignalCount(t, ou, live), "its own evidence and correlation's")
}

// waitForLockWait waits until a session of the test database waits for a
// lock.
func waitForLockWait(t *testing.T) {
	t.Helper()
	require.Eventually(t, func() bool {
		var n int64
		require.NoError(t, db.GetDB().Raw(`SELECT COUNT(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&n).Error)
		return n > 0
	}, 10*time.Second, 10*time.Millisecond)
}

// A delete that waits for a transaction writing the agent's evidence (a scan,
// publish or correlation holding its row) removes that evidence too, once the
// writer commits.
func TestShadowDeleteRemovesEvidenceWrittenWhileItWaited(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	c := newShadowConnection(t, repo, ou, "conn")
	t0 := time.Now().UTC().Truncate(time.Microsecond)
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: c.ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0, Complete: true,
		Findings: []ShadowFindingInput{agentInput("agent_1", "Bot", t0)},
	})
	require.NoError(t, err)
	id := shadowAgentsByID(t, repo, ou)["agent_1"].ID

	writer := db.GetDB().Begin()
	require.NoError(t, writer.Error)
	committed := false
	t.Cleanup(func() {
		if !committed {
			writer.Rollback()
		}
	})
	require.NoError(t, writer.Exec(`UPDATE shadow_findings SET updated_at = NOW() WHERE id = ?`, id).Error)
	require.NoError(t, writer.Exec(`INSERT INTO shadow_finding_signals (ou_id, finding_id, code, source)
		VALUES (?, ?, 'openai.agent_object', 'GET /v1/agents/late')`, ou, id).Error)

	done := make(chan error, 1)
	go func() {
		_, err := repo.DeleteFinding(ctx, ou, id)
		done <- err
	}()
	waitForLockWait(t)
	require.NoError(t, writer.Commit().Error)
	committed = true
	require.NoError(t, <-done)

	row := shadowRow(t, id)
	require.NotNil(t, row)
	assert.NotNil(t, row.DeletedAt)
	assert.Zero(t, shadowSignalCount(t, ou, id), "the evidence written while the delete waited is removed")
}

// PruneScans removes, like DeleteScan, the agents that are no longer found,
// not onboarded, and that only the pruned scans listed. An onboarded agent
// that is no longer found keeps its link, and a live agent stays.
func TestShadowPruneScansRemovesAgentsNoScanLists(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	c := newShadowConnection(t, repo, ou, "conn")
	t.Cleanup(func() { db.GetDB().Exec("DELETE FROM shadow_scans WHERE ou_id = ?", ou) })
	t0 := time.Now().UTC().Truncate(time.Microsecond).Add(-24 * time.Hour)
	apply := func(at time.Time, ids ...string) uuid.UUID {
		t.Helper()
		scan := finishedScan(t, ou, models.ShadowScanSucceeded, models.ShadowCallOK, at, c.ID)
		in := ShadowConnectionApply{OUID: ou, ConnectionID: c.ID, ScanID: scan, ScanStartedAt: at, Complete: true}
		for _, id := range ids {
			in.Findings = append(in.Findings, agentInput(id, "Agent "+id, at))
		}
		_, err := repo.ApplyConnectionResult(ctx, in)
		require.NoError(t, err)
		return scan
	}
	first := apply(t0, "live", "gone", "linked")
	agents := shadowAgentsByID(t, repo, ou)
	gone, linked := agents["gone"].ID, agents["linked"].ID
	require.NoError(t, repo.OnboardFinding(ctx, ou, linked, "default", "linked-agent", "user-1", t0))
	latest := apply(t0.Add(time.Hour), "live")
	require.Equal(t, first, *shadowRow(t, gone).LastScanID, "the gone agent was last seen in the first scan")

	n, err := repo.PruneScans(ctx, ou, []uuid.UUID{c.ID}, 1)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n, "the first scan is pruned, though an agent was last seen in it")
	assert.Equal(t, []uuid.UUID{latest}, shadowScanIDs(t, ou))
	assert.Nil(t, shadowRow(t, gone), "a gone agent only the pruned scan listed is removed")
	row := shadowRow(t, linked)
	require.NotNil(t, row, "an onboarded agent keeps its link")
	assert.False(t, row.Present)
	assert.Equal(t, "linked-agent", row.LinkedAgent)
	assert.Nil(t, row.LastScanID, "nothing points at a deleted scan")
	row = shadowRow(t, agents["live"].ID)
	require.NotNil(t, row)
	assert.True(t, row.Present)
	assert.Equal(t, latest, *row.LastScanID)
}

// An inventory agent last listed by an old upload stays when PruneScans
// deletes that upload: it is still live, and no longer points at the upload.
func TestShadowPruneScansKeepsLiveAgents(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	ou := "ou-" + uuid.NewString()
	c := newShadowConnection(t, repo, ou, "inventory")
	t.Cleanup(func() { db.GetDB().Exec("DELETE FROM shadow_scans WHERE ou_id = ?", ou) })
	t0 := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Microsecond)
	upload := func(at time.Time, id string) *models.ShadowScan {
		t.Helper()
		s := uploadedScan(ou, c, at)
		_, err := repo.SaveUploadedScan(ctx, s, ShadowConnectionApply{
			OUID: ou, ConnectionID: c.ID, ScanID: s.ID, ScanStartedAt: at,
			Findings: []ShadowFindingInput{agentInput(id, "Agent "+id, at)},
		})
		require.NoError(t, err)
		return s
	}
	old := upload(t0, "inv_old")
	latest := upload(t0.Add(time.Hour), "inv_new")
	require.Equal(t, old.ID, *shadowAgentsByID(t, repo, ou)["inv_old"].LastScanID)

	n, err := repo.PruneScans(ctx, ou, []uuid.UUID{c.ID}, 1)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)
	assert.Equal(t, []uuid.UUID{latest.ID}, shadowScanIDs(t, ou))
	agents := shadowAgentsByID(t, repo, ou)
	require.Contains(t, agents, "inv_old", "a live agent stays")
	assert.True(t, agents["inv_old"].Present)
	assert.Nil(t, agents["inv_old"].LastScanID, "nothing points at a deleted scan")
	assert.EqualValues(t, 1, shadowSignalCount(t, ou, agents["inv_old"].ID), "its evidence stays")
	assert.Contains(t, agents, "inv_new")
}
