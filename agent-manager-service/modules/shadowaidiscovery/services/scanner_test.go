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

// Package services is Shadow AI Discovery's service layer: platform connections, scans and the agents they found.
// It is main's services/shadow_agent_service.go, ported to the module: a connection's credential is kept in the
// module's secrets (rt.Secrets()), the caller comes from modkit, and the routes record the audit trail.
package services

// These are main's scan worker tests: services/shadow_agent_scanner_unit_test.go,
// services/shadow_agent_truncated_listing_unit_test.go and the scanner part of
// services/shadow_agent_service_unit_test.go.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/models"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/repositories/repomocks"
	sa "github.com/wso2/agent-manager/agent-manager-service/modules/shadowaidiscovery/shadowagents"
)

func TestConnectionOutcome(t *testing.T) {
	ok := models.ShadowScanCallResult{Call: "a", Outcome: models.ShadowCallOK}
	skip := models.ShadowScanCallResult{Call: "b", Outcome: models.ShadowCallSkipped}
	denied := models.ShadowScanCallResult{Call: "c", Outcome: models.ShadowCallPermissionDenied, Message: "no"}
	auth := models.ShadowScanCallResult{Call: "d", Outcome: models.ShadowCallAuthFailed, Message: "bad key"}
	o, _ := connectionOutcome([]models.ShadowScanCallResult{ok, skip})
	assert.Equal(t, shadowConnectionOK, o)
	o, msg := connectionOutcome([]models.ShadowScanCallResult{ok, denied})
	assert.Equal(t, shadowConnectionPartial, o)
	assert.Contains(t, msg, "1 of 2 calls failed")
	o, _ = connectionOutcome([]models.ShadowScanCallResult{auth, skip})
	assert.Equal(t, models.ShadowCallAuthFailed, o)
	o, _ = connectionOutcome([]models.ShadowScanCallResult{denied})
	assert.Equal(t, shadowConnectionFailed, o)
}

// ---- scanner ----

type fakeShadowConnector struct {
	provider string
	scan     func(conn sa.Connection) *sa.Result
	// scanCtx, when set, is used instead of scan.
	scanCtx func(ctx context.Context, conn sa.Connection) *sa.Result
}

func (f *fakeShadowConnector) Provider() string { return f.provider }
func (f *fakeShadowConnector) Scan(ctx context.Context, conn sa.Connection) *sa.Result {
	if f.scanCtx != nil {
		return f.scanCtx(ctx, conn)
	}
	return f.scan(conn)
}

func (f *fakeShadowConnector) Test(context.Context, sa.Connection) models.ShadowConnectionTestInfo {
	return models.ShadowConnectionTestInfo{OK: true, Checks: []models.ShadowConnectionCheck{}}
}

type shadowScannerHarness struct {
	mu       sync.Mutex
	applied  map[string]repositories.ShadowConnectionApply
	finished *models.ShadowScan
	// progress is every progress write, in order.
	progress [][]models.ShadowScanConnectionResult
	// cancelled makes the scan no longer running, as a user's cancel does.
	cancelled bool
	repo      *repomocks.ShadowAgentRepositoryMock
}

func (h *shadowScannerHarness) cancel() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cancelled = true
}

