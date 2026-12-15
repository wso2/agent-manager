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

package gwrepo

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// importBase is the revision origin the tests count hours from.
var importBase = time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC)

func at(hours int) time.Time { return importBase.Add(time.Duration(hours) * time.Hour) }

func recordImported(t *testing.T, p gwmodels.Placement, revisionAt time.Time, status gwmodels.DeploymentStatus) (*gwmodels.Deployment, bool) {
	t.Helper()
	deployment := newDeployment(p)
	var recorded bool
	require.NoError(t, db.GetDB().Transaction(func(tx *gorm.DB) error {
		var err error
		recorded, err = NewDeploymentRepo(db.GetDB()).RecordImported(
			context.Background(), tx, p, deployment, status, revisionAt.UnixMicro())
		return err
	}))
	return deployment, recorded
}

// pushDeployedErr records a push of revisionAt that the repository may refuse, and returns its error.
func pushDeployedErr(p gwmodels.Placement, revisionAt time.Time) error {
	return db.GetDB().Transaction(func(tx *gorm.DB) error {
		_, err := NewDeploymentRepo(db.GetDB()).RecordImported(context.Background(), tx, p, newDeployment(p),
			gwmodels.DeploymentStatusDeployed, revisionAt.UnixMicro())
		return err
	})
}

func deploymentCount(t *testing.T, p gwmodels.Placement) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.GetDB().Model(&gwmodels.Deployment{}).
		Where("artifact_id = ? AND org_id = ? AND gateway_id = ?", p.ArtifactUUID, p.OUID, p.GatewayUUID).Count(&n).Error)
	return n
}

func recordImportRemoved(t *testing.T, p gwmodels.Placement, removedAt time.Time) bool {
	t.Helper()
	var recorded bool
	require.NoError(t, db.GetDB().Transaction(func(tx *gorm.DB) error {
		var err error
		recorded, err = NewDeploymentRepo(db.GetDB()).RecordImportRemoved(context.Background(), tx, p, removedAt)
		return err
	}))
	return recorded
}

func TestRecordImportedWritesDeploymentAndRow(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	// A render queued or claimed on an earlier import row must not survive: the row is never due for rendering.
	recordImported(t, p, at(0), gwmodels.DeploymentStatusDeployed)
	require.NoError(t, db.GetDB().Model(&gwmodels.DeploymentStatusRecord{}).
		Where(statusRowWhere, p.ArtifactUUID, p.OUID, p.GatewayUUID).
		Updates(map[string]any{
			"next_attempt_at": dbx.Now(), "attempt_count": 3, "render_reason": "waiting",
			"claimed_by": "worker-1", "claimed_until": dbx.Now().Add(time.Minute),
		}).Error)
	deployedAt := at(1).Add(30*time.Minute + 15*time.Second)

	deployment, recorded := recordImported(t, p, deployedAt, gwmodels.DeploymentStatusDeployed)

	assert.True(t, recorded)
	row := statusRow(t, p)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, row.Status)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, row.StatusDesired)
	require.NotNil(t, row.DeploymentID)
	assert.Equal(t, deployment.DeploymentID, *row.DeploymentID)
	assert.True(t, deployedAt.Equal(row.PerformedAt), "performed_at is the push time")
	assert.Nil(t, row.NextAttemptAt, "nothing is due for rendering")
	var claimed int64
	require.NoError(t, db.GetDB().Model(&gwmodels.DeploymentStatusRecord{}).
		Where(statusRowWhere+" AND (claimed_by IS NOT NULL OR claimed_until IS NOT NULL)", p.ArtifactUUID, p.OUID, p.GatewayUUID).
		Count(&claimed).Error)
	assert.Zero(t, claimed, "no claim is held")
	assert.Zero(t, row.AttemptCount)
	assert.Empty(t, row.RenderReason)

	stored, err := NewDeploymentRepo(db.GetDB()).GetWithContent(deployment.DeploymentID.String(), p.ArtifactUUID.String(), p.OUID)
	require.NoError(t, err)
	assert.Equal(t, ImportedDeploymentName, stored.Name)
	assert.True(t, deployedAt.Equal(stored.CreatedAt), "created_at is the revision")
	assert.EqualValues(t, deployedAt.UnixMicro(), metadataRevision(stored.Metadata))
}

