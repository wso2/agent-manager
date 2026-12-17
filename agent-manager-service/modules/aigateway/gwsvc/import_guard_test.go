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
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

const (
	guardProviderKind = "llm_provider/v1"
	guardTemplateKind = "llm_provider_template/v1"
)

type guardFixture struct {
	guard       *ImportGuard
	managed     *gwtest.FakeManaged
	imports     gwrepo.GatewayImportRepository
	deployments gwrepo.DeploymentRepository
	ouID        string
	gateway     *gwmodels.Gateway
}

func newGuardFixture(t *testing.T) *guardFixture {
	t.Helper()
	gdb := db.GetDB()
	f := &guardFixture{ouID: dbtest.Org(t, gdb), managed: &gwtest.FakeManaged{DB: gdb}}
	f.gateway = gwtest.Gateway(t, gdb, f.ouID, gwmodels.GatewayRoleEgress)
	f.imports, f.deployments = gwrepo.NewGatewayImportRepo(gdb), gwrepo.NewDeploymentRepo(gdb)
	f.guard = NewImportGuard(gdb, f.imports, f.deployments, f.managed)
	return f
}

// importedProvider is a module artifact marked as the import of a core provider, with an import placement. The
// core row is listed as managed when listed is true.
func (f *guardFixture) importedProvider(t *testing.T, handle string, listed bool) (uuid.UUID, string, gwmodels.Placement) {
	t.Helper()
	ctx, gdb := context.Background(), db.GetDB()
	id, coreID := uuid.New(), uuid.NewString()
	require.NoError(t, gwrepo.NewArtifactRepo(gdb, gwtest.NewSecrets()).Create(gdb, &gwmodels.Artifact{
		UUID: id, Handle: handle, Name: handle, Version: "v1.0", Kind: gwmodels.KindLLMProvider, OUID: f.ouID,
	}))
	p := gwmodels.Placement{
		ArtifactRef: gwmodels.ArtifactRef{OUID: f.ouID, ArtifactUUID: id, Kind: gwmodels.KindLLMProvider, Handle: handle},
		GatewayUUID: f.gateway.UUID,
	}
	kind := gwmodels.CoreKindProvider
	require.NoError(t, gdb.Transaction(func(tx *gorm.DB) error {
		d := &gwmodels.Deployment{Name: "d", ArtifactUUID: id, OUID: f.ouID, GatewayUUID: f.gateway.UUID, Content: []byte("kind: x\n")}
		if _, err := f.deployments.RecordImported(ctx, tx, p, d, gwmodels.DeploymentStatusDeployed, 1); err != nil {
			return err
		}
		if err := f.imports.MarkImported(ctx, tx, gwmodels.ImportedArtifact{
			ArtifactUUID: id, OUID: f.ouID, CoreKind: &kind, CoreID: &coreID, SourceLabel: "gw",
		}); err != nil {
			return err
		}
		return f.imports.PutClaim(ctx, tx, gwmodels.ImportClaim{
			OUID: f.ouID, Kind: kind, Handle: handle, CoreID: coreID,
		})
	}))
	if listed {
		f.managed.Seed(guardProviderKind, modkit.ManagedRow{Handle: handle, ID: coreID})
	}
	return id, coreID, p
}

func TestGuardIgnoresUnmarkedArtifact(t *testing.T) {
	f := newGuardFixture(t)

	require.NoError(t, f.guard.RequireEditable(context.Background(), f.ouID, uuid.New()))

	assert.Zero(t, f.managed.ListCalls, "an unmarked artifact needs no core read")
}

func TestGuardRefusesImportedProvider(t *testing.T) {
	f := newGuardFixture(t)
	id, _, _ := f.importedProvider(t, "openai", true)

	err := f.guard.RequireEditable(context.Background(), f.ouID, id)

	require.ErrorIs(t, err, gwerr.ErrArtifactReadOnly)
	imported, err := f.guard.Imported(context.Background(), f.ouID, id)
	require.NoError(t, err)
	assert.True(t, imported)
}

func TestGuardDetachedProviderCleansUp(t *testing.T) {
	f := newGuardFixture(t)
	id, coreID, p := f.importedProvider(t, "openai", false)

	require.NoError(t, f.guard.RequireEditable(context.Background(), f.ouID, id))

	mark, err := f.imports.Mark(context.Background(), nil, f.ouID, id)
	require.NoError(t, err)
	assert.Nil(t, mark, "the mark is gone")
	assert.Zero(t, statusRows(t, p), "the import placement is gone")
	claim, err := f.imports.Claim(context.Background(), nil, f.ouID, gwmodels.CoreKindProvider, "openai")
	require.NoError(t, err)
	require.NotNil(t, claim)
	assert.True(t, claim.Detached)
	assert.Equal(t, coreID, claim.CoreID)
}