// newShadowScannerHarness runs one claimed scan over conns with an in-memory
// repository that records what each connection applied.
func newShadowScannerHarness(scan models.ShadowScan, conns ...models.ShadowConnection) *shadowScannerHarness {
	h := &shadowScannerHarness{applied: map[string]repositories.ShadowConnectionApply{}}
	byID := map[uuid.UUID]models.ShadowConnection{}
	for _, c := range conns {
		byID[c.ID] = c
	}
	h.repo = &repomocks.ShadowAgentRepositoryMock{
		ClaimDueScansFunc: func(context.Context, time.Time, time.Duration, int) ([]models.ShadowScan, error) {
			return []models.ShadowScan{scan}, nil
		},
		GetConnectionFunc: func(_ context.Context, _ string, id uuid.UUID) (*models.ShadowConnection, error) {
			c, ok := byID[id]
			if !ok {
				return nil, gorm.ErrRecordNotFound
			}
			return &c, nil
		},
		// Connections run concurrently, so the mock's callbacks are too.
		ListConnectionsFunc: func(context.Context, string) ([]models.ShadowConnection, error) {
			return conns, nil
		},
		// As the repository does, a result of a scan no longer running is
		// refused and nothing is written.
		ApplyConnectionResultFunc: func(_ context.Context, in repositories.ShadowConnectionApply) (int, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			if in.Result != nil && h.cancelled {
				return 0, models.ErrShadowScanNotRunning
			}
			h.applied[in.ConnectionID.String()] = in
			return len(in.Findings), nil
		},
		ListOrgFindingsFunc: func(context.Context, string) ([]models.ShadowFinding, error) { return []models.ShadowFinding{}, nil },
		ApplyCorrelationFunc: func(context.Context, string, map[uuid.UUID][]models.ShadowFindingRelation,
			map[uuid.UUID][]models.ShadowFindingSignal,
		) error {
			return nil
		},
		FinishScanFunc: func(_ context.Context, s *models.ShadowScan) (bool, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.cancelled {
				return false, nil
			}
			h.finished = s
			return true, nil
		},
		RenewScanLeaseFunc: func(context.Context, uuid.UUID, int, time.Time) (bool, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			return !h.cancelled, nil
		},
		UpdateScanProgressFunc: func(
			_ context.Context, _ uuid.UUID, _ int, results []models.ShadowScanConnectionResult,
		) (bool, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.cancelled {
				return false, nil
			}
			h.progress = append(h.progress, results)
			return true, nil
		},
		ScanRunningFunc: func(context.Context, uuid.UUID, int) (bool, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			return !h.cancelled, nil
		},
	}
	return h
}

func agentResult(id string, calls ...models.ShadowScanCallResult) *sa.Result {
	return &sa.Result{
		Findings: []*sa.Finding{{
			Kind: models.ShadowKindPlatformAgent, ExternalID: id,
			Signals: []sa.Signal{{Code: sa.SigOpenAIAgentObject, Source: "GET /v1/agents"}},
		}},
		Calls: calls,
	}
}