func TestRecordImportedUsesNoSavepoint(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	recording, statements := gwtest.RecordStatements(db.GetDB())
	deployment := newDeployment(p)
	var recorded bool

	require.NoError(t, recording.Transaction(func(tx *gorm.DB) error {
		var err error
		recorded, err = NewDeploymentRepo(db.GetDB()).RecordImported(
			context.Background(), tx, p, deployment, gwmodels.DeploymentStatusDeployed, at(0).UnixMicro())
		if err != nil {
			return err
		}
		// A second push takes the update path.
		_, err = NewDeploymentRepo(db.GetDB()).RecordImported(
			context.Background(), tx, p, newDeployment(p), gwmodels.DeploymentStatusDeployed, at(1).UnixMicro())
		return err
	}))

	assert.True(t, recorded)
	assert.Positive(t, statements.Count())
	assert.Zero(t, statements.Savepoints(), "a managed unit's transaction refuses savepoints")
	assert.EqualValues(t, 2, deploymentCount(t, p))
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, statusRow(t, p).Status)
}

func TestRecordImportedSameRevisionWritesNothing(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	recordImported(t, p, at(0), gwmodels.DeploymentStatusDeployed)

	_, recorded := recordImported(t, p, at(0), gwmodels.DeploymentStatusDeployed)

	assert.False(t, recorded)
	assert.EqualValues(t, 1, deploymentCount(t, p))
}

func TestRecordImportedSameRevisionNewStatusRecords(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	recordImported(t, p, at(0), gwmodels.DeploymentStatusFailed)

	_, recorded := recordImported(t, p, at(0), gwmodels.DeploymentStatusDeployed)

	assert.True(t, recorded)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, statusRow(t, p).Status)
}

func TestRecordImportedNewRevisionAddsDeployment(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	recordImported(t, p, at(0), gwmodels.DeploymentStatusDeployed)

	second, recorded := recordImported(t, p, at(1), gwmodels.DeploymentStatusDeployed)

	assert.True(t, recorded)
	assert.EqualValues(t, 2, deploymentCount(t, p))
	row := statusRow(t, p)
	require.NotNil(t, row.DeploymentID)
	assert.Equal(t, second.DeploymentID, *row.DeploymentID)
}

func TestRecordImportedFailedStatus(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)

	recordImported(t, p, at(0), gwmodels.DeploymentStatusFailed)

	row := statusRow(t, p)
	assert.Equal(t, gwmodels.DeploymentStatusFailed, row.Status)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, row.StatusDesired)
}

func TestRecordImportRemoved(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	removedAt := at(10)
	deployment, _ := recordImported(t, p, removedAt.Add(-time.Hour), gwmodels.DeploymentStatusDeployed)

	assert.True(t, recordImportRemoved(t, p, removedAt))

	row := statusRow(t, p)
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, row.Status)
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, row.StatusDesired)
	require.NotNil(t, row.DeploymentID, "the deployment is kept")
	assert.Equal(t, deployment.DeploymentID, *row.DeploymentID)
	assert.Nil(t, row.NextAttemptAt)

	later := removedAt.Add(time.Hour)
	assert.True(t, recordImportRemoved(t, p, later))
	assert.True(t, later.Equal(statusRow(t, p).PerformedAt), "a later removal advances the removal time")
	assert.False(t, recordImportRemoved(t, p, removedAt.Add(time.Minute)))
	assert.True(t, later.Equal(statusRow(t, p).PerformedAt), "an older removal changes nothing")

	none := seedPlacement(t, gwmodels.KindLLMProvider)
	assert.False(t, recordImportRemoved(t, none, removedAt))
	got, err := NewDeploymentRepo(db.GetDB()).GetStatusRecord(context.Background(), none)
	require.NoError(t, err)
	assert.Nil(t, got, "no row is created")
}

