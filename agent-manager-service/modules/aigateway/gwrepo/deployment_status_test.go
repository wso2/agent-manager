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
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// seedPlacement writes a gateway and an artifact of kind in a fresh org, with no status row.
func seedPlacement(t *testing.T, kind string) gwmodels.Placement {
	t.Helper()
	gdb := db.GetDB()
	ouID := newOrg(t)
	gatewayID, artifactUUID := newGateway(t, ouID, gwmodels.GatewayRoleEgress), uuid.New()
	handle := "handle-" + artifactUUID.String()[:8]
	require.NoError(t, NewArtifactRepo(gdb, gwtest.NewSecrets()).Create(gdb, &gwmodels.Artifact{
		UUID: artifactUUID, Handle: handle, Name: handle, Version: "v1.0", Kind: kind, OUID: ouID,
	}))
	return gwmodels.Placement{
		ArtifactRef: gwmodels.ArtifactRef{OUID: ouID, ArtifactUUID: artifactUUID, Kind: kind, Handle: handle},
		GatewayUUID: gatewayID,
	}
}

func newDeployment(p gwmodels.Placement) *gwmodels.Deployment {
	return &gwmodels.Deployment{
		Name: "deployment", ArtifactUUID: p.ArtifactUUID, OUID: p.OUID, GatewayUUID: p.GatewayUUID,
		Content: []byte("kind: " + p.Kind + "\n"),
	}
}

func startDeploy(t *testing.T, p gwmodels.Placement) *gwmodels.Deployment {
	t.Helper()
	deployment := newDeployment(p)
	require.NoError(t, db.GetDB().Transaction(func(tx *gorm.DB) error {
		return NewDeploymentRepo(db.GetDB()).StartDeploy(context.Background(), tx, p, deployment)
	}))
	return deployment
}

func beginUndeploy(t *testing.T, p gwmodels.Placement) (bool, error) {
	t.Helper()
	var sendEvent bool
	err := db.GetDB().Transaction(func(tx *gorm.DB) error {
		var err error
		sendEvent, err = NewDeploymentRepo(db.GetDB()).BeginUndeploy(context.Background(), tx, p)
		return err
	})
	return sendEvent, err
}

func statusRow(t *testing.T, p gwmodels.Placement) gwmodels.DeploymentStatusRecord {
	t.Helper()
	row, err := NewDeploymentRepo(db.GetDB()).GetStatusRecord(context.Background(), p)
	require.NoError(t, err)
	require.NotNil(t, row)
	return *row
}

// insertPendingRow writes a deploy owed to a gateway that was never sent anything.
func insertPendingRow(t *testing.T, p gwmodels.Placement) {
	t.Helper()
	now := dbx.Now()
	require.NoError(t, db.GetDB().Create(&gwmodels.DeploymentStatusRecord{
		ArtifactUUID: p.ArtifactUUID, OUID: p.OUID, GatewayUUID: p.GatewayUUID,
		Status: gwmodels.DeploymentStatusPending, StatusDesired: gwmodels.DeploymentStatusDeployed,
		PerformedAt: now, NextAttemptAt: &now, RenderReason: "waiting", UpdatedAt: now,
	}).Error)
}

// queueRender marks a deploy owed on the row, as the render queue would.
func queueRender(t *testing.T, p gwmodels.Placement) {
	t.Helper()
	require.NoError(t, db.GetDB().Model(&gwmodels.DeploymentStatusRecord{}).
		Where(statusRowWhere, p.ArtifactUUID, p.OUID, p.GatewayUUID).
		Updates(map[string]any{"next_attempt_at": dbx.Now(), "attempt_count": 3, "render_reason": "waiting"}).Error)
}

func backdate(t *testing.T, p gwmodels.Placement, by time.Duration) {
	t.Helper()
	require.NoError(t, db.GetDB().Model(&gwmodels.DeploymentStatusRecord{}).
		Where(statusRowWhere, p.ArtifactUUID, p.OUID, p.GatewayUUID).
		Update("performed_at", statusRow(t, p).PerformedAt.Add(-by)).Error)
}

func deployAck(deploymentID uuid.UUID, status, errorCode string) gwmodels.DeploymentAck {
	return gwmodels.DeploymentAck{
		DeploymentID: deploymentID.String(), Action: gwmodels.DeploymentAckActionDeploy, Status: status,
		ErrorCode: errorCode,
	}
}

func undeployAck(artifactID, status string) gwmodels.DeploymentAck {
	return gwmodels.DeploymentAck{ArtifactID: artifactID, Action: gwmodels.DeploymentAckActionUndeploy, Status: status}
}

func applyAck(t *testing.T, p gwmodels.Placement, ack gwmodels.DeploymentAck, afterLive AfterLiveFunc) bool {
	t.Helper()
	applied, err := NewDeploymentRepo(db.GetDB()).ApplyAck(context.Background(), p.GatewayUUID.String(), ack, afterLive)
	require.NoError(t, err)
	return applied
}