// One platform failing (here, panicking) never breaks the others: its
// connection fails, the other's agents are saved, the scan is partial.
func TestShadowScannerIsolatesFailingProviders(t *testing.T) {
	good := models.ShadowConnection{ID: uuid.New(), OrgID: shadowTestOU, Name: "good", Provider: models.ShadowProviderOpenAI}
	bad := models.ShadowConnection{ID: uuid.New(), OrgID: shadowTestOU, Name: "bad", Provider: models.ShadowProviderAnthropic}
	require.NoError(t, putStoredSecret(&good, models.ShadowConnectionSecret{ScopedKeys: map[string]string{"proj_a": shadowSecretKey}}))
	connectors := ShadowConnectors{
		models.ShadowProviderOpenAI: &fakeShadowConnector{provider: models.ShadowProviderOpenAI, scan: func(conn sa.Connection) *sa.Result {
			assert.Equal(t, shadowSecretKey, conn.Secret.ScopedKeys["proj_a"], "the connector gets the stored secret")
			return agentResult("agent_1", models.ShadowScanCallResult{Call: "GET /v1/agents", Outcome: models.ShadowCallOK, Items: 1})
		}},
		models.ShadowProviderAnthropic: &fakeShadowConnector{provider: models.ShadowProviderAnthropic, scan: func(sa.Connection) *sa.Result {
			panic("connector bug")
		}},
	}
	started := time.Now().UTC()
	scan := models.ShadowScan{
		ID: uuid.New(), OrgID: shadowTestOU, Status: models.ShadowScanRunning, Attempts: 1,
		StartedAt: &started, ConnectionIDs: []string{good.ID.String(), bad.ID.String()},
	}
	h := newShadowScannerHarness(scan, good, bad)
	logs := &bytes.Buffer{}
	scanner := NewShadowAgentScanner(h.repo, connectors, testSecrets, slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	scanner.RunOnce(context.Background())

	require.NotNil(t, h.finished)
	assert.Equal(t, models.ShadowScanPartial, h.finished.Status)
	require.Len(t, h.finished.Results, 2)
	byName := map[string]models.ShadowScanConnectionResult{}
	for _, r := range h.finished.Results {
		byName[r.ConnectionName] = r
	}
	assert.Equal(t, shadowConnectionOK, byName["good"].Outcome)
	assert.Equal(t, 1, byName["good"].FindingsCount)
	assert.Equal(t, shadowConnectionFailed, byName["bad"].Outcome)
	assert.Contains(t, byName["bad"].Calls[0].Message, "internal error")
	assert.True(t, h.applied[good.ID.String()].Complete, "every call succeeded: the listing is complete")
	assert.False(t, h.applied[bad.ID.String()].Complete, "a failed connection never marks an agent as gone")
	assert.Equal(t, started, h.applied[good.ID.String()].ScanStartedAt)
	assert.NotContains(t, logs.String(), "SECRETSECRET", "the credential is never logged")
}

// A listing is complete only when every call succeeded or was skipped on
// purpose; then the repository may mark agents that were not returned.
func TestShadowScannerCompleteListing(t *testing.T) {
	cases := map[string]struct {
		calls    []models.ShadowScanCallResult
		complete bool
	}{
		"all ok":             {[]models.ShadowScanCallResult{{Call: "a", Outcome: models.ShadowCallOK}}, true},
		"ok and skipped":     {[]models.ShadowScanCallResult{{Call: "a", Outcome: models.ShadowCallOK}, {Call: "b", Outcome: models.ShadowCallSkipped}}, true},
		"one call failed":    {[]models.ShadowScanCallResult{{Call: "a", Outcome: models.ShadowCallOK}, {Call: "b", Outcome: models.ShadowCallPermissionDenied}}, false},
		"page limit reached": {[]models.ShadowScanCallResult{{Call: "a", Outcome: models.ShadowCallOK}, {Call: "a (page limit)", Outcome: models.ShadowCallFailed}}, false},
		"auth failed":        {[]models.ShadowScanCallResult{{Call: "a", Outcome: models.ShadowCallAuthFailed}}, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c := models.ShadowConnection{ID: uuid.New(), OrgID: shadowTestOU, Name: "c", Provider: models.ShadowProviderOpenAI}
			started := time.Now().UTC()
			scan := models.ShadowScan{ID: uuid.New(), OrgID: shadowTestOU, Attempts: 1, StartedAt: &started, ConnectionIDs: []string{c.ID.String()}}
			h := newShadowScannerHarness(scan, c)
			connectors := ShadowConnectors{models.ShadowProviderOpenAI: &fakeShadowConnector{
				provider: models.ShadowProviderOpenAI, scan: func(sa.Connection) *sa.Result { return agentResult("agent_1", tc.calls...) },
			}}
			NewShadowAgentScanner(h.repo, connectors, testSecrets, discardLogger()).RunOnce(context.Background())
			assert.Equal(t, tc.complete, h.applied[c.ID.String()].Complete)
			assert.Len(t, h.applied[c.ID.String()].Findings, 1, "the agents found are saved either way")
		})
	}
}

func TestShadowScannerGivesUpAfterMaxAttempts(t *testing.T) {
	scan := models.ShadowScan{ID: uuid.New(), OrgID: shadowTestOU, Attempts: shadowScanMaxAttempts + 1, ConnectionIDs: []string{uuid.New().String()}}
	var finished *models.ShadowScan
	repo := &repomocks.ShadowAgentRepositoryMock{
		ClaimDueScansFunc: func(context.Context, time.Time, time.Duration, int) ([]models.ShadowScan, error) {
			return []models.ShadowScan{scan}, nil
		},
		FinishScanFunc: func(_ context.Context, s *models.ShadowScan) (bool, error) {
			finished = s
			return true, nil
		},
		ListConnectionsFunc: func(context.Context, string) ([]models.ShadowConnection, error) {
			return []models.ShadowConnection{}, nil
		},
	}
	NewShadowAgentScanner(repo, ShadowConnectors{}, testSecrets, discardLogger()).RunOnce(context.Background())
	require.NotNil(t, finished)
	assert.Equal(t, models.ShadowScanFailed, finished.Status)
}

// TestShadowScannerLeavesPendingScans: a tick only claims queued (and
// orphaned running) scans. A pending source code scan never expires; it waits
// for its results until they are published or uploaded, or it is cancelled.
// Every other repository func is nil, so any other call panics.
func TestShadowScannerLeavesPendingScans(t *testing.T) {
	claimed := 0
	repo := &repomocks.ShadowAgentRepositoryMock{
		ClaimDueScansFunc: func(context.Context, time.Time, time.Duration, int) ([]models.ShadowScan, error) {
			claimed++
			return nil, nil
		},
	}
	scanner := NewShadowAgentScanner(repo, ShadowConnectors{}, testSecrets, discardLogger())
	scanner.(*shadowAgentScanner).now = func() time.Time { return time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC) }
	scanner.RunOnce(context.Background())
	scanner.RunOnce(context.Background())
	assert.Equal(t, 2, claimed)
}