// hookLogger runs fn once, after the first statement whose SQL contains match.
// waitUntilBlockedBy waits until a statement of another connection waits for a lock held by holder's transaction.
func waitUntilBlockedBy(t *testing.T, holder *gorm.DB) {
	t.Helper()
	var pid int
	require.NoError(t, holder.Raw("SELECT pg_backend_pid()").Scan(&pid).Error)
	require.Eventually(t, func() bool {
		var waiting int
		err := db.GetDB().Raw("SELECT COUNT(*) FROM pg_stat_activity WHERE ? = ANY(pg_blocking_pids(pid))", pid).
			Scan(&waiting).Error
		return err == nil && waiting > 0
	}, 10*time.Second, 20*time.Millisecond, "nothing waited for the held transaction")
}

// A removal waits for a push of the same placement in progress, then judges that push by its revision.
func TestRecordImportRemovedWaitsForAPushInProgress(t *testing.T) {
	gdb := db.GetDB()
	if gdb.Name() != "postgres" {
		t.Skip("needs row locks: SQLite runs one writer at a time")
	}
	for _, tc := range []struct {
		name     string
		pushedAt time.Time
		want     gwmodels.DeploymentStatus
	}{
		{"an older push", at(1), gwmodels.DeploymentStatusUndeployed},
		{"a newer push", at(3), gwmodels.DeploymentStatusDeployed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			p := seedPlacement(t, gwmodels.KindLLMProvider)
			recordImported(t, p, at(0), gwmodels.DeploymentStatusDeployed)
			repo := NewDeploymentRepo(gdb)
			push := gdb.Begin()
			require.NoError(t, push.Error)
			defer push.Rollback()
			recorded, err := repo.RecordImported(ctx, push, p, newDeployment(p), gwmodels.DeploymentStatusDeployed,
				tc.pushedAt.UnixMicro())
			require.NoError(t, err)
			require.True(t, recorded)

			done := make(chan error, 1)
			go func() {
				done <- gdb.Transaction(func(tx *gorm.DB) error {
					_, err := repo.RecordImportRemoved(ctx, tx, p, at(2))
					return err
				})
			}()
			waitUntilBlockedBy(t, push)
			require.NoError(t, push.Commit().Error)
			require.NoError(t, <-done)

			assert.Equal(t, tc.want, statusRow(t, p).Status)
		})
	}
}

// A push waits for a removal of the same placement in progress, and one made before that removal is refused.
func TestRecordImportedWaitsForARemovalInProgress(t *testing.T) {
	gdb := db.GetDB()
	if gdb.Name() != "postgres" {
		t.Skip("needs row locks: SQLite runs one writer at a time")
	}
	ctx := context.Background()
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	recordImported(t, p, at(0), gwmodels.DeploymentStatusDeployed)
	repo := NewDeploymentRepo(gdb)
	removal := gdb.Begin()
	require.NoError(t, removal.Error)
	defer removal.Rollback()
	recorded, err := repo.RecordImportRemoved(ctx, removal, p, at(2))
	require.NoError(t, err)
	require.True(t, recorded)

	done := make(chan error, 1)
	go func() {
		done <- gdb.Transaction(func(tx *gorm.DB) error {
			_, err := repo.RecordImported(ctx, tx, p, newDeployment(p), gwmodels.DeploymentStatusDeployed,
				at(1).UnixMicro())
			return err
		})
	}()
	waitUntilBlockedBy(t, removal)
	require.NoError(t, removal.Commit().Error)

	assert.ErrorIs(t, <-done, ErrImportRemoved)
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, statusRow(t, p).Status)
	assert.EqualValues(t, 1, deploymentCount(t, p), "the refused push left no deployment")
}

func TestImportRemovedAfter(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	repo := NewDeploymentRepo(db.GetDB())
	removed, err := repo.ImportRemovedAfter(context.Background(), nil, p, at(1).UnixMicro())
	require.NoError(t, err)
	assert.False(t, removed, "no row")

	recordImported(t, p, at(0), gwmodels.DeploymentStatusDeployed)
	removed, err = repo.ImportRemovedAfter(context.Background(), nil, p, at(1).UnixMicro())
	require.NoError(t, err)
	assert.False(t, removed, "deployed")

	require.True(t, recordImportRemoved(t, p, at(2)))
	removed, err = repo.ImportRemovedAfter(context.Background(), nil, p, at(1).UnixMicro())
	require.NoError(t, err)
	assert.True(t, removed, "a push made before the removal")
	removed, err = repo.ImportRemovedAfter(context.Background(), nil, p, at(3).UnixMicro())
	require.NoError(t, err)
	assert.False(t, removed, "a push made after the removal")
}

