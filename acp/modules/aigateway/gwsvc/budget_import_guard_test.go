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
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/db"
	"github.com/wso2/agent-manager/acp/modkit"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/acp/pkg/apiv1"
	"github.com/wso2/agent-manager/acp/pkg/httpx"
)

// importedGuardFixture is a budget service over the real repositories, with one budget the
// gateway made.
type importedGuardFixture struct {
	*budgetImportFixture
	svc           BudgetService
	sender        *recordingSender
	channelAccess bool
	// shownKeys are the API key names the caller is shown; none by default.
	shownKeys []string
}

func newImportedGuardFixture(t *testing.T) *importedGuardFixture {
	t.Helper()
	f := &importedGuardFixture{budgetImportFixture: newBudgetImportFixture(t), sender: &recordingSender{}, channelAccess: true}
	gdb := db.GetDB()
	perms := NewPermissions()
	perms.Use(func(_ context.Context, perm string) bool {
		return (perm == "events:read" && f.channelAccess) || (perm == "llm_provider_gateway:api_key_manage" && len(f.shownKeys) > 0)
	})
	apiKeys := &gwrepomocks.APIKeyRepositoryMock{
		ListPermanentByArtifactKindsFunc: func(string, []string) ([]gwmodels.StoredAPIKey, error) {
			out := make([]gwmodels.StoredAPIKey, len(f.shownKeys))
			for i, n := range f.shownKeys {
				out[i] = gwmodels.StoredAPIKey{Name: n}
			}
			return out, nil
		},
	}
	core := &gwtest.Core{GetOrgFunc: func(_ context.Context, id string) (modkit.Org, error) {
		return modkit.Org{ID: id, Handle: "acme"}, nil
	}}
	f.svc = NewBudgetService(f.budgets, f.imports, gwrepo.NewGatewayRepo(gdb), &gwrepomocks.ArtifactRepositoryMock{},
		apiKeys, core, f.sender, gwrepo.NewBudgetUsageRepository(gdb), nil, perms)
	return f
}

// importBudget has the gateway push the budget, with no filter and three exemptions: a
// project and two API keys.
func (f *importedGuardFixture) importBudget(t *testing.T, name string, labels []string) *gwmodels.Budget {
	t.Helper()
	return f.importWithExemptions(t, name, labels, [][2]string{{"project", "ops"}, {"apiKey", "key-1"}, {"apiKey", "key-2"}})
}

// importWithExemptions has the gateway push the budget with the exemptions given as type and id, in order.
func (f *importedGuardFixture) importWithExemptions(t *testing.T, name string, labels []string, exemptions [][2]string) *gwmodels.Budget {
	t.Helper()
	it := budgetImportItem(t, name, budgetImportTime(), nil)
	it.Configuration = pushedBudgetConfig(t, name, labels, func(spec map[string]any) {
		spec["filters"] = []any{}
		list := []any{}
		for _, e := range exemptions {
			list = append(list, map[string]any{"type": e[0], "id": e[1]})
		}
		spec["exemptions"] = list
	})
	requireBudgetImported(t, f.run(it), it)
	return f.budget(t, name)
}

// kind is the budget as the API returns it, ready to send back.
func (f *importedGuardFixture) kind(t *testing.T, name string) apiv1.Budget {
	t.Helper()
	got, err := f.svc.Get(context.Background(), f.ouID, name)
	require.NoError(t, err)
	kind := *got
	kind.Status = nil
	return kind
}

func requireBudgetCode(t *testing.T, err error, code, field string) *BudgetError {
	t.Helper()
	var be *BudgetError
	require.True(t, errors.As(err, &be), "want a budget error, got %v", err)
	assert.Equal(t, code, be.Code)
	assert.Equal(t, field, be.Field)
	return be
}