// fastShadowScanner is a scanner that writes progress and checks for a
// cancel every few milliseconds.
func fastShadowScanner(h *shadowScannerHarness, connectors ShadowConnectors) ShadowAgentScanner {
	s := NewShadowAgentScanner(h.repo, connectors, testSecrets, discardLogger())
	s.(*shadowAgentScanner).progressEvery = 5 * time.Millisecond
	s.(*shadowAgentScanner).watchEvery = 5 * time.Millisecond
	return s
}

func shadowTestConnection(t *testing.T, name string) models.ShadowConnection {
	t.Helper()
	return models.ShadowConnection{ID: uuid.New(), OrgID: shadowTestOU, Name: name, Provider: models.ShadowProviderOpenAI}
}

// waitFor polls cond until it holds or a second passes.
func waitFor(cond func() bool) bool {
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(2 * time.Millisecond)
	}
	return false
}

// A running scan writes each connection's progress: queued, then running
// with the calls made so far (scrubbed), then its final result.
func TestShadowScannerWritesProgress(t *testing.T) {
	c := shadowTestConnection(t, "OpenAI prod")
	scan := models.ShadowScan{ID: uuid.New(), OrgID: shadowTestOU, Status: models.ShadowScanRunning, Attempts: 1, ConnectionIDs: []string{c.ID.String()}}
	h := newShadowScannerHarness(scan, c)
	var sawCalls bool
	connectors := ShadowConnectors{models.ShadowProviderOpenAI: &fakeShadowConnector{
		provider: models.ShadowProviderOpenAI,
		scanCtx: func(ctx context.Context, _ sa.Connection) *sa.Result {
			calls := sa.NewCallsFor(ctx)
			calls.Record("GET /v1/agents", 1, nil)
			calls.Note("GET /v1/agents", "listed with sk-SECRETSECRETSECRET")
			// The calls so far are written before the connection ends.
			sawCalls = waitFor(func() bool {
				h.mu.Lock()
				defer h.mu.Unlock()
				last := h.progress[len(h.progress)-1][0]
				return last.Outcome == models.ShadowConnectionRunning && len(last.Calls) == 1
			})
			return agentResult("agent_1", calls.Results()...)
		},
	}}
	fastShadowScanner(h, connectors).RunOnce(context.Background())

	assert.True(t, sawCalls, "the calls made so far are written while the connection runs")
	require.NotEmpty(t, h.progress)
	first := h.progress[0]
	require.Len(t, first, 1)
	assert.Equal(t, models.ShadowConnectionQueued, first[0].Outcome)
	assert.Equal(t, c.ID.String(), first[0].ConnectionID)
	assert.NotNil(t, first[0].Calls)

	var running *models.ShadowScanConnectionResult
	for _, p := range h.progress {
		if p[0].Outcome == models.ShadowConnectionRunning {
			running = &p[0]
			break
		}
	}
	require.NotNil(t, running, "the connection is written as running when it starts")
	assert.Equal(t, "OpenAI prod", running.ConnectionName)
	assert.Equal(t, models.ShadowProviderOpenAI, running.Provider)
	assert.NotNil(t, running.StartedAt)

	last := h.progress[len(h.progress)-1][0]
	assert.Equal(t, shadowConnectionOK, last.Outcome, "the final result is written when the connection ends")
	assert.NotNil(t, last.FinishedAt)
	b, err := json.Marshal(h.progress)
	require.NoError(t, err)
	assert.NotContains(t, string(b), "SECRETSECRET", "progress is scrubbed like the final result")

	require.NotNil(t, h.finished)
	assert.Equal(t, models.ShadowScanSucceeded, h.finished.Status)
	require.Len(t, h.finished.Results, 1)
	assert.NotNil(t, h.finished.Results[0].StartedAt)
	assert.NotNil(t, h.finished.Results[0].FinishedAt)

	applied := h.applied[c.ID.String()]
	require.NotNil(t, applied.Result, "the final result is saved with the agents")
	assert.Equal(t, 0, applied.ResultIndex)
	assert.Equal(t, shadowConnectionOK, applied.Result.Outcome)
	assert.NotNil(t, applied.Result.FinishedAt)
}

