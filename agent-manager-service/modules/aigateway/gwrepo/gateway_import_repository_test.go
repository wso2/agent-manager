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
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

func importedArtifact(t *testing.T, ouID string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	require.NoError(t, NewArtifactRepo(db.GetDB(), gwtest.NewSecrets()).Create(db.GetDB(), &gwmodels.Artifact{
		UUID: id, Handle: "imp-" + id.String()[:8], Name: "imp-" + id.String()[:8], Version: "v1.0",
		Kind: gwmodels.KindLLMProvider, OUID: ouID,
	}))
	return id
}

func ptr(s string) *string { return &s }

func TestImportMarkRoundTrip(t *testing.T) {
	repo := NewGatewayImportRepo(db.GetDB())
	ctx := context.Background()
	ouID := testOrg(t)
	artifact, coreID := importedArtifact(t, ouID), uuid.NewString()

	none, err := repo.Mark(ctx, nil, ouID, artifact)
	require.NoError(t, err)
	assert.Nil(t, none)

	m := gwmodels.ImportedArtifact{
		ArtifactUUID: artifact, OUID: ouID, CoreKind: ptr(gwmodels.CoreKindProvider), CoreID: &coreID, SourceLabel: "gw-a",
	}
	require.NoError(t, repo.MarkImported(ctx, nil, m))
	got, err := repo.Mark(ctx, nil, ouID, artifact)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, gwmodels.CoreKindProvider, *got.CoreKind)
	assert.Equal(t, coreID, *got.CoreID)
	assert.Equal(t, "gw-a", got.SourceLabel)

	m.SourceLabel = "gw-b"
	require.NoError(t, repo.MarkImported(ctx, nil, m))
	got, err = repo.Mark(ctx, nil, ouID, artifact)
	require.NoError(t, err)
	assert.Equal(t, "gw-b", got.SourceLabel)

	marks, err := repo.MarksOfCore(ctx, nil, ouID, gwmodels.CoreKindProvider, coreID)
	require.NoError(t, err)
	assert.Len(t, marks, 1)
}

func TestImportMarkGoesWithItsArtifact(t *testing.T) {
	gdb := db.GetDB()
	repo := NewGatewayImportRepo(gdb)
	ctx := context.Background()
	ouID := testOrg(t)
	artifact := importedArtifact(t, ouID)
	require.NoError(t, repo.MarkImported(ctx, nil, gwmodels.ImportedArtifact{ArtifactUUID: artifact, OUID: ouID, SourceLabel: "gw"}))

	require.NoError(t, gdb.Where("id = ?", artifact).Delete(&gwmodels.Artifact{}).Error)
	got, err := repo.Mark(ctx, nil, ouID, artifact)
	require.NoError(t, err)
	assert.Nil(t, got)
}

func TestForgetCoreDropsClaimAndMarks(t *testing.T) {
	repo := NewGatewayImportRepo(db.GetDB())
	ctx := context.Background()
	ouID := testOrg(t)
	artifact, coreID := importedArtifact(t, ouID), uuid.NewString()
	require.NoError(t, repo.MarkImported(ctx, nil, gwmodels.ImportedArtifact{
		ArtifactUUID: artifact, OUID: ouID, CoreKind: ptr(gwmodels.CoreKindMCPServer), CoreID: &coreID, SourceLabel: "gw",
	}))
	require.NoError(t, repo.PutClaim(ctx, nil, gwmodels.ImportClaim{
		OUID: ouID, Kind: gwmodels.CoreKindMCPServer, Handle: "srv", CoreID: coreID,
	}))
	claim, err := repo.Claim(ctx, nil, ouID, gwmodels.CoreKindMCPServer, "srv")
	require.NoError(t, err)
	require.NotNil(t, claim)
	assert.False(t, claim.Released)

	// A second put updates the claim in place.
	require.NoError(t, repo.PutClaim(ctx, nil, gwmodels.ImportClaim{
		OUID: ouID, Kind: gwmodels.CoreKindMCPServer, Handle: "srv", CoreID: coreID, Released: true,
	}))
	claim, err = repo.ClaimOfCore(ctx, nil, ouID, gwmodels.CoreKindMCPServer, coreID)
	require.NoError(t, err)
	require.NotNil(t, claim)
	assert.True(t, claim.Released)

	require.NoError(t, repo.ForgetCore(ctx, nil, ouID, gwmodels.CoreKindMCPServer, coreID))
	claim, err = repo.ClaimOfCore(ctx, nil, ouID, gwmodels.CoreKindMCPServer, coreID)
	require.NoError(t, err)
	assert.Nil(t, claim)
	marks, err := repo.MarksOfCore(ctx, nil, ouID, gwmodels.CoreKindMCPServer, coreID)
	require.NoError(t, err)
	assert.Empty(t, marks)
}

