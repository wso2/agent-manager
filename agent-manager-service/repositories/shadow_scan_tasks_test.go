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
	"fmt"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// shadowEpoch is a moment no other test's task is due at: ClaimScanTasks
// claims across the whole table, and integration packages share the
// database, so these tests date their tasks in 1990 and claim "then". A
// queued task created after the claim's now is not claimed, so other tests'
// tasks are left alone.
func shadowEpoch() time.Time {
	return time.Date(1990, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(rand.IntN(1_000_000)) * time.Minute)
}

// queueShadowScan queues a scan of n new connections of org ou, its tasks
// moved to start at at, as far apart as CreateScan made them.
func queueShadowScan(
	t *testing.T, repo ShadowAgentRepository, ou string, n int, at time.Time,
) (*models.ShadowScan, []*models.ShadowConnection) {
	t.Helper()
	conns := make([]*models.ShadowConnection, n)
	ids := make([]string, n)
	for i := range conns {
		conns[i] = newShadowConnection(t, repo, ou, fmt.Sprintf("OpenAI %d", i))
		ids[i] = conns[i].ID.String()
	}
	t.Cleanup(func() { db.GetDB().Exec("DELETE FROM shadow_scans WHERE ou_id = ?", ou) })
	scan := &models.ShadowScan{ID: uuid.New(), OUID: ou, Status: models.ShadowScanQueued, ConnectionIDs: ids}
	require.NoError(t, repo.CreateScan(context.Background(), scan))
	require.NoError(t, db.GetDB().Exec(`UPDATE shadow_scan_tasks
		SET created_at = ?::timestamptz + (created_at - (SELECT MIN(created_at) FROM shadow_scan_tasks WHERE scan_id = ?))
		WHERE scan_id = ?`, at, scan.ID, scan.ID).Error)
	return scan, conns
}

// claimedByOrg groups claimed tasks' connection IDs by org.
func claimedByOrg(claims []ShadowClaimedTask) map[string][]string {
	out := map[string][]string{}
	for _, c := range claims {
		out[c.Task.OUID] = append(out[c.Task.OUID], c.Task.ConnectionID)
	}
	return out
}

func taskRef(c ShadowClaimedTask) ShadowScanTaskRef {
	return ShadowScanTaskRef{ID: c.Task.ID, ScanID: c.Task.ScanID, Attempt: c.Task.Attempts}
}

func okResult(connID string) *models.ShadowScanConnectionResult {
	return &models.ShadowScanConnectionResult{ConnectionID: connID, Outcome: "ok", Calls: []models.ShadowScanCallResult{}}
}

var defaultShadowClaimLimits = ShadowScanClaimLimits{Slots: 8, OrgLimit: 2, OrgBusyLimit: 1}

// Three orgs queue a scan of three connections each. One claim with eight
// slots gives each org its two oldest connections, oldest org first, and
// leaves two slots free rather than take an org past its limit of two.
func TestShadowClaimScanTasksSharesSlotsFairly(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	epoch := shadowEpoch()
	orgs := []string{"ou-a-" + uuid.NewString(), "ou-b-" + uuid.NewString(), "ou-c-" + uuid.NewString()}
	conns := map[string][]*models.ShadowConnection{}
	scans := map[string]*models.ShadowScan{}
	for i, ou := range orgs {
		scans[ou], conns[ou] = queueShadowScan(t, repo, ou, 3, epoch.Add(time.Duration(i)*time.Minute))
	}
	now := epoch.Add(time.Hour)

	claims, err := repo.ClaimScanTasks(ctx, now, time.Minute, defaultShadowClaimLimits)
	require.NoError(t, err)
	require.Len(t, claims, 6, "two slots stay free: every org is at its limit")
	byOrg := claimedByOrg(claims)
	for _, ou := range orgs {
		assert.ElementsMatch(t, []string{conns[ou][0].ID.String(), conns[ou][1].ID.String()}, byOrg[ou],
			"an org's oldest connections go first")
	}
	for _, c := range claims {
		assert.Equal(t, models.ShadowScanTaskRunning, c.Task.Status)
		assert.Equal(t, 1, c.Task.Attempts)
		require.NotNil(t, c.Task.ClaimedUntil)
		assert.True(t, c.Task.ClaimedUntil.Equal(now.Add(time.Minute)))
		assert.Equal(t, models.ShadowScanRunning, c.Scan.Status, "the first claim starts the scan")
		require.NotNil(t, c.Scan.StartedAt)
		assert.True(t, c.Scan.StartedAt.Equal(now))
	}

	again, err := repo.ClaimScanTasks(ctx, now.Add(time.Second), time.Minute, defaultShadowClaimLimits)
	require.NoError(t, err)
	assert.Empty(t, again, "no org may run a third connection")

	// One org's connection ends: that org may run another.
	done := claims[0]
	_, err = repo.FinishScanTask(ctx, ShadowConnectionApply{
		OUID: done.Task.OUID, ScanID: done.Task.ScanID, Task: new(taskRef(done)), Result: okResult(done.Task.ConnectionID),
	})
	require.NoError(t, err)
	next, err := repo.ClaimScanTasks(ctx, now.Add(2*time.Second), time.Minute, defaultShadowClaimLimits)
	require.NoError(t, err)
	require.Len(t, next, 1)
	assert.Equal(t, done.Task.OUID, next[0].Task.OUID)
	assert.Equal(t, conns[done.Task.OUID][2].ID.String(), next[0].Task.ConnectionID)
	got, err := repo.GetScan(ctx, done.Task.OUID, done.Task.ScanID)
	require.NoError(t, err)
	assert.True(t, got.StartedAt.Equal(now), "a later claim keeps the scan's start")
}