// A connection that ends after the user's cancel committed, before the
// worker noticed it, saves nothing: the repository refuses its result, and
// the worker stops without recording an outcome.
func TestShadowScannerApplyAfterCancelSavesNothing(t *testing.T) {
	c := shadowTestConnection(t, "c")
	scan := models.ShadowScan{ID: uuid.New(), OrgID: shadowTestOU, Status: models.ShadowScanRunning, Attempts: 1, ConnectionIDs: []string{c.ID.String()}}
	h := newShadowScannerHarness(scan, c)
	connectors := ShadowConnectors{models.ShadowProviderOpenAI: &fakeShadowConnector{
		provider: models.ShadowProviderOpenAI,
		scan: func(sa.Connection) *sa.Result {
			h.cancel() // the cancel commits as the connector returns
			return agentResult("agent_1", models.ShadowScanCallResult{Call: "a", Outcome: models.ShadowCallOK})
		},
	}}
	// The default intervals: the watcher does not notice the cancel first.
	NewShadowAgentScanner(h.repo, connectors, testSecrets, discardLogger()).RunOnce(context.Background())
	require.Len(t, h.repo.ApplyConnectionResultCalls(), 1)
	assert.Empty(t, h.applied, "nothing is applied after the cancel")
	assert.Nil(t, h.finished, "the worker does not overwrite the cancelled scan")
}

// A failing progress write is logged and never fails the scan.
func TestShadowScannerProgressFailureIsNotFatal(t *testing.T) {
	c := shadowTestConnection(t, "c")
	scan := models.ShadowScan{ID: uuid.New(), OrgID: shadowTestOU, Attempts: 1, ConnectionIDs: []string{c.ID.String()}}
	h := newShadowScannerHarness(scan, c)
	h.repo.UpdateScanProgressFunc = func(context.Context, uuid.UUID, int, []models.ShadowScanConnectionResult) (bool, error) {
		return false, errors.New("db down")
	}
	connectors := ShadowConnectors{models.ShadowProviderOpenAI: &fakeShadowConnector{
		provider: models.ShadowProviderOpenAI,
		scan: func(sa.Connection) *sa.Result {
			return agentResult("agent_1", models.ShadowScanCallResult{Call: "a", Outcome: models.ShadowCallOK})
		},
	}}
	fastShadowScanner(h, connectors).RunOnce(context.Background())
	require.NotNil(t, h.finished)
	assert.Equal(t, models.ShadowScanSucceeded, h.finished.Status)
	assert.Len(t, h.applied, 1)
}

// When the user cancels a running scan, the connection still running has its
// context cancelled and saves nothing; the connection that finished keeps its
// agents; the worker does not record an outcome over the cancel.
func TestShadowScannerStopsOnCancel(t *testing.T) {
	done := shadowTestConnection(t, "done")
	slow := shadowTestConnection(t, "slow")
	slow.Provider = models.ShadowProviderAnthropic
	scan := models.ShadowScan{
		ID: uuid.New(), OrgID: shadowTestOU, Status: models.ShadowScanRunning, Attempts: 1,
		ConnectionIDs: []string{done.ID.String(), slow.ID.String()},
	}
	h := newShadowScannerHarness(scan, done, slow)
	var cause error
	connectors := ShadowConnectors{
		models.ShadowProviderOpenAI: &fakeShadowConnector{provider: models.ShadowProviderOpenAI, scan: func(sa.Connection) *sa.Result {
			return agentResult("agent_done", models.ShadowScanCallResult{Call: "a", Outcome: models.ShadowCallOK})
		}},
		models.ShadowProviderAnthropic: &fakeShadowConnector{
			provider: models.ShadowProviderAnthropic,
			scanCtx: func(ctx context.Context, _ sa.Connection) *sa.Result {
				assert.True(t, waitFor(func() bool {
					h.mu.Lock()
					defer h.mu.Unlock()
					_, ok := h.applied[done.ID.String()]
					return ok
				}))
				h.cancel()
				select {
				case <-ctx.Done():
					cause = context.Cause(ctx)
				case <-time.After(5 * time.Second):
				}
				return agentResult("agent_slow", models.ShadowScanCallResult{Call: "b", Outcome: models.ShadowCallFailed})
			},
		},
	}
	fastShadowScanner(h, connectors).RunOnce(context.Background())

	require.ErrorIs(t, cause, errShadowScanCancelled, "the cancel stops the connection's calls")
	assert.Contains(t, h.applied, done.ID.String(), "a connection that finished keeps its agents")
	assert.NotContains(t, h.applied, slow.ID.String(), "nothing the cancelled connection found is saved")
	assert.Nil(t, h.finished, "the worker does not overwrite the cancelled scan")
}