func assertQueueClear(t *testing.T, row gwmodels.DeploymentStatusRecord) {
	t.Helper()
	assert.Nil(t, row.NextAttemptAt)
	assert.Zero(t, row.AttemptCount)
	assert.Empty(t, row.RenderReason)
}

func TestStartDeployStartsADeployTransition(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	insertPendingRow(t, p)
	before := gwmodels.NewPerformedAt(time.Now())

	deployment := startDeploy(t, p)

	row := statusRow(t, p)
	assert.Equal(t, gwmodels.DeploymentStatusDeploying, row.Status)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, row.StatusDesired)
	require.NotNil(t, row.DeploymentID)
	assert.Equal(t, deployment.DeploymentID, *row.DeploymentID)
	assert.Empty(t, row.StatusReason)
	assertQueueClear(t, row)
	assert.Equal(t, gwmodels.NewPerformedAt(row.PerformedAt), row.PerformedAt.UTC(), "milliseconds")
	assert.False(t, row.PerformedAt.Before(before))

	require.NotNil(t, deployment.Status)
	assert.Equal(t, gwmodels.DeploymentStatusDeploying, *deployment.Status)
	require.NotNil(t, deployment.UpdatedAt)
	assert.True(t, row.PerformedAt.Equal(*deployment.UpdatedAt), "the caller's event carries performed_at exactly")
}

func TestStartDeployOverAFailedRowClearsTheReason(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	first := startDeploy(t, p)
	applyAck(t, p, deployAck(first.DeploymentID, gwmodels.DeploymentAckStatusFailed, "GATEWAY_PROCESSING_ERROR"), nil)
	queueRender(t, p)

	second := startDeploy(t, p)

	row := statusRow(t, p)
	assert.Equal(t, gwmodels.DeploymentStatusDeploying, row.Status)
	assert.Equal(t, second.DeploymentID, *row.DeploymentID)
	assert.Empty(t, row.StatusReason)
	assertQueueClear(t, row)
}

// Retention: past the hard limit of 25 the oldest archived deployments go; the current one never does.
func TestStartDeployPrunesTheOldestArchivedDeployments(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProxy)
	var ids []uuid.UUID
	for range 26 {
		ids = append(ids, startDeploy(t, p).DeploymentID)
	}

	var kept []uuid.UUID
	require.NoError(t, db.GetDB().Raw(`SELECT id FROM mod_ai_gateway_artifact_deployments WHERE artifact_id = ? AND org_id = ?`,
		p.ArtifactUUID, p.OUID).Scan(&kept).Error)
	assert.Less(t, len(kept), 26)
	assert.NotContains(t, kept, ids[0], "the oldest archived deployment is pruned")
	assert.Contains(t, kept, ids[25])
	assert.Equal(t, ids[25], *statusRow(t, p).DeploymentID)
}

// A restore points the row at an earlier deployment and clears the queue, so a waiting redeploy can't overwrite it.
func TestStartRestore(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	first := startDeploy(t, p)
	second := startDeploy(t, p)
	applyAck(t, p, deployAck(second.DeploymentID, gwmodels.DeploymentAckStatusFailed, "GATEWAY_PROCESSING_ERROR"), nil)
	queueRender(t, p)
	before := statusRow(t, p).PerformedAt

	require.NoError(t, db.GetDB().Transaction(func(tx *gorm.DB) error {
		return NewDeploymentRepo(db.GetDB()).StartRestore(context.Background(), tx, p, first.DeploymentID)
	}))

	row := statusRow(t, p)
	assert.Equal(t, gwmodels.DeploymentStatusDeploying, row.Status)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, row.StatusDesired)
	assert.Equal(t, first.DeploymentID, *row.DeploymentID)
	assert.Empty(t, row.StatusReason)
	assertQueueClear(t, row)
	assert.False(t, row.PerformedAt.Before(before))
}