// The fewest running go first, then the org that waited longest; an org
// already running a connection gets no other while another org waits with
// none running (the busy limit of one), and slots bound each claim.
func TestShadowClaimScanTasksBusyLimitAndSlots(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	epoch := shadowEpoch()
	a, b, c := "ou-a-"+uuid.NewString(), "ou-b-"+uuid.NewString(), "ou-c-"+uuid.NewString()
	_, connsA := queueShadowScan(t, repo, a, 3, epoch)
	now := epoch.Add(time.Hour)
	first, err := repo.ClaimScanTasks(ctx, now, time.Minute, ShadowScanClaimLimits{Slots: 1, OrgLimit: 2, OrgBusyLimit: 1})
	require.NoError(t, err)
	require.Len(t, first, 1, "a claim takes no more than its slots")
	assert.Equal(t, connsA[0].ID.String(), first[0].Task.ConnectionID)

	// B and C queue later than A's tasks; A runs one connection.
	_, connsB := queueShadowScan(t, repo, b, 2, epoch.Add(time.Minute))
	_, connsC := queueShadowScan(t, repo, c, 2, epoch.Add(2*time.Minute))
	one := ShadowScanClaimLimits{Slots: 1, OrgLimit: 2, OrgBusyLimit: 1}
	got, err := repo.ClaimScanTasks(ctx, now.Add(time.Second), time.Minute, one)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, connsB[0].ID.String(), got[0].Task.ConnectionID, "an org with none running goes before A's older task")
	got, err = repo.ClaimScanTasks(ctx, now.Add(2*time.Second), time.Minute, one)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, connsC[0].ID.String(), got[0].Task.ConnectionID, "C still waits with none running: A and B stay at one")
	got, err = repo.ClaimScanTasks(ctx, now.Add(3*time.Second), time.Minute, one)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, connsA[1].ID.String(), got[0].Task.ConnectionID,
		"with none waiting, the org whose next task waited longest goes first")
	got, err = repo.ClaimScanTasks(ctx, now.Add(4*time.Second), time.Minute, defaultShadowClaimLimits)
	require.NoError(t, err)
	byOrg := claimedByOrg(got)
	assert.Equal(t, map[string][]string{b: {connsB[1].ID.String()}, c: {connsC[1].ID.String()}}, byOrg,
		"each org stops at its limit of two")
}

// A task whose lease ran out is taken over: claimed again with its attempts
// raised. The old worker is fenced off: its renew, check, progress and
// finish change nothing, and the new holder's finish ends the scan.
func TestShadowClaimScanTasksTakeOver(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	epoch := shadowEpoch()
	ou := "ou-" + uuid.NewString()
	scan, conns := queueShadowScan(t, repo, ou, 1, epoch)
	now := epoch.Add(time.Hour)
	claims, err := repo.ClaimScanTasks(ctx, now, time.Minute, defaultShadowClaimLimits)
	require.NoError(t, err)
	require.Len(t, claims, 1)
	old := taskRef(claims[0])

	live, err := repo.LiveScanTasks(ctx, []ShadowScanTaskRef{old})
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{old.ID}, live)
	renewed, err := repo.RenewScanTaskLeases(ctx, []ShadowScanTaskRef{old}, now, now.Add(2*time.Minute))
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{old.ID}, renewed)
	notYet, err := repo.ClaimScanTasks(ctx, now.Add(90*time.Second), time.Minute, defaultShadowClaimLimits)
	require.NoError(t, err)
	assert.Empty(t, notYet, "a renewed lease is not taken over")

	taken, err := repo.ClaimScanTasks(ctx, now.Add(3*time.Minute), time.Minute, defaultShadowClaimLimits)
	require.NoError(t, err)
	require.Len(t, taken, 1)
	assert.Equal(t, old.ID, taken[0].Task.ID)
	assert.Equal(t, 2, taken[0].Task.Attempts)
	newer := taskRef(taken[0])

	renewed, err = repo.RenewScanTaskLeases(ctx, []ShadowScanTaskRef{old, newer}, now.Add(3*time.Minute), now.Add(time.Hour))
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{newer.ID}, renewed, "the old worker cannot renew the lease")
	live, err = repo.LiveScanTasks(ctx, []ShadowScanTaskRef{old})
	require.NoError(t, err)
	assert.Empty(t, live, "the task no longer runs under the old claim")
	stale := models.ShadowScanConnectionResult{ConnectionID: conns[0].ID.String(), Outcome: "stale", Calls: []models.ShadowScanCallResult{}}
	ok, err := repo.UpdateScanTaskProgress(ctx, old, stale)
	require.NoError(t, err)
	assert.False(t, ok, "the old worker's progress is not written")
	t0 := time.Now().UTC().Truncate(time.Microsecond)
	_, err = repo.FinishScanTask(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: conns[0].ID, ScanID: scan.ID, ScanStartedAt: t0, Complete: true, Task: &old,
		Findings: []ShadowFindingInput{agentInput("agent_stale", "Stale", t0)}, Result: okResult(conns[0].ID.String()),
	})
	require.ErrorIs(t, err, utils.ErrShadowScanNotRunning)
	_, total, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	assert.Zero(t, total, "the old worker's agents are not written")

	progress := models.ShadowScanConnectionResult{
		ConnectionID: conns[0].ID.String(), ConnectionName: conns[0].Name, Outcome: models.ShadowConnectionRunning,
		Calls: []models.ShadowScanCallResult{{Call: "GET /v1/agents", Outcome: "ok", Items: 1}},
	}
	ok, err = repo.UpdateScanTaskProgress(ctx, newer, progress)
	require.NoError(t, err)
	assert.True(t, ok)
	got, err := repo.GetScan(ctx, ou, scan.ID)
	require.NoError(t, err)
	require.Len(t, got.Results, 1)
	assert.Equal(t, models.ShadowConnectionRunning, got.Results[0].Outcome)
	done, err := repo.FinishScanTask(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: conns[0].ID, ScanID: scan.ID, ScanStartedAt: t0, Complete: true, Task: &newer,
		Findings: []ShadowFindingInput{agentInput("agent_new", "New", t0)}, Result: okResult(conns[0].ID.String()),
	})
	require.NoError(t, err)
	assert.Equal(t, ShadowScanTaskFinish{Written: 1, ScanFinished: true, ScanStatus: models.ShadowScanSucceeded, ScanFindings: 1}, done)
	got, err = repo.GetScan(ctx, ou, scan.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanSucceeded, got.Status)
	assert.Equal(t, 1, got.FindingsCount)
	require.NotNil(t, got.FinishedAt)
	_, err = repo.FinishScanTask(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: conns[0].ID, ScanID: scan.ID, ScanStartedAt: t0, Task: &newer, Result: okResult(conns[0].ID.String()),
	})
	require.ErrorIs(t, err, utils.ErrShadowScanNotRunning, "a finished task ends once")
}