func TestImportedBudgetEditsThreeFields(t *testing.T) {
	f := newImportedGuardFixture(t)
	b := f.importBudget(t, "team-a", nil)
	kind := f.kind(t, "team-a")
	name, desc := "Team A", "Shared by the gateways"
	kind.Spec.DisplayName, kind.Spec.Description = &name, &desc
	kind.Spec.Warnings = &apiv1.BudgetWarnings{Thresholds: []int32{50, 80}, Channels: []string{"ops-mail"}}

	got, err := f.svc.Update(context.Background(), f.ouID, "team-a", kind)

	require.NoError(t, err)
	require.NotNil(t, got.Spec.DisplayName)
	assert.Equal(t, "Team A", *got.Spec.DisplayName)
	stored := f.budget(t, "team-a")
	assert.Equal(t, "Team A", stored.Configuration.DisplayName)
	require.NotNil(t, stored.Configuration.Description)
	assert.Equal(t, desc, *stored.Configuration.Description)
	require.NotNil(t, stored.Configuration.Warnings)
	assert.Equal(t, []int32{50, 80}, stored.Configuration.Warnings.Thresholds)
	assert.Equal(t, gwmodels.BudgetOriginGateway, stored.Origin)
	assert.Equal(t, b.Configuration.Limit, stored.Configuration.Limit, "gateway fields stay")
	assert.Empty(t, f.sender.sent, "nothing goes to the gateways")
}

func TestImportedBudgetLockedFields(t *testing.T) {
	inactive := "inactive"
	allow := "allow"
	tests := []struct {
		name  string
		field string
		edit  func(k *apiv1.Budget)
	}{
		{"status", "spec.status", func(k *apiv1.Budget) { k.Spec.Status = &inactive }},
		{"amount", "spec.limit.amount", func(k *apiv1.Budget) { k.Spec.Limit.Amount = "400" }},
		{"action", "spec.limit.action", func(k *apiv1.Budget) { k.Spec.Limit.Action = allow; k.Spec.Limit.BlockAt = nil }},
		{"blockAt", "spec.limit.blockAt", func(k *apiv1.Budget) { v := int32(50); k.Spec.Limit.BlockAt = &v }},
		{"exemptions", "spec.exemptions", func(k *apiv1.Budget) { k.Spec.Exemptions = []apiv1.BudgetExemption{} }},
		{"labels", "metadata.labels", func(k *apiv1.Budget) { k.Metadata.Labels = []string{"other"} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newImportedGuardFixture(t)
			f.importBudget(t, "team-a", []string{"finance"})
			kind := f.kind(t, "team-a")
			tt.edit(&kind)

			_, err := f.svc.Update(context.Background(), f.ouID, "team-a", kind)

			be := requireBudgetCode(t, err, gwerr.ErrCodeArtifactReadOnly, tt.field)
			assert.ErrorIs(t, err, gwerr.ErrArtifactReadOnly)
			assert.Contains(t, be.Message, "ACP")
			assert.Empty(t, f.sender.sent)
		})
	}
}

func TestImportedBudgetHiddenKeysNotAChange(t *testing.T) {
	f := newImportedGuardFixture(t)
	f.importBudget(t, "team-a", nil)
	// The caller is shown no API key: both read back as one "Other keys" exemption.
	kind := f.kind(t, "team-a")
	require.Len(t, kind.Spec.Exemptions, 2)
	require.NotNil(t, kind.Spec.Exemptions[1].Id)
	assert.Equal(t, otherKeys, *kind.Spec.Exemptions[1].Id)
	desc := "edited"
	kind.Spec.Description = &desc

	_, err := f.svc.Update(context.Background(), f.ouID, "team-a", kind)

	require.NoError(t, err)
	stored := f.budget(t, "team-a")
	require.Len(t, stored.Configuration.Exemptions, 3, "the hidden keys are kept")
	assert.Equal(t, "key-1", *stored.Configuration.Exemptions[1].ID)
	assert.Equal(t, "key-2", *stored.Configuration.Exemptions[2].ID)
	assert.Equal(t, "edited", *stored.Configuration.Description)
}

// pushAfterGet is a budget repository whose Get is followed by a gateway push, as when one
// lands between an update's read and its write.
type pushAfterGet struct {
	gwrepo.BudgetRepository
	push func(read *gwmodels.Budget)
}

func (r *pushAfterGet) Get(ctx context.Context, ouID, name string) (*gwmodels.Budget, error) {
	b, err := r.BudgetRepository.Get(ctx, ouID, name)
	if err == nil && r.push != nil {
		read := *b
		r.push(&read)
	}
	return b, err
}