func TestBeginUndeploy(t *testing.T) {
	t.Run("a PENDING row is undeployed at once, with no event and no deployment", func(t *testing.T) {
		p := seedPlacement(t, gwmodels.KindLLMProxy)
		insertPendingRow(t, p)

		sendEvent, err := beginUndeploy(t, p)
		require.NoError(t, err)
		assert.False(t, sendEvent)
		row := statusRow(t, p)
		assert.Equal(t, gwmodels.DeploymentStatusUndeployed, row.Status)
		assert.Equal(t, gwmodels.DeploymentStatusUndeployed, row.StatusDesired)
		assert.Nil(t, row.DeploymentID)
		assertQueueClear(t, row)
	})
	t.Run("a DEPLOYING row starts undeploying, with an event", func(t *testing.T) {
		p := seedPlacement(t, gwmodels.KindLLMProxy)
		deployment := startDeploy(t, p)
		queueRender(t, p)
		before := statusRow(t, p).PerformedAt

		sendEvent, err := beginUndeploy(t, p)
		require.NoError(t, err)
		assert.True(t, sendEvent)
		row := statusRow(t, p)
		assert.Equal(t, gwmodels.DeploymentStatusUndeploying, row.Status)
		assert.Equal(t, gwmodels.DeploymentStatusUndeployed, row.StatusDesired)
		assert.Equal(t, deployment.DeploymentID, *row.DeploymentID, "the row still names what the gateway may hold")
		assertQueueClear(t, row)
		assert.False(t, row.PerformedAt.Before(before))
	})
	t.Run("a failed deploy can be undeployed", func(t *testing.T) {
		p := seedPlacement(t, gwmodels.KindLLMProxy)
		deployment := startDeploy(t, p)
		applyAck(t, p, deployAck(deployment.DeploymentID, gwmodels.DeploymentAckStatusFailed, "E"), nil)

		sendEvent, err := beginUndeploy(t, p)
		require.NoError(t, err)
		assert.True(t, sendEvent)
		assert.Equal(t, gwmodels.DeploymentStatusUndeploying, statusRow(t, p).Status)
	})
	failUndeploy := func(t *testing.T, p gwmodels.Placement) {
		t.Helper()
		startDeploy(t, p)
		_, err := beginUndeploy(t, p)
		require.NoError(t, err)
		applyAck(t, p, undeployAck(p.ArtifactUUID.String(), gwmodels.DeploymentAckStatusFailed), nil)
		row := statusRow(t, p)
		require.Equal(t, gwmodels.DeploymentStatusFailed, row.Status)
		require.Equal(t, gwmodels.DeploymentStatusUndeployed, row.StatusDesired)
	}
	t.Run("a failed undeploy can be retried", func(t *testing.T) {
		p := seedPlacement(t, gwmodels.KindLLMProxy)
		failUndeploy(t, p)

		sendEvent, err := beginUndeploy(t, p)
		require.NoError(t, err)
		assert.True(t, sendEvent)
		row := statusRow(t, p)
		assert.Equal(t, gwmodels.DeploymentStatusUndeploying, row.Status)
		assert.Equal(t, gwmodels.DeploymentStatusUndeployed, row.StatusDesired)
		assertQueueClear(t, row)
	})
	t.Run("a timed-out undeploy can be retried", func(t *testing.T) {
		p := seedPlacement(t, gwmodels.KindLLMProxy)
		startDeploy(t, p)
		_, err := beginUndeploy(t, p)
		require.NoError(t, err)
		backdate(t, p, 10*time.Minute)
		_, err = NewDeploymentRepo(db.GetDB()).FailStaleTransitional(context.Background(), time.Now().Add(-5*time.Minute))
		require.NoError(t, err)

		sendEvent, err := beginUndeploy(t, p)
		require.NoError(t, err)
		assert.True(t, sendEvent)
		assert.Equal(t, gwmodels.DeploymentStatusUndeploying, statusRow(t, p).Status)
	})
	t.Run("a failed undeploy with a redeploy owed is retried and loses its queue", func(t *testing.T) {
		p := seedPlacement(t, gwmodels.KindLLMProxy)
		failUndeploy(t, p)
		_, err := NewDeploymentRepo(db.GetDB()).QueueRender(context.Background(), nil, p.OUID, p.ArtifactUUID, nil,
			"redeploy", QueueScopeAny)
		require.NoError(t, err)

		sendEvent, err := beginUndeploy(t, p)
		require.NoError(t, err)
		assert.True(t, sendEvent)
		row := statusRow(t, p)
		assert.Equal(t, gwmodels.DeploymentStatusUndeploying, row.Status)
		assertQueueClear(t, row)
	})
	t.Run("an undeploy already under way is not active", func(t *testing.T) {
		p := seedPlacement(t, gwmodels.KindLLMProxy)
		startDeploy(t, p)
		_, err := beginUndeploy(t, p)
		require.NoError(t, err)

		_, err = beginUndeploy(t, p)
		assert.ErrorIs(t, err, gwerr.ErrDeploymentNotActive)
	})
	t.Run("an undeployed row with a deploy owed only loses its queue", func(t *testing.T) {
		p := seedPlacement(t, gwmodels.KindLLMProxy)
		startDeploy(t, p)
		_, err := beginUndeploy(t, p)
		require.NoError(t, err)
		_, err = NewDeploymentRepo(db.GetDB()).QueueRender(context.Background(), nil, p.OUID, p.ArtifactUUID, nil,
			"redeploy", QueueScopeAny)
		require.NoError(t, err)

		sendEvent, err := beginUndeploy(t, p)
		require.NoError(t, err)
		assert.False(t, sendEvent)
		row := statusRow(t, p)
		assert.Equal(t, gwmodels.DeploymentStatusUndeploying, row.Status)
		assert.Equal(t, gwmodels.DeploymentStatusUndeployed, row.StatusDesired)
		assertQueueClear(t, row)

		_, err = beginUndeploy(t, p)
		assert.ErrorIs(t, err, gwerr.ErrDeploymentNotActive, "with no queue left there is nothing to undeploy")
	})
	t.Run("no row is not active", func(t *testing.T) {
		_, err := beginUndeploy(t, seedPlacement(t, gwmodels.KindLLMProxy))
		assert.ErrorIs(t, err, gwerr.ErrDeploymentNotActive)
	})
}

