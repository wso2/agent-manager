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

package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/repositories/repomocks"
	sa "github.com/wso2/agent-manager/agent-manager-service/services/shadowagents"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// fastShadowScanner is a scanner that writes progress and checks for a
// cancel every few milliseconds.
func fastShadowScanner(h *shadowScannerHarness, connectors ShadowConnectors) ShadowAgentScanner {
	s := NewShadowAgentScanner(h.repo, connectors, shadowTestKey, discardLogger())
	s.(*shadowAgentScanner).progressEvery = 5 * time.Millisecond
	s.(*shadowAgentScanner).watchEvery = 5 * time.Millisecond
	return s
}

func shadowTestConnection(t *testing.T, name string) models.ShadowConnection {
	t.Helper()
	enc, err := (&shadowAgentService{encryptionKey: shadowTestKey}).encryptSecret(models.ShadowConnectionSecret{})
	require.NoError(t, err)
	return models.ShadowConnection{ID: uuid.New(), OUID: shadowTestOU, Name: name, Provider: models.ShadowProviderOpenAI, SecretEncrypted: enc}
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

// A running connection writes its progress: running with the calls made so
// far (scrubbed); its final result is saved with its agents.
func TestShadowScannerWritesProgress(t *testing.T) {
	c := shadowTestConnection(t, "OpenAI prod")
	scan := models.ShadowScan{ID: uuid.New(), OUID: shadowTestOU, Status: models.ShadowScanRunning, Attempts: 1, ConnectionIDs: []string{c.ID.String()}}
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
				last := h.progress[len(h.progress)-1]
				return last.Outcome == models.ShadowConnectionRunning && len(last.Calls) == 1
			})
			return agentResult("agent_1", calls.Results()...)
		},
	}}
	fastShadowScanner(h, connectors).RunOnce(context.Background())

	assert.True(t, sawCalls, "the calls made so far are written while the connection runs")
	require.NotEmpty(t, h.progress)
	running := h.progress[0]
	assert.Equal(t, models.ShadowConnectionRunning, running.Outcome, "the connection is written as running when it starts")
	assert.Equal(t, c.ID.String(), running.ConnectionID)
	assert.Equal(t, "OpenAI prod", running.ConnectionName)
	assert.Equal(t, models.ShadowProviderOpenAI, running.Provider)
	assert.NotNil(t, running.StartedAt)
	b, err := json.Marshal(h.progress)
	require.NoError(t, err)
	assert.NotContains(t, string(b), "SECRETSECRET", "progress is scrubbed like the final result")

	require.NotNil(t, h.finished, "the last connection to end finishes the scan")
	assert.Equal(t, models.ShadowScanSucceeded, h.finished.Status)
	require.Len(t, h.finished.Results, 1)
	assert.Equal(t, shadowConnectionOK, h.finished.Results[0].Outcome)
	assert.NotNil(t, h.finished.Results[0].StartedAt)
	assert.NotNil(t, h.finished.Results[0].FinishedAt)
	assert.Equal(t, 1, h.finished.FindingsCount)

	applied := h.applied[c.ID.String()]
	require.NotNil(t, applied.Result, "the final result is saved with the agents")
	assert.Equal(t, shadowConnectionOK, applied.Result.Outcome)
	assert.NotNil(t, applied.Result.FinishedAt)
	assert.Equal(t, sa.MaxScanAgents, applied.MaxScanAgents, "the scan's agent limit is checked as the agents are saved")
}

// A connection that ends after the user's cancel committed, before the
// worker noticed it, saves nothing: the repository refuses its result.
func TestShadowScannerApplyAfterCancelSavesNothing(t *testing.T) {
	c := shadowTestConnection(t, "c")
	scan := models.ShadowScan{ID: uuid.New(), OUID: shadowTestOU, Status: models.ShadowScanRunning, Attempts: 1, ConnectionIDs: []string{c.ID.String()}}
	h := newShadowScannerHarness(scan, c)
	connectors := ShadowConnectors{models.ShadowProviderOpenAI: &fakeShadowConnector{
		provider: models.ShadowProviderOpenAI,
		scan: func(sa.Connection) *sa.Result {
			h.cancel() // the cancel commits as the connector returns
			return agentResult("agent_1", models.ShadowScanCallResult{Call: "a", Outcome: models.ShadowCallOK})
		},
	}}
	// The default intervals: the watcher does not notice the cancel first.
	NewShadowAgentScanner(h.repo, connectors, shadowTestKey, discardLogger()).RunOnce(context.Background())
	require.Len(t, h.repo.FinishScanTaskCalls(), 1, "a refused result is not saved again as a failure")
	assert.Empty(t, h.applied, "nothing is applied after the cancel")
	assert.Nil(t, h.finished, "the worker does not overwrite the cancelled scan")
	assert.Empty(t, h.repo.ApplyCorrelationCalls())
}