// When the last two connections of a scan finish at the same time, the
// scan is finished exactly once, with both results.
func TestShadowFinishScanTaskFinishesTheScanOnce(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	for round := range 5 {
		epoch := shadowEpoch()
		ou := fmt.Sprintf("ou-%d-%s", round, uuid.NewString())
		scan, conns := queueShadowScan(t, repo, ou, 2, epoch)
		claims, err := repo.ClaimScanTasks(ctx, epoch.Add(time.Hour), time.Hour, defaultShadowClaimLimits)
		require.NoError(t, err)
		require.Len(t, claims, 2)
		t0 := time.Now().UTC().Truncate(time.Microsecond)
		var wg sync.WaitGroup
		start := make(chan struct{})
		finishes := make([]ShadowScanTaskFinish, 2)
		errs := make([]error, 2)
		for i, c := range claims {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				id, _ := uuid.Parse(c.Task.ConnectionID)
				finishes[i], errs[i] = repo.FinishScanTask(ctx, ShadowConnectionApply{
					OUID: ou, ConnectionID: id, ScanID: scan.ID, ScanStartedAt: t0, Complete: true, Task: new(taskRef(c)),
					Findings: []ShadowFindingInput{agentInput("agent_"+c.Task.ConnectionID, "Agent", t0)},
					Result:   okResult(c.Task.ConnectionID),
				})
			}()
		}
		close(start)
		wg.Wait()
		require.NoError(t, errs[0])
		require.NoError(t, errs[1])
		assert.NotEqual(t, finishes[0].ScanFinished, finishes[1].ScanFinished, "exactly one finish ends the scan")
		got, err := repo.GetScan(ctx, ou, scan.ID)
		require.NoError(t, err)
		assert.Equal(t, models.ShadowScanSucceeded, got.Status)
		assert.Equal(t, 2, got.FindingsCount)
		require.Len(t, got.Results, 2)
		for i, r := range got.Results {
			assert.Equal(t, conns[i].ID.String(), r.ConnectionID)
			assert.Equal(t, "ok", r.Outcome)
			assert.Equal(t, 1, r.FindingsCount)
		}
	}
}

// A scan keeps no more agents than MaxScanAgents across its connections, which
// may run on different replicas: a connection keeps what the others left,
// says so with its over-limit result, and marks nothing as gone.
func TestShadowFinishScanTaskKeepsTheScanAgentLimit(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	epoch := shadowEpoch()
	ou := "ou-" + uuid.NewString()
	scan, conns := queueShadowScan(t, repo, ou, 2, epoch)
	t0 := time.Now().UTC().Truncate(time.Microsecond)
	// The second connection had an agent from an earlier scan.
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: conns[1].ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0.Add(-time.Hour),
		Findings: []ShadowFindingInput{agentInput("agent_old", "Old", t0.Add(-time.Hour))},
	})
	require.NoError(t, err)
	claims, err := repo.ClaimScanTasks(ctx, epoch.Add(time.Hour), time.Hour, defaultShadowClaimLimits)
	require.NoError(t, err)
	require.Len(t, claims, 2)
	byConn := map[string]ShadowClaimedTask{}
	for _, c := range claims {
		byConn[c.Task.ConnectionID] = c
	}
	finish := func(i int, agents ...string) ShadowScanTaskFinish {
		t.Helper()
		in := ShadowConnectionApply{
			OUID: ou, ConnectionID: conns[i].ID, ScanID: scan.ID, ScanStartedAt: t0, Complete: true,
			Task: new(taskRef(byConn[conns[i].ID.String()])), Result: okResult(conns[i].ID.String()), MaxScanAgents: 3,
			OverLimitResult: &models.ShadowScanConnectionResult{
				ConnectionID: conns[i].ID.String(), Outcome: "partial", Message: "limit", Calls: []models.ShadowScanCallResult{},
			},
		}
		for _, a := range agents {
			in.Findings = append(in.Findings, agentInput(a, a, t0))
		}
		done, err := repo.FinishScanTask(ctx, in)
		require.NoError(t, err)
		return done
	}
	first := finish(0, "a1", "a2")
	assert.Equal(t, 2, first.Written)
	assert.False(t, first.LimitReached)
	second := finish(1, "b1", "b2")
	assert.Equal(t, 1, second.Written, "the scan had one agent left")
	assert.True(t, second.LimitReached)
	assert.True(t, second.ScanFinished)
	assert.Equal(t, models.ShadowScanPartial, second.ScanStatus)
	assert.Equal(t, 3, second.ScanFindings)
	got, err := repo.GetScan(ctx, ou, scan.ID)
	require.NoError(t, err)
	assert.Equal(t, "partial", got.Results[1].Outcome, "the over-limit result is saved")
	assert.Equal(t, 1, got.Results[1].FindingsCount)
	rows, _, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{ConnectionID: &conns[1].ID, Limit: 10})
	require.NoError(t, err)
	ids := []string{}
	for _, r := range rows {
		ids = append(ids, r.ExternalID)
	}
	assert.ElementsMatch(t, []string{"agent_old", "b1"}, ids, "a listing cut by the limit marks nothing as gone")
}