func TestApplyAckDeploy(t *testing.T) {
	t.Run("success goes DEPLOYED and runs afterLive once", func(t *testing.T) {
		p := seedPlacement(t, gwmodels.KindLLMProvider)
		deployment := startDeploy(t, p)
		queueRender(t, p)
		var calls []uuid.UUID
		afterLive := func(_ context.Context, tx *gorm.DB, got gwmodels.Placement, deploymentID uuid.UUID) error {
			assert.NotNil(t, tx)
			assert.Equal(t, p, got)
			calls = append(calls, deploymentID)
			return nil
		}

		assert.True(t, applyAck(t, p, deployAck(deployment.DeploymentID, gwmodels.DeploymentAckStatusSuccess, ""), afterLive))
		assert.False(t, applyAck(t, p, deployAck(deployment.DeploymentID, gwmodels.DeploymentAckStatusSuccess, ""), afterLive),
			"the same ack twice changes nothing")

		row := statusRow(t, p)
		assert.Equal(t, gwmodels.DeploymentStatusDeployed, row.Status)
		assert.Empty(t, row.StatusReason)
		assert.Equal(t, []uuid.UUID{deployment.DeploymentID}, calls)
		assert.NotNil(t, row.NextAttemptAt, "acks never touch the queue")
		assert.Equal(t, 3, row.AttemptCount)
	})
	t.Run("failure goes FAILED with the gateway's error code", func(t *testing.T) {
		p := seedPlacement(t, gwmodels.KindLLMProvider)
		deployment := startDeploy(t, p)

		assert.True(t, applyAck(t, p, deployAck(deployment.DeploymentID, gwmodels.DeploymentAckStatusFailed,
			"GATEWAY_PROCESSING_ERROR"), nil))
		assert.False(t, applyAck(t, p, deployAck(deployment.DeploymentID, gwmodels.DeploymentAckStatusFailed,
			"GATEWAY_PROCESSING_ERROR"), nil))

		row := statusRow(t, p)
		assert.Equal(t, gwmodels.DeploymentStatusFailed, row.Status)
		assert.Equal(t, gwmodels.DeploymentStatusDeployed, row.StatusDesired)
		assert.Equal(t, "GATEWAY_PROCESSING_ERROR", row.StatusReason)
	})
	t.Run("an ack for a superseded deployment changes nothing", func(t *testing.T) {
		p := seedPlacement(t, gwmodels.KindLLMProvider)
		old := startDeploy(t, p)
		current := startDeploy(t, p)

		assert.False(t, applyAck(t, p, deployAck(old.DeploymentID, gwmodels.DeploymentAckStatusSuccess, ""), nil))
		row := statusRow(t, p)
		assert.Equal(t, gwmodels.DeploymentStatusDeploying, row.Status)
		assert.Equal(t, current.DeploymentID, *row.DeploymentID)
	})
	t.Run("a deploy ack while undeploying changes nothing", func(t *testing.T) {
		p := seedPlacement(t, gwmodels.KindLLMProvider)
		deployment := startDeploy(t, p)
		_, err := beginUndeploy(t, p)
		require.NoError(t, err)

		assert.False(t, applyAck(t, p, deployAck(deployment.DeploymentID, gwmodels.DeploymentAckStatusSuccess, ""), nil))
		assert.Equal(t, gwmodels.DeploymentStatusUndeploying, statusRow(t, p).Status)
	})
	t.Run("a late ack lands on a row the sweeper timed out", func(t *testing.T) {
		p := seedPlacement(t, gwmodels.KindLLMProvider)
		deployment := startDeploy(t, p)
		backdate(t, p, 10*time.Minute)
		_, err := NewDeploymentRepo(db.GetDB()).FailStaleTransitional(context.Background(), time.Now().Add(-5*time.Minute))
		require.NoError(t, err)
		require.Equal(t, "DEPLOYMENT_TIMEOUT", statusRow(t, p).StatusReason)
		var calls int
		afterLive := func(context.Context, *gorm.DB, gwmodels.Placement, uuid.UUID) error { calls++; return nil }

		assert.True(t, applyAck(t, p, deployAck(deployment.DeploymentID, gwmodels.DeploymentAckStatusSuccess, ""), afterLive))
		row := statusRow(t, p)
		assert.Equal(t, gwmodels.DeploymentStatusDeployed, row.Status)
		assert.Empty(t, row.StatusReason)
		assert.Equal(t, 1, calls)
	})
	t.Run("another gateway's ack changes nothing", func(t *testing.T) {
		p := seedPlacement(t, gwmodels.KindLLMProvider)
		deployment := startDeploy(t, p)
		other := p
		other.GatewayUUID = uuid.New()

		assert.False(t, applyAck(t, other, deployAck(deployment.DeploymentID, gwmodels.DeploymentAckStatusSuccess, ""), nil))
		assert.Equal(t, gwmodels.DeploymentStatusDeploying, statusRow(t, p).Status)
	})
	t.Run("an afterLive error is rolled back and the ack still commits", func(t *testing.T) {
		p := seedPlacement(t, gwmodels.KindLLMProvider)
		deployment := startDeploy(t, p)
		afterLive := func(_ context.Context, tx *gorm.DB, _ gwmodels.Placement, _ uuid.UUID) error {
			require.NoError(t, tx.Exec(`UPDATE mod_ai_gateway_artifacts SET name = 'written-by-hook' WHERE id = ?`, p.ArtifactUUID).Error)
			return errors.New("hook failed")
		}

		assert.True(t, applyAck(t, p, deployAck(deployment.DeploymentID, gwmodels.DeploymentAckStatusSuccess, ""), afterLive))
		assert.Equal(t, gwmodels.DeploymentStatusDeployed, statusRow(t, p).Status)
		var name string
		require.NoError(t, db.GetDB().Raw(`SELECT name FROM mod_ai_gateway_artifacts WHERE id = ?`, p.ArtifactUUID).Scan(&name).Error)
		assert.Equal(t, p.Handle, name, "the hook's writes are rolled back")
	})
}

