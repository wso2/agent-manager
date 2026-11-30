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

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

// importFixture is an organization with a gateway, and a repository on a rolled-back transaction.
func importFixture(t *testing.T) (GatewayImportRepository, string, uuid.UUID, func(string) int64) {
	t.Helper()
	tx := db.DB(context.Background()).Begin()
	require.NoError(t, tx.Error)
	t.Cleanup(func() { require.NoError(t, tx.Rollback().Error) })
	org := dbtest.Org(t, tx)
	gw := gwtest.GatewayIn(t, tx, org, "both")
	count := func(orgID string) int64 {
		var n int64
		require.NoError(t, tx.Model(&gwmodels.GatewayImport{}).Where("org_id = ?", orgID).Count(&n).Error)
		return n
	}
	return NewGatewayImportRepo(tx), org, gw.UUID, count
}

func TestGatewayImportSaveAndUpdate(t *testing.T) {
	repo, org, gw, count := importFixture(t)
	ctx := context.Background()
	a := uuid.New()
	require.NoError(t, repo.Save(ctx, &gwmodels.GatewayImport{
		OrgID: org, TargetKind: gwmodels.ImportTargetArtifact, TargetID: a, GatewayID: gw, ConfigHash: "h1",
	}))
	first, err := repo.GetByArtifact(ctx, org, a)
	require.NoError(t, err)
	require.NotNil(t, first)
	assert.NotEqual(t, uuid.Nil, first.ID)
	assert.Equal(t, "h1", first.ConfigHash)

	rec := &gwmodels.GatewayImport{OrgID: org, TargetKind: gwmodels.ImportTargetArtifact, TargetID: a, GatewayID: gw, ConfigHash: "h2"}
	require.NoError(t, repo.Save(ctx, rec))
	second, err := repo.GetByArtifact(ctx, org, a)
	require.NoError(t, err)
	assert.Equal(t, first.ID, second.ID)
	assert.Equal(t, "h2", second.ConfigHash)
	assert.EqualValues(t, 1, count(org))
}

func TestGatewayImportGetMissingIsNil(t *testing.T) {
	repo, org, _, _ := importFixture(t)
	got, err := repo.GetByArtifact(context.Background(), org, uuid.New())
	require.NoError(t, err)
	assert.Nil(t, got)
}

func TestGatewayImportGetByArtifactMatchesDeployed(t *testing.T) {
	repo, org, gw, _ := importFixture(t)
	ctx := context.Background()
	a, b := uuid.New(), uuid.New()
	require.NoError(t, repo.Save(ctx, &gwmodels.GatewayImport{
		OrgID: org, TargetKind: gwmodels.ImportTargetArtifact, TargetID: a, DeployedArtifactID: &b, GatewayID: gw, ConfigHash: "h",
	}))
	for _, id := range []uuid.UUID{a, b} {
		got, err := repo.GetByArtifact(ctx, org, id)
		require.NoError(t, err)
		require.NotNil(t, got)
		assert.Equal(t, a, got.TargetID)
	}
}

func TestGatewayImportDelete(t *testing.T) {
	repo, org, gw, count := importFixture(t)
	ctx := context.Background()
	a := uuid.New()
	require.NoError(t, repo.Save(ctx, &gwmodels.GatewayImport{
		OrgID: org, TargetKind: gwmodels.ImportTargetArtifact, TargetID: a, GatewayID: gw, ConfigHash: "h",
	}))
	require.NoError(t, repo.Delete(ctx, org, a))
	assert.EqualValues(t, 0, count(org))
	require.NoError(t, repo.Delete(ctx, org, uuid.New()))
}

func TestGatewayImportRejectsUnknownKind(t *testing.T) {
	tx := db.DB(context.Background()).Begin()
	require.NoError(t, tx.Error)
	t.Cleanup(func() { require.NoError(t, tx.Rollback().Error) })
	org := dbtest.Org(t, tx)
	gw := gwtest.GatewayIn(t, tx, org, "both")
	err := NewGatewayImportRepo(tx).Save(context.Background(), &gwmodels.GatewayImport{
		OrgID: org, TargetKind: "other", TargetID: uuid.New(), GatewayID: gw.UUID, ConfigHash: "h",
	})
	assert.Error(t, err)
}

func TestGatewayImportIsPerOrg(t *testing.T) {
	repo, org, gw, _ := importFixture(t)
	ctx := context.Background()
	a := uuid.New()
	require.NoError(t, repo.Save(ctx, &gwmodels.GatewayImport{
		OrgID: org, TargetKind: gwmodels.ImportTargetArtifact, TargetID: a, GatewayID: gw, ConfigHash: "h",
	}))
	got, err := repo.GetByArtifact(ctx, uuid.NewString(), a)
	require.NoError(t, err)
	assert.Nil(t, got)
}

func TestGatewayImportListByArtifacts(t *testing.T) {
	repo, org, gw, _ := importFixture(t)
	ctx := context.Background()
	a, tmpl := uuid.New(), uuid.New()
	require.NoError(t, repo.Save(ctx, &gwmodels.GatewayImport{OrgID: org, TargetKind: gwmodels.ImportTargetArtifact, TargetID: a, GatewayID: gw, ConfigHash: "ha"}))
	require.NoError(t, repo.Save(ctx, &gwmodels.GatewayImport{OrgID: org, TargetKind: gwmodels.ImportTargetTemplate, TargetID: tmpl, GatewayID: gw, ConfigHash: "ht"}))
	got, err := repo.ListByArtifacts(ctx, org, []uuid.UUID{a, tmpl, uuid.New()})
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, "ha", got[a].ConfigHash)
	assert.Equal(t, "ht", got[tmpl].ConfigHash)
}
