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
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconv"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

// countingImports counts the BudgetCopies calls.
type countingImports struct {
	gwrepo.GatewayImportRepository
	copies int
}

func (c *countingImports) BudgetCopies(ctx context.Context, tx *gorm.DB, ouID string, ids []uuid.UUID) (map[uuid.UUID][]gwmodels.ImportedBudgetCopy, error) {
	c.copies++
	return c.GatewayImportRepository.BudgetCopies(ctx, tx, ouID, ids)
}

// countingGateways counts the gateway reads.
type countingGateways struct {
	gwrepo.GatewayRepository
	reads int
}

func (c *countingGateways) GetByUUID(id string) (*gwmodels.Gateway, error) {
	c.reads++
	return c.GatewayRepository.GetByUUID(id)
}

func (c *countingGateways) GetByOrganizationID(ctx context.Context, ouID string) ([]*gwmodels.Gateway, error) {
	c.reads++
	return c.GatewayRepository.GetByOrganizationID(ctx, ouID)
}

func TestImportedBudgetStatus(t *testing.T) {
	f := newImportedGuardFixture(t)
	gw2 := f.otherGateway(t)
	at := budgetImportTime()
	it1, it2 := budgetImportItem(t, "team-a", at, nil), budgetImportItem(t, "team-a", at, nil)
	id := uuid.MustParse(requireBudgetImported(t, f.run(it1), it1))
	requireBudgetImported(t, f.runOn(gw2, it2), it2)

	got, err := f.svc.Get(context.Background(), f.ouID, "team-a")

	require.NoError(t, err)
	require.NotNil(t, got.Status)
	m := got.Status.Managed
	require.NotNil(t, m)
	assert.Equal(t, gwperm.Module, m.Manager)
	assert.Equal(t, gwconv.ManagedDisplayName, m.ManagerDisplayName)
	assert.True(t, m.ManagerActive)
	assert.Equal(t, []string{"spec.displayName", "spec.description", "spec.warnings"}, m.EditableFields)
	names := []string{f.gateway.Name, gw2.Name}
	slices.Sort(names)
	assert.Equal(t, names[0]+", "+names[1], m.SourceLabel)
	require.Len(t, got.Status.Gateways, 2)
	for i, g := range got.Status.Gateways {
		assert.Equal(t, names[i], g.Name)
		assert.False(t, g.Removed)
	}

	// One gateway deletes its copy; it stays listed, flagged.
	_, err = f.imports.RemoveBudgetCopy(context.Background(), nil, f.ouID, id, gw2.UUID, at.UnixMicro(), at.Add(time.Minute))
	require.NoError(t, err)
	got, err = f.svc.Get(context.Background(), f.ouID, "team-a")
	require.NoError(t, err)
	assert.Equal(t, f.gateway.Name, got.Status.Managed.SourceLabel)
	removed := map[string]bool{}
	for _, g := range got.Status.Gateways {
		removed[g.Name] = g.Removed
	}
	assert.Equal(t, map[string]bool{f.gateway.Name: false, gw2.Name: true}, removed)

	// Once none holds a copy, the label is the gateway whose copy went last.
	_, err = f.imports.RemoveBudgetCopy(context.Background(), nil, f.ouID, id, f.gateway.UUID, at.UnixMicro(), at.Add(2*time.Minute))
	require.NoError(t, err)
	got, err = f.svc.Get(context.Background(), f.ouID, "team-a")
	require.NoError(t, err)
	assert.Equal(t, f.gateway.Name, got.Status.Managed.SourceLabel)
	require.Len(t, got.Status.Gateways, 2)
	for _, g := range got.Status.Gateways {
		assert.True(t, g.Removed)
	}
}

func TestConsoleBudgetHasNoManaged(t *testing.T) {
	f := newImportedGuardFixture(t)
	f.importWithExemptions(t, "team-a", nil, nil)
	kind := f.kind(t, "team-a")
	kind.Metadata.Name = "console-b"
	key := "console-b-key"
	kind.Spec.BudgetKey = &key

	created, err := f.svc.Create(context.Background(), f.ouID, "alice", kind)
	require.NoError(t, err)
	got, err := f.svc.Get(context.Background(), f.ouID, "console-b")
	require.NoError(t, err)

	for _, b := range []*apiv1.Budget{created, got} {
		require.NotNil(t, b.Status)
		assert.Nil(t, b.Status.Managed)
		assert.Nil(t, b.Status.Gateways)
	}
}

func TestBudgetListOneCopiesQuery(t *testing.T) {
	f := newImportedGuardFixture(t)
	for i := 0; i < 50; i++ {
		name := fmt.Sprintf("team-%02d", i)
		it := budgetImportItem(t, name, budgetImportTime(), nil)
		requireBudgetImported(t, f.run(it), it)
	}
	imports := &countingImports{GatewayImportRepository: f.imports}
	gateways := &countingGateways{GatewayRepository: gwrepo.NewGatewayRepo(db.GetDB())}
	core := &gwtest.Core{GetOrgFunc: func(_ context.Context, id string) (modkit.Org, error) {
		return modkit.Org{ID: id, Handle: "acme"}, nil
	}}
	svc := NewBudgetService(f.budgets, imports, gateways, &gwrepomocks.ArtifactRepositoryMock{},
		&gwrepomocks.APIKeyRepositoryMock{}, core, f.sender, gwrepo.NewBudgetUsageRepository(db.GetDB()), nil, NewPermissions())

	page, err := svc.List(context.Background(), f.ouID, nil, nil, "", "", 50, 0)

	require.NoError(t, err)
	require.Len(t, page.Budgets, 50)
	assert.Equal(t, 1, imports.copies, "one BudgetCopies call for the page")
	assert.Equal(t, 1, gateways.reads, "one gateway lookup for the page")
	for _, b := range page.Budgets {
		require.NotNil(t, b.Status.Managed)
		assert.Equal(t, f.gateway.Name, b.Status.Managed.SourceLabel)
		require.Len(t, b.Status.Gateways, 1)
	}
}