func TestReleaseCoreLeavesAClaimGivenToAnotherRow(t *testing.T) {
	repo := NewGatewayImportRepo(db.GetDB())
	ctx := context.Background()
	ouID := testOrg(t)
	artifact, released, reimported := importedArtifact(t, ouID), uuid.NewString(), uuid.NewString()
	require.NoError(t, repo.MarkImported(ctx, nil, gwmodels.ImportedArtifact{
		ArtifactUUID: artifact, OUID: ouID, CoreKind: ptr(gwmodels.CoreKindProvider), CoreID: &released, SourceLabel: "gw",
	}))
	// The handle was imported again as another row before the clean-up of the released one ran.
	require.NoError(t, repo.PutClaim(ctx, nil, gwmodels.ImportClaim{
		OUID: ouID, Kind: gwmodels.CoreKindProvider, Handle: "openai", CoreID: reimported,
	}))

	require.NoError(t, repo.ReleaseCore(ctx, nil, ouID, gwmodels.CoreKindProvider, released))

	claim, err := repo.Claim(ctx, nil, ouID, gwmodels.CoreKindProvider, "openai")
	require.NoError(t, err)
	require.NotNil(t, claim)
	assert.Equal(t, reimported, claim.CoreID)
	assert.False(t, claim.Released, "the other row's claim stays active")
	marks, err := repo.MarksOfCore(ctx, nil, ouID, gwmodels.CoreKindProvider, released)
	require.NoError(t, err)
	assert.Empty(t, marks, "the released row's marks go")

	require.NoError(t, repo.ReleaseCore(ctx, nil, ouID, gwmodels.CoreKindProvider, reimported))
	claim, err = repo.Claim(ctx, nil, ouID, gwmodels.CoreKindProvider, "openai")
	require.NoError(t, err)
	require.NotNil(t, claim)
	assert.True(t, claim.Released, "releasing the row the claim names marks it released")
}

func TestRefusedTemplateLifecycle(t *testing.T) {
	gdb := db.GetDB()
	repo := NewGatewayImportRepo(gdb)
	ctx := context.Background()
	ouID := testOrg(t)
	gw := gwtest.Gateway(t, gdb, ouID, gwmodels.GatewayRoleIngress)

	require.NoError(t, repo.RefuseTemplate(ctx, nil, ouID, gw.UUID, "tpl"))
	require.NoError(t, repo.RefuseTemplate(ctx, nil, ouID, gw.UUID, "tpl"))
	refused, err := repo.TemplateRefused(ctx, nil, ouID, gw.UUID, "tpl")
	require.NoError(t, err)
	assert.True(t, refused)

	require.NoError(t, repo.ClearRefusedTemplate(ctx, nil, ouID, gw.UUID, "tpl"))
	refused, err = repo.TemplateRefused(ctx, nil, ouID, gw.UUID, "tpl")
	require.NoError(t, err)
	assert.False(t, refused)

	// ForgetTemplate drops the claim and the refused rows of the handle.
	require.NoError(t, repo.RefuseTemplate(ctx, nil, ouID, gw.UUID, "tpl"))
	require.NoError(t, repo.PutClaim(ctx, nil, gwmodels.ImportClaim{
		OUID: ouID, Kind: gwmodels.CoreKindTemplate, Handle: "tpl", CoreID: uuid.NewString(),
	}))
	require.NoError(t, repo.ForgetTemplate(ctx, nil, ouID, "tpl"))
	refused, err = repo.TemplateRefused(ctx, nil, ouID, gw.UUID, "tpl")
	require.NoError(t, err)
	assert.False(t, refused)
	claim, err := repo.Claim(ctx, nil, ouID, gwmodels.CoreKindTemplate, "tpl")
	require.NoError(t, err)
	assert.Nil(t, claim)

	// The refusal goes with its gateway.
	require.NoError(t, repo.RefuseTemplate(ctx, nil, ouID, gw.UUID, "tpl2"))
	require.NoError(t, NewGatewayRepo(gdb).Delete(gw.UUID.String(), ouID))
	refused, err = repo.TemplateRefused(ctx, nil, ouID, gw.UUID, "tpl2")
	require.NoError(t, err)
	assert.False(t, refused)
}

