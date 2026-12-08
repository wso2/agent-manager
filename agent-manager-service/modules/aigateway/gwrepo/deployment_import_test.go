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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

func recordImported(t *testing.T, p gwmodels.Placement, createdAt time.Time, status gwmodels.DeploymentStatus, revision string) (*gwmodels.Deployment, bool) {
	t.Helper()
	deployment := newDeployment(p)
	deployment.CreatedAt = createdAt
	var recorded bool
	require.NoError(t, db.GetDB().Transaction(func(tx *gorm.DB) error {
		var err error
		recorded, err = NewDeploymentRepo(db.GetDB()).RecordImported(context.Background(), tx, p, deployment, status, revision)
		return err
	}))
	return deployment, recorded
}

func deploymentCount(t *testing.T, p gwmodels.Placement) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.GetDB().Model(&gwmodels.Deployment{}).
		Where("artifact_id = ? AND org_id = ? AND gateway_id = ?", p.ArtifactUUID, p.OUID, p.GatewayUUID).Count(&n).Error)
	return n
}

func TestRecordImportedWritesDeploymentAndRow(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	// A render queued or claimed on an earlier import row must not survive: the row is never due for rendering.
	recordImported(t, p, time.Date(2026, 11, 19, 0, 0, 0, 0, time.UTC), gwmodels.DeploymentStatusDeployed, "r0")
	require.NoError(t, db.GetDB().Model(&gwmodels.DeploymentStatusRecord{}).
		Where(statusRowWhere, p.ArtifactUUID, p.OUID, p.GatewayUUID).
		Updates(map[string]any{
			"next_attempt_at": dbx.Now(), "attempt_count": 3, "render_reason": "waiting",
			"claimed_by": "worker-1", "claimed_until": dbx.Now().Add(time.Minute),
		}).Error)
	deployedAt := time.Date(2026, 11, 20, 8, 30, 15, 0, time.UTC)

	deployment, recorded := recordImported(t, p, deployedAt, gwmodels.DeploymentStatusDeployed, "r1")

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
	assert.Equal(t, "gateway-import", stored.Name)
	assert.True(t, deployedAt.Equal(stored.CreatedAt), "created_at is the push time")
	assert.Equal(t, "r1", stored.Metadata["deploymentRevision"])
}

func TestRecordImportedSameRevisionWritesNothing(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	recordImported(t, p, dbx.Now(), gwmodels.DeploymentStatusDeployed, "r1")

	_, recorded := recordImported(t, p, dbx.Now(), gwmodels.DeploymentStatusDeployed, "r1")

	assert.False(t, recorded)
	assert.EqualValues(t, 1, deploymentCount(t, p))
}

func TestRecordImportedEmptyRevisionIsNeverTheSame(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	recordImported(t, p, dbx.Now(), gwmodels.DeploymentStatusDeployed, "")

	_, recorded := recordImported(t, p, dbx.Now(), gwmodels.DeploymentStatusDeployed, "")

	assert.True(t, recorded)
	assert.EqualValues(t, 2, deploymentCount(t, p))
}

func TestRecordImportedSameRevisionNewStatusRecords(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	recordImported(t, p, dbx.Now(), gwmodels.DeploymentStatusFailed, "r1")

	_, recorded := recordImported(t, p, dbx.Now(), gwmodels.DeploymentStatusDeployed, "r1")

	assert.True(t, recorded)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, statusRow(t, p).Status)
}

func TestRecordImportedNewRevisionAddsDeployment(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	recordImported(t, p, dbx.Now(), gwmodels.DeploymentStatusDeployed, "r1")

	second, recorded := recordImported(t, p, dbx.Now(), gwmodels.DeploymentStatusDeployed, "r2")

	assert.True(t, recorded)
	assert.EqualValues(t, 2, deploymentCount(t, p))
	row := statusRow(t, p)
	require.NotNil(t, row.DeploymentID)
	assert.Equal(t, second.DeploymentID, *row.DeploymentID)
}

func TestRecordImportedFailedStatus(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)

	recordImported(t, p, dbx.Now(), gwmodels.DeploymentStatusFailed, "r1")

	row := statusRow(t, p)
	assert.Equal(t, gwmodels.DeploymentStatusFailed, row.Status)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, row.StatusDesired)
}

func recordImportRemoved(t *testing.T, p gwmodels.Placement, at time.Time) {
	t.Helper()
	require.NoError(t, db.GetDB().Transaction(func(tx *gorm.DB) error {
		return NewDeploymentRepo(db.GetDB()).RecordImportRemoved(context.Background(), tx, p, at)
	}))
}

func TestRecordImportRemoved(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	removedAt := time.Date(2026, 11, 21, 9, 0, 0, 0, time.UTC)
	deployment, _ := recordImported(t, p, removedAt.Add(-time.Hour), gwmodels.DeploymentStatusDeployed, "r1")

	recordImportRemoved(t, p, removedAt)

	row := statusRow(t, p)
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, row.Status)
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, row.StatusDesired)
	require.NotNil(t, row.DeploymentID, "the deployment is kept")
	assert.Equal(t, deployment.DeploymentID, *row.DeploymentID)
	assert.Nil(t, row.NextAttemptAt)

	later := removedAt.Add(time.Hour)
	recordImportRemoved(t, p, later)
	assert.True(t, later.Equal(statusRow(t, p).PerformedAt), "a later removal advances the removal time")
	recordImportRemoved(t, p, removedAt.Add(time.Minute))
	assert.True(t, later.Equal(statusRow(t, p).PerformedAt), "an older removal changes nothing")

	none := seedPlacement(t, gwmodels.KindLLMProvider)
	recordImportRemoved(t, none, removedAt)
	got, err := NewDeploymentRepo(db.GetDB()).GetStatusRecord(context.Background(), none)
	require.NoError(t, err)
	assert.Nil(t, got, "no row is created")
}

