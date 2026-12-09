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
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// importFixture is a gateway holding an AMP provider and an imported one, each DEPLOYED.
type importFixture struct {
	amp, imported                     gwmodels.Placement
	ampDeployment, importedDeployment *gwmodels.Deployment
}

func newImportFixture(t *testing.T) importFixture {
	t.Helper()
	amp := seedPlacement(t, gwmodels.KindLLMProvider)
	imported := seedArtifactOn(t, amp, amp.OUID, gwmodels.KindLLMProvider)
	f := importFixture{amp: amp, imported: imported}
	f.ampDeployment = deployLive(t, amp)
	f.importedDeployment = deployLive(t, imported)
	markImported(t, imported)
	return f
}

// deployLive deploys p and acks it, leaving its row DEPLOYED with no render owed.
func deployLive(t *testing.T, p gwmodels.Placement) *gwmodels.Deployment {
	t.Helper()
	deployment := startDeploy(t, p)
	require.True(t, applyAck(t, p, deployAck(deployment.DeploymentID, gwmodels.DeploymentAckStatusSuccess, ""), nil))
	return deployment
}

func markImported(t *testing.T, p gwmodels.Placement) {
	t.Helper()
	require.NoError(t, NewArtifactRepo(db.GetDB(), nil).MarkImported(db.GetDB(), p.OUID, p.ArtifactUUID))
}

func TestQueueRenderSkipsImports(t *testing.T) {
	f := newImportFixture(t)

	assert.Equal(t, int64(0), queue(t, f.imported, nil, QueueScopePlaced))
	assert.Equal(t, int64(0), queue(t, f.imported, []uuid.UUID{f.imported.GatewayUUID}, QueueScopeAny))
	assert.Nil(t, statusRow(t, f.imported).NextAttemptAt, "no render is owed on an import")

	assert.Equal(t, int64(1), queue(t, f.amp, nil, QueueScopePlaced))
	assert.NotNil(t, statusRow(t, f.amp).NextAttemptAt)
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
			if p.OUID == f.amp.OUID {
				listed = append(listed, p)
			}
		}
		afterKey = DriftKey(page[len(page)-1])
	}

	assert.Equal(t, []gwmodels.Placement{f.amp}, listed)
}

func TestGetPullableSkipsImports(t *testing.T) {
	f := newImportFixture(t)
	repo := NewDeploymentRepo(db.GetDB())

	got, err := repo.GetPullable(context.Background(), f.imported.OUID, f.imported.ArtifactUUID, f.imported.GatewayUUID.String())
	require.NoError(t, err)
	assert.Nil(t, got)

	got, err = repo.GetPullable(context.Background(), f.amp.OUID, f.amp.ArtifactUUID, f.amp.GatewayUUID.String())
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, f.ampDeployment.DeploymentID, got.DeploymentID)
}

func TestListExistingSkipsImports(t *testing.T) {
	f := newImportFixture(t)
	ampProxy := seedArtifactOn(t, f.amp, f.amp.OUID, gwmodels.KindLLMProxy)
	importedProxy := seedArtifactOn(t, f.amp, f.amp.OUID, gwmodels.KindLLMProxy)
	markImported(t, importedProxy)

	got, err := NewArtifactRepo(db.GetDB(), nil).ListExisting(context.Background(), f.amp.OUID,
		[]uuid.UUID{f.amp.ArtifactUUID, f.imported.ArtifactUUID},
		[]string{ampProxy.Handle, importedProxy.Handle})
	require.NoError(t, err)

	assert.ElementsMatch(t, []gwmodels.ArtifactRef{f.amp.ArtifactRef, ampProxy.ArtifactRef}, got,
		"an import is the gateway's own, by id or by LLM proxy handle")
}