// Cancelling a scan ends its tasks: they are no longer live, renewed or
// claimed, and their progress and finish change nothing.
func TestShadowCancelEndsTheScanTasks(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	epoch := shadowEpoch()
	ou := "ou-" + uuid.NewString()
	scan, conns := queueShadowScan(t, repo, ou, 3, epoch)
	claims, err := repo.ClaimScanTasks(ctx, epoch.Add(time.Hour), time.Hour, defaultShadowClaimLimits)
	require.NoError(t, err)
	require.Len(t, claims, 2)
	cancelled, err := repo.CancelActiveScan(ctx, ou, scan.ID, time.Now().UTC())
	require.NoError(t, err)
	require.True(t, cancelled)
	refs := []ShadowScanTaskRef{taskRef(claims[0]), taskRef(claims[1])}
	live, err := repo.LiveScanTasks(ctx, refs)
	require.NoError(t, err)
	assert.Empty(t, live)
	renewed, err := repo.RenewScanTaskLeases(ctx, refs, epoch.Add(time.Hour), epoch.Add(2*time.Hour))
	require.NoError(t, err)
	assert.Empty(t, renewed)
	ok, err := repo.UpdateScanTaskProgress(ctx, refs[0], *okResult(claims[0].Task.ConnectionID))
	require.NoError(t, err)
	assert.False(t, ok)
	_, err = repo.FinishScanTask(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: conns[0].ID, ScanID: scan.ID, Task: &refs[0], Result: okResult(claims[0].Task.ConnectionID),
	})
	require.ErrorIs(t, err, utils.ErrShadowScanNotRunning)
	again, err := repo.ClaimScanTasks(ctx, epoch.Add(3*time.Hour), time.Hour, defaultShadowClaimLimits)
	require.NoError(t, err)
	assert.Empty(t, again, "a cancelled scan's queued connection is not claimed")
	var open int64
	require.NoError(t, db.GetDB().Raw(`SELECT COUNT(*) FROM shadow_scan_tasks WHERE scan_id = ? AND status <> 'done'`,
		scan.ID).Scan(&open).Error)
	assert.Zero(t, open)
}

// A scan's connections are claimed in the order the scan lists them.
func TestShadowClaimScanTasksInConnectionOrder(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	epoch := shadowEpoch()
	_, conns := queueShadowScan(t, repo, "ou-"+uuid.NewString(), 6, epoch)
	one := ShadowScanClaimLimits{Slots: 1, OrgLimit: 6, OrgBusyLimit: 6}
	for i, c := range conns {
		got, err := repo.ClaimScanTasks(ctx, epoch.Add(time.Hour+time.Duration(i)*time.Second), time.Hour, one)
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.Equal(t, c.ID.String(), got[0].Task.ConnectionID, "connection %d goes next", i)
	}
}

// Ten replicas claim at once over three orgs with five connections each:
// the claims are serialized, so no task is claimed twice and no org runs
// more than its limit of two. One claim round only: a later round would
// take over this round's tasks, whose leases are dated in the past.
func TestShadowClaimScanTasksConcurrently(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	epoch := shadowEpoch()
	orgs := []string{"ou-a-" + uuid.NewString(), "ou-b-" + uuid.NewString(), "ou-c-" + uuid.NewString()}
	for i, ou := range orgs {
		queueShadowScan(t, repo, ou, 5, epoch.Add(time.Duration(i)*time.Minute))
	}
	now := epoch.Add(time.Hour)
	limits := ShadowScanClaimLimits{Slots: 1, OrgLimit: 2, OrgBusyLimit: 1}

	var (
		wg     sync.WaitGroup
		mu     sync.Mutex
		claims []ShadowClaimedTask
		errs   []error
	)
	start := make(chan struct{})
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			got, err := repo.ClaimScanTasks(ctx, now, time.Minute, limits)
			mu.Lock()
			defer mu.Unlock()
			claims = append(claims, got...)
			errs = append(errs, err)
		}()
	}
	close(start)
	wg.Wait()
	for _, err := range errs {
		require.NoError(t, err)
	}
	seen := map[uuid.UUID]bool{}
	for _, c := range claims {
		assert.False(t, seen[c.Task.ID], "task %s is claimed twice", c.Task.ID)
		seen[c.Task.ID] = true
	}
	byOrg := claimedByOrg(claims)
	for _, ou := range orgs {
		assert.Len(t, byOrg[ou], 2, "each org runs its limit of two, no more")
		var running int64
		require.NoError(t, db.GetDB().Raw(`SELECT COUNT(*) FROM shadow_scan_tasks
			WHERE ou_id = ? AND status = 'running' AND claimed_until >= ?`, ou, now).Scan(&running).Error)
		assert.EqualValues(t, 2, running)
	}
	assert.Len(t, claims, 6)
}

// oldReplicaScan saves a scan of n new connections of org ou as a replica
// from before scans were split into tasks did: with no task. s gives its
// status and, for a running scan, its lease, attempts and results.
func oldReplicaScan(
	t *testing.T, repo ShadowAgentRepository, ou string, n int, s models.ShadowScan,
) (*models.ShadowScan, []*models.ShadowConnection) {
	t.Helper()
	conns := make([]*models.ShadowConnection, n)
	for i := range conns {
		conns[i] = newShadowConnection(t, repo, ou, fmt.Sprintf("OpenAI %d", i))
		s.ConnectionIDs = append(s.ConnectionIDs, conns[i].ID.String())
	}
	s.ID, s.OUID = uuid.New(), ou
	if s.Results == nil {
		s.Results = []models.ShadowScanConnectionResult{}
	}
	t.Cleanup(func() { db.GetDB().Exec("DELETE FROM shadow_scans WHERE ou_id = ?", ou) })
	require.NoError(t, db.GetDB().Create(&s).Error)
	return &s, conns
}

func scanTaskCount(t *testing.T, scanID uuid.UUID) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.GetDB().Raw(`SELECT COUNT(*) FROM shadow_scan_tasks WHERE scan_id = ?`, scanID).Scan(&n).Error)
	return n
}