// requireDescriptionEditSaves sends the budget back from the caller's view with a new description
// and asserts it saves with the stored exemptions (typ:id, in order) unchanged.
func (f *importedGuardFixture) requireDescriptionEditSaves(t *testing.T, name string, want []string) {
	t.Helper()
	kind := f.kind(t, name)
	desc := "edited"
	kind.Spec.Description = &desc

	_, err := f.svc.Update(context.Background(), f.ouID, name, kind)

	require.NoError(t, err)
	stored := f.budget(t, name)
	require.NotNil(t, stored.Configuration.Description)
	assert.Equal(t, "edited", *stored.Configuration.Description)
	got := []string{}
	for _, e := range stored.Configuration.Exemptions {
		got = append(got, e.Type+":"+*e.ID)
	}
	assert.Equal(t, want, got)
}

func TestImportedBudgetInterleavedHiddenKeysNotAChange(t *testing.T) {
	f := newImportedGuardFixture(t)
	f.importWithExemptions(t, "team-a", nil, [][2]string{{"apiKey", "k1"}, {"project", "ops"}, {"apiKey", "k2"}})

	f.requireDescriptionEditSaves(t, "team-a", []string{"apiKey:k1", "project:ops", "apiKey:k2"})
}

func TestImportedBudgetMixedVisibilityKeysNotAChange(t *testing.T) {
	f := newImportedGuardFixture(t)
	f.shownKeys = []string{"shown"}
	f.importWithExemptions(t, "team-a", nil, [][2]string{{"apiKey", "hidden1"}, {"apiKey", "shown"}, {"apiKey", "hidden2"}})
	kind := f.kind(t, "team-a")
	require.Len(t, kind.Spec.Exemptions, 2, "the hidden keys read as one entry")

	f.requireDescriptionEditSaves(t, "team-a", []string{"apiKey:hidden1", "apiKey:shown", "apiKey:hidden2"})
}

func TestImportedBudgetEditKeepsGatewayFields(t *testing.T) {
	f := newImportedGuardFixture(t)
	f.importBudget(t, "team-a", nil)
	kind := f.kind(t, "team-a")
	repo := &pushAfterGet{BudgetRepository: f.budgets}
	f.svc = NewBudgetService(repo, f.imports, gwrepo.NewGatewayRepo(db.GetDB()), &gwrepomocks.ArtifactRepositoryMock{},
		nil, &gwtest.Core{GetOrgFunc: func(_ context.Context, id string) (modkit.Org, error) {
			return modkit.Org{ID: id, Handle: "acme"}, nil
		}}, f.sender, gwrepo.NewBudgetUsageRepository(db.GetDB()), nil, NewPermissions())
	repo.push = func(read *gwmodels.Budget) {
		read.Configuration.Limit.Amount = "250"
		require.NoError(t, db.GetDB().Transaction(func(tx *gorm.DB) error {
			return f.budgets.UpdateInTx(context.Background(), tx, read)
		}))
		repo.push = nil
	}
	name := "Renamed"
	kind.Spec.DisplayName = &name

	saved, err := f.svc.Update(context.Background(), f.ouID, "team-a", kind)

	require.NoError(t, err)
	got := f.budget(t, "team-a")
	assert.Equal(t, "Renamed", got.Configuration.DisplayName)
	assert.Equal(t, "250", got.Configuration.Limit.Amount, "the newer gateway amount stays")
	require.NotNil(t, saved.Spec.DisplayName)
	assert.Equal(t, "Renamed", *saved.Spec.DisplayName)
	assert.Equal(t, "250", saved.Spec.Limit.Amount, "the answer shows the stored amount")
}

func TestImportedBudgetDeleteWhileOnGateway(t *testing.T) {
	f := newImportedGuardFixture(t)
	b := f.importBudget(t, "team-a", nil)
	second := gwtest.Gateway(t, db.GetDB(), f.ouID, gwmodels.GatewayRoleEgress)
	require.NoError(t, f.imports.PutBudgetCopy(context.Background(), nil, gwmodels.ImportedBudgetCopy{
		BudgetID: b.ID, GatewayID: second.UUID, OrgID: f.ouID, DPID: uuid.NewString(), Revision: 1,
	}))

	err := f.svc.Delete(context.Background(), f.ouID, "team-a")

	be := requireBudgetCode(t, err, gwerr.ErrCodeArtifactDeployed, "")
	assert.ErrorIs(t, err, gwerr.ErrArtifactDeployed)
	want := []string{f.gateway.Name, second.Name}
	if want[0] > want[1] {
		want[0], want[1] = want[1], want[0]
	}
	assert.Contains(t, be.Message, "still on gateway "+strings.Join(want, ", "))
	assert.Equal(t, 1, f.count(t), "the budget stays")
}