// A scan cancelled after its claim stops at its first progress write.
func TestShadowScannerStopsOnCancelBeforeStart(t *testing.T) {
	c := shadowTestConnection(t, "c")
	scan := models.ShadowScan{ID: uuid.New(), OrgID: shadowTestOU, Status: models.ShadowScanRunning, Attempts: 1, ConnectionIDs: []string{c.ID.String()}}
	h := newShadowScannerHarness(scan, c)
	h.cancel()
	connectors := ShadowConnectors{models.ShadowProviderOpenAI: &fakeShadowConnector{
		provider: models.ShadowProviderOpenAI,
		scan: func(sa.Connection) *sa.Result {
			t.Error("a cancelled scan runs no connector")
			return &sa.Result{}
		},
	}}
	fastShadowScanner(h, connectors).RunOnce(context.Background())
	assert.Empty(t, h.applied)
	assert.Nil(t, h.finished)
}

// A worker claims one scan per run, and fences every write with the
// attempts value of its claim, so a worker whose lease another took over
// writes nothing.
func TestShadowScannerClaimsOneScanAndFencesWrites(t *testing.T) {
	c := shadowTestConnection(t, "c")
	scan := models.ShadowScan{ID: uuid.New(), OrgID: shadowTestOU, Status: models.ShadowScanRunning, Attempts: 2, ConnectionIDs: []string{c.ID.String()}}
	h := newShadowScannerHarness(scan, c)
	var limit int
	h.repo.ClaimDueScansFunc = func(_ context.Context, _ time.Time, _ time.Duration, n int) ([]models.ShadowScan, error) {
		limit = n
		return []models.ShadowScan{scan}, nil
	}
	connectors := ShadowConnectors{models.ShadowProviderOpenAI: &fakeShadowConnector{
		provider: models.ShadowProviderOpenAI,
		scan: func(sa.Connection) *sa.Result {
			return agentResult("agent_1", models.ShadowScanCallResult{Call: "a", Outcome: models.ShadowCallOK})
		},
	}}
	fastShadowScanner(h, connectors).RunOnce(context.Background())

	assert.Equal(t, 1, limit, "one scan per run: only the running scan's lease is renewed")
	assert.Equal(t, 2, h.applied[c.ID.String()].Attempt, "the agents are saved under the claim's attempt")
	require.NotEmpty(t, h.repo.UpdateScanProgressCalls())
	for _, call := range h.repo.UpdateScanProgressCalls() {
		assert.Equal(t, 2, call.Attempt)
	}
	require.NotNil(t, h.finished)
	assert.Equal(t, 2, h.finished.Attempts, "the outcome is recorded under the claim's attempt")
}

// When the lease cannot be renewed because another worker took the scan over
// (its lease ran out), the scan stops: the running connection is cancelled,
// nothing it found is saved, and the outcome is not recorded.
func TestShadowScannerStopsWhenLeaseIsLost(t *testing.T) {
	c := shadowTestConnection(t, "c")
	scan := models.ShadowScan{ID: uuid.New(), OrgID: shadowTestOU, Status: models.ShadowScanRunning, Attempts: 1, ConnectionIDs: []string{c.ID.String()}}
	h := newShadowScannerHarness(scan, c)
	h.repo.RenewScanLeaseFunc = func(_ context.Context, _ uuid.UUID, attempt int, _ time.Time) (bool, error) {
		assert.Equal(t, 1, attempt)
		return false, nil // another worker re-claimed it
	}
	var cause error
	connectors := ShadowConnectors{models.ShadowProviderOpenAI: &fakeShadowConnector{
		provider: models.ShadowProviderOpenAI,
		scanCtx: func(ctx context.Context, _ sa.Connection) *sa.Result {
			select {
			case <-ctx.Done():
				cause = context.Cause(ctx)
			case <-time.After(5 * time.Second):
			}
			return agentResult("agent_1", models.ShadowScanCallResult{Call: "a", Outcome: models.ShadowCallOK})
		},
	}}
	s := fastShadowScanner(h, connectors)
	s.(*shadowAgentScanner).renewEvery = 5 * time.Millisecond
	s.RunOnce(context.Background())

	require.ErrorIs(t, cause, errShadowScanCancelled, "losing the lease stops the connection's calls")
	assert.NotEmpty(t, h.repo.RenewScanLeaseCalls())
	assert.Empty(t, h.applied, "nothing is saved after the lease was lost")
	assert.Empty(t, h.repo.FinishScanCalls(), "the outcome is not recorded over the new holder's")
}