// During a rolling upgrade, replicas of the earlier version still create
// and claim whole scans after migration 063. The claim gives their scans
// tasks: a queued scan's connections are queued; a running scan whose lease
// ran out has its unfinished connections taken over (its finished ones keep
// their results), or all of them when every one had finished. A running
// scan whose lease is live is left to its replica.
func TestShadowClaimScanTasksBackfillsOlderReplicasScans(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	epoch := shadowEpoch()
	now := epoch.Add(time.Hour)
	expired, live := epoch.Add(30*time.Minute), epoch.Add(2*time.Hour)

	queued, queuedConns := oldReplicaScan(t, repo, "ou-q-"+uuid.NewString(), 2, models.ShadowScan{
		Status: models.ShadowScanQueued, CreatedAt: epoch,
	})
	dead, deadConns := oldReplicaScan(t, repo, "ou-d-"+uuid.NewString(), 3, models.ShadowScan{
		Status: models.ShadowScanRunning, CreatedAt: epoch.Add(time.Minute), StartedAt: &epoch,
		Attempts: 1, ClaimedUntil: &expired,
	})
	require.NoError(t, db.GetDB().Model(&models.ShadowScan{}).Where("id = ?", dead.ID).Update("results",
		gorm.Expr("?::jsonb", fmt.Sprintf(`[{"connectionId":%q,"outcome":"ok","findingsCount":0,"calls":[]},
			{"connectionId":%q,"outcome":"running","findingsCount":0,"calls":[]}]`,
			deadConns[0].ID, deadConns[1].ID))).Error)
	allDone, allDoneConns := oldReplicaScan(t, repo, "ou-f-"+uuid.NewString(), 1, models.ShadowScan{
		Status: models.ShadowScanRunning, CreatedAt: epoch.Add(2 * time.Minute), StartedAt: &epoch,
		Attempts: 1, ClaimedUntil: &expired,
	})
	require.NoError(t, db.GetDB().Model(&models.ShadowScan{}).Where("id = ?", allDone.ID).Update("results",
		gorm.Expr("?::jsonb", fmt.Sprintf(`[{"connectionId":%q,"outcome":"ok","findingsCount":0,"calls":[]}]`,
			allDoneConns[0].ID))).Error)
	held, _ := oldReplicaScan(t, repo, "ou-l-"+uuid.NewString(), 1, models.ShadowScan{
		Status: models.ShadowScanRunning, CreatedAt: epoch, StartedAt: &epoch, Attempts: 1, ClaimedUntil: &live,
	})

	claims, err := repo.ClaimScanTasks(ctx, now, time.Hour, defaultShadowClaimLimits)
	require.NoError(t, err)
	byScan := map[uuid.UUID][]ShadowClaimedTask{}
	for _, c := range claims {
		byScan[c.Task.ScanID] = append(byScan[c.Task.ScanID], c)
	}

	q := byScan[queued.ID]
	require.Len(t, q, 2)
	assert.ElementsMatch(t, []string{queuedConns[0].ID.String(), queuedConns[1].ID.String()},
		[]string{q[0].Task.ConnectionID, q[1].Task.ConnectionID})
	for _, c := range q {
		assert.Equal(t, 1, c.Task.Attempts)
		assert.Equal(t, models.ShadowScanRunning, c.Scan.Status)
	}

	d := byScan[dead.ID]
	require.Len(t, d, 2, "the finished connection is not scanned again")
	assert.ElementsMatch(t, []string{deadConns[1].ID.String(), deadConns[2].ID.String()},
		[]string{d[0].Task.ConnectionID, d[1].Task.ConnectionID})
	for _, c := range d {
		assert.Equal(t, 2, c.Task.Attempts, "a take-over of the scan's first attempt")
		assert.Equal(t, 2, c.Scan.Attempts, "the older replica is fenced out")
		assert.Nil(t, c.Scan.ClaimedUntil)
	}

	f := byScan[allDone.ID]
	require.Len(t, f, 1, "a scan whose connections all finished runs again")
	assert.Empty(t, f[0].Scan.Results)

	assert.Empty(t, byScan[held.ID])
	assert.Zero(t, scanTaskCount(t, held.ID), "a live lease is left to its replica")
	got, err := repo.GetScan(ctx, held.OUID, held.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, got.Attempts)
	require.NotNil(t, got.ClaimedUntil)
	assert.True(t, got.ClaimedUntil.Equal(live))

	// The taken-over connections end the scan, with the finished one's result.
	t0 := time.Now().UTC().Truncate(time.Microsecond)
	var last ShadowScanTaskFinish
	for _, c := range d {
		id, _ := uuid.Parse(c.Task.ConnectionID)
		last, err = repo.FinishScanTask(ctx, ShadowConnectionApply{
			OUID: dead.OUID, ConnectionID: id, ScanID: dead.ID, ScanStartedAt: t0, Complete: true,
			Task: new(taskRef(c)), Result: okResult(c.Task.ConnectionID),
		})
		require.NoError(t, err)
	}
	assert.True(t, last.ScanFinished)
	got, err = repo.GetScan(ctx, dead.OUID, dead.ID)
	require.NoError(t, err)
	assert.Equal(t, models.ShadowScanSucceeded, got.Status)
	require.Len(t, got.Results, 3)
	for i, r := range got.Results {
		assert.Equal(t, deadConns[i].ID.String(), r.ConnectionID)
		assert.Equal(t, "ok", r.Outcome)
	}
}