func TestRecordImportedAfterARemoval(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	deployedAt := at(2)
	removedAt := deployedAt.Add(2 * time.Hour)
	recordImported(t, p, deployedAt, gwmodels.DeploymentStatusDeployed)
	recordImportRemoved(t, p, removedAt)

	err := pushDeployedErr(p, deployedAt.Add(time.Hour))

	assert.ErrorIs(t, err, ErrImportRemoved, "a push made before the removal is stale")
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, statusRow(t, p).Status)
	assert.EqualValues(t, 1, deploymentCount(t, p))

	_, recorded := recordImported(t, p, removedAt.Add(time.Hour), gwmodels.DeploymentStatusDeployed)

	assert.True(t, recorded, "a push made after the removal is recorded")
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, statusRow(t, p).Status)
	assert.EqualValues(t, 2, deploymentCount(t, p))
}

// A deployment made between two removals is stale once the later removal is recorded.
func TestRecordImportedBetweenTwoRemovals(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	deployedAt := at(2)
	recordImported(t, p, deployedAt, gwmodels.DeploymentStatusDeployed)
	recordImportRemoved(t, p, deployedAt.Add(2*time.Hour))
	recordImportRemoved(t, p, deployedAt.Add(4*time.Hour))

	err := pushDeployedErr(p, deployedAt.Add(3*time.Hour))

	assert.ErrorIs(t, err, ErrImportRemoved, "the gateway removed it after that deployment")
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, statusRow(t, p).Status)
	assert.EqualValues(t, 1, deploymentCount(t, p))
}

func TestRecordImportRemovedMadeBeforeTheDeployment(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	deployedAt := at(2)
	redeployedAt := deployedAt.Add(90 * time.Minute)
	recordImported(t, p, deployedAt, gwmodels.DeploymentStatusDeployed)
	redeployment, _ := recordImported(t, p, redeployedAt, gwmodels.DeploymentStatusDeployed)

	assert.False(t, recordImportRemoved(t, p, deployedAt.Add(time.Hour)))

	row := statusRow(t, p)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, row.Status, "a removal made before the deployment is stale")
	require.NotNil(t, row.DeploymentID)
	assert.Equal(t, redeployment.DeploymentID, *row.DeploymentID)

	assert.True(t, recordImportRemoved(t, p, redeployedAt.Add(time.Minute)))

	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, statusRow(t, p).Status, "a removal made after it applies")
}

func TestRecordImportedLeavesAControlPlaneRowAlone(t *testing.T) {
	repo := NewDeploymentRepo(db.GetDB())
	t.Run("deployed by the control plane", func(t *testing.T) {
		p := seedPlacement(t, gwmodels.KindLLMProvider)
		cpDeployment := startDeploy(t, p)
		before := statusRow(t, p)

		_, recorded := recordImported(t, p, dbx.Now().Add(time.Hour), gwmodels.DeploymentStatusDeployed)
		removed := recordImportRemoved(t, p, dbx.Now())

		assert.False(t, recorded)
		assert.False(t, removed)
		assert.EqualValues(t, 1, deploymentCount(t, p), "no deployment is added")
		after := statusRow(t, p)
		assert.Equal(t, before.Status, after.Status)
		assert.Equal(t, before.StatusDesired, after.StatusDesired)
		require.NotNil(t, after.DeploymentID)
		assert.Equal(t, cpDeployment.DeploymentID, *after.DeploymentID)
	})
	t.Run("pending from the control plane", func(t *testing.T) {
		p := seedPlacement(t, gwmodels.KindLLMProvider)
		inserted, err := repo.InsertPending(context.Background(), nil, p, "placed")
		require.NoError(t, err)
		require.True(t, inserted)

		_, recorded := recordImported(t, p, dbx.Now(), gwmodels.DeploymentStatusDeployed)
		recordImportRemoved(t, p, dbx.Now())

		assert.False(t, recorded)
		assert.EqualValues(t, 0, deploymentCount(t, p))
		row := statusRow(t, p)
		assert.Equal(t, gwmodels.DeploymentStatusPending, row.Status)
		assert.NotNil(t, row.NextAttemptAt, "the owed render stays queued")
	})
}