func TestApplyAckUndeploy(t *testing.T) {
	t.Run("success goes UNDEPLOYED on artifact and gateway", func(t *testing.T) {
		p := seedPlacement(t, gwmodels.KindLLMProvider)
		deployment := startDeploy(t, p)
		_, err := beginUndeploy(t, p)
		require.NoError(t, err)
		var calls int
		afterLive := func(context.Context, *gorm.DB, gwmodels.Placement, uuid.UUID) error { calls++; return nil }

		assert.True(t, applyAck(t, p, undeployAck(p.ArtifactUUID.String(), gwmodels.DeploymentAckStatusSuccess), afterLive))
		assert.False(t, applyAck(t, p, undeployAck(p.ArtifactUUID.String(), gwmodels.DeploymentAckStatusSuccess), afterLive))

		row := statusRow(t, p)
		assert.Equal(t, gwmodels.DeploymentStatusUndeployed, row.Status)
		assert.Equal(t, deployment.DeploymentID, *row.DeploymentID)
		assert.Zero(t, calls)
	})
	t.Run("an LLM proxy is acked by its handle", func(t *testing.T) {
		p := seedPlacement(t, gwmodels.KindLLMProxy)
		startDeploy(t, p)
		_, err := beginUndeploy(t, p)
		require.NoError(t, err)

		assert.True(t, applyAck(t, p, undeployAck(p.Handle, gwmodels.DeploymentAckStatusSuccess), nil))
		assert.Equal(t, gwmodels.DeploymentStatusUndeployed, statusRow(t, p).Status)
	})
	t.Run("failure goes FAILED", func(t *testing.T) {
		p := seedPlacement(t, gwmodels.KindMCPProxy)
		startDeploy(t, p)
		_, err := beginUndeploy(t, p)
		require.NoError(t, err)
		ack := undeployAck(p.ArtifactUUID.String(), gwmodels.DeploymentAckStatusFailed)
		ack.ErrorCode = "GATEWAY_PROCESSING_ERROR"

		assert.True(t, applyAck(t, p, ack, nil))
		row := statusRow(t, p)
		assert.Equal(t, gwmodels.DeploymentStatusFailed, row.Status)
		assert.Equal(t, gwmodels.DeploymentStatusUndeployed, row.StatusDesired)
		assert.Equal(t, "GATEWAY_PROCESSING_ERROR", row.StatusReason)
	})
	t.Run("a row never sent to the gateway is not acked", func(t *testing.T) {
		p := seedPlacement(t, gwmodels.KindLLMProvider)
		insertPendingRow(t, p)
		_, err := beginUndeploy(t, p)
		require.NoError(t, err)

		assert.False(t, applyAck(t, p, undeployAck(p.ArtifactUUID.String(), gwmodels.DeploymentAckStatusFailed), nil))
		assert.Equal(t, gwmodels.DeploymentStatusUndeployed, statusRow(t, p).Status)
	})
	t.Run("ignored while the row is to be deployed", func(t *testing.T) {
		p := seedPlacement(t, gwmodels.KindLLMProvider)
		startDeploy(t, p)

		assert.False(t, applyAck(t, p, undeployAck(p.ArtifactUUID.String(), gwmodels.DeploymentAckStatusSuccess), nil))
		assert.Equal(t, gwmodels.DeploymentStatusDeploying, statusRow(t, p).Status)
	})
}