func TestImportedBudgetDeleteAfterRemoval(t *testing.T) {
	f := newImportedGuardFixture(t)
	b := f.importBudget(t, "team-a", nil)
	second := gwtest.Gateway(t, db.GetDB(), f.ouID, gwmodels.GatewayRoleEgress)
	require.NoError(t, f.imports.PutBudgetCopy(context.Background(), nil, gwmodels.ImportedBudgetCopy{
		BudgetID: b.ID, GatewayID: second.UUID, OrgID: f.ouID, DPID: uuid.NewString(), Revision: 1,
	}))
	// One copy is removed by its gateway, the other goes with its gateway.
	removed, err := f.imports.RemoveBudgetCopy(context.Background(), nil, f.ouID, b.ID, f.gateway.UUID, 1, budgetImportTime())
	require.NoError(t, err)
	require.True(t, removed)
	require.NoError(t, gwrepo.NewGatewayRepo(db.GetDB()).Delete(second.UUID.String(), f.ouID))

	require.NoError(t, f.svc.Delete(context.Background(), f.ouID, "team-a"))

	assert.Equal(t, 0, f.count(t))
	assert.Empty(t, f.sender.sent, "no event for a budget the gateways made")
}

// pushAfterCopiesCheck is an import repository whose first read of the copies outside a transaction is followed by a
// gateway push, as when one lands between a delete's check and its lock.
type pushAfterCopiesCheck struct {
	gwrepo.GatewayImportRepository
	push func()
}

func (r *pushAfterCopiesCheck) BudgetCopies(
	ctx context.Context, tx *gorm.DB, ouID string, ids []uuid.UUID,
) (map[uuid.UUID][]gwmodels.ImportedBudgetCopy, error) {
	copies, err := r.GatewayImportRepository.BudgetCopies(ctx, tx, ouID, ids)
	if push := r.push; err == nil && tx == nil && push != nil {
		r.push = nil
		push()
	}
	return copies, err
}

// countedBudgetLocks counts the budget locks taken.
type countedBudgetLocks struct {
	gwrepo.BudgetRepository
	locks int
}

func (r *countedBudgetLocks) GetForUpdate(ctx context.Context, tx *gorm.DB, ouID, name string) (*gwmodels.Budget, error) {
	r.locks++
	return r.BudgetRepository.GetForUpdate(ctx, tx, ouID, name)
}

func TestImportedBudgetDeleteRechecksUnderTheLock(t *testing.T) {
	f := newImportedGuardFixture(t)
	ctx := context.Background()
	b := f.importBudget(t, "team-a", nil)
	removedAt := time.Now().UTC().Add(-30 * time.Minute)
	removed, err := f.imports.RemoveBudgetCopy(ctx, nil, f.ouID, b.ID, f.gateway.UUID, removedAt.UnixMicro(), removedAt)
	require.NoError(t, err)
	require.True(t, removed)
	again := budgetImportItem(t, "team-a", removedAt.Add(time.Minute), func(spec map[string]any) {
		spec["filters"] = []any{}
		spec["exemptions"] = []any{
			map[string]any{"type": "project", "id": "ops"},
			map[string]any{"type": "apiKey", "id": "key-1"},
			map[string]any{"type": "apiKey", "id": "key-2"},
		}
	})
	imports := &pushAfterCopiesCheck{GatewayImportRepository: f.imports, push: func() {
		requireBudgetImported(t, f.run(again), again)
	}}
	budgets := &countedBudgetLocks{BudgetRepository: f.budgets}
	svc := NewBudgetService(budgets, imports, gwrepo.NewGatewayRepo(db.GetDB()), &gwrepomocks.ArtifactRepositoryMock{},
		nil, &gwtest.Core{GetOrgFunc: func(_ context.Context, id string) (modkit.Org, error) {
			return modkit.Org{ID: id, Handle: "acme"}, nil
		}}, f.sender, gwrepo.NewBudgetUsageRepository(db.GetDB()), nil, NewPermissions())

	err = svc.Delete(ctx, f.ouID, "team-a")

	be := requireBudgetCode(t, err, gwerr.ErrCodeArtifactDeployed, "")
	assert.Contains(t, be.Message, "still on gateway "+f.gateway.Name)
	assert.Equal(t, 1, budgets.locks)
	assert.Equal(t, 1, f.count(t), "the budget the gateway pushed again stays")

	removedAt = removedAt.Add(2 * time.Minute)
	removed, err = f.imports.RemoveBudgetCopy(ctx, nil, f.ouID, b.ID, f.gateway.UUID, removedAt.UnixMicro(), removedAt)
	require.NoError(t, err)
	require.True(t, removed)
	require.NoError(t, svc.Delete(ctx, f.ouID, "team-a"))
	assert.Equal(t, 2, budgets.locks)
	assert.Equal(t, 0, f.count(t))
}