func TestRecordImportedStalePushWritesNothing(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	current, _ := recordImported(t, p, at(5), gwmodels.DeploymentStatusDeployed)

	_, recorded := recordImported(t, p, at(4), gwmodels.DeploymentStatusDeployed)

	assert.False(t, recorded)
	assert.EqualValues(t, 1, deploymentCount(t, p))
	row := statusRow(t, p)
	require.NotNil(t, row.DeploymentID)
	assert.Equal(t, current.DeploymentID, *row.DeploymentID)
}

func TestImportPlacementsListsOnlyThisGatewaysImports(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	repo := NewDeploymentRepo(db.GetDB())
	recordImported(t, p, at(3), gwmodels.DeploymentStatusFailed)
	cp := seedArtifactOn(t, p, p.OUID, gwmodels.KindLLMProvider)
	startDeploy(t, cp)
	other := p
	other.GatewayUUID = newGateway(t, p.OUID, gwmodels.GatewayRoleEgress)
	recordImported(t, other, at(4), gwmodels.DeploymentStatusDeployed)

	got, err := repo.ImportPlacements(context.Background(), p.OUID, p.GatewayUUID)

	require.NoError(t, err)
	assert.Equal(t, map[uuid.UUID]gwmodels.ImportPlacement{
		p.ArtifactUUID: {Status: gwmodels.DeploymentStatusFailed, Revision: at(3).UnixMicro()},
	}, got)
}

func TestDropImportPlacementsKeepsControlPlanePlacements(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	repo := NewDeploymentRepo(db.GetDB())
	recordImported(t, p, at(1), gwmodels.DeploymentStatusDeployed)
	recordImported(t, p, at(2), gwmodels.DeploymentStatusDeployed)
	cp := p
	cp.GatewayUUID = newGateway(t, p.OUID, gwmodels.GatewayRoleEgress)
	cpDeployment := startDeploy(t, cp)

	require.NoError(t, db.GetDB().Transaction(func(tx *gorm.DB) error {
		return repo.DropImportPlacements(context.Background(), tx, p.OUID, []uuid.UUID{p.ArtifactUUID})
	}))

	got, err := repo.GetStatusRecord(context.Background(), p)
	require.NoError(t, err)
	assert.Nil(t, got, "the import's status row is gone")
	assert.Zero(t, deploymentCount(t, p), "its gateway-import deployments are gone")
	row := statusRow(t, cp)
	require.NotNil(t, row.DeploymentID)
	assert.Equal(t, cpDeployment.DeploymentID, *row.DeploymentID)
	assert.EqualValues(t, 1, deploymentCount(t, cp))
}

func TestDeleteEventGatewaysSkipsImports(t *testing.T) {
	gw1 := seedPlacement(t, gwmodels.KindLLMProvider)
	gw2 := gw1
	gw2.GatewayUUID = newGateway(t, gw1.OUID, gwmodels.GatewayRoleEgress)
	recordImported(t, gw1, at(1), gwmodels.DeploymentStatusDeployed)
	startDeploy(t, gw2)
	repo := NewDeploymentRepo(db.GetDB())

	sent, err := repo.SentGateways(context.Background(), gw1.OUID, gw1.ArtifactUUID)
	require.NoError(t, err)
	assert.Equal(t, []string{gw2.GatewayUUID.String()}, sent)

	// gw1 stays active: the org's active gateways are targets too, except one holding an import.
	events, err := repo.DeleteEventGateways(context.Background(), gw1.OUID, gw1.ArtifactUUID)
	require.NoError(t, err)
	assert.Equal(t, []string{gw2.GatewayUUID.String()}, events)

	// An active gateway with no placement is still a target, for an artifact whose rows are gone.
	gw3 := newGateway(t, gw1.OUID, gwmodels.GatewayRoleEgress)
	events, err = repo.DeleteEventGateways(context.Background(), gw1.OUID, gw1.ArtifactUUID)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{gw2.GatewayUUID.String(), gw3.String()}, events)
}