func TestFailStaleTransitional(t *testing.T) {
	repo := NewDeploymentRepo(db.GetDB()).(*DeploymentRepo)
	stale, fresh, staleUndeploy, deployed := seedPlacement(t, gwmodels.KindLLMProvider),
		seedPlacement(t, gwmodels.KindLLMProvider), seedPlacement(t, gwmodels.KindLLMProvider),
		seedPlacement(t, gwmodels.KindLLMProvider)
	startDeploy(t, stale)
	queueRender(t, stale)
	backdate(t, stale, 10*time.Minute)
	startDeploy(t, fresh)
	startDeploy(t, staleUndeploy)
	_, err := beginUndeploy(t, staleUndeploy)
	require.NoError(t, err)
	backdate(t, staleUndeploy, 10*time.Minute)
	acked := startDeploy(t, deployed)
	applyAck(t, deployed, deployAck(acked.DeploymentID, gwmodels.DeploymentAckStatusSuccess, ""), nil)
	backdate(t, deployed, 10*time.Minute)

	_, err = repo.FailStaleTransitional(context.Background(), time.Now().Add(-5*time.Minute))
	require.NoError(t, err)

	for _, p := range []gwmodels.Placement{stale, staleUndeploy} {
		row := statusRow(t, p)
		assert.Equal(t, gwmodels.DeploymentStatusFailed, row.Status)
		assert.Equal(t, "DEPLOYMENT_TIMEOUT", row.StatusReason)
	}
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, statusRow(t, staleUndeploy).StatusDesired)
	assert.NotNil(t, statusRow(t, stale).NextAttemptAt, "the sweeper never touches the queue")
	assert.Equal(t, gwmodels.DeploymentStatusDeploying, statusRow(t, fresh).Status)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, statusRow(t, deployed).Status)
}

// The sweeper's UPDATE re-checks its guard after waiting on the row lock, so an ack that commits first wins.
func TestFailStaleTransitionalDoesNotOverwriteAConcurrentAck(t *testing.T) {
	repo := NewDeploymentRepo(db.GetDB()).(*DeploymentRepo)
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	deployment := startDeploy(t, p)
	backdate(t, p, 10*time.Minute)

	tx := db.GetDB().Begin()
	require.NoError(t, tx.Exec(`UPDATE mod_ai_gateway_artifact_gateway_status SET status = 'DEPLOYED' WHERE deployment_id = ?`,
		deployment.DeploymentID).Error)
	swept := make(chan int64)
	go func() {
		n, err := repo.FailStaleTransitional(context.Background(), time.Now().Add(-5*time.Minute))
		assert.NoError(t, err)
		swept <- n
	}()
	time.Sleep(100 * time.Millisecond)
	require.NoError(t, tx.Commit().Error)

	<-swept
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, statusRow(t, p).Status)
}

func TestFailStaleTransitionalWithTwoSweepers(t *testing.T) {
	repo := NewDeploymentRepo(db.GetDB()).(*DeploymentRepo)
	var placements []gwmodels.Placement
	for range 5 {
		p := seedPlacement(t, gwmodels.KindLLMProvider)
		startDeploy(t, p)
		backdate(t, p, 10*time.Minute)
		placements = append(placements, p)
	}

	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := repo.FailStaleTransitional(context.Background(), time.Now().Add(-5*time.Minute))
			assert.NoError(t, err)
		}()
	}
	wg.Wait()

	for _, p := range placements {
		assert.Equal(t, gwmodels.DeploymentStatusFailed, statusRow(t, p).Status)
	}
}