// A budget of the same name made after the delete's first check is a different budget: the delete leaves it.
func TestImportedBudgetDeleteLeavesAReplacement(t *testing.T) {
	f := newImportedGuardFixture(t)
	ctx := context.Background()
	b := f.importBudget(t, "team-a", nil)
	removedAt := time.Now().UTC().Add(-30 * time.Minute)
	removed, err := f.imports.RemoveBudgetCopy(ctx, nil, f.ouID, b.ID, f.gateway.UUID, removedAt.UnixMicro(), removedAt)
	require.NoError(t, err)
	require.True(t, removed)
	again := budgetImportItem(t, "team-a", removedAt.Add(time.Minute), nil)
	imports := &pushAfterCopiesCheck{GatewayImportRepository: f.imports, push: func() {
		require.NoError(t, f.budgets.Delete(ctx, f.ouID, "team-a"))
		requireBudgetImported(t, f.run(again), again)
	}}
	svc := NewBudgetService(f.budgets, imports, gwrepo.NewGatewayRepo(db.GetDB()), &gwrepomocks.ArtifactRepositoryMock{},
		nil, &gwtest.Core{GetOrgFunc: func(_ context.Context, id string) (modkit.Org, error) {
			return modkit.Org{ID: id, Handle: "acme"}, nil
		}}, f.sender, gwrepo.NewBudgetUsageRepository(db.GetDB()), nil, NewPermissions())

	err = svc.Delete(ctx, f.ouID, "team-a")

	requireBudgetCode(t, err, gwerr.ErrCodeBudgetNotFound, "")
	got, err := f.budgets.Get(ctx, f.ouID, "team-a")
	require.NoError(t, err, "the new budget stays")
	assert.NotEqual(t, b.ID, got.ID)
}

func TestCSVUpdateOfImportedBudgetRefused(t *testing.T) {
	f := newImportedGuardFixture(t)
	f.importBudget(t, "team-a", nil)
	csv := "name,amount,period,action\nteam-a,500,month,block\nfresh,100,month,block\n"

	result, err := f.svc.Import(context.Background(), f.ouID, "alice", strings.NewReader(csv), true, OnExistingUpdate)

	require.NoError(t, err)
	require.Len(t, result.Results, 2)
	require.Len(t, result.Results[0].Errors, 1)
	e := result.Results[0].Errors[0]
	assert.Equal(t, gwerr.ErrCodeArtifactReadOnly, e.Code)
	require.NotNil(t, e.Column)
	assert.Equal(t, csvName, *e.Column)
	assert.Contains(t, e.Message, "ACP")
	assert.Empty(t, result.Results[1].Errors)
	require.NotNil(t, result.Results[1].Action)
	assert.Equal(t, importCreate, *result.Results[1].Action)
	assert.Equal(t, int32(1), result.Summary.Error)
	assert.Equal(t, int32(1), result.Summary.Created)
}

func TestWarningChannelsStillChecked(t *testing.T) {
	f := newImportedGuardFixture(t)
	f.importBudget(t, "team-a", nil)
	f.channelAccess = false
	kind := f.kind(t, "team-a")
	kind.Spec.Warnings = &apiv1.BudgetWarnings{Thresholds: []int32{80}, Channels: []string{"ops-mail"}}

	_, err := f.svc.Update(context.Background(), f.ouID, "team-a", kind)

	assert.ErrorIs(t, err, httpx.ErrForbidden)
	assert.Nil(t, f.budget(t, "team-a").Configuration.Warnings)
}
