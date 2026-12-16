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

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

// importFixture is a gateway holding a control-plane provider and an imported one, each DEPLOYED.
type importFixture struct {
	cp, imported                     gwmodels.Placement
	cpDeployment, importedDeployment *gwmodels.Deployment
}

func newImportFixture(t *testing.T) importFixture {
	t.Helper()
	cp := seedPlacement(t, gwmodels.KindLLMProvider)
	imported := seedArtifactOn(t, cp, cp.OUID, gwmodels.KindLLMProvider)
	f := importFixture{cp: cp, imported: imported}
	f.cpDeployment = deployLive(t, cp)
	var recorded bool
	f.importedDeployment, recorded = recordImported(t, imported, at(1), gwmodels.DeploymentStatusDeployed)
	require.True(t, recorded)
	return f
}

// deployLive deploys p and acks it, leaving its row DEPLOYED with no render owed.
func deployLive(t *testing.T, p gwmodels.Placement) *gwmodels.Deployment {
	t.Helper()
	deployment := startDeploy(t, p)
	require.True(t, applyAck(t, p, deployAck(deployment.DeploymentID, gwmodels.DeploymentAckStatusSuccess, ""), nil))
	return deployment
}

func TestImportDeploymentSQL(t *testing.T) {
	assert.Equal(t, "EXISTS (SELECT 1 FROM mod_ai_gateway_artifact_deployments d WHERE d.id = s.deployment_id AND "+
		"d.name = 'gateway-import')", ImportDeploymentSQL("s"))
}

func TestQueueRenderSkipsImports(t *testing.T) {
	f := newImportFixture(t)

	assert.Equal(t, int64(0), queue(t, f.imported, nil, QueueScopePlaced))
	assert.Equal(t, int64(0), queue(t, f.imported, []uuid.UUID{f.imported.GatewayUUID}, QueueScopeAny))
	assert.Nil(t, statusRow(t, f.imported).NextAttemptAt, "no render is owed on an import")

	assert.Equal(t, int64(1), queue(t, f.cp, nil, QueueScopePlaced))
	assert.NotNil(t, statusRow(t, f.cp).NextAttemptAt)
}

func TestListDeployedForDriftSkipsImports(t *testing.T) {
	f := newImportFixture(t)

	var listed []gwmodels.Placement
	afterKey := ""
	for {
		page, err := renderQueue().ListDeployedForDrift(context.Background(), gwmodels.KindLLMProvider, afterKey, 50)
		require.NoError(t, err)
		if len(page) == 0 {
			break
		}
		for _, p := range page {
			if p.OUID == f.cp.OUID {
				listed = append(listed, p)
			}
		}
		afterKey = DriftKey(page[len(page)-1])
	}

	assert.Equal(t, []gwmodels.Placement{f.cp}, listed)
}

func TestGetPullableSkipsImports(t *testing.T) {
	f := newImportFixture(t)
	repo := NewDeploymentRepo(db.GetDB())

	got, err := repo.GetPullable(context.Background(), f.imported.OUID, f.imported.ArtifactUUID, f.imported.GatewayUUID.String())
	require.NoError(t, err)
	assert.Nil(t, got)

	got, err = repo.GetPullable(context.Background(), f.cp.OUID, f.cp.ArtifactUUID, f.cp.GatewayUUID.String())
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, f.cpDeployment.DeploymentID, got.DeploymentID)
}

func TestHasGatewayDeploymentsIgnoresImports(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	hasDeployments := func() bool {
		t.Helper()
		has, err := NewGatewayRepo(db.GetDB()).HasGatewayDeployments(p.GatewayUUID.String(), p.OUID)
		require.NoError(t, err)
		return has
	}
	_, recorded := recordImported(t, p, at(1), gwmodels.DeploymentStatusDeployed)
	require.True(t, recorded)

	assert.False(t, hasDeployments(), "a gateway holding only an import can be deleted")

	cp := seedArtifactOn(t, p, p.OUID, gwmodels.KindLLMProvider)
	deployLive(t, cp)
	assert.True(t, hasDeployments(), "a control-plane placement still holds the gateway")
}

func TestSyncListsLeaveOutImports(t *testing.T) {
	f := newImportFixture(t)
	repo := NewDeploymentRepo(db.GetDB())

	synced := listForGatewaySync(t, f.cp)
	require.Len(t, synced, 1)
	assert.Contains(t, synced, f.cp.ArtifactUUID)

	contents, err := repo.ListContentForGateway(context.Background(), f.cp.OUID, f.cp.GatewayUUID.String(),
		[]uuid.UUID{f.cpDeployment.DeploymentID, f.importedDeployment.DeploymentID})
	require.NoError(t, err)
	require.Len(t, contents, 1)
	assert.Equal(t, f.cp.ArtifactUUID, contents[0].ArtifactUUID)
}