// The gateway pulls before it acks, so a deploy is served while it is DEPLOYING; an undeploy is never served.
func TestGetPullable(t *testing.T) {
	repo := NewDeploymentRepo(db.GetDB()).(*DeploymentRepo)
	pull := func(p gwmodels.Placement) *gwmodels.Deployment {
		deployment, err := repo.GetPullable(context.Background(), p.OUID, p.ArtifactUUID, p.GatewayUUID.String())
		require.NoError(t, err)
		return deployment
	}

	deploying := seedPlacement(t, gwmodels.KindLLMProvider)
	deployment := startDeploy(t, deploying)
	got := pull(deploying)
	require.NotNil(t, got)
	assert.Equal(t, deployment.DeploymentID, got.DeploymentID)
	assert.Equal(t, deployment.Content, got.Content)

	failed := seedPlacement(t, gwmodels.KindLLMProvider)
	failedDeployment := startDeploy(t, failed)
	applyAck(t, failed, deployAck(failedDeployment.DeploymentID, gwmodels.DeploymentAckStatusFailed, "E"), nil)
	assert.NotNil(t, pull(failed), "a failed deploy is still the one the gateway should hold")

	undeploying := seedPlacement(t, gwmodels.KindLLMProvider)
	startDeploy(t, undeploying)
	_, err := beginUndeploy(t, undeploying)
	require.NoError(t, err)
	assert.Nil(t, pull(undeploying))

	pending := seedPlacement(t, gwmodels.KindLLMProvider)
	insertPendingRow(t, pending)
	assert.Nil(t, pull(pending))

	other := deploying
	other.OUID = uuid.NewString()
	assert.Nil(t, pull(other))
}

func TestPlacedGateways(t *testing.T) {
	repo := NewDeploymentRepo(db.GetDB()).(*DeploymentRepo)
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	deployment := startDeploy(t, p)

	placed, err := repo.PlacedGateways(context.Background(), p.OUID, p.ArtifactUUID)
	require.NoError(t, err)
	assert.Equal(t, []string{p.GatewayUUID.String()}, placed)

	applyAck(t, p, deployAck(deployment.DeploymentID, gwmodels.DeploymentAckStatusSuccess, ""), nil)
	placed, err = repo.PlacedGateways(context.Background(), p.OUID, p.ArtifactUUID)
	require.NoError(t, err)
	assert.Equal(t, []string{p.GatewayUUID.String()}, placed)

	_, err = beginUndeploy(t, p)
	require.NoError(t, err)
	placed, err = repo.PlacedGateways(context.Background(), p.OUID, p.ArtifactUUID)
	require.NoError(t, err)
	assert.Empty(t, placed)
}

func TestGetStatusRecordWithNoRow(t *testing.T) {
	row, err := NewDeploymentRepo(db.GetDB()).GetStatusRecord(context.Background(), seedPlacement(t, gwmodels.KindLLMProvider))
	require.NoError(t, err)
	assert.Nil(t, row)
}

// Delete refuses the deployment a placed or held row points at, under the row's lock, and detaches an UNDEPLOYED
// row instead of cascading it away.
func TestDeleteKeepsTheStatusRow(t *testing.T) {
	repo := NewDeploymentRepo(db.GetDB()).(*DeploymentRepo)
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	deployment := startDeploy(t, p)
	id, artifact := deployment.DeploymentID.String(), p.ArtifactUUID.String()

	assert.ErrorIs(t, repo.Delete(id, artifact, p.OUID), gwerr.ErrDeploymentIsDeployed)
	assert.Equal(t, deployment.DeploymentID, *statusRow(t, p).DeploymentID)

	_, err := beginUndeploy(t, p)
	require.NoError(t, err)
	applyAck(t, p, undeployAck(artifact, gwmodels.DeploymentAckStatusSuccess), nil)
	require.NoError(t, repo.Delete(id, artifact, p.OUID))

	row := statusRow(t, p)
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, row.Status)
	assert.Nil(t, row.DeploymentID)
}

// LockStatusRows holds the artifacts' rows until its transaction ends: a second locker waits for it.
func TestLockStatusRows(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	startDeploy(t, p)
	gdb := db.GetDB()
	repo := NewDeploymentRepo(gdb)

	locked := gdb.Begin()
	t.Cleanup(func() { locked.Rollback() })
	require.NoError(t, repo.LockStatusRows(context.Background(), locked, p.OUID, []uuid.UUID{p.ArtifactUUID, uuid.New()}))

	var order []string
	var mu sync.Mutex
	note := func(s string) { mu.Lock(); order = append(order, s); mu.Unlock() }
	done := make(chan error, 1)
	go func() {
		done <- gdb.Transaction(func(tx *gorm.DB) error {
			if err := repo.LockStatusRows(context.Background(), tx, p.OUID, []uuid.UUID{p.ArtifactUUID}); err != nil {
				return err
			}
			note("second")
			return nil
		})
	}()
	time.Sleep(200 * time.Millisecond)
	note("first released")
	require.NoError(t, repo.LockStatusRows(context.Background(), locked, p.OUID, nil))
	require.NoError(t, locked.Commit().Error)
	require.NoError(t, <-done)
	assert.Equal(t, []string{"first released", "second"}, order, "the row is held until the transaction ends")
}