func TestImportRepoWritesUseNoSavepoint(t *testing.T) {
	gdb := db.GetDB()
	repo := NewGatewayImportRepo(gdb)
	ctx := context.Background()
	ouID := testOrg(t)
	gw := gwtest.Gateway(t, gdb, ouID, gwmodels.GatewayRoleIngress)
	artifact, coreID := importedArtifact(t, ouID), uuid.NewString()

	require.NoError(t, gdb.Transaction(func(tx *gorm.DB) error {
		rec, stmts := gwtest.RecordStatements(tx)
		m := gwmodels.ImportedArtifact{ArtifactUUID: artifact, OUID: ouID, CoreKind: ptr(gwmodels.CoreKindProvider), CoreID: &coreID, SourceLabel: "a"}
		claim := gwmodels.ImportClaim{OUID: ouID, Kind: gwmodels.CoreKindProvider, Handle: "p", CoreID: coreID}
		for _, step := range []func() error{
			func() error { return repo.MarkImported(ctx, rec, m) },
			func() error { m.SourceLabel = "b"; return repo.MarkImported(ctx, rec, m) },
			func() error { return repo.PutClaim(ctx, rec, claim) },
			func() error { claim.Released = true; return repo.PutClaim(ctx, rec, claim) },
			func() error { return repo.RefuseTemplate(ctx, rec, ouID, gw.UUID, "t") },
			func() error { return repo.RefuseTemplate(ctx, rec, ouID, gw.UUID, "t") },
			func() error { return repo.ClearRefusedTemplate(ctx, rec, ouID, gw.UUID, "t") },
			func() error { return repo.ForgetTemplate(ctx, rec, ouID, "t") },
			func() error { return repo.ReleaseCore(ctx, rec, ouID, gwmodels.CoreKindProvider, coreID) },
			func() error { return repo.ForgetCore(ctx, rec, ouID, gwmodels.CoreKindProvider, coreID) },
		} {
			require.NoError(t, step())
		}
		assert.Positive(t, stmts.Count(), "the recorder sees the writers' statements")
		assert.Zero(t, stmts.Savepoints())
		return nil
	}))
}

func TestMarksOfReadsTheMarkedArtifactsInOneQuery(t *testing.T) {
	repo := NewGatewayImportRepo(db.GetDB())
	ctx := context.Background()
	ouID, otherOrg := testOrg(t), dbtest.Org(t, db.GetDB())
	marked, unmarked, foreign := importedArtifact(t, ouID), importedArtifact(t, ouID), importedArtifact(t, otherOrg)
	coreID := uuid.NewString()
	require.NoError(t, repo.MarkImported(ctx, nil, gwmodels.ImportedArtifact{
		ArtifactUUID: marked, OUID: ouID, CoreKind: ptr(gwmodels.CoreKindMCPServer), CoreID: &coreID, SourceLabel: "gw-a",
	}))
	require.NoError(t, repo.MarkImported(ctx, nil, gwmodels.ImportedArtifact{ArtifactUUID: foreign, OUID: otherOrg, SourceLabel: "gw-x"}))

	empty, err := repo.MarksOf(ctx, ouID, nil)
	require.NoError(t, err)
	assert.Empty(t, empty)

	recorded, statements := gwtest.RecordStatements(db.GetDB())
	got, err := NewGatewayImportRepo(recorded).MarksOf(ctx, ouID, []uuid.UUID{marked, unmarked, foreign})
	require.NoError(t, err)

	require.Len(t, got, 1, "only this organization's marks of the listed artifacts")
	assert.Equal(t, "gw-a", got[marked].SourceLabel)
	assert.Equal(t, coreID, *got[marked].CoreID)
	assert.Equal(t, 1, statements.Count(), "one query for all the artifacts")
}