// A replica of the earlier version can claim, whole, a scan this version
// queued. The first claim of one of its tasks raises the scan's attempts
// and clears its lease: the older replica can no longer renew or write,
// and never claims the scan again.
func TestShadowClaimScanTasksFencesOutAnOlderReplica(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	epoch := shadowEpoch()
	scan, _ := queueShadowScan(t, repo, "ou-"+uuid.NewString(), 2, epoch)
	now := epoch.Add(time.Hour)
	oldStart := epoch.Add(30 * time.Minute)
	// The older replica's ClaimDueScans.
	res := db.GetDB().Exec(`UPDATE shadow_scans SET status = 'running', claimed_until = ?,
			started_at = COALESCE(started_at, ?), attempts = attempts + 1
		WHERE id = ? AND status = 'queued'`, now.Add(5*time.Minute), oldStart, scan.ID)
	require.NoError(t, res.Error)
	require.EqualValues(t, 1, res.RowsAffected)

	claims, err := repo.ClaimScanTasks(ctx, now, time.Hour, defaultShadowClaimLimits)
	require.NoError(t, err)
	require.Len(t, claims, 2)
	for _, c := range claims {
		assert.Equal(t, 1, c.Task.Attempts)
		assert.Equal(t, 2, c.Scan.Attempts)
		assert.Nil(t, c.Scan.ClaimedUntil)
		require.NotNil(t, c.Scan.StartedAt)
		assert.True(t, c.Scan.StartedAt.Equal(oldStart), "the scan keeps its start")
	}

	// The older replica's RenewScanLease and ClaimDueScans.
	res = db.GetDB().Exec(`UPDATE shadow_scans SET claimed_until = ? WHERE id = ? AND status = 'running' AND attempts = 1`,
		now.Add(10*time.Minute), scan.ID)
	require.NoError(t, res.Error)
	assert.Zero(t, res.RowsAffected, "the older replica cannot renew its lease")
	var claimable int64
	require.NoError(t, db.GetDB().Raw(`SELECT COUNT(*) FROM shadow_scans
		WHERE id = ? AND (status = 'queued' OR (status = 'running' AND claimed_until < ?))`,
		scan.ID, now.Add(24*time.Hour)).Scan(&claimable).Error)
	assert.Zero(t, claimable, "the older replica never claims the scan again")
}

// A task its worker released when it was stopping is taken over at once,
// and the released claim is not counted as an attempt: a task released on
// every claim keeps running. A claim is released once, and a lease that
// already ran out is not released.
func TestShadowReleasedTaskIsClaimableAtOnce(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	epoch := shadowEpoch()
	scan, _ := queueShadowScan(t, repo, "ou-"+uuid.NewString(), 1, epoch)
	now := epoch.Add(time.Hour)
	claims, err := repo.ClaimScanTasks(ctx, now, 5*time.Minute, defaultShadowClaimLimits)
	require.NoError(t, err)
	require.Len(t, claims, 1)
	ref := taskRef(claims[0])

	for i := 1; i <= 4; i++ {
		now = now.Add(time.Minute)
		released, err := repo.ReleaseScanTaskLease(ctx, ref, now)
		require.NoError(t, err)
		assert.True(t, released)
		again, err := repo.ReleaseScanTaskLease(ctx, ref, now)
		require.NoError(t, err)
		assert.False(t, again, "a claim is released once")
		taken, err := repo.ClaimScanTasks(ctx, now.Add(time.Second), 5*time.Minute, defaultShadowClaimLimits)
		require.NoError(t, err)
		require.Len(t, taken, 1, "a released task is taken over at once")
		assert.Equal(t, ref.ID, taken[0].Task.ID)
		assert.Equal(t, scan.ID, taken[0].Scan.ID)
		assert.Equal(t, i+1, taken[0].Task.Attempts, "every claim still raises attempts")
		assert.Equal(t, i, taken[0].Task.Releases, "the released claims are not counted")
		ref = taskRef(taken[0])
	}

	now = now.Add(10 * time.Minute)
	released, err := repo.ReleaseScanTaskLease(ctx, ref, now)
	require.NoError(t, err)
	assert.False(t, released, "a lease that ran out is not released")
	taken, err := repo.ClaimScanTasks(ctx, now, 5*time.Minute, defaultShadowClaimLimits)
	require.NoError(t, err)
	require.Len(t, taken, 1)
	assert.Equal(t, 6, taken[0].Task.Attempts)
	assert.Equal(t, 4, taken[0].Task.Releases, "a claim whose lease ran out stays counted")
}

// Releasing a task does not let the worker that released it write again:
// its lease is not renewed, and the next claim still raises attempts, so the
// released claim renews, releases, records progress and finishes nothing,
// while the new claim does.
func TestShadowReleasedTaskFencesOutTheStoppedWorker(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	epoch := shadowEpoch()
	ou := "ou-" + uuid.NewString()
	scan, conns := queueShadowScan(t, repo, ou, 1, epoch)
	now := epoch.Add(time.Hour)
	claims, err := repo.ClaimScanTasks(ctx, now, 5*time.Minute, defaultShadowClaimLimits)
	require.NoError(t, err)
	require.Len(t, claims, 1)
	old := taskRef(claims[0])
	released, err := repo.ReleaseScanTaskLease(ctx, old, now.Add(time.Second))
	require.NoError(t, err)
	require.True(t, released)
	renewed, err := repo.RenewScanTaskLeases(ctx, []ShadowScanTaskRef{old}, now.Add(time.Second), now.Add(time.Hour))
	require.NoError(t, err)
	assert.Empty(t, renewed, "a released lease is not renewed, even before the task is taken over")
	taken, err := repo.ClaimScanTasks(ctx, now.Add(2*time.Second), 5*time.Minute, defaultShadowClaimLimits)
	require.NoError(t, err)
	require.Len(t, taken, 1)
	newer := taskRef(taken[0])
	require.NotEqual(t, old.Attempt, newer.Attempt, "the new claim has its own fencing value")

	renewed, err = repo.RenewScanTaskLeases(ctx, []ShadowScanTaskRef{old}, now.Add(2*time.Second), now.Add(time.Hour))
	require.NoError(t, err)
	assert.Empty(t, renewed, "the released claim cannot renew the lease")
	live, err := repo.LiveScanTasks(ctx, []ShadowScanTaskRef{old})
	require.NoError(t, err)
	assert.Empty(t, live, "the task no longer runs under the released claim")
	released, err = repo.ReleaseScanTaskLease(ctx, old, now.Add(3*time.Second))
	require.NoError(t, err)
	assert.False(t, released, "the released claim cannot release the new one")
	stale := models.ShadowScanConnectionResult{ConnectionID: conns[0].ID.String(), Outcome: "stale", Calls: []models.ShadowScanCallResult{}}
	ok, err := repo.UpdateScanTaskProgress(ctx, old, stale)
	require.NoError(t, err)
	assert.False(t, ok, "the released claim's progress is not written")
	t0 := time.Now().UTC().Truncate(time.Microsecond)
	_, err = repo.FinishScanTask(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: conns[0].ID, ScanID: scan.ID, ScanStartedAt: t0, Complete: true, Task: &old,
		Findings: []ShadowFindingInput{agentInput("agent_stale", "Stale", t0)}, Result: okResult(conns[0].ID.String()),
	})
	require.ErrorIs(t, err, utils.ErrShadowScanNotRunning, "the released claim cannot finish the task")

	var releases int
	require.NoError(t, db.GetDB().Raw(`SELECT releases FROM shadow_scan_tasks WHERE id = ?`, newer.ID).Scan(&releases).Error)
	assert.Equal(t, 1, releases, "only the stopping worker's own release is counted")
	renewed, err = repo.RenewScanTaskLeases(ctx, []ShadowScanTaskRef{newer}, now.Add(4*time.Second), now.Add(time.Hour))
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{newer.ID}, renewed, "the new claim runs the task")
	done, err := repo.FinishScanTask(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: conns[0].ID, ScanID: scan.ID, ScanStartedAt: t0, Complete: true, Task: &newer,
		Findings: []ShadowFindingInput{agentInput("agent_new", "New", t0)}, Result: okResult(conns[0].ID.String()),
	})
	require.NoError(t, err)
	assert.True(t, done.ScanFinished)
	_, total, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, 1, total, "only the new claim's agents are written")
}