// StatusRecordsFor reads several artifacts' rows in one query, and only the org's.
func TestStatusRecordsForReadsSeveralArtifacts(t *testing.T) {
	first, other := seedPlacement(t, gwmodels.KindLLMProvider), seedPlacement(t, gwmodels.KindLLMProvider)
	secondUUID := uuid.New()
	require.NoError(t, NewArtifactRepo(db.GetDB(), gwtest.NewSecrets()).Create(db.GetDB(), &gwmodels.Artifact{
		UUID: secondUUID, Handle: "handle-" + secondUUID.String()[:8], Name: "second", Version: "v1.0",
		Kind: gwmodels.KindLLMProvider, OUID: first.OUID,
	}))
	second := first
	second.ArtifactUUID = secondUUID
	insertPendingRow(t, first)
	insertPendingRow(t, second)
	insertPendingRow(t, other)
	repo := NewDeploymentRepo(db.GetDB()).(*DeploymentRepo)

	rows, err := repo.StatusRecordsFor(context.Background(), first.OUID,
		[]uuid.UUID{first.ArtifactUUID, second.ArtifactUUID, other.ArtifactUUID})
	require.NoError(t, err)
	got := []uuid.UUID{}
	for _, row := range rows {
		got = append(got, row.ArtifactUUID)
	}
	assert.ElementsMatch(t, []uuid.UUID{first.ArtifactUUID, second.ArtifactUUID}, got, "another org's rows are left out")

	rows, err = repo.StatusRecordsFor(context.Background(), first.OUID, nil)
	require.NoError(t, err)
	assert.Empty(t, rows)
}

func TestApplyAckFailureDetail(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindModel)
	deployment := startDeploy(t, p)
	ack := deployAck(deployment.DeploymentID, gwmodels.DeploymentAckStatusFailed, "MODEL_VALIDATION_FAILED")
	ack.ErrorMessage = "spec.endpoints[1]: model endpoint 'partners' has no transformer for provider 'anthropic-prod'"
	assert.True(t, applyAck(t, p, ack, nil))
	row := statusRow(t, p)
	assert.Equal(t, gwmodels.DeploymentStatusFailed, row.Status)
	assert.Equal(t, "MODEL_VALIDATION_FAILED: "+ack.ErrorMessage, row.StatusReason,
		"the reason starts with the code, then the gateway's detail")
}

func TestApplyModelServing(t *testing.T) {
	repo := NewDeploymentRepo(db.GetDB()).(*DeploymentRepo)
	ctx := context.Background()
	serving := func(p gwmodels.Placement, notServed ...gwmodels.ModelNotServed) bool {
		t.Helper()
		changed, err := repo.ApplyModelServing(ctx, p.GatewayUUID.String(), gwmodels.ModelServing{
			ArtifactID: p.ArtifactUUID.String(), NotServed: notServed,
		})
		require.NoError(t, err)
		return changed
	}
	left := gwmodels.ModelNotServed{Endpoint: "partners", Reason: "accessControl refuses POST /v1/messages"}

	t.Run("a deployed Model shows the endpoints it is left off, and clears when served again", func(t *testing.T) {
		p := seedPlacement(t, gwmodels.KindModel)
		deployment := startDeploy(t, p)
		require.True(t, applyAck(t, p, deployAck(deployment.DeploymentID, gwmodels.DeploymentAckStatusSuccess, ""), nil))

		assert.True(t, serving(p, left))
		assert.False(t, serving(p, left), "the same report twice changes nothing")
		row := statusRow(t, p)
		assert.Equal(t, gwmodels.DeploymentStatusDeployed, row.Status, "a Model left off one endpoint stays DEPLOYED")
		assert.Equal(t, "NOT_SERVED_ON_ENDPOINTS: partners: accessControl refuses POST /v1/messages", row.StatusReason)

		assert.True(t, serving(p))
		assert.Empty(t, statusRow(t, p).StatusReason)
	})
	t.Run("a deploy in flight or failed keeps its own status and reason", func(t *testing.T) {
		p := seedPlacement(t, gwmodels.KindModel)
		deployment := startDeploy(t, p)
		assert.False(t, serving(p, left), "an unacked deploy is not reported on")
		require.True(t, applyAck(t, p, deployAck(deployment.DeploymentID, gwmodels.DeploymentAckStatusFailed, "MODEL_VALIDATION_FAILED"), nil))
		assert.False(t, serving(p, left))
		assert.Equal(t, "MODEL_VALIDATION_FAILED", statusRow(t, p).StatusReason)
	})
	t.Run("only Models", func(t *testing.T) {
		p := seedPlacement(t, gwmodels.KindLLMProvider)
		deployment := startDeploy(t, p)
		require.True(t, applyAck(t, p, deployAck(deployment.DeploymentID, gwmodels.DeploymentAckStatusSuccess, ""), nil))
		assert.False(t, serving(p, left), "a report naming another kind's artifact changes nothing")
	})
}