func TestGuardMarkWithoutCoreKindIsImported(t *testing.T) {
	f := newGuardFixture(t)
	gdb := db.GetDB()
	id := uuid.New()
	require.NoError(t, gwrepo.NewArtifactRepo(gdb, gwtest.NewSecrets()).Create(gdb, &gwmodels.Artifact{
		UUID: id, Handle: "p", Name: "p", Version: "v1.0", Kind: gwmodels.KindLLMProxy, OUID: f.ouID,
	}))
	require.NoError(t, f.imports.MarkImported(context.Background(), nil, gwmodels.ImportedArtifact{
		ArtifactUUID: id, OUID: f.ouID, SourceLabel: "gw",
	}))

	require.ErrorIs(t, f.guard.RequireEditable(context.Background(), f.ouID, id), gwerr.ErrArtifactReadOnly)
	assert.Zero(t, f.managed.ListCalls)
}

func TestGuardTemplate(t *testing.T) {
	f := newGuardFixture(t)
	ctx := context.Background()
	coreID := uuid.NewString()
	require.NoError(t, f.imports.PutClaim(ctx, nil, gwmodels.ImportClaim{
		OUID: f.ouID, Kind: gwmodels.CoreKindTemplate, Handle: "custom", CoreID: coreID,
	}))
	f.managed.Seed(guardTemplateKind, modkit.ManagedRow{Handle: "custom", ID: coreID})

	require.ErrorIs(t, f.guard.RequireTemplateEditable(ctx, f.ouID, "custom"), gwerr.ErrArtifactReadOnly)

	require.NoError(t, f.guard.RequireTemplateEditable(ctx, f.ouID, "unclaimed"), "a template the module never imported")

	require.NoError(t, f.managed.Do(ctx, func(_ context.Context, u modkit.ManagedTx) error {
		return u.Detach(guardTemplateKind, "custom")
	}))
	require.NoError(t, f.guard.RequireTemplateEditable(ctx, f.ouID, "custom"))
	claim, err := f.imports.Claim(ctx, nil, f.ouID, gwmodels.CoreKindTemplate, "custom")
	require.NoError(t, err)
	require.NotNil(t, claim)
	assert.True(t, claim.Detached)
	require.NoError(t, f.guard.RequireTemplateEditable(ctx, f.ouID, "custom"), "a detached claim stays editable")
}

func TestStillImportedDropsDetachedWithoutWriting(t *testing.T) {
	f := newGuardFixture(t)
	ctx := context.Background()
	live, _, _ := f.importedProvider(t, "live", true)
	gone, _, gonePlacement := f.importedProvider(t, "gone", false)
	marks := map[uuid.UUID]gwmodels.ImportedArtifact{}
	for _, id := range []uuid.UUID{live, gone} {
		m, err := f.imports.Mark(ctx, nil, f.ouID, id)
		require.NoError(t, err)
		require.NotNil(t, m)
		marks[id] = *m
	}
	f.managed.ListCalls = 0

	kept, err := f.guard.StillImported(ctx, f.ouID, marks)

	require.NoError(t, err)
	assert.Len(t, kept, 1)
	assert.Contains(t, kept, live)
	assert.Equal(t, 1, f.managed.ListCalls, "one List per core kind")
	mark, err := f.imports.Mark(ctx, nil, f.ouID, gone)
	require.NoError(t, err)
	assert.NotNil(t, mark, "nothing is written")
	assert.EqualValues(t, 1, statusRows(t, gonePlacement))
}

type failingLister struct{}

func (failingLister) List(context.Context, string) ([]modkit.ManagedRow, error) {
	return nil, assert.AnError
}

func TestGuardListFailureLeavesTheImport(t *testing.T) {
	f := newGuardFixture(t)
	ctx := context.Background()
	id, _, p := f.importedProvider(t, "openai", true)
	guard := NewImportGuard(db.GetDB(), f.imports, f.deployments, failingLister{})

	err := guard.RequireEditable(ctx, f.ouID, id)

	require.ErrorIs(t, err, assert.AnError)
	mark, err := f.imports.Mark(ctx, nil, f.ouID, id)
	require.NoError(t, err)
	assert.NotNil(t, mark, "the mark stays")
	assert.EqualValues(t, 1, statusRows(t, p), "the placement stays")
	claim, err := f.imports.Claim(ctx, nil, f.ouID, gwmodels.CoreKindProvider, "openai")
	require.NoError(t, err)
	require.NotNil(t, claim)
	assert.False(t, claim.Detached)
}

func TestRequireEditableLoaded(t *testing.T) {
	f := newGuardFixture(t)
	svc := NewLLMProviderService(nil, nil, nil, nil, nil, nil, nil, nil, nil).WithImportGuard(f.guard)
	imported, _, _ := f.importedProvider(t, "imported", true)
	detached, _, p := f.importedProvider(t, "detached", false)
	ctx := context.Background()

	require.ErrorIs(t, svc.RequireEditableLoaded(ctx, f.ouID, &gwmodels.LLMProvider{UUID: imported}), gwerr.ErrArtifactReadOnly)
	require.NoError(t, svc.RequireEditableLoaded(ctx, f.ouID, &gwmodels.LLMProvider{UUID: detached}))
	assert.Zero(t, statusRows(t, p), "the detached import's placement is gone before the caller reads placements")
	require.NoError(t, svc.RequireEditableLoaded(ctx, f.ouID, nil))
}