func TestRecordImportedAfterARemoval(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	deployedAt := time.Date(2026, 11, 21, 10, 0, 0, 0, time.UTC)
	removedAt := deployedAt.Add(2 * time.Hour)
	recordImported(t, p, deployedAt, gwmodels.DeploymentStatusDeployed, "r1")
	recordImportRemoved(t, p, removedAt)

	_, recorded := recordImported(t, p, deployedAt.Add(time.Hour), gwmodels.DeploymentStatusDeployed, "r2")

	assert.False(t, recorded, "a push made before the removal is stale")
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, statusRow(t, p).Status)
	assert.EqualValues(t, 1, deploymentCount(t, p))

	_, recorded = recordImported(t, p, removedAt.Add(time.Hour), gwmodels.DeploymentStatusDeployed, "r3")

	assert.True(t, recorded, "a push made after the removal is recorded")
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, statusRow(t, p).Status)
	assert.EqualValues(t, 2, deploymentCount(t, p))
}

// A deployment made between two removals is stale once the later removal is recorded.
func TestRecordImportedBetweenTwoRemovals(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	deployedAt := time.Date(2026, 11, 21, 10, 0, 0, 0, time.UTC)
	recordImported(t, p, deployedAt, gwmodels.DeploymentStatusDeployed, "r1")
	recordImportRemoved(t, p, deployedAt.Add(2*time.Hour))
	recordImportRemoved(t, p, deployedAt.Add(4*time.Hour))

	_, recorded := recordImported(t, p, deployedAt.Add(3*time.Hour), gwmodels.DeploymentStatusDeployed, "r2")

	assert.False(t, recorded, "the gateway removed it after that deployment")
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, statusRow(t, p).Status)
	assert.EqualValues(t, 1, deploymentCount(t, p))
}

func TestRecordImportRemovedMadeBeforeTheDeployment(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	deployedAt := time.Date(2026, 11, 21, 10, 0, 0, 0, time.UTC)
	redeployedAt := deployedAt.Add(90 * time.Minute)
	recordImported(t, p, deployedAt, gwmodels.DeploymentStatusDeployed, "r1")
	redeployment, _ := recordImported(t, p, redeployedAt, gwmodels.DeploymentStatusDeployed, "r2")

	recordImportRemoved(t, p, deployedAt.Add(time.Hour))

	row := statusRow(t, p)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, row.Status, "a removal made before the deployment is stale")
	require.NotNil(t, row.DeploymentID)
	assert.Equal(t, redeployment.DeploymentID, *row.DeploymentID)

	recordImportRemoved(t, p, redeployedAt.Add(time.Minute))

	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, statusRow(t, p).Status, "a removal made after it applies")
}

func TestLatestDeploymentTime(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	repo := NewDeploymentRepo(db.GetDB())

	got, err := repo.LatestDeploymentTime(context.Background(), nil, p.OUID, p.ArtifactUUID)
	require.NoError(t, err)
	assert.Nil(t, got)

	other := p
	other.GatewayUUID = newGateway(t, p.OUID, gwmodels.GatewayRoleEgress)
	older := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	newer := time.Date(2026, 11, 5, 0, 0, 0, 0, time.UTC)
	recordImported(t, p, newer, gwmodels.DeploymentStatusDeployed, "r1")
	recordImported(t, other, older, gwmodels.DeploymentStatusDeployed, "r1")

	got, err = repo.LatestDeploymentTime(context.Background(), nil, p.OUID, p.ArtifactUUID)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.True(t, newer.Equal(*got))
}

func TestRecordImportedLeavesAnAMPRowAlone(t *testing.T) {
	repo := NewDeploymentRepo(db.GetDB())
	t.Run("deployed by AMP", func(t *testing.T) {
		p := seedPlacement(t, gwmodels.KindLLMProvider)
		ampDeployment := startDeploy(t, p)
		before := statusRow(t, p)

		_, recorded := recordImported(t, p, dbx.Now().Add(time.Hour), gwmodels.DeploymentStatusDeployed, "r1")
		recordImportRemoved(t, p, dbx.Now())

		assert.False(t, recorded)
		assert.EqualValues(t, 1, deploymentCount(t, p), "no deployment is added")
		after := statusRow(t, p)
		assert.Equal(t, before.Status, after.Status)
		assert.Equal(t, before.StatusDesired, after.StatusDesired)
		require.NotNil(t, after.DeploymentID)
		assert.Equal(t, ampDeployment.DeploymentID, *after.DeploymentID)
	})
	t.Run("pending from AMP", func(t *testing.T) {
		p := seedPlacement(t, gwmodels.KindLLMProvider)
		inserted, err := repo.InsertPending(context.Background(), nil, p, "placed")
		require.NoError(t, err)
		require.True(t, inserted)

		_, recorded := recordImported(t, p, dbx.Now(), gwmodels.DeploymentStatusDeployed, "r1")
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
	newer := time.Date(2026, 11, 5, 0, 0, 0, 0, time.UTC)
	current, _ := recordImported(t, p, newer, gwmodels.DeploymentStatusDeployed, "r2")

	_, recorded := recordImported(t, p, newer.Add(-time.Hour), gwmodels.DeploymentStatusDeployed, "r1")

	assert.False(t, recorded)
	assert.EqualValues(t, 1, deploymentCount(t, p))
	row := statusRow(t, p)
	require.NotNil(t, row.DeploymentID)
	assert.Equal(t, current.DeploymentID, *row.DeploymentID)
}
