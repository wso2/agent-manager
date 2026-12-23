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

	"github.com/wso2/agent-manager/acp/db"
	"github.com/wso2/agent-manager/acp/db/dbtest"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwtest"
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
	assert.False(t, claim.Detached)

	// A second put updates the claim in place.
	require.NoError(t, repo.PutClaim(ctx, nil, gwmodels.ImportClaim{
		OUID: ouID, Kind: gwmodels.CoreKindMCPServer, Handle: "srv", CoreID: coreID, Detached: true,
	}))
	claim, err = repo.ClaimOfCore(ctx, nil, ouID, gwmodels.CoreKindMCPServer, coreID)
	require.NoError(t, err)
	require.NotNil(t, claim)
	assert.True(t, claim.Detached)

	require.NoError(t, repo.ForgetCore(ctx, nil, ouID, gwmodels.CoreKindMCPServer, coreID))
	claim, err = repo.ClaimOfCore(ctx, nil, ouID, gwmodels.CoreKindMCPServer, coreID)
	require.NoError(t, err)
	assert.Nil(t, claim)
	marks, err := repo.MarksOfCore(ctx, nil, ouID, gwmodels.CoreKindMCPServer, coreID)
	require.NoError(t, err)
	assert.Empty(t, marks)
}

func TestDetachCoreLeavesAClaimGivenToAnotherRow(t *testing.T) {
	repo := NewGatewayImportRepo(db.GetDB())
	ctx := context.Background()
	ouID := testOrg(t)
	artifact, detached, reimported := importedArtifact(t, ouID), uuid.NewString(), uuid.NewString()
	require.NoError(t, repo.MarkImported(ctx, nil, gwmodels.ImportedArtifact{
		ArtifactUUID: artifact, OUID: ouID, CoreKind: ptr(gwmodels.CoreKindProvider), CoreID: &detached, SourceLabel: "gw",
	}))
	// The handle was imported again as another row before the clean-up of the detached one ran.
	require.NoError(t, repo.PutClaim(ctx, nil, gwmodels.ImportClaim{
		OUID: ouID, Kind: gwmodels.CoreKindProvider, Handle: "openai", CoreID: reimported,
	}))

	require.NoError(t, repo.DetachCore(ctx, nil, ouID, gwmodels.CoreKindProvider, detached))

	claim, err := repo.Claim(ctx, nil, ouID, gwmodels.CoreKindProvider, "openai")
	require.NoError(t, err)
	require.NotNil(t, claim)
	assert.Equal(t, reimported, claim.CoreID)
	assert.False(t, claim.Detached, "the other row's claim stays active")
	marks, err := repo.MarksOfCore(ctx, nil, ouID, gwmodels.CoreKindProvider, detached)
	require.NoError(t, err)
	assert.Empty(t, marks, "the detached row's marks go")

	require.NoError(t, repo.DetachCore(ctx, nil, ouID, gwmodels.CoreKindProvider, reimported))
	claim, err = repo.Claim(ctx, nil, ouID, gwmodels.CoreKindProvider, "openai")
	require.NoError(t, err)
	require.NotNil(t, claim)
	assert.True(t, claim.Detached, "detaching the row the claim names marks it detached")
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
			func() error { claim.Detached = true; return repo.PutClaim(ctx, rec, claim) },
			func() error { return repo.RefuseTemplate(ctx, rec, ouID, gw.UUID, "t") },
			func() error { return repo.RefuseTemplate(ctx, rec, ouID, gw.UUID, "t") },
			func() error { return repo.ClearRefusedTemplate(ctx, rec, ouID, gw.UUID, "t") },
			func() error { return repo.ForgetTemplate(ctx, rec, ouID, "t") },
			func() error { return repo.DetachCore(ctx, rec, ouID, gwmodels.CoreKindProvider, coreID) },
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

func TestBudgetCopyPutAndList(t *testing.T) {
	gdb := db.GetDB()
	repo := NewGatewayImportRepo(gdb)
	ctx := context.Background()
	ouID := testOrg(t)
	budgetID := createBudget(t, gdb, ouID, "team-a")
	gw1 := gwtest.Gateway(t, gdb, ouID, gwmodels.GatewayRoleIngress)
	gw2 := gwtest.Gateway(t, gdb, ouID, gwmodels.GatewayRoleIngress)

	require.NoError(t, repo.PutBudgetCopy(ctx, nil, gwmodels.ImportedBudgetCopy{
		OrgID: ouID, BudgetID: budgetID, GatewayID: gw1.UUID, DPID: "dp-1", Revision: 5,
	}))
	require.NoError(t, repo.PutBudgetCopy(ctx, nil, gwmodels.ImportedBudgetCopy{
		OrgID: ouID, BudgetID: budgetID, GatewayID: gw2.UUID, DPID: "dp-2", Revision: 7,
	}))

	copies, err := repo.BudgetCopies(ctx, nil, ouID, []uuid.UUID{budgetID, uuid.New()})
	require.NoError(t, err)
	require.Len(t, copies, 1)
	byGateway := map[uuid.UUID]gwmodels.ImportedBudgetCopy{}
	for _, c := range copies[budgetID] {
		byGateway[c.GatewayID] = c
	}
	require.Len(t, byGateway, 2)
	assert.Equal(t, int64(5), byGateway[gw1.UUID].Revision)
	assert.Equal(t, "dp-2", byGateway[gw2.UUID].DPID)
	assert.Nil(t, byGateway[gw1.UUID].RemovedAt)

	// A later put updates the copy in place and brings back a removed one.
	removed, err := repo.RemoveBudgetCopy(ctx, nil, ouID, budgetID, gw1.UUID, 5, time.Now().UTC())
	require.NoError(t, err)
	require.True(t, removed)
	require.NoError(t, repo.PutBudgetCopy(ctx, nil, gwmodels.ImportedBudgetCopy{
		OrgID: ouID, BudgetID: budgetID, GatewayID: gw1.UUID, DPID: "dp-1", Revision: 9,
	}))
	copies, err = repo.BudgetCopies(ctx, nil, ouID, []uuid.UUID{budgetID})
	require.NoError(t, err)
	require.Len(t, copies[budgetID], 2)
	for _, c := range copies[budgetID] {
		assert.Nil(t, c.RemovedAt)
		if c.GatewayID == gw1.UUID {
			assert.Equal(t, int64(9), c.Revision)
		}
	}
}

func TestBudgetCopyRemoveKeepsBudget(t *testing.T) {
	gdb := db.GetDB()
	repo := NewGatewayImportRepo(gdb)
	ctx := context.Background()
	ouID := testOrg(t)
	budgetID := createBudget(t, gdb, ouID, "team-a")
	gw := gwtest.Gateway(t, gdb, ouID, gwmodels.GatewayRoleIngress)
	require.NoError(t, repo.PutBudgetCopy(ctx, nil, gwmodels.ImportedBudgetCopy{
		OrgID: ouID, BudgetID: budgetID, GatewayID: gw.UUID, DPID: "dp", Revision: 1,
	}))

	at := time.Now().UTC().Truncate(time.Microsecond)
	removed, err := repo.RemoveBudgetCopy(ctx, nil, ouID, budgetID, gw.UUID, 3, at)
	require.NoError(t, err)
	assert.True(t, removed)
	copies, err := repo.BudgetCopies(ctx, nil, ouID, []uuid.UUID{budgetID})
	require.NoError(t, err)
	require.Len(t, copies[budgetID], 1)
	require.NotNil(t, copies[budgetID][0].RemovedAt)
	assert.WithinDuration(t, at, *copies[budgetID][0].RemovedAt, time.Second)
	assert.Equal(t, int64(3), copies[budgetID][0].Revision)

	_, err = newBudgetRepo(gdb).Get(ctx, ouID, "team-a")
	assert.NoError(t, err, "the budget stays")

	// Removed again, the copy takes the revision and keeps its first time.
	removed, err = repo.RemoveBudgetCopy(ctx, nil, ouID, budgetID, gw.UUID, 4, at.Add(time.Hour))
	require.NoError(t, err)
	assert.True(t, removed)
	copies, err = repo.BudgetCopies(ctx, nil, ouID, []uuid.UUID{budgetID})
	require.NoError(t, err)
	require.NotNil(t, copies[budgetID][0].RemovedAt)
	assert.WithinDuration(t, at, *copies[budgetID][0].RemovedAt, time.Second)
	assert.Equal(t, int64(4), copies[budgetID][0].Revision)

	// Another org's removal reaches nothing.
	removed, err = repo.RemoveBudgetCopy(ctx, nil, uuid.NewString(), budgetID, gw.UUID, 5, at)
	require.NoError(t, err)
	assert.False(t, removed)

	// A gateway with no copy has nothing to remove.
	removed, err = repo.RemoveBudgetCopy(ctx, nil, ouID, budgetID, uuid.New(), 5, at)
	require.NoError(t, err)
	assert.False(t, removed)
}

func TestBudgetCopyPutRemoved(t *testing.T) {
	gdb := db.GetDB()
	repo := NewGatewayImportRepo(gdb)
	ctx := context.Background()
	ouID := testOrg(t)
	budgetID := createBudget(t, gdb, ouID, "team-a")
	gw := gwtest.Gateway(t, gdb, ouID, gwmodels.GatewayRoleIngress)
	at := time.Now().UTC().Truncate(time.Microsecond)

	require.NoError(t, repo.PutBudgetCopy(ctx, nil, gwmodels.ImportedBudgetCopy{
		OrgID: ouID, BudgetID: budgetID, GatewayID: gw.UUID, DPID: "dp", Revision: 6, RemovedAt: &at,
	}))

	copies, err := repo.BudgetCopies(ctx, nil, ouID, []uuid.UUID{budgetID})
	require.NoError(t, err)
	require.Len(t, copies[budgetID], 1)
	c := copies[budgetID][0]
	require.NotNil(t, c.RemovedAt, "a copy put with a removal time is recorded removed")
	assert.WithinDuration(t, at, *c.RemovedAt, time.Second)
	assert.Equal(t, int64(6), c.Revision)

	require.NoError(t, repo.PutBudgetCopy(ctx, nil, gwmodels.ImportedBudgetCopy{
		OrgID: ouID, BudgetID: budgetID, GatewayID: gw.UUID, DPID: "dp", Revision: 7,
	}))
	copies, err = repo.BudgetCopies(ctx, nil, ouID, []uuid.UUID{budgetID})
	require.NoError(t, err)
	assert.Nil(t, copies[budgetID][0].RemovedAt, "a put without one is live")
}

func TestBudgetCopiesGoWithTheirGatewayAndBudget(t *testing.T) {
	gdb := db.GetDB()
	repo := NewGatewayImportRepo(gdb)
	ctx := context.Background()
	ouID := testOrg(t)
	kept, doomed := createBudget(t, gdb, ouID, "kept"), createBudget(t, gdb, ouID, "doomed")
	gw := gwtest.Gateway(t, gdb, ouID, gwmodels.GatewayRoleIngress)
	for _, id := range []uuid.UUID{kept, doomed} {
		require.NoError(t, repo.PutBudgetCopy(ctx, nil, gwmodels.ImportedBudgetCopy{
			OrgID: ouID, BudgetID: id, GatewayID: gw.UUID, DPID: "dp", Revision: 1,
		}))
	}

	require.NoError(t, newBudgetRepo(gdb).Delete(ctx, ouID, "doomed"))
	copies, err := repo.BudgetCopies(ctx, nil, ouID, []uuid.UUID{kept, doomed})
	require.NoError(t, err)
	assert.Len(t, copies[kept], 1)
	assert.Empty(t, copies[doomed], "a copy goes with its budget")

	require.NoError(t, NewGatewayRepo(gdb).Delete(gw.UUID.String(), ouID))
	copies, err = repo.BudgetCopies(ctx, nil, ouID, []uuid.UUID{kept})
	require.NoError(t, err)
	assert.Empty(t, copies[kept], "a copy goes with its gateway")
	_, err = newBudgetRepo(gdb).Get(ctx, ouID, "kept")
	assert.NoError(t, err, "the budget stays")
}

func TestRefusedBudgetGateways(t *testing.T) {
	gdb := db.GetDB()
	repo := NewGatewayImportRepo(gdb)
	ctx := context.Background()
	ouID := testOrg(t)
	gw1 := gwtest.Gateway(t, gdb, ouID, gwmodels.GatewayRoleIngress)
	gw2 := gwtest.Gateway(t, gdb, ouID, gwmodels.GatewayRoleIngress)

	require.NoError(t, repo.RefuseBudget(ctx, nil, ouID, gw1.UUID, "team-a"))
	require.NoError(t, repo.RefuseBudget(ctx, nil, ouID, gw1.UUID, "team-a"), "refusing twice is fine")
	require.NoError(t, repo.RefuseBudget(ctx, nil, ouID, gw2.UUID, "team-a"))
	require.NoError(t, repo.RefuseBudget(ctx, nil, ouID, gw1.UUID, "team-b"))

	now := time.Now()
	got, err := repo.RefusedBudgetGateways(ctx, ouID, []string{"team-a", "team-b", "team-c"}, now)
	require.NoError(t, err)
	assert.ElementsMatch(t, []uuid.UUID{gw1.UUID, gw2.UUID}, got["team-a"])
	assert.Equal(t, []uuid.UUID{gw1.UUID}, got["team-b"])
	assert.NotContains(t, got, "team-c")

	// A cleared refusal holds for a cutoff before the clear, not one after it.
	require.NoError(t, repo.ClearRefusedBudget(ctx, nil, ouID, gw1.UUID, "team-a"))
	got, err = repo.RefusedBudgetGateways(ctx, ouID, []string{"team-a"}, now.Add(-time.Minute))
	require.NoError(t, err)
	assert.ElementsMatch(t, []uuid.UUID{gw1.UUID, gw2.UUID}, got["team-a"])
	later := time.Now().Add(time.Second)
	got, err = repo.RefusedBudgetGateways(ctx, ouID, []string{"team-a"}, later)
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{gw2.UUID}, got["team-a"])

	// Refused again, it holds for any cutoff.
	require.NoError(t, repo.RefuseBudget(ctx, nil, ouID, gw1.UUID, "team-a"))
	got, err = repo.RefusedBudgetGateways(ctx, ouID, []string{"team-a"}, later)
	require.NoError(t, err)
	assert.ElementsMatch(t, []uuid.UUID{gw1.UUID, gw2.UUID}, got["team-a"])

	// A refusal cleared long ago is deleted with the gateway's next clear.
	require.NoError(t, repo.ClearRefusedBudget(ctx, nil, ouID, gw1.UUID, "team-b"))
	require.NoError(t, gdb.Model(&gwmodels.RefusedBudget{}).Where("gateway_id = ? AND name = ?", gw1.UUID, "team-b").
		Update("cleared_at", time.Now().UTC().Add(-25*time.Hour)).Error)
	require.NoError(t, repo.ClearRefusedBudget(ctx, nil, ouID, gw1.UUID, "team-a"))
	var kept int64
	require.NoError(t, gdb.Model(&gwmodels.RefusedBudget{}).Where("gateway_id = ?", gw1.UUID).Count(&kept).Error)
	assert.Equal(t, int64(1), kept)

	// A refusal goes with its gateway.
	require.NoError(t, NewGatewayRepo(gdb).Delete(gw2.UUID.String(), ouID))
	got, err = repo.RefusedBudgetGateways(ctx, ouID, []string{"team-a"}, now)
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{gw1.UUID}, got["team-a"])
}