// A take-over keeps the scan's start, so the scan's time limit, counted from
// it, does not move.
func TestShadowTakeOverKeepsTheScanStart(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	epoch := shadowEpoch()
	queueShadowScan(t, repo, "ou-"+uuid.NewString(), 1, epoch)
	now := epoch.Add(time.Hour)
	claims, err := repo.ClaimScanTasks(ctx, now, time.Minute, defaultShadowClaimLimits)
	require.NoError(t, err)
	require.Len(t, claims, 1)
	taken, err := repo.ClaimScanTasks(ctx, now.Add(10*time.Minute), time.Minute, defaultShadowClaimLimits)
	require.NoError(t, err)
	require.Len(t, taken, 1)
	assert.Equal(t, 2, taken[0].Task.Attempts)
	require.NotNil(t, taken[0].Scan.StartedAt)
	assert.True(t, taken[0].Scan.StartedAt.Equal(now), "the scan keeps the start of its first claim")
}

// Lease renewals and a cancel of the same scan run at once without a
// deadlock: both lock the scan's tasks in ID order.
func TestShadowRenewAndCancelConcurrently(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	six := ShadowScanClaimLimits{Slots: 6, OrgLimit: 6, OrgBusyLimit: 6}
	for round := range 10 {
		epoch := shadowEpoch()
		ou := fmt.Sprintf("ou-%d-%s", round, uuid.NewString())
		scan, _ := queueShadowScan(t, repo, ou, 6, epoch)
		claims, err := repo.ClaimScanTasks(ctx, epoch.Add(time.Hour), time.Hour, six)
		require.NoError(t, err)
		require.Len(t, claims, 6)
		refs := make([]ShadowScanTaskRef, len(claims))
		for i, c := range claims {
			refs[i] = taskRef(c)
		}
		var wg sync.WaitGroup
		start := make(chan struct{})
		errs := make([]error, 4)
		for w := range 3 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				mine := append([]ShadowScanTaskRef(nil), refs...)
				for range 5 {
					rand.Shuffle(len(mine), func(i, j int) { mine[i], mine[j] = mine[j], mine[i] })
					if _, err := repo.RenewScanTaskLeases(ctx, mine, epoch.Add(time.Hour), epoch.Add(2*time.Hour)); err != nil {
						errs[w] = err
						return
					}
				}
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, errs[3] = repo.CancelActiveScan(ctx, ou, scan.ID, time.Now().UTC())
		}()
		close(start)
		wg.Wait()
		for _, err := range errs {
			require.NoError(t, err)
		}
		live, err := repo.LiveScanTasks(ctx, refs)
		require.NoError(t, err)
		assert.Empty(t, live, "the cancel ended every task")
	}
}

// An agent listed twice is kept once, so it counts once against the scan's
// agent limit: a listing within the limit is complete and marks the agents
// it did not return as gone.
func TestShadowFinishScanTaskCountsDuplicatesOnce(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	epoch := shadowEpoch()
	ou := "ou-" + uuid.NewString()
	scan, conns := queueShadowScan(t, repo, ou, 1, epoch)
	t0 := time.Now().UTC().Truncate(time.Microsecond)
	_, err := repo.ApplyConnectionResult(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: conns[0].ID, ScanID: newShadowScan(t, repo, ou), ScanStartedAt: t0.Add(-time.Hour),
		Findings: []ShadowFindingInput{agentInput("agent_old", "Old", t0.Add(-time.Hour))},
	})
	require.NoError(t, err)
	claims, err := repo.ClaimScanTasks(ctx, epoch.Add(time.Hour), time.Hour, defaultShadowClaimLimits)
	require.NoError(t, err)
	require.Len(t, claims, 1)
	done, err := repo.FinishScanTask(ctx, ShadowConnectionApply{
		OUID: ou, ConnectionID: conns[0].ID, ScanID: scan.ID, ScanStartedAt: t0, Complete: true,
		Task: new(taskRef(claims[0])), Result: okResult(conns[0].ID.String()), MaxScanAgents: 2,
		OverLimitResult: &models.ShadowScanConnectionResult{
			ConnectionID: conns[0].ID.String(), Outcome: "partial", Message: "limit", Calls: []models.ShadowScanCallResult{},
		},
		Findings: []ShadowFindingInput{agentInput("a1", "A1", t0), agentInput("a1", "A1", t0), agentInput("a2", "A2", t0)},
	})
	require.NoError(t, err)
	assert.False(t, done.LimitReached, "two agents fit a limit of two")
	assert.Equal(t, models.ShadowScanSucceeded, done.ScanStatus, "the result is not replaced by the over-limit one")
	rows, _, err := repo.ListFindings(ctx, ou, ShadowFindingFilter{ConnectionID: &conns[0].ID, Limit: 10})
	require.NoError(t, err)
	present := map[string]bool{}
	for _, r := range rows {
		present[r.ExternalID] = r.Present
	}
	assert.Equal(t, map[string]bool{"a1": true, "a2": true}, present, "the present agents list")
	var oldPresent []bool
	require.NoError(t, db.GetDB().Raw(`SELECT present FROM shadow_findings WHERE ou_id = ? AND external_id = 'agent_old'`,
		ou).Scan(&oldPresent).Error)
	assert.Equal(t, []bool{false}, oldPresent, "a complete listing marks the agent it did not return as gone")
}