// A scan given up after its workers stopped fails the connections its last
// attempt left queued or running, and keeps the ones that finished.
func TestShadowScannerGiveUpFailsUnfinishedConnections(t *testing.T) {
	a, b, q := shadowTestConnection(t, "a"), shadowTestConnection(t, "b"), shadowTestConnection(t, "queued")
	scan := models.ShadowScan{
		ID: uuid.New(), OrgID: shadowTestOU, Attempts: shadowScanMaxAttempts + 1,
		ConnectionIDs: []string{a.ID.String(), b.ID.String(), q.ID.String()},
		Results: []models.ShadowScanConnectionResult{
			{ConnectionID: a.ID.String(), ConnectionName: "a", Outcome: shadowConnectionOK, FindingsCount: 3},
			{ConnectionID: b.ID.String(), ConnectionName: "b", Outcome: models.ShadowConnectionRunning, FindingsCount: 0},
			{ConnectionID: q.ID.String(), Outcome: models.ShadowConnectionQueued},
		},
	}
	h := newShadowScannerHarness(scan, a, b, q)
	NewShadowAgentScanner(h.repo, ShadowConnectors{}, testSecrets, discardLogger()).RunOnce(context.Background())
	require.NotNil(t, h.finished)
	require.Len(t, h.finished.Results, 3)
	assert.Equal(t, shadowConnectionOK, h.finished.Results[0].Outcome)
	assert.Equal(t, shadowConnectionFailed, h.finished.Results[1].Outcome)
	assert.Contains(t, h.finished.Results[1].Message, "gave up")
	assert.Equal(t, shadowConnectionFailed, h.finished.Results[2].Outcome)
	assert.Equal(t, "queued", h.finished.Results[2].ConnectionName, "a queued connection gets its name")
	assert.Equal(t, models.ShadowProviderOpenAI, h.finished.Results[2].Provider)
	assert.Equal(t, 3, h.finished.FindingsCount, "agents of the connections that finished are counted")
}

// ---- cancel ----

func cancelFixture(status string) (*repomocks.ShadowAgentRepositoryMock, *models.ShadowScan) {
	scan := &models.ShadowScan{ID: uuid.New(), OrgID: shadowTestOU, Status: status, ConnectionIDs: []string{uuid.NewString()}}
	repo := &repomocks.ShadowAgentRepositoryMock{
		GetScanFunc: func(_ context.Context, orgID string, id uuid.UUID) (*models.ShadowScan, error) {
			if orgID != shadowTestOU || id != scan.ID {
				return nil, gorm.ErrRecordNotFound
			}
			s := *scan
			return &s, nil
		},
	}
	return repo, scan
}

func TestShadowCancelQueuedAndRunningScans(t *testing.T) {
	for _, status := range []string{models.ShadowScanQueued, models.ShadowScanRunning} {
		t.Run(status, func(t *testing.T) {
			repo, scan := cancelFixture(status)
			repo.CancelActiveScanFunc = func(_ context.Context, orgID string, id uuid.UUID, _ time.Time) (bool, error) {
				assert.Equal(t, shadowTestOU, orgID)
				assert.Equal(t, scan.ID, id)
				scan.Status = models.ShadowScanFailed
				scan.Results = []models.ShadowScanConnectionResult{{
					ConnectionID: scan.ConnectionIDs[0], Outcome: shadowConnectionFailed, Message: models.ShadowConnectionCancelledMessage,
				}}
				return true, nil
			}
			// CancelPendingScan is nil: reaching it panics.
			got, err := newShadowSvc(repo).CancelScan(context.Background(), shadowTestOU, scan.ID)
			require.NoError(t, err)
			assert.Equal(t, models.ShadowScanFailed, got.Status)
			assert.Equal(t, models.ShadowConnectionCancelledMessage, got.Results[0].Message)
			require.Len(t, repo.CancelActiveScanCalls(), 1)
		})
	}
}