// A failing progress write is logged and never fails the connection.
func TestShadowScannerProgressFailureIsNotFatal(t *testing.T) {
	c := shadowTestConnection(t, "c")
	scan := models.ShadowScan{ID: uuid.New(), OUID: shadowTestOU, Attempts: 1, ConnectionIDs: []string{c.ID.String()}}
	h := newShadowScannerHarness(scan, c)
	h.repo.UpdateScanTaskProgressFunc = func(context.Context, repositories.ShadowScanTaskRef, models.ShadowScanConnectionResult) (bool, error) {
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

// A connection whose agents cannot be saved fails, and its task still ends,
// so the scan finishes.
func TestShadowScannerSaveFailureFailsTheConnection(t *testing.T) {
	c := shadowTestConnection(t, "c")
	scan := models.ShadowScan{ID: uuid.New(), OUID: shadowTestOU, Attempts: 1, ConnectionIDs: []string{c.ID.String()}}
	h := newShadowScannerHarness(scan, c)
	finish := h.repo.FinishScanTaskFunc
	h.repo.FinishScanTaskFunc = func(ctx context.Context, in repositories.ShadowConnectionApply) (repositories.ShadowScanTaskFinish, error) {
		if len(in.Findings) > 0 {
			return repositories.ShadowScanTaskFinish{}, errors.New("db down")
		}
		return finish(ctx, in)
	}
	connectors := ShadowConnectors{models.ShadowProviderOpenAI: &fakeShadowConnector{
		provider: models.ShadowProviderOpenAI,
		scan: func(sa.Connection) *sa.Result {
			return agentResult("agent_1", models.ShadowScanCallResult{Call: "a", Outcome: models.ShadowCallOK})
		},
	}}
	fastShadowScanner(h, connectors).RunOnce(context.Background())
	require.NotNil(t, h.finished)
	assert.Equal(t, models.ShadowScanFailed, h.finished.Status)
	assert.Equal(t, "failed to save what the scan found", h.finished.Results[0].Message)
	assert.False(t, h.applied[c.ID.String()].Complete)
}

// When the user cancels a running scan, the connection still running has its
// context cancelled and saves nothing; the connection that finished keeps its
// agents; the worker does not record an outcome over the cancel.
func TestShadowScannerStopsOnCancel(t *testing.T) {
	done := shadowTestConnection(t, "done")
	slow := shadowTestConnection(t, "slow")
	slow.Provider = models.ShadowProviderAnthropic
	scan := models.ShadowScan{
		ID: uuid.New(), OUID: shadowTestOU, Status: models.ShadowScanRunning, Attempts: 1,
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
	assert.Empty(t, h.repo.ReleaseScanTaskLeaseCalls(), "a cancelled connection's lease is not released")
}

// A scan cancelled after its claim stops at its first progress write.
func TestShadowScannerStopsOnCancelBeforeStart(t *testing.T) {
	c := shadowTestConnection(t, "c")
	scan := models.ShadowScan{ID: uuid.New(), OUID: shadowTestOU, Status: models.ShadowScanRunning, Attempts: 1, ConnectionIDs: []string{c.ID.String()}}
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
	assert.Empty(t, h.repo.FinishScanTaskCalls())
	assert.Nil(t, h.finished)
}

// A worker claims as many tasks as it has free slots, within the
// organization limits, and fences every write with the attempts value of the
// task's claim, so a worker whose lease another took over writes nothing.
func TestShadowScannerClaimsFreeSlotsAndFencesWrites(t *testing.T) {
	c := shadowTestConnection(t, "c")
	scan := models.ShadowScan{ID: uuid.New(), OUID: shadowTestOU, Status: models.ShadowScanRunning, Attempts: 2, ConnectionIDs: []string{c.ID.String()}}
	h := newShadowScannerHarness(scan, c)
	claim := h.repo.ClaimScanTasksFunc
	var limits []repositories.ShadowScanClaimLimits
	h.repo.ClaimScanTasksFunc = func(
		ctx context.Context, now time.Time, lease time.Duration, l repositories.ShadowScanClaimLimits,
	) ([]repositories.ShadowClaimedTask, error) {
		limits = append(limits, l)
		return claim(ctx, now, lease, l)
	}
	connectors := ShadowConnectors{models.ShadowProviderOpenAI: &fakeShadowConnector{
		provider: models.ShadowProviderOpenAI,
		scan: func(sa.Connection) *sa.Result {
			return agentResult("agent_1", models.ShadowScanCallResult{Call: "a", Outcome: models.ShadowCallOK})
		},
	}}
	s := fastShadowScanner(h, connectors)
	s.(*shadowAgentScanner).limits = repositories.ShadowScanClaimLimits{Slots: 3, OrgLimit: 2, OrgBusyLimit: 1}
	s.RunOnce(context.Background())

	require.NotEmpty(t, limits)
	assert.Equal(t, repositories.ShadowScanClaimLimits{Slots: 3, OrgLimit: 2, OrgBusyLimit: 1}, limits[0],
		"every free slot is offered, with the organization limits")
	require.Len(t, h.repo.FinishScanTaskCalls(), 1)
	assert.Equal(t, 2, h.repo.FinishScanTaskCalls()[0].In.Task.Attempt, "the agents are saved under the claim's attempt")
	require.NotEmpty(t, h.repo.UpdateScanTaskProgressCalls())
	for _, call := range h.repo.UpdateScanTaskProgressCalls() {
		assert.Equal(t, 2, call.Task.Attempt)
	}
	require.NotNil(t, h.finished)
}

// A worker with one slot runs one connection at a time and claims the next
// as soon as one ends, until the scan's last connection finishes it. A
// connection claimed after another saved agents keeps only what the scan's
// agent limit has left.
func TestShadowScannerFillsSlotsAsTasksEnd(t *testing.T) {
	a, b, c := shadowTestConnection(t, "a"), shadowTestConnection(t, "b"), shadowTestConnection(t, "c")
	scan := models.ShadowScan{
		ID: uuid.New(), OUID: shadowTestOU, Status: models.ShadowScanRunning, Attempts: 1,
		ConnectionIDs: []string{a.ID.String(), b.ID.String(), c.ID.String()},
	}
	h := newShadowScannerHarness(scan, a, b, c)
	var running, most int
	var mu sync.Mutex
	connectors := ShadowConnectors{models.ShadowProviderOpenAI: &fakeShadowConnector{
		provider: models.ShadowProviderOpenAI,
		scanCtx: func(ctx context.Context, conn sa.Connection) *sa.Result {
			mu.Lock()
			running++
			most = max(most, running)
			mu.Unlock()
			defer func() {
				mu.Lock()
				running--
				mu.Unlock()
			}()
			return agentsConnector(sa.MaxScanAgents/2).scanCtx(ctx, conn)
		},
	}}
	s := fastShadowScanner(h, connectors)
	s.(*shadowAgentScanner).limits = repositories.ShadowScanClaimLimits{Slots: 1, OrgLimit: 2, OrgBusyLimit: 1}
	s.RunOnce(context.Background())

	assert.Equal(t, 1, most, "one slot runs one connection at a time")
	assert.Len(t, h.repo.FinishScanTaskCalls(), 3)
	require.NotNil(t, h.finished)
	assert.Equal(t, sa.MaxScanAgents, h.finished.FindingsCount, "the scan keeps no more than its limit")
	assert.Len(t, h.applied[c.ID.String()].Findings, 0, "the last connection had nothing left to keep")
	assert.Equal(t, models.ShadowScanPartial, h.finished.Status)
	assert.Len(t, h.repo.ApplyCorrelationCalls(), 1, "the scan is correlated once, when it finishes")
}

// When the lease cannot be renewed because another worker took the task
// over (its lease ran out), the connection stops: its context is cancelled,
// nothing it found is saved, and the outcome is not recorded.
func TestShadowScannerStopsWhenLeaseIsLost(t *testing.T) {
	c := shadowTestConnection(t, "c")
	scan := models.ShadowScan{ID: uuid.New(), OUID: shadowTestOU, Status: models.ShadowScanRunning, Attempts: 1, ConnectionIDs: []string{c.ID.String()}}
	h := newShadowScannerHarness(scan, c)
	h.repo.RenewScanTaskLeasesFunc = func(_ context.Context, refs []repositories.ShadowScanTaskRef, _, _ time.Time) ([]uuid.UUID, error) {
		for _, r := range refs {
			assert.Equal(t, 1, r.Attempt)
		}
		return []uuid.UUID{}, nil // another worker re-claimed it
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
	assert.NotEmpty(t, h.repo.RenewScanTaskLeasesCalls())
	assert.Empty(t, h.applied, "nothing is saved after the lease was lost")
	assert.Empty(t, h.repo.FinishScanTaskCalls(), "the outcome is not recorded over the new holder's")
	for _, call := range h.repo.RenewScanTaskLeasesCalls() {
		assert.True(t, call.Until.After(time.Now()), "a lease taken over is not released")
	}
	assert.Empty(t, h.repo.ReleaseScanTaskLeaseCalls(), "a lease taken over is not released")
}

// Stopping the worker stops its running connections without saving
// anything: their leases run out and another worker takes them over.
func TestShadowScannerStopSavesNothing(t *testing.T) {
	c := shadowTestConnection(t, "c")
	scan := models.ShadowScan{ID: uuid.New(), OUID: shadowTestOU, Status: models.ShadowScanRunning, Attempts: 1, ConnectionIDs: []string{c.ID.String()}}
	h := newShadowScannerHarness(scan, c)
	started := make(chan struct{})
	var cause error
	connectors := ShadowConnectors{models.ShadowProviderOpenAI: &fakeShadowConnector{
		provider: models.ShadowProviderOpenAI,
		scanCtx: func(ctx context.Context, _ sa.Connection) *sa.Result {
			close(started)
			select {
			case <-ctx.Done():
				cause = ctx.Err()
			case <-time.After(5 * time.Second):
			}
			return agentResult("agent_1", models.ShadowScanCallResult{Call: "a", Outcome: models.ShadowCallOK})
		},
	}}
	s := fastShadowScanner(h, connectors)
	require.NoError(t, s.Start(context.Background()))
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the worker did not claim the task")
	}
	require.NoError(t, s.Stop())

	require.ErrorIs(t, cause, context.Canceled, "stopping cancels the running connection")
	assert.Empty(t, h.repo.FinishScanTaskCalls(), "a stopped connection saves nothing")
	assert.Nil(t, h.finished)
}

// Stopping the worker releases the leases of the connections it stopped, so
// another worker takes them over at once rather than when the leases run
// out. The release is fenced by the claim and is not cut by the stop.
func TestShadowScannerStopReleasesTheLease(t *testing.T) {
	c := shadowTestConnection(t, "c")
	scan := models.ShadowScan{ID: uuid.New(), OUID: shadowTestOU, Status: models.ShadowScanRunning, Attempts: 1, ConnectionIDs: []string{c.ID.String()}}
	h := newShadowScannerHarness(scan, c)
	var releaseCtxErr error
	var hasDeadline bool
	h.repo.ReleaseScanTaskLeaseFunc = func(ctx context.Context, _ repositories.ShadowScanTaskRef, _ time.Time) (bool, error) {
		releaseCtxErr = ctx.Err()
		_, hasDeadline = ctx.Deadline()
		return true, nil
	}
	started := make(chan struct{})
	connectors := ShadowConnectors{models.ShadowProviderOpenAI: &fakeShadowConnector{
		provider: models.ShadowProviderOpenAI,
		scanCtx: func(ctx context.Context, _ sa.Connection) *sa.Result {
			close(started)
			<-ctx.Done()
			return agentResult("agent_1", models.ShadowScanCallResult{Call: "a", Outcome: models.ShadowCallOK})
		},
	}}
	s := fastShadowScanner(h, connectors)
	// The current time, not a fixed date: the connection's time limit is a
	// deadline counted from it, and one already past would end the
	// connection before the stop.
	now := time.Now().UTC()
	s.(*shadowAgentScanner).now = func() time.Time { return now }
	require.NoError(t, s.Start(context.Background()))
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the worker did not claim the task")
	}
	require.NoError(t, s.Stop())

	calls := h.repo.ReleaseScanTaskLeaseCalls()
	require.Len(t, calls, 1, "the stopped connection's lease is released once")
	assert.True(t, calls[0].Now.Equal(now), "the lease ends now")
	assert.Equal(t, h.tasks[0].ID, calls[0].Task.ID)
	assert.Equal(t, 1, calls[0].Task.Attempt, "the release is fenced by the claim")
	require.NoError(t, releaseCtxErr, "the stop does not cancel the release")
	assert.True(t, hasDeadline, "the release cannot hold up the stop for long")
	assert.Empty(t, h.repo.FinishScanTaskCalls(), "a stopped connection saves nothing")
}

// A scan given up after its workers stopped fails the connections its last
// attempts left queued or running, and keeps the ones that finished.
func TestShadowScannerGiveUpFailsUnfinishedConnections(t *testing.T) {
	a, b, q := shadowTestConnection(t, "a"), shadowTestConnection(t, "b"), shadowTestConnection(t, "queued")
	scan := models.ShadowScan{
		ID: uuid.New(), OUID: shadowTestOU, Attempts: shadowScanMaxAttempts + 1,
		ConnectionIDs: []string{a.ID.String(), b.ID.String(), q.ID.String()},
		Results: []models.ShadowScanConnectionResult{
			{ConnectionID: a.ID.String(), ConnectionName: "a", Outcome: shadowConnectionOK, FindingsCount: 3},
			{
				ConnectionID: b.ID.String(), ConnectionName: "b", Outcome: models.ShadowConnectionRunning,
				Calls: []models.ShadowScanCallResult{{Call: "GET /v1/agents", Outcome: models.ShadowCallOK}},
			},
			{ConnectionID: q.ID.String(), Outcome: models.ShadowConnectionQueued},
		},
	}
	h := newShadowScannerHarness(scan, a, b, q)
	NewShadowAgentScanner(h.repo, ShadowConnectors{}, shadowTestKey, discardLogger()).RunOnce(context.Background())
	require.NotNil(t, h.finished)
	require.Len(t, h.finished.Results, 3)
	assert.Equal(t, shadowConnectionOK, h.finished.Results[0].Outcome)
	assert.Equal(t, shadowConnectionFailed, h.finished.Results[1].Outcome)
	assert.Contains(t, h.finished.Results[1].Message, "gave up")
	assert.Len(t, h.finished.Results[1].Calls, 1, "the calls its last attempt made are kept")
	assert.Equal(t, shadowConnectionFailed, h.finished.Results[2].Outcome)
	assert.Equal(t, "queued", h.finished.Results[2].ConnectionName, "a queued connection gets its name")
	assert.Equal(t, models.ShadowProviderOpenAI, h.finished.Results[2].Provider)
	assert.Equal(t, 3, h.finished.FindingsCount, "agents of the connections that finished are counted")
	assert.Equal(t, models.ShadowScanPartial, h.finished.Status)
}

// A claim the worker released when it was stopping is not counted as an
// attempt: a task claimed once more than the attempts allow, after one
// release, still runs.
func TestShadowScannerReleasedClaimIsNotCountedAsAnAttempt(t *testing.T) {
	c := shadowTestConnection(t, "c")
	scan := models.ShadowScan{ID: uuid.New(), OUID: shadowTestOU, Attempts: shadowScanMaxAttempts + 1, ConnectionIDs: []string{c.ID.String()}}
	h := newShadowScannerHarness(scan, c)
	h.tasks[0].Releases = 1
	connectors := ShadowConnectors{models.ShadowProviderOpenAI: &fakeShadowConnector{provider: models.ShadowProviderOpenAI, scan: func(sa.Connection) *sa.Result {
		return agentResult("agent_1", models.ShadowScanCallResult{Call: "GET /v1/agents", Outcome: models.ShadowCallOK, Items: 1})
	}}}
	fastShadowScanner(h, connectors).RunOnce(context.Background())
	require.NotNil(t, h.finished)
	require.Len(t, h.finished.Results, 1)
	assert.Equal(t, shadowConnectionOK, h.finished.Results[0].Outcome, "the connection runs, not given up")
	assert.Equal(t, 1, h.finished.FindingsCount)
}

// ---- cancel ----

func cancelFixture(status string) (*repomocks.ShadowAgentRepositoryMock, *models.ShadowScan) {
	scan := &models.ShadowScan{ID: uuid.New(), OUID: shadowTestOU, Status: status, ConnectionIDs: []string{uuid.NewString()}}
	repo := &repomocks.ShadowAgentRepositoryMock{
		GetScanFunc: func(_ context.Context, ouID string, id uuid.UUID) (*models.ShadowScan, error) {
			if ouID != shadowTestOU || id != scan.ID {
				return nil, gorm.ErrRecordNotFound
			}
			s := *scan
			return &s, nil
		},
		PruneScansFunc: func(context.Context, string, []uuid.UUID, int) (int64, error) { return 0, nil },
	}
	return repo, scan
}

func TestShadowCancelQueuedAndRunningScans(t *testing.T) {
	for _, status := range []string{models.ShadowScanQueued, models.ShadowScanRunning} {
		t.Run(status, func(t *testing.T) {
			repo, scan := cancelFixture(status)
			repo.CancelActiveScanFunc = func(_ context.Context, ouID string, id uuid.UUID, _ time.Time) (bool, error) {
				assert.Equal(t, shadowTestOU, ouID)
				assert.Equal(t, scan.ID, id)
				scan.Status = models.ShadowScanFailed
				scan.Results = []models.ShadowScanConnectionResult{{
					ConnectionID: scan.ConnectionIDs[0], Outcome: shadowConnectionFailed, Message: models.ShadowConnectionCancelledMessage,
				}}
				return true, nil
			}
			// CancelPendingScan is nil: reaching it panics. So are the
			// correlation funcs: a scan that never started saved no agents.
			svc := newShadowSvc(repo)
			got, err := svc.CancelRunnerScan(context.Background(), shadowTestOU, scan.ID)
			require.NoError(t, err)
			waitForPrunes(svc)
			assert.Equal(t, models.ShadowScanFailed, got.Status)
			assert.Equal(t, models.ShadowConnectionCancelledMessage, got.Results[0].Message)
			require.Len(t, repo.CancelActiveScanCalls(), 1)
			require.Len(t, repo.PruneScansCalls(), 1, "a cancelled scan has finished: its source's old scans may go")
			assert.Equal(t, []uuid.UUID{uuid.MustParse(scan.ConnectionIDs[0])}, repo.PruneScansCalls()[0].ConnectionIDs)
		})
	}
}

// Cancelling a scan that started recomputes the possible duplicates across
// connections, since the connections that finished kept their agents.
func TestShadowCancelStartedScanCorrelates(t *testing.T) {
	repo, scan := cancelFixture(models.ShadowScanRunning)
	started := time.Now().UTC()
	scan.StartedAt = &started
	repo.CancelActiveScanFunc = func(context.Context, string, uuid.UUID, time.Time) (bool, error) {
		scan.Status = models.ShadowScanFailed
		return true, nil
	}
	repo.ListOrgFindingsFunc = func(context.Context, string) ([]models.ShadowFinding, error) { return []models.ShadowFinding{}, nil }
	repo.ApplyCorrelationFunc = func(context.Context, string, map[uuid.UUID][]models.ShadowFindingRelation,
		map[uuid.UUID][]models.ShadowFindingSignal,
	) error {
		return errors.New("db down")
	}
	got, err := newShadowSvc(repo).CancelRunnerScan(context.Background(), shadowTestOU, scan.ID)
	require.NoError(t, err, "a failed correlation does not fail the cancel")
	assert.Equal(t, models.ShadowScanFailed, got.Status)
	assert.Len(t, repo.ApplyCorrelationCalls(), 1)
}

func TestShadowCancelFinishedScanIsRefused(t *testing.T) {
	for _, status := range []string{models.ShadowScanSucceeded, models.ShadowScanPartial, models.ShadowScanFailed} {
		t.Run(status, func(t *testing.T) {
			repo, scan := cancelFixture(status)
			// Every cancel func is nil: reaching one panics.
			_, err := newShadowSvc(repo).CancelRunnerScan(context.Background(), shadowTestOU, scan.ID)
			require.ErrorIs(t, err, utils.ErrShadowScanFinished)
		})
	}

	// It finished between the read and the cancel.
	repo, scan := cancelFixture(models.ShadowScanRunning)
	repo.CancelActiveScanFunc = func(context.Context, string, uuid.UUID, time.Time) (bool, error) {
		scan.Status = models.ShadowScanSucceeded
		return false, nil
	}
	_, err := newShadowSvc(repo).CancelRunnerScan(context.Background(), shadowTestOU, scan.ID)
	require.ErrorIs(t, err, utils.ErrShadowScanFinished)

	_, err = newShadowSvc(repo).CancelRunnerScan(context.Background(), "ou-other", scan.ID)
	require.ErrorIs(t, err, utils.ErrShadowScanNotFound, "another org's scan is not found")

	// Every connection finished: an older replica, running the scan whole,
	// is recording it (during a rolling upgrade).
	repo, scan = cancelFixture(models.ShadowScanRunning)
	repo.CancelActiveScanFunc = func(context.Context, string, uuid.UUID, time.Time) (bool, error) { return false, nil }
	_, err = newShadowSvc(repo).CancelRunnerScan(context.Background(), shadowTestOU, scan.ID)
	require.ErrorIs(t, err, utils.ErrShadowScanFinished)
}

// agentsConnector is a connector that lists count agents through the
// findings index the scanner limits.
func agentsConnector(count int) *fakeShadowConnector {
	return &fakeShadowConnector{
		provider: models.ShadowProviderOpenAI,
		scanCtx: func(ctx context.Context, _ sa.Connection) *sa.Result {
			fs := sa.NewFindingsFor(ctx)
			for i := range count {
				f := fs.Get(models.ShadowKindPlatformAgent, fmt.Sprintf("agent_%d", i))
				f.Signals = []sa.Signal{{Code: sa.SigOpenAIAgentObject, Source: "GET /v1/agents"}}
			}
			ok := models.ShadowScanCallResult{Call: "GET /v1/agents", Outcome: models.ShadowCallOK, Items: count}
			return &sa.Result{Findings: fs.All(), Calls: []models.ShadowScanCallResult{ok}}
		},
	}
}

// A connection that lists more agents than a scan keeps saves the first
// sa.MaxScanAgents; its result is partial, so the agents not kept are not
// marked as gone.
func TestShadowScannerKeepsNoMoreAgentsThanTheLimit(t *testing.T) {
	c := shadowTestConnection(t, "OpenAI prod")
	scan := models.ShadowScan{ID: uuid.New(), OUID: shadowTestOU, Status: models.ShadowScanRunning, Attempts: 1, ConnectionIDs: []string{c.ID.String()}}
	h := newShadowScannerHarness(scan, c)
	connectors := ShadowConnectors{models.ShadowProviderOpenAI: agentsConnector(sa.MaxScanAgents + 5)}
	fastShadowScanner(h, connectors).RunOnce(context.Background())

	applied := h.applied[c.ID.String()]
	require.NotNil(t, applied.Result)
	assert.Len(t, applied.Findings, sa.MaxScanAgents)
	assert.False(t, applied.Complete, "agents not kept are not marked as gone")
	assert.Equal(t, shadowConnectionPartial, applied.Result.Outcome)
	var limit *models.ShadowScanCallResult
	for i := range applied.Result.Calls {
		if applied.Result.Calls[i].Call == "agent limit" {
			limit = &applied.Result.Calls[i]
		}
	}
	require.NotNil(t, limit, "the result says the agent limit was reached")
	assert.Equal(t, models.ShadowCallFailed, limit.Outcome)
}

// The connections of one scan share its agent limit.
func TestShadowScannerConnectionsShareTheAgentLimit(t *testing.T) {
	a := shadowTestConnection(t, "OpenAI a")
	b := shadowTestConnection(t, "OpenAI b")
	scan := models.ShadowScan{ID: uuid.New(), OUID: shadowTestOU, Status: models.ShadowScanRunning, Attempts: 1, ConnectionIDs: []string{a.ID.String(), b.ID.String()}}
	h := newShadowScannerHarness(scan, a, b)
	connectors := ShadowConnectors{models.ShadowProviderOpenAI: agentsConnector(sa.MaxScanAgents * 3 / 4)}
	fastShadowScanner(h, connectors).RunOnce(context.Background())

	kept := len(h.applied[a.ID.String()].Findings) + len(h.applied[b.ID.String()].Findings)
	assert.Equal(t, sa.MaxScanAgents, kept, "both connections together keep no more than the scan's limit")
	require.NotNil(t, h.finished)
	assert.Equal(t, models.ShadowScanPartial, h.finished.Status)
}

// timeLimitedScanner is a fast scanner with the given time limits.
func timeLimitedScanner(h *shadowScannerHarness, connectors ShadowConnectors, limits shadowScanTimeLimits) ShadowAgentScanner {
	s := fastShadowScanner(h, connectors)
	s.(*shadowAgentScanner).timeLimits = limits
	return s
}

// blockingConnector lists one agent with a call that worked, then waits for
// its context to end, as a slow platform does.
func blockingConnector(provider string) *fakeShadowConnector {
	return &fakeShadowConnector{provider: provider, scanCtx: func(ctx context.Context, _ sa.Connection) *sa.Result {
		<-ctx.Done()
		res := agentResult("agent_"+provider,
			models.ShadowScanCallResult{Call: "GET /agents", Outcome: models.ShadowCallOK, Items: 1},
			models.ShadowScanCallResult{Call: "GET /agents?page=2", Outcome: models.ShadowCallFailed, Message: ctx.Err().Error()})
		if provider == models.ShadowProviderBedrock {
			res.Findings[0].Signals = []sa.Signal{{Code: sa.SigBedrockClassicAgent, Source: "ListAgents"}}
		}
		return res
	}}
}

func TestShadowScanTimeLimitsByProvider(t *testing.T) {
	l := shadowScanTimeLimits{connection: time.Minute, google: 2 * time.Minute, bedrock: 3 * time.Minute, scan: time.Hour}
	assert.Equal(t, time.Minute, l.forProvider(models.ShadowProviderOpenAI))
	assert.Equal(t, time.Minute, l.forProvider(models.ShadowProviderAnthropic))
	assert.Equal(t, time.Minute, l.forProvider(models.ShadowProviderFoundry))
	assert.Equal(t, 2*time.Minute, l.forProvider(models.ShadowProviderGoogle))
	assert.Equal(t, 3*time.Minute, l.forProvider(models.ShadowProviderBedrock))

	assert.Equal(t, "60 minute", shadowLimitText(time.Hour))
	assert.Equal(t, "10 minute", shadowLimitText(10*time.Minute))
	assert.Equal(t, "45 second", shadowLimitText(45*time.Second))
	assert.Equal(t, "1m30s", shadowLimitText(90*time.Second))
}

// A connection cut by its platform's time limit keeps what it found, is
// partial and marks nothing gone; a connection of another platform, with its
// own limit, is not cut.
func TestShadowScannerConnectionTimeLimit(t *testing.T) {
	slow := shadowTestConnection(t, "slow")
	slow.Provider = models.ShadowProviderBedrock
	fast := shadowTestConnection(t, "fast")
	started := time.Now().UTC()
	scan := models.ShadowScan{
		ID: uuid.New(), OUID: shadowTestOU, Attempts: 1, StartedAt: &started,
		ConnectionIDs: []string{slow.ID.String(), fast.ID.String()},
	}
	h := newShadowScannerHarness(scan, slow, fast)
	connectors := ShadowConnectors{
		models.ShadowProviderBedrock: blockingConnector(models.ShadowProviderBedrock),
		models.ShadowProviderOpenAI: &fakeShadowConnector{provider: models.ShadowProviderOpenAI, scan: func(sa.Connection) *sa.Result {
			return agentResult("agent_fast", models.ShadowScanCallResult{Call: "GET /v1/agents", Outcome: models.ShadowCallOK, Items: 1})
		}},
	}
	limits := shadowScanTimeLimits{connection: time.Hour, google: time.Hour, bedrock: 50 * time.Millisecond, scan: time.Hour}
	timeLimitedScanner(h, connectors, limits).RunOnce(context.Background())

	require.NotNil(t, h.finished)
	assert.Equal(t, models.ShadowScanPartial, h.finished.Status)
	cut := h.finished.Results[0]
	assert.Equal(t, shadowConnectionPartial, cut.Outcome)
	assert.Equal(t, "Stopped: the connection reached its 50ms time limit; the results are partial.", cut.Message)
	assert.Equal(t, 1, cut.FindingsCount, "what the connection found before the limit is kept")
	assert.False(t, h.applied[slow.ID.String()].Complete, "a connection cut by its time limit marks nothing gone")
	assert.Equal(t, shadowConnectionOK, h.finished.Results[1].Outcome)
	assert.True(t, h.applied[fast.ID.String()].Complete)
}

// The scan's time limit runs from its start: a connection still running when
// it is reached is cut, and says the scan's limit stopped it.
func TestShadowScannerScanTimeLimitCutsARunningConnection(t *testing.T) {
	c := shadowTestConnection(t, "c")
	// The scan's limit comes 2 seconds after the test starts: time enough
	// for the connection to start before it.
	started := time.Now().UTC().Add(-time.Hour + 2*time.Second)
	scan := models.ShadowScan{ID: uuid.New(), OUID: shadowTestOU, Attempts: 1, StartedAt: &started, ConnectionIDs: []string{c.ID.String()}}
	h := newShadowScannerHarness(scan, c)
	connectors := ShadowConnectors{models.ShadowProviderOpenAI: blockingConnector(models.ShadowProviderOpenAI)}
	limits := shadowScanTimeLimits{connection: 10 * time.Minute, google: time.Hour, bedrock: time.Hour, scan: time.Hour}
	timeLimitedScanner(h, connectors, limits).RunOnce(context.Background())

	require.NotNil(t, h.finished)
	assert.Equal(t, models.ShadowScanPartial, h.finished.Status)
	assert.Equal(t, "Stopped: the scan reached its 60 minute time limit; the results are partial.", h.finished.Results[0].Message)
	assert.False(t, h.applied[c.ID.String()].Complete)
}

// A connection whose task starts after the scan's time limit is not scanned:
// it ends at once with a message, and the scan keeps the connections that
// finished in time.
func TestShadowScannerScanTimeLimitSkipsConnectionsNotStarted(t *testing.T) {
	done, late := shadowTestConnection(t, "done"), shadowTestConnection(t, "late")
	started := time.Now().UTC().Add(-2 * time.Hour)
	scan := models.ShadowScan{
		ID: uuid.New(), OUID: shadowTestOU, Attempts: 1, StartedAt: &started,
		ConnectionIDs: []string{done.ID.String(), late.ID.String()},
		Results: []models.ShadowScanConnectionResult{
			{ConnectionID: done.ID.String(), ConnectionName: "done", Outcome: shadowConnectionOK, FindingsCount: 3},
		},
	}
	h := newShadowScannerHarness(scan, done, late)
	connectors := ShadowConnectors{models.ShadowProviderOpenAI: &fakeShadowConnector{
		provider: models.ShadowProviderOpenAI,
		scan: func(sa.Connection) *sa.Result {
			t.Error("a connection not started before the scan's time limit is not scanned")
			return &sa.Result{}
		},
	}}
	limits := shadowScanTimeLimits{connection: time.Minute, google: time.Minute, bedrock: time.Minute, scan: time.Hour}
	timeLimitedScanner(h, connectors, limits).RunOnce(context.Background())

	require.NotNil(t, h.finished)
	assert.Equal(t, models.ShadowScanPartial, h.finished.Status)
	assert.Equal(t, 3, h.finished.FindingsCount)
	skipped := h.finished.Results[1]
	assert.Equal(t, shadowConnectionFailed, skipped.Outcome)
	assert.Equal(t, "Not scanned: the scan reached its 60 minute time limit.", skipped.Message)
	assert.Equal(t, "late", skipped.ConnectionName, "a connection not scanned gets its name")
	assert.NotNil(t, skipped.FinishedAt)
	assert.Empty(t, h.applied[late.ID.String()].Findings)
	assert.False(t, h.applied[late.ID.String()].Complete, "a connection not scanned marks nothing gone")
}

// A connection whose preparation outlasts the scan's time limit is not
// scanned: its connector is never called.
func TestShadowScannerScanTimeLimitReachedWhilePreparing(t *testing.T) {
	conn := shadowTestConnection(t, "slow")
	started := time.Now().UTC().Add(-time.Hour + 100*time.Millisecond)
	scan := models.ShadowScan{
		ID: uuid.New(), OUID: shadowTestOU, Attempts: 1, StartedAt: &started,
		ConnectionIDs: []string{conn.ID.String()},
	}
	h := newShadowScannerHarness(scan, conn)
	get := h.repo.GetConnectionFunc
	h.repo.GetConnectionFunc = func(ctx context.Context, ou string, id uuid.UUID) (*models.ShadowConnection, error) {
		time.Sleep(300 * time.Millisecond)
		return get(ctx, ou, id)
	}
	connectors := ShadowConnectors{models.ShadowProviderOpenAI: &fakeShadowConnector{
		provider: models.ShadowProviderOpenAI,
		scan: func(sa.Connection) *sa.Result {
			t.Error("a connection prepared after the scan's time limit is not scanned")
			return &sa.Result{}
		},
	}}
	limits := shadowScanTimeLimits{connection: time.Minute, google: time.Minute, bedrock: time.Minute, scan: time.Hour}
	timeLimitedScanner(h, connectors, limits).RunOnce(context.Background())

	require.NotNil(t, h.finished)
	skipped := h.finished.Results[0]
	assert.Equal(t, shadowConnectionFailed, skipped.Outcome)
	assert.Equal(t, "Not scanned: the scan reached its 60 minute time limit.", skipped.Message)
	assert.False(t, h.applied[conn.ID.String()].Complete, "a connection not scanned marks nothing gone")
}

// A task this worker still runs when its lease ran out and a claim gave it
// back as a new attempt: the older run stops, both count against the slots
// until they end, and only the new attempt's result is saved.
func TestShadowScannerReclaimedTaskStopsTheOlderRun(t *testing.T) {
	conn := shadowTestConnection(t, "reclaimed")
	scan := models.ShadowScan{ID: uuid.New(), OUID: shadowTestOU, Attempts: 1, ConnectionIDs: []string{conn.ID.String()}}
	h := newShadowScannerHarness(scan, conn)
	olderRunning, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	var olderCause error
	connectors := ShadowConnectors{models.ShadowProviderOpenAI: &fakeShadowConnector{
		provider: models.ShadowProviderOpenAI,
		scanCtx: func(ctx context.Context, _ sa.Connection) *sa.Result {
			if calls.Add(1) == 1 {
				close(olderRunning)
				select {
				case <-ctx.Done():
					olderCause = context.Cause(ctx)
				case <-time.After(5 * time.Second):
				}
				<-release
				return &sa.Result{}
			}
			<-release
			return agentResult("agent_1", models.ShadowScanCallResult{Call: "a", Outcome: models.ShadowCallOK})
		},
	}}
	s := fastShadowScanner(h, connectors).(*shadowAgentScanner)
	ctx := context.Background()
	claims, err := h.repo.ClaimScanTasks(ctx, time.Now(), shadowScanLease, repositories.ShadowScanClaimLimits{Slots: 1})
	require.NoError(t, err)
	require.Len(t, claims, 1)
	older, newer := claims[0], claims[0]
	newer.Task.Attempts++

	s.start(ctx, &older)
	<-olderRunning
	s.start(ctx, &newer)
	assert.Equal(t, 2, s.runningCount(), "both runs hold a slot until they end")
	close(release)
	s.tasks.Wait()

	require.ErrorIs(t, olderCause, errShadowScanCancelled, "the older run stops when its task is taken over")
	assert.Equal(t, int32(2), calls.Load())
	require.Len(t, h.repo.FinishScanTaskCalls(), 1, "only the new attempt saves its result")
	assert.Equal(t, 2, h.repo.FinishScanTaskCalls()[0].In.Task.Attempt)
	assert.Zero(t, s.runningCount())
}

// A connection cut by a time limit that finds, when it saves, the scan's
// agent limit used up (by a connection running elsewhere) still says the
// time limit stopped it; its calls show the agent limit.
func TestShadowScannerTimeLimitKeepsItsMessageAtTheAgentLimit(t *testing.T) {
	c := shadowTestConnection(t, "slow")
	started := time.Now().UTC()
	scan := models.ShadowScan{ID: uuid.New(), OUID: shadowTestOU, Attempts: 1, StartedAt: &started, ConnectionIDs: []string{c.ID.String()}}
	h := newShadowScannerHarness(scan, c)
	slow := blockingConnector(models.ShadowProviderOpenAI)
	blocked := slow.scanCtx
	slow.scanCtx = func(ctx context.Context, conn sa.Connection) *sa.Result {
		res := blocked(ctx, conn)
		// A connection on another replica saves the scan's last agents.
		h.mu.Lock()
		h.results["elsewhere"] = models.ShadowScanConnectionResult{
			ConnectionID: "elsewhere", Outcome: shadowConnectionOK, FindingsCount: sa.MaxScanAgents,
		}
		h.mu.Unlock()
		return res
	}
	limits := shadowScanTimeLimits{connection: 50 * time.Millisecond, google: time.Hour, bedrock: time.Hour, scan: time.Hour}
	timeLimitedScanner(h, ShadowConnectors{models.ShadowProviderOpenAI: slow}, limits).RunOnce(context.Background())

	require.NotNil(t, h.finished)
	got := h.finished.Results[0]
	assert.Equal(t, shadowConnectionPartial, got.Outcome)
	assert.Equal(t, "Stopped: the connection reached its 50ms time limit; the results are partial.", got.Message)
	assert.Zero(t, got.FindingsCount, "the scan had no agent left")
	assert.True(t, hasAgentLimitCall(got.Calls), "its calls show the agent limit")
	assert.False(t, h.applied[c.ID.String()].Complete)
}

// A connector that ignores its context and runs past its time limit by more
// than the grace is given up on: its connection fails with the calls it made
// so far and saves no agents, its slot goes to the next task, and its lease
// is no longer renewed. Nothing is saved when it returns later.
func TestShadowScannerGivesUpOnAConnectorPastItsTimeLimit(t *testing.T) {
	stuck := shadowTestConnection(t, "stuck")
	stuck.Provider = models.ShadowProviderBedrock
	next := shadowTestConnection(t, "next")
	started := time.Now().UTC()
	scan := models.ShadowScan{
		ID: uuid.New(), OUID: shadowTestOU, Attempts: 1, StartedAt: &started,
		ConnectionIDs: []string{stuck.ID.String(), next.ID.String()},
	}
	h := newShadowScannerHarness(scan, stuck, next)
	release, returned := make(chan struct{}), make(chan struct{})
	connectors := ShadowConnectors{
		models.ShadowProviderBedrock: &fakeShadowConnector{
			provider: models.ShadowProviderBedrock,
			scanCtx: func(ctx context.Context, _ sa.Connection) *sa.Result {
				defer close(returned)
				calls := sa.NewCallsFor(ctx)
				calls.Record("ListAgents us-east-1", 1, nil)
				<-release // ignores ctx
				return agentResult("agent_stuck", calls.Results()...)
			},
		},
		models.ShadowProviderOpenAI: &fakeShadowConnector{provider: models.ShadowProviderOpenAI, scan: func(sa.Connection) *sa.Result {
			return agentResult("agent_next", models.ShadowScanCallResult{Call: "GET /v1/agents", Outcome: models.ShadowCallOK, Items: 1})
		}},
	}
	limits := shadowScanTimeLimits{connection: time.Hour, google: time.Hour, bedrock: 30 * time.Millisecond, scan: time.Hour}
	s := timeLimitedScanner(h, connectors, limits).(*shadowAgentScanner)
	s.limits.Slots = 1 // the next connection runs only once the stuck one's slot is freed
	s.stuckGrace = 20 * time.Millisecond
	s.renewEvery = 5 * time.Millisecond
	stopped := newLogSignal("Shadow agent scan of a connection stopped")
	s.logger = slog.New(stopped)
	var renewedAfterGivingUp bool
	h.repo.RenewScanTaskLeasesFunc = func(
		_ context.Context, refs []repositories.ShadowScanTaskRef, _, _ time.Time,
	) ([]uuid.UUID, error) {
		out := []uuid.UUID{}
		h.mu.Lock()
		defer h.mu.Unlock()
		for _, r := range refs {
			if h.done[r.ID] && r.ID == h.tasks[0].ID {
				renewedAfterGivingUp = true
			}
			out = append(out, r.ID)
		}
		return out, nil
	}

	finished := make(chan struct{})
	go func() {
		defer close(finished)
		s.RunOnce(context.Background())
	}()
	select {
	case <-finished:
	case <-time.After(10 * time.Second):
		close(release)
		t.Fatal("the worker waited for a connector that ignores its context")
	}

	require.NotNil(t, h.finished, "the scan finishes without the stuck connector")
	assert.Equal(t, models.ShadowScanPartial, h.finished.Status)
	got := h.finished.Results[0]
	assert.Equal(t, shadowConnectionFailed, got.Outcome)
	assert.Equal(t, "Stopped: the connection reached its 30ms time limit, but its platform calls did not end; "+
		"nothing it found is saved.", got.Message)
	require.Len(t, got.Calls, 1, "the calls made so far are kept")
	assert.Equal(t, "ListAgents us-east-1", got.Calls[0].Call)
	assert.Zero(t, got.FindingsCount)
	assert.Empty(t, h.applied[stuck.ID.String()].Findings, "no agents are saved")
	assert.False(t, h.applied[stuck.ID.String()].Complete, "nothing is marked gone")
	assert.Equal(t, shadowConnectionOK, h.finished.Results[1].Outcome, "the freed slot runs the next connection")
	assert.False(t, renewedAfterGivingUp, "the stuck connection's lease is not renewed once given up on")

	close(release)
	select {
	case <-returned:
	case <-time.After(5 * time.Second):
		t.Fatal("the stuck connector did not return")
	}
	select {
	case <-stopped.seen:
	case <-time.After(5 * time.Second):
		t.Fatal("the stuck connection's run did not end after its connector returned")
	}
	require.ErrorIs(t, stopped.cause(), errShadowConnectorStuck,
		"the run ends as given up on, so it neither saves nor releases the lease")
	assert.Len(t, h.repo.FinishScanTaskCalls(), 2, "nothing is saved when the stuck connector returns")
}

// A connector that returns before the worker gives up on it is not given
// up on, and once it is given up on, the run's context ends with that cause
// before the connector's result could be saved.
func TestShadowTaskRunGivesUpOnlyOnARunningConnector(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	run := &shadowTaskRun{cancel: cancel}
	now := time.Now()

	run.connectorRunning(now.Add(-time.Second), "the connection reached its 10 minute time limit")
	run.connectorEnded()
	_, stuck := run.giveUpIfStuck(now)
	assert.False(t, stuck, "a connector that returned is not given up on")
	require.NoError(t, ctx.Err())

	run.connectorRunning(now.Add(time.Second), "the connection reached its 10 minute time limit")
	_, stuck = run.giveUpIfStuck(now)
	assert.False(t, stuck, "a connector within its grace is not given up on")
	require.NoError(t, ctx.Err())

	run.connectorRunning(now.Add(-time.Second), "the connection reached its 10 minute time limit")
	limitText, stuck := run.giveUpIfStuck(now)
	assert.True(t, stuck)
	assert.Equal(t, "the connection reached its 10 minute time limit", limitText)
	assert.ErrorIs(t, context.Cause(ctx), errShadowConnectorStuck, "giving up ends the run's context at once")
}

// Stopping the worker does not wait for ever on a connector that ignores its
// context and is still within its time limit: the stop waits at most
// stopWait, and the connection saves nothing.
func TestShadowScannerStopDoesNotWaitForAConnectorThatIgnoresItsContext(t *testing.T) {
	c := shadowTestConnection(t, "c")
	scan := models.ShadowScan{ID: uuid.New(), OUID: shadowTestOU, Status: models.ShadowScanRunning, Attempts: 1, ConnectionIDs: []string{c.ID.String()}}
	h := newShadowScannerHarness(scan, c)
	started, release := make(chan struct{}), make(chan struct{})
	connectors := ShadowConnectors{models.ShadowProviderOpenAI: &fakeShadowConnector{
		provider: models.ShadowProviderOpenAI,
		scanCtx: func(_ context.Context, _ sa.Connection) *sa.Result {
			close(started)
			<-release // ignores ctx
			return agentResult("agent_1", models.ShadowScanCallResult{Call: "a", Outcome: models.ShadowCallOK})
		},
	}}
	s := fastShadowScanner(h, connectors)
	s.(*shadowAgentScanner).stopWait = 50 * time.Millisecond
	defer close(release)
	require.NoError(t, s.Start(context.Background()))
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the worker did not claim the task")
	}

	stoppedAt := make(chan error)
	go func() { stoppedAt <- s.Stop() }()
	select {
	case err := <-stoppedAt:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("the stop waited for a connector that ignores its context")
	}
	assert.Zero(t, s.(*shadowAgentScanner).runningCount(), "the connection left behind frees its slot")
	assert.Empty(t, h.repo.FinishScanTaskCalls(), "a stopped connection saves nothing")
}

// A stop does not wait on the write that fails a connection given up on:
// the write ends with the stop, and has its own time limit too. Nothing is
// saved, so the task runs again when its lease runs out.
func TestShadowScannerStopDoesNotWaitForAGiveUp(t *testing.T) {
	c := shadowTestConnection(t, "stuck")
	c.Provider = models.ShadowProviderBedrock
	started := time.Now().UTC()
	scan := models.ShadowScan{
		ID: uuid.New(), OUID: shadowTestOU, Status: models.ShadowScanRunning, Attempts: 1, StartedAt: &started,
		ConnectionIDs: []string{c.ID.String()},
	}
	h := newShadowScannerHarness(scan, c)
	release := make(chan struct{})
	defer close(release)
	connectors := ShadowConnectors{models.ShadowProviderBedrock: &fakeShadowConnector{
		provider: models.ShadowProviderBedrock,
		scanCtx: func(_ context.Context, _ sa.Connection) *sa.Result {
			<-release // ignores ctx
			return agentResult("agent_stuck", models.ShadowScanCallResult{Call: "a", Outcome: models.ShadowCallOK})
		},
	}}
	limits := shadowScanTimeLimits{connection: time.Hour, google: time.Hour, bedrock: 30 * time.Millisecond, scan: time.Hour}
	s := timeLimitedScanner(h, connectors, limits).(*shadowAgentScanner)
	s.stuckGrace = 20 * time.Millisecond
	s.renewEvery = 5 * time.Millisecond
	s.stopWait = 50 * time.Millisecond
	entered := make(chan struct{})
	var finishErr error
	var hasDeadline bool
	h.repo.FinishScanTaskFunc = func(ctx context.Context, _ repositories.ShadowConnectionApply) (repositories.ShadowScanTaskFinish, error) {
		_, hasDeadline = ctx.Deadline()
		close(entered)
		<-ctx.Done() // a write that does not end on its own
		finishErr = ctx.Err()
		return repositories.ShadowScanTaskFinish{}, ctx.Err()
	}
	require.NoError(t, s.Start(context.Background()))
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the worker did not give up on the stuck connector")
	}

	stopped := make(chan error)
	go func() { stopped <- s.Stop() }()
	select {
	case err := <-stopped:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("the stop waited for the give-up's write")
	}
	require.ErrorIs(t, finishErr, context.Canceled, "the stop ends the give-up's write")
	assert.True(t, hasDeadline, "the give-up's write has a time limit")
	assert.Len(t, h.repo.FinishScanTaskCalls(), 1, "the write is not tried again once the stop ended it")
	assert.Nil(t, h.finished, "nothing is saved, so the task runs again when its lease runs out")
	assert.Zero(t, s.runningCount(), "the given up connection frees its slot")
}