func TestHasGatewayDeploymentsIgnoresImports(t *testing.T) {
	p := seedPlacement(t, gwmodels.KindLLMProvider)
	deployLive(t, p)
	hasDeployments := func() bool {
		t.Helper()
		has, err := NewGatewayRepo(db.GetDB()).HasGatewayDeployments(p.GatewayUUID.String(), p.OUID)
		require.NoError(t, err)
		return has
	}
	require.True(t, hasDeployments(), "the same row holds the gateway while AMP owns it")

	markImported(t, p)

	assert.False(t, hasDeployments(), "a gateway holding only an import can be deleted")
}

func TestSyncListsMarkImports(t *testing.T) {
	f := newImportFixture(t)
	repo := NewDeploymentRepo(db.GetDB())

	synced := listForGatewaySync(t, f.amp)
	require.Len(t, synced, 2, "the context-clash check still sees the import")
	assert.False(t, synced[f.amp.ArtifactUUID].Imported)
	assert.True(t, synced[f.imported.ArtifactUUID].Imported)
	assert.Equal(t, f.importedDeployment.DeploymentID.String(), synced[f.imported.ArtifactUUID].DeploymentID)

	contents, err := repo.ListContentForGateway(context.Background(), f.amp.OUID, f.amp.GatewayUUID.String(),
		[]uuid.UUID{f.ampDeployment.DeploymentID, f.importedDeployment.DeploymentID})
	require.NoError(t, err)
	require.Len(t, contents, 2)
	imported := map[uuid.UUID]bool{}
	for _, c := range contents {
		imported[c.ArtifactUUID] = c.Imported
	}
	assert.Equal(t, map[uuid.UUID]bool{f.amp.ArtifactUUID: false, f.imported.ArtifactUUID: true}, imported)
}

// A deployment recorded as a gateway's push is never served, even on an artifact not marked imported, though the
// context-clash check still sees it.
func TestPushedDeploymentIsNotServedWhateverTheOrigin(t *testing.T) {
	f := newImportFixture(t)
	pushed := seedArtifactOn(t, f.amp, f.amp.OUID, gwmodels.KindLLMProvider)
	pushedDeployment, recorded := recordImported(t, pushed, dbx.Now(), gwmodels.DeploymentStatusDeployed, "r1")
	require.True(t, recorded)
	repo := NewDeploymentRepo(db.GetDB())
	ctx := context.Background()

	got, err := repo.GetPullable(ctx, pushed.OUID, pushed.ArtifactUUID, pushed.GatewayUUID.String())
	require.NoError(t, err)
	assert.Nil(t, got)

	synced := listForGatewaySync(t, f.amp)
	require.Contains(t, synced, pushed.ArtifactUUID)
	assert.True(t, synced[pushed.ArtifactUUID].Imported)
	assert.False(t, synced[f.amp.ArtifactUUID].Imported)

	contents, err := repo.ListContentForGateway(ctx, f.amp.OUID, f.amp.GatewayUUID.String(),
		[]uuid.UUID{f.ampDeployment.DeploymentID, pushedDeployment.DeploymentID})
	require.NoError(t, err)
	served := map[uuid.UUID]bool{}
	for _, c := range contents {
		served[c.ArtifactUUID] = !c.Imported
	}
	assert.Equal(t, map[uuid.UUID]bool{f.amp.ArtifactUUID: true, pushed.ArtifactUUID: false}, served)
}

func TestIsImported(t *testing.T) {
	f := newImportFixture(t)
	repo := renderQueue()
	ctx := context.Background()

	imported, err := repo.IsImported(ctx, nil, f.imported.OUID, f.imported.ArtifactUUID)
	require.NoError(t, err)
	assert.True(t, imported)

	imported, err = repo.IsImported(ctx, nil, f.amp.OUID, f.amp.ArtifactUUID)
	require.NoError(t, err)
	assert.False(t, imported, "an AMP artifact is not imported")

	imported, err = repo.IsImported(ctx, nil, f.imported.OUID, uuid.New())
	require.NoError(t, err)
	assert.False(t, imported, "an artifact that is gone is not imported")

	imported, err = repo.IsImported(ctx, nil, uuid.NewString(), f.imported.ArtifactUUID)
	require.NoError(t, err)
	assert.False(t, imported, "the check is scoped to the org")
}