// A new scan's connections are claimed least recently scanned first: never
// scanned, then by when an earlier scan last started them; ties keep the
// scan's order.
func TestShadowClaimScanTasksLeastRecentlyScannedFirst(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	epoch := shadowEpoch()
	ou := "ou-" + uuid.NewString()
	conns := make([]*models.ShadowConnection, 4)
	ids := make([]string, len(conns))
	for i := range conns {
		conns[i] = newShadowConnection(t, repo, ou, fmt.Sprintf("OpenAI %d", i))
		ids[i] = conns[i].ID.String()
	}
	t.Cleanup(func() { db.GetDB().Exec("DELETE FROM shadow_scans WHERE ou_id = ?", ou) })
	// Two earlier scans: connection 0 was started in both, last at t0+2h;
	// connection 1 at t0+1h; connections 2 and 3 never started (3 was not
	// scanned: the scan reached its time limit).
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	at := func(d time.Duration) *time.Time { v := t0.Add(d); return &v }
	older := models.ShadowScan{
		ID: uuid.New(), OUID: ou, Status: models.ShadowScanSucceeded, ConnectionIDs: ids[:1],
		Results: []models.ShadowScanConnectionResult{{ConnectionID: ids[0], Outcome: "ok", StartedAt: at(0)}},
	}
	last := models.ShadowScan{
		ID: uuid.New(), OUID: ou, Status: models.ShadowScanPartial, ConnectionIDs: ids,
		Results: []models.ShadowScanConnectionResult{
			{ConnectionID: ids[0], Outcome: "ok", StartedAt: at(2 * time.Hour)},
			{ConnectionID: ids[1], Outcome: "ok", StartedAt: at(time.Hour)},
			{ConnectionID: ids[3], Outcome: "failed", Message: "Not scanned"},
		},
	}
	require.NoError(t, repo.CreateScan(ctx, &older))
	require.NoError(t, repo.CreateScan(ctx, &last))

	scan := &models.ShadowScan{ID: uuid.New(), OUID: ou, Status: models.ShadowScanQueued, ConnectionIDs: ids}
	require.NoError(t, repo.CreateScan(ctx, scan))
	require.NoError(t, db.GetDB().Exec(`UPDATE shadow_scan_tasks
		SET created_at = ?::timestamptz + (created_at - (SELECT MIN(created_at) FROM shadow_scan_tasks WHERE scan_id = ?))
		WHERE scan_id = ?`, epoch, scan.ID, scan.ID).Error)
	got, err := repo.GetScan(ctx, ou, scan.ID)
	require.NoError(t, err)
	assert.Equal(t, ids, got.ConnectionIDs, "the scan lists its connections in their order")

	one := ShadowScanClaimLimits{Slots: 1, OrgLimit: 4, OrgBusyLimit: 4}
	want := []string{ids[2], ids[3], ids[1], ids[0]}
	for i, id := range want {
		claims, err := repo.ClaimScanTasks(ctx, epoch.Add(time.Hour+time.Duration(i)*time.Second), time.Hour, one)
		require.NoError(t, err)
		require.Len(t, claims, 1)
		assert.Equal(t, id, claims[0].Task.ConnectionID, "claim %d", i)
	}
}

// The claim ends the tasks of a scan that is no longer queued or running:
// an older replica finished, gave up or cancelled it without its tasks.
func TestShadowClaimScanTasksEndsTasksOfFinishedScans(t *testing.T) {
	ctx := context.Background()
	repo := NewShadowAgentRepository(db.GetDB())
	epoch := shadowEpoch()
	scan, _ := queueShadowScan(t, repo, "ou-"+uuid.NewString(), 3, epoch)
	now := epoch.Add(time.Hour)
	claims, err := repo.ClaimScanTasks(ctx, now, time.Hour, defaultShadowClaimLimits)
	require.NoError(t, err)
	require.Len(t, claims, 2, "two running, one queued")
	// The older replica's cancel, which knows nothing of tasks.
	require.NoError(t, db.GetDB().Exec(`UPDATE shadow_scans SET status = 'failed', finished_at = ? WHERE id = ?`,
		now, scan.ID).Error)

	again, err := repo.ClaimScanTasks(ctx, now.Add(time.Second), time.Hour, defaultShadowClaimLimits)
	require.NoError(t, err)
	for _, c := range again {
		assert.NotEqual(t, scan.ID, c.Task.ScanID)
	}
	var open int64
	require.NoError(t, db.GetDB().Raw(`SELECT COUNT(*) FROM shadow_scan_tasks WHERE scan_id = ? AND status <> 'done'`,
		scan.ID).Scan(&open).Error)
	assert.Zero(t, open, "the finished scan's tasks are ended")
	var unended int64
	require.NoError(t, db.GetDB().Raw(`SELECT COUNT(*) FROM shadow_scan_tasks
		WHERE scan_id = ? AND (finished_at IS NULL OR claimed_until IS NOT NULL)`, scan.ID).Scan(&unended).Error)
	assert.Zero(t, unended)
}