func TestShadowCancelFinishedScanIsRefused(t *testing.T) {
	for _, status := range []string{models.ShadowScanSucceeded, models.ShadowScanPartial, models.ShadowScanFailed} {
		t.Run(status, func(t *testing.T) {
			repo, scan := cancelFixture(status)
			// Every cancel func is nil: reaching one panics.
			_, err := newShadowSvc(repo).CancelScan(context.Background(), shadowTestOU, scan.ID)
			require.ErrorIs(t, err, models.ErrShadowScanFinished)
		})
	}

	// It finished between the read and the cancel.
	repo, scan := cancelFixture(models.ShadowScanRunning)
	repo.CancelActiveScanFunc = func(context.Context, string, uuid.UUID, time.Time) (bool, error) {
		scan.Status = models.ShadowScanSucceeded
		return false, nil
	}
	_, err := newShadowSvc(repo).CancelScan(context.Background(), shadowTestOU, scan.ID)
	require.ErrorIs(t, err, models.ErrShadowScanFinished)

	_, err = newShadowSvc(repo).CancelScan(context.Background(), "ou-other", scan.ID)
	require.ErrorIs(t, err, models.ErrShadowScanNotFound, "another org's scan is not found")

	// Every connection finished; the worker is recording the scan.
	repo, scan = cancelFixture(models.ShadowScanRunning)
	repo.CancelActiveScanFunc = func(context.Context, string, uuid.UUID, time.Time) (bool, error) { return false, nil }
	_, err = newShadowSvc(repo).CancelScan(context.Background(), shadowTestOU, scan.ID)
	require.ErrorIs(t, err, models.ErrShadowScanFinished)
}

// A listing that stopped early (page limit, a nextLink to another origin, no
// cursor) is recorded by the connectors as a failed call. The connection is
// then partial and not complete, so agents on the unread pages are not
// marked gone, while the agents that were read are still saved.
func TestShadowScannerTruncatedListingIsNotComplete(t *testing.T) {
	truncated := &sa.CallError{Outcome: models.ShadowCallFailed, Message: "stopped after 100 pages; the results are partial"}
	cases := map[string]func(c *sa.Calls){
		// Azure and Foundry: the call is ok, a "(more pages)" entry fails.
		"more pages entry": func(c *sa.Calls) {
			c.Record("GET {projectEndpoint}/agents", 100, nil)
			c.Record("GET {projectEndpoint}/agents (more pages)", 0, truncated)
		},
		// Bedrock: the listing call itself fails with what it read.
		"truncated call": func(c *sa.Calls) {
			c.Record("ListAgents", 100, truncated)
		},
	}
	for name, record := range cases {
		t.Run(name, func(t *testing.T) {
			calls := sa.NewCalls()
			record(calls)
			c := models.ShadowConnection{ID: uuid.New(), OrgID: shadowTestOU, Name: "c", Provider: models.ShadowProviderOpenAI}
			started := time.Now().UTC()
			scan := models.ShadowScan{ID: uuid.New(), OrgID: shadowTestOU, Attempts: 1, StartedAt: &started, ConnectionIDs: []string{c.ID.String()}}
			h := newShadowScannerHarness(scan, c)
			connectors := ShadowConnectors{models.ShadowProviderOpenAI: &fakeShadowConnector{
				provider: models.ShadowProviderOpenAI, scan: func(sa.Connection) *sa.Result { return agentResult("agent_1", calls.Results()...) },
			}}
			NewShadowAgentScanner(h.repo, connectors, testSecrets, discardLogger()).RunOnce(context.Background())

			outcome, _ := connectionOutcome(calls.Results())
			assert.NotEqual(t, shadowConnectionOK, outcome)
			applied := h.applied[c.ID.String()]
			assert.False(t, applied.Complete, "a truncated listing never marks agents as gone")
			assert.Len(t, applied.Findings, 1, "the agents read are saved")
		})
	}
}
