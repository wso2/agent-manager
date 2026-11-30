//go:build integration

// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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
)

func recordImported(t *testing.T, p gwmodels.Placement, at time.Time) *gwmodels.Deployment {
	t.Helper()
	deployment := &gwmodels.Deployment{Content: []byte("kind: LlmProvider\n")}
	require.NoError(t, db.GetDB().Transaction(func(tx *gorm.DB) error {
		return NewDeploymentRepo(db.GetDB()).RecordImported(context.Background(), tx, p, deployment, at)
	}))
	return deployment
}

// markImported records p's artifact as imported from its gateway.
func markImported(t *testing.T, p gwmodels.Placement) {
	t.Helper()
	artifact := p.ArtifactUUID
	require.NoError(t, db.GetDB().Create(&gwmodels.GatewayImport{
		ID: uuid.New(), OrgID: p.OUID, TargetKind: gwmodels.ImportTargetArtifact, TargetID: uuid.New(),
		DeployedArtifactID: &artifact, GatewayID: p.GatewayUUID, ConfigHash: "h",
	}).Error)
	t.Cleanup(func() {
		db.GetDB().Exec(`DELETE FROM mod_ai_gateway_gateway_imports WHERE deployed_artifact_id = ?`, artifact)
	})
}

func TestRecordImportedWritesDeployedRow(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	insertPendingRow(t, p)
	at := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)

	deployment := recordImported(t, p, at)

	row, err := NewDeploymentRepo(db.GetDB()).GetStatusRecord(context.Background(), p)
	require.NoError(t, err)
	require.NotNil(t, row)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, row.Status)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, row.StatusDesired)
	require.NotNil(t, row.DeploymentID)
	assert.Equal(t, deployment.DeploymentID, *row.DeploymentID)
	assert.True(t, at.Equal(row.PerformedAt))
	assertQueueClear(t, *row)

	got, err := NewDeploymentRepo(db.GetDB()).GetWithContent(deployment.DeploymentID.String(), p.ArtifactUUID.String(), p.OUID)
	require.NoError(t, err)
	assert.Equal(t, "gateway-import", got.Name)
	assert.Equal(t, []byte("kind: LlmProvider\n"), got.Content)
}

func TestRecordImportRemovedUndeploys(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	deployment := recordImported(t, p, time.Now())

	require.NoError(t, db.GetDB().Transaction(func(tx *gorm.DB) error {
		return NewDeploymentRepo(db.GetDB()).RecordImportRemoved(context.Background(), tx, p, time.Now())
	}))

	row, err := NewDeploymentRepo(db.GetDB()).GetStatusRecord(context.Background(), p)
	require.NoError(t, err)
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, row.Status)
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, row.StatusDesired)
	require.NotNil(t, row.DeploymentID)
	assert.Equal(t, deployment.DeploymentID, *row.DeploymentID)
	assertQueueClear(t, *row)
}

func TestRecordImportRemovedWithoutRowIsNoop(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	require.NoError(t, db.GetDB().Transaction(func(tx *gorm.DB) error {
		return NewDeploymentRepo(db.GetDB()).RecordImportRemoved(context.Background(), tx, p, time.Now())
	}))
	row, err := NewDeploymentRepo(db.GetDB()).GetStatusRecord(context.Background(), p)
	require.NoError(t, err)
	assert.Nil(t, row)
}

func TestListForGatewaySyncSkipsImports(t *testing.T) {
	amp := seedPlacement(t, gwmodels.KindLLMProvider)
	imported := seedArtifactOn(t, amp, amp.OUID, gwmodels.KindLLMProvider)
	startDeploy(t, amp)
	recordImported(t, imported, time.Now())
	markImported(t, imported)

	rows := listForGatewaySync(t, amp)
	assert.Contains(t, rows, amp.ArtifactUUID)
	assert.NotContains(t, rows, imported.ArtifactUUID)
}

func TestQueueRenderSkipsImports(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	recordImported(t, p, time.Now())
	markImported(t, p)

	affected, err := NewDeploymentRepo(db.GetDB()).QueueRender(
		context.Background(), nil, p.OUID, p.ArtifactUUID, nil, "input changed", QueueScopeAny)
	require.NoError(t, err)
	assert.Zero(t, affected)
	row, err := NewDeploymentRepo(db.GetDB()).GetStatusRecord(context.Background(), p)
	require.NoError(t, err)
	assert.Nil(t, row.NextAttemptAt)
}

func TestListDeployedForDriftSkipsImports(t *testing.T) {
	amp := seedPlacement(t, gwmodels.KindLLMProvider)
	imported := seedArtifactOn(t, amp, amp.OUID, gwmodels.KindLLMProvider)
	recordImported(t, amp, time.Now())
	recordImported(t, imported, time.Now())
	markImported(t, imported)

	var listed []uuid.UUID
	after := ""
	for {
		page, err := NewDeploymentRepo(db.GetDB()).ListDeployedForDrift(context.Background(), gwmodels.KindLLMProvider, after, 500)
		require.NoError(t, err)
		for _, p := range page {
			listed = append(listed, p.ArtifactUUID)
		}
		if len(page) < 500 {
			break
		}
		last := page[len(page)-1]
		after = last.ArtifactUUID.String() + "/" + last.GatewayUUID.String()
	}
	assert.Contains(t, listed, amp.ArtifactUUID)
	assert.NotContains(t, listed, imported.ArtifactUUID)
}