// The writes that fail the connections given up on in one pass share one
// time limit, so writes that do not end hold the watch up for that limit
// once, not once for each connection.
func TestShadowScannerGiveUpsShareOneTimeLimit(t *testing.T) {
	scan := models.ShadowScan{ID: uuid.New(), OUID: shadowTestOU, Status: models.ShadowScanRunning, Attempts: 1}
	h := newShadowScannerHarness(scan)
	s := fastShadowScanner(h, ShadowConnectors{}).(*shadowAgentScanner)
	s.giveUpTimeout = 50 * time.Millisecond
	var mu sync.Mutex
	var deadlines []time.Time
	h.repo.FinishScanTaskFunc = func(ctx context.Context, _ repositories.ShadowConnectionApply) (repositories.ShadowScanTaskFinish, error) {
		d, ok := ctx.Deadline()
		require.True(t, ok, "the give-up's write has a time limit")
		mu.Lock()
		deadlines = append(deadlines, d)
		mu.Unlock()
		<-ctx.Done() // a write that does not end on its own
		return repositories.ShadowScanTaskFinish{}, ctx.Err()
	}
	left := 0
	stuck := func() *shadowTaskRun {
		task := models.ShadowScanTask{
			ID: uuid.New(), ScanID: scan.ID, OUID: shadowTestOU, ConnectionID: uuid.NewString(), Attempts: 1,
		}
		ref := repositories.ShadowScanTaskRef{ID: task.ID, ScanID: scan.ID, Attempt: 1}
		ctx, cancel := context.WithCancelCause(context.Background())
		t.Cleanup(func() { cancel(ctx.Err()) })
		run := &shadowTaskRun{
			ref: ref, task: task, scan: scan, cancel: cancel, leave: func() { left++ },
			progress: newShadowTaskProgress(ref, task.ConnectionID, h.repo, cancel, discardLogger()),
		}
		run.connectorRunning(time.Now().Add(-time.Second), "the connection reached its 10 minute time limit")
		return run
	}

	keep := s.stopStuck(context.Background(), []*shadowTaskRun{stuck(), stuck(), stuck()})

	assert.Empty(t, keep, "every stuck connection is given up on")
	assert.Equal(t, 3, left, "every given up connection frees its slot")
	require.Len(t, deadlines, 3)
	for _, d := range deadlines[1:] {
		assert.True(t, d.Equal(deadlines[0]), "the writes of one pass share one time limit")
	}
	assert.Len(t, h.repo.FinishScanTaskCalls(), 3, "a write cut by the time limit is not tried again")
}

// logSignal is a log handler that closes seen when a record with msg is
// logged, and keeps that record's cause.
type logSignal struct {
	msg  string
	seen chan struct{}
	once *sync.Once
	mu   *sync.Mutex
	got  *error
}

func newLogSignal(msg string) logSignal {
	var cause error
	return logSignal{msg: msg, seen: make(chan struct{}), once: &sync.Once{}, mu: &sync.Mutex{}, got: &cause}
}

func (l logSignal) Enabled(context.Context, slog.Level) bool { return true }

func (l logSignal) Handle(_ context.Context, r slog.Record) error {
	if r.Message != l.msg {
		return nil
	}
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "cause" {
			if err, ok := a.Value.Any().(error); ok {
				l.mu.Lock()
				*l.got = err
				l.mu.Unlock()
			}
		}
		return true
	})
	l.once.Do(func() { close(l.seen) })
	return nil
}

func (l logSignal) WithAttrs([]slog.Attr) slog.Handler { return l }

func (l logSignal) WithGroup(string) slog.Handler { return l }

func (l logSignal) cause() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return *l.got
}
