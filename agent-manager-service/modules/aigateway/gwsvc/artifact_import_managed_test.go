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
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

func TestDropReleasedImport(t *testing.T) {
	ctx := context.Background()
	gdb := db.GetDB()
	ouID := dbtest.Org(t, gdb)
	gw := gwtest.Gateway(t, gdb, ouID, gwmodels.GatewayRoleEgress)
	imports, deployments := gwrepo.NewGatewayImportRepo(gdb), gwrepo.NewDeploymentRepo(gdb)
	artifacts := gwrepo.NewArtifactRepo(gdb, gwtest.NewSecrets())
	coreID := uuid.NewString()

	artifact := func(handle string) gwmodels.Placement {
		id := uuid.New()
		require.NoError(t, artifacts.Create(gdb, &gwmodels.Artifact{
			UUID: id, Handle: handle, Name: handle, Version: "v1.0", Kind: gwmodels.KindLLMProvider, OUID: ouID,
		}))
		return gwmodels.Placement{
			ArtifactRef: gwmodels.ArtifactRef{OUID: ouID, ArtifactUUID: id, Kind: gwmodels.KindLLMProvider, Handle: handle},
			GatewayUUID: gw.UUID,
		}
	}
	imported, placed := artifact("imported"), artifact("cp-placed")
	require.NoError(t, gdb.Transaction(func(tx *gorm.DB) error {
		for _, p := range []gwmodels.Placement{imported, placed} {
			d := &gwmodels.Deployment{
				Name: "d", ArtifactUUID: p.ArtifactUUID, OUID: ouID, GatewayUUID: gw.UUID, Content: []byte("kind: x\n"),
			}
			if p == imported {
				if _, err := deployments.RecordImported(ctx, tx, p, d, gwmodels.DeploymentStatusDeployed, 1); err != nil {
					return err
				}
				continue
			}
			if err := deployments.StartDeploy(ctx, tx, p, d); err != nil {
				return err
			}
		}
		if err := imports.MarkImported(ctx, tx, gwmodels.ImportedArtifact{
			ArtifactUUID: imported.ArtifactUUID, OUID: ouID, CoreKind: ptrTo(gwmodels.CoreKindProvider), CoreID: &coreID,
			SourceLabel: "gw",
		}); err != nil {
			return err
		}
		return imports.PutClaim(ctx, tx, gwmodels.ImportClaim{
			OUID: ouID, Kind: gwmodels.CoreKindProvider, Handle: "imported", CoreID: coreID,
		})
	}))

	recording, statements := gwtest.RecordStatements(gdb)
	require.NoError(t, recording.Transaction(func(tx *gorm.DB) error {
		return dropReleasedImport(ctx, tx, imports, deployments, ouID, gwmodels.CoreKindProvider, coreID)
	}))

	assert.Zero(t, statements.Savepoints(), "a managed unit's transaction refuses savepoints")
	claim, err := imports.Claim(ctx, nil, ouID, gwmodels.CoreKindProvider, "imported")
	require.NoError(t, err)
	require.NotNil(t, claim)
	assert.True(t, claim.Released)
	assert.Equal(t, coreID, claim.CoreID)
	marks, err := imports.MarksOfCore(ctx, nil, ouID, gwmodels.CoreKindProvider, coreID)
	require.NoError(t, err)
	assert.Empty(t, marks)
	assert.Zero(t, statusRows(t, imported), "the import placement is gone")
	assert.Zero(t, deploymentRows(t, imported))
	assert.EqualValues(t, 1, statusRows(t, placed), "a placement the Agent Control Plane made stays")
	assert.EqualValues(t, 1, deploymentRows(t, placed))
}

func TestDropReleasedImportWithoutClaim(t *testing.T) {
	ctx := context.Background()
	gdb := db.GetDB()
	ouID := dbtest.Org(t, gdb)

	require.NoError(t, gdb.Transaction(func(tx *gorm.DB) error {
		return dropReleasedImport(ctx, tx, gwrepo.NewGatewayImportRepo(gdb), gwrepo.NewDeploymentRepo(gdb),
			ouID, gwmodels.CoreKindProvider, uuid.NewString())
	}))
}

func ptrTo(s string) *string { return &s }

func statusRows(t *testing.T, p gwmodels.Placement) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.GetDB().Model(&gwmodels.DeploymentStatusRecord{}).
		Where("artifact_id = ? AND org_id = ?", p.ArtifactUUID, p.OUID).Count(&n).Error)
	return n
}

func deploymentRows(t *testing.T, p gwmodels.Placement) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.GetDB().Model(&gwmodels.Deployment{}).
		Where("artifact_id = ? AND org_id = ?", p.ArtifactUUID, p.OUID).Count(&n).Error)
	return n
}
