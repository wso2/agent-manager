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

package gwsvc

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
)

// markMCPImported marks the fixture's proxy and its binding as a gateway's import, as the importer does.
func (f *mcpFixture) markMCPImported(t *testing.T) {
	t.Helper()
	require.NoError(t, gwrepo.NewArtifactRepo(db.GetDB(), nil).MarkImported(db.GetDB(), f.sync.ouID, f.proxy.UUID, f.artifact))
}

// An import whose gateway was deleted has no status row. The environment's other gateway must not get it.
func TestUnplacedRecordsSkipsImportedMCPBinding(t *testing.T) {
	f := newMCPFixture(t)
	gateway := f.mapGateway(t, f.env)
	unplaced := func() []uuid.UUID {
		t.Helper()
		records, err := f.svc.kind.UnplacedRecords(context.Background(), f.sync.ouID, &f.env, "", 10)
		require.NoError(t, err)
		ids := make([]uuid.UUID, 0, len(records))
		for _, r := range records {
			ids = append(ids, r.ArtifactUUID)
		}
		return ids
	}
	require.Equal(t, []uuid.UUID{f.artifact}, unplaced(), "AMP's own binding with no row is placed")

	f.markMCPImported(t)

	assert.Empty(t, unplaced())
	require.NoError(t, f.worker.PlaceEnv(context.Background(), f.sync.ouID, f.env))
	assert.Nil(t, f.mcpRow(t, gateway), "the placement pass leaves the import off the environment's gateway")
}

// A gateway's own import doesn't keep the gateway mapped to its environment.
func TestPlacedOnSkipsImportedMCPBinding(t *testing.T) {
	f := newMCPFixture(t)
	gateway := f.mapGateway(t, f.env)
	ref := gwmodels.ArtifactRef{
		OUID: f.sync.ouID, ArtifactUUID: f.artifact, Kind: gwmodels.KindMCPMapping,
		Handle: mcpProxyEnvArtifactHandle(f.proxy.Handle, "primary", f.env.String()),
	}
	_, deployment := f.sync.deploy(t, ref, gateway)
	_, err := f.sync.repo.ApplyAck(context.Background(), gateway.String(), gwmodels.DeploymentAck{
		DeploymentID: deployment.DeploymentID.String(), Action: gwmodels.DeploymentAckActionDeploy,
		Status: gwmodels.DeploymentAckStatusSuccess,
	}, nil)
	require.NoError(t, err)
	require.Equal(t, gwmodels.DeploymentStatusDeployed, f.mcpRow(t, gateway).Status)
	placedOn := func() bool {
		t.Helper()
		placed, err := f.svc.kind.PlacedOn(context.Background(), db.GetDB(), f.env, gateway)
		require.NoError(t, err)
		return placed
	}
	require.True(t, placedOn(), "AMP's own DEPLOYED binding is placed")

	f.markMCPImported(t)

	assert.False(t, placedOn())
}
