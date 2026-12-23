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
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/modkit"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/acp/pkg/dbx"
)

// BudgetRepository stores budgets. Names are unique in the organization. Read budgets carry
// their organization's handle, from the core.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg gwrepomocks -out gwrepomocks/budget_repository_mock.go . BudgetRepository:BudgetRepositoryMock
type BudgetRepository interface {
	// CreateForControlPlane creates a control-plane budget named name. budget.ID is set
	// when nil, and Name and the timestamps are filled in. It returns
	// gwerr.ErrBudgetAlreadyExists when another budget holds the name.
	CreateForControlPlane(ctx context.Context, budget *gwmodels.Budget, name string) error
	// CreateManyForControlPlane creates control-plane budgets and updates others in one
	// transaction, all or none: budgets[i] is named names[i]; updates replace stored
	// budgets' configurations, as Update does. When a name is held by another budget
	// nothing is saved and the error is a *BudgetNameTakenError naming it.
	CreateManyForControlPlane(ctx context.Context, budgets []*gwmodels.Budget, names []string, updates []*gwmodels.Budget) error
	// CreateFromGateway creates, in tx, the budget a gateway made, under its Name and Key as given, with origin
	// gateway_api. A name another budget holds is a *BudgetNameTakenError and a key it holds a *BudgetKeyTakenError;
	// both unwrap to gwerr.ErrBudgetAlreadyExists.
	CreateFromGateway(ctx context.Context, tx *gorm.DB, budget *gwmodels.Budget) error
	// GetForUpdate returns the organization's budget named name, locked for the rest of tx, or
	// gwerr.ErrBudgetNotFound. Its OrgName is left empty.
	GetForUpdate(ctx context.Context, tx *gorm.DB, ouID, name string) (*gwmodels.Budget, error)
	// UpdateInTx replaces a budget's configuration and touches its updated_at, as Update does, in tx.
	UpdateInTx(ctx context.Context, tx *gorm.DB, budget *gwmodels.Budget) error
	// TakenNames returns which of names another budget of the organization holds.
	TakenNames(ctx context.Context, ouID string, names []string) ([]string, error)
	// Get returns the organization's budget named name, or gwerr.ErrBudgetNotFound.
	Get(ctx context.Context, ouID, name string) (*gwmodels.Budget, error)
	// Update replaces a budget's configuration and touches its updated_at.
	Update(ctx context.Context, budget *gwmodels.Budget) error
	// UpdateLocalFields replaces only the display name, description and warnings of the budget and touches its
	// updated_at; the gateways' fields are not written. The budget's configuration is then read back as stored,
	// with any gateway push since the caller's read. It returns gwerr.ErrBudgetNotFound when no budget has the ID.
	UpdateLocalFields(ctx context.Context, ouID string, budget *gwmodels.Budget) error
	// Delete deletes the organization's budget named name, or returns
	// gwerr.ErrBudgetNotFound.
	Delete(ctx context.Context, ouID, name string) error
	// DeleteInTx deletes the organization's budget named name in tx, as Delete does.
	DeleteInTx(ctx context.Context, tx *gorm.DB, ouID, name string) error
	// Transaction runs fn in one transaction, for the *InTx and GetForUpdate calls that must commit together.
	Transaction(ctx context.Context, fn func(tx *gorm.DB) error) error
	// List returns the organization's budgets, ordered by name.
	List(ctx context.Context, ouID string) ([]gwmodels.Budget, error)
}

// BudgetOwners looks up the handle of the organization that owns a budget: the core's,
// which the module cannot join.
type BudgetOwners interface {
	GetOrg(ctx context.Context, orgID string) (modkit.Org, error)
}

type budgetRepository struct {
	db     *gorm.DB
	owners BudgetOwners
}

// NewBudgetRepository creates a BudgetRepository. owners, when not nil, fills in the
// organization's handle of the budgets it reads.
func NewBudgetRepository(db *gorm.DB, owners BudgetOwners) BudgetRepository {
	return &budgetRepository{db: db, owners: owners}
}

// BudgetNameTakenError is a budget name another budget of the organization holds.
type BudgetNameTakenError struct{ Name string }

func (e *BudgetNameTakenError) Error() string { return fmt.Sprintf("budget name %q is taken", e.Name) }

// Unwrap makes it gwerr.ErrBudgetAlreadyExists.
func (e *BudgetNameTakenError) Unwrap() error { return gwerr.ErrBudgetAlreadyExists }

// BudgetKeyTakenError is a budget key another budget of the organization holds.
type BudgetKeyTakenError struct{ Key string }

func (e *BudgetKeyTakenError) Error() string { return fmt.Sprintf("budget key %q is taken", e.Key) }

// Unwrap makes it gwerr.ErrBudgetAlreadyExists.
func (e *BudgetKeyTakenError) Unwrap() error { return gwerr.ErrBudgetAlreadyExists }

func (r *budgetRepository) CreateForControlPlane(ctx context.Context, budget *gwmodels.Budget, name string) error {
	if budget.OrgID == "" {
		return errNoOrganization
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return createControlPlaneBudget(tx, budget, name)
	})
}

func (r *budgetRepository) CreateManyForControlPlane(ctx context.Context, budgets []*gwmodels.Budget, names []string, updates []*gwmodels.Budget) error {
	if len(budgets) != len(names) {
		return fmt.Errorf("got %d budgets and %d names", len(budgets), len(names))
	}
	for _, b := range slices.Concat(budgets, updates) {
		if b.OrgID == "" {
			return errNoOrganization
		}
	}
	// In name order, so two bulk creates of the same new names cannot each hold one the other waits for.
	order := make([]int, len(names))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int { return strings.Compare(names[a], names[b]) })
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, i := range order {
			if err := createControlPlaneBudget(tx, budgets[i], names[i]); err != nil {
				return err
			}
		}
		// In key order, the order recording usage locks budgets in, so the two cannot deadlock.
		ordered := slices.Clone(updates)
		slices.SortFunc(ordered, func(a, b *gwmodels.Budget) int { return slices.Compare(a.ID[:], b.ID[:]) })
		for _, b := range ordered {
			if err := updateBudget(tx, b); err != nil {
				return err
			}
		}
		return nil
	})
}

// createControlPlaneBudget creates a control-plane budget in tx.
func createControlPlaneBudget(tx *gorm.DB, budget *gwmodels.Budget, name string) error {
	return createBudgetRow(tx, budget, name, gwmodels.BudgetOriginControlPlane)
}

func (r *budgetRepository) CreateFromGateway(ctx context.Context, tx *gorm.DB, budget *gwmodels.Budget) error {
	if budget.OrgID == "" {
		return errNoOrganization
	}
	return createBudgetRow(tx.WithContext(ctx), budget, budget.Name, gwmodels.BudgetOriginGateway)
}

func (r *budgetRepository) GetForUpdate(ctx context.Context, tx *gorm.DB, ouID, name string) (*gwmodels.Budget, error) {
	if ouID == "" {
		return nil, errNoOrganization
	}
	tx = tx.WithContext(ctx)
	// Lock by updating first: SQL Server rejects FOR UPDATE.
	err := dbx.LockRow(tx, budgetRow{}.TableName(), "updated_at", "org_id = ? AND name = ?", ouID, name)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, gwerr.ErrBudgetNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to lock budget %q: %w", name, err)
	}
	var row budgetRow
	err = tx.Where("org_id = ? AND name = ?", ouID, name).Take(&row).Error
	if err != nil {
		return nil, fmt.Errorf("failed to get budget %q: %w", name, err)
	}
	// No owner lookup: it would wait for a second pool connection while this one holds the lock.
	b := row.budget()
	return &b, nil
}

func (r *budgetRepository) UpdateInTx(ctx context.Context, tx *gorm.DB, budget *gwmodels.Budget) error {
	if budget.OrgID == "" {
		return errNoOrganization
	}
	return updateBudget(tx.WithContext(ctx), budget)
}

// createBudgetRow inserts a budget of the origin in tx.
func createBudgetRow(tx *gorm.DB, budget *gwmodels.Budget, name string, origin gwmodels.BudgetOrigin) error {
	if budget.ID == uuid.Nil {
		budget.ID = uuid.Must(uuid.NewV7())
	}
	if budget.Key == "" {
		budget.Key = newBudgetKey(name)
	}
	now := dbx.Now()
	budget.Name = name // the stored kind is named after it
	budget.Origin = origin
	budget.CreatedAt, budget.UpdatedAt = now, now
	row := newBudgetRow(budget)
	inserted, err := dbx.InsertIfAbsent(tx, &row)
	if err != nil {
		return fmt.Errorf("failed to create budget %q: %w", name, err)
	}
	if !inserted {
		return budgetConflict(tx, budget, name)
	}
	return nil
}

// budgetConflict says which unique value a refused insert hit: the name when the
// organization has a budget with it, else the key.
func budgetConflict(tx *gorm.DB, budget *gwmodels.Budget, name string) error {
	var named int64
	if err := tx.Model(&budgetRow{}).Where("org_id = ? AND name = ?", budget.OrgID, name).Count(&named).Error; err != nil {
		return fmt.Errorf("failed to check budget name %q: %w", name, err)
	}
	if named > 0 {
		return &BudgetNameTakenError{Name: name}
	}
	return &BudgetKeyTakenError{Key: budget.Key}
}

func (r *budgetRepository) TakenNames(ctx context.Context, ouID string, names []string) ([]string, error) {
	if ouID == "" {
		return nil, errNoOrganization
	}
	taken := []string{}
	for _, chunk := range dbx.Chunks(names) {
		var found []string
		if err := r.db.WithContext(ctx).Model(&budgetRow{}).
			Where("org_id = ? AND name IN ?", ouID, chunk).Pluck("name", &found).Error; err != nil {
			return nil, fmt.Errorf("failed to check budget names: %w", err)
		}
		taken = append(taken, found...)
	}
	return taken, nil
}

// BudgetsUsing returns the names of the organization's budgets for which uses is true, in
// name order: what refuses deleting a provider they use. An organization
// has at most a few thousand budgets, so they are checked in code rather than with
// database-specific JSON queries.
func BudgetsUsing(tx *gorm.DB, ouID string, uses func(gwmodels.Budget) bool) ([]string, error) {
	var rows []budgetRow
	if err := tx.Where("org_id = ?", ouID).Order("name").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to read budgets: %w", err)
	}
	names := []string{}
	for _, b := range budgetsFromRows(rows) {
		if uses(b) {
			names = append(names, b.Name)
		}
	}
	return names, nil
}

// ChannelBudgets returns the names of the organization's budgets that send warnings to
// the channel, sorted: budgets name their channels by handle, so a channel they name is
// not deleted.
func ChannelBudgets(db *gorm.DB, ouID, handle string) ([]string, error) {
	return BudgetsUsing(db, ouID, func(b gwmodels.Budget) bool {
		return b.Configuration.Warnings != nil && slices.Contains(b.Configuration.Warnings.Channels, handle)
	})
}

// withOwners fills in the budgets' organization handle.
func (r *budgetRepository) withOwners(ctx context.Context, ouID string, budgets []gwmodels.Budget) error {
	if r.owners == nil || len(budgets) == 0 {
		return nil
	}
	org, err := r.owners.GetOrg(ctx, ouID)
	if err != nil && !errors.Is(err, modkit.ErrNotFound) {
		return fmt.Errorf("failed to get organization: %w", err)
	}
	for i := range budgets {
		budgets[i].OrgName = org.Handle
	}
	return nil
}

func (r *budgetRepository) Get(ctx context.Context, ouID, name string) (*gwmodels.Budget, error) {
	if ouID == "" {
		return nil, errNoOrganization
	}
	var row budgetRow
	err := r.db.WithContext(ctx).Where("org_id = ? AND name = ?", ouID, name).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, gwerr.ErrBudgetNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get budget %q: %w", name, err)
	}
	one := []gwmodels.Budget{row.budget()}
	if err := r.withOwners(ctx, ouID, one); err != nil {
		return nil, err
	}
	return &one[0], nil
}

func (r *budgetRepository) Update(ctx context.Context, budget *gwmodels.Budget) error {
	if budget.OrgID == "" {
		return errNoOrganization
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return updateBudget(tx, budget)
	})
}

// updateBudget replaces a budget's configuration and touches its updated_at in tx. A gateway
// ignores a revision that is not newer, so the row is locked before the clock is read, revisions
// following commit order, and the new one is later than the stored one whatever the instances'
// clocks say.
func updateBudget(tx *gorm.DB, budget *gwmodels.Budget) error {
	return updateBudgetColumns(tx, budget, budgetConfigColumns)
}

func (r *budgetRepository) UpdateLocalFields(ctx context.Context, ouID string, budget *gwmodels.Budget) error {
	if ouID == "" {
		return errNoOrganization
	}
	budget.OrgID = ouID
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := updateBudgetColumns(tx, budget, budgetLocalColumns); err != nil {
			return err
		}
		var row budgetRow
		if err := tx.Where("id = ? AND org_id = ?", budget.ID, ouID).Take(&row).Error; err != nil {
			return fmt.Errorf("failed to read budget %q: %w", budget.Name, err)
		}
		budget.Configuration = row.budget().Configuration
		return nil
	})
}

// updateBudgetColumns writes the given columns of the budget, with the revision rule of updateBudget.
func updateBudgetColumns(tx *gorm.DB, budget *gwmodels.Budget, columns []string) error {
	locked, err := dbx.LockRows(tx, budgetRow{}.TableName(), "updated_at", "id = ? AND org_id = ?", budget.ID, budget.OrgID)
	if err != nil {
		return fmt.Errorf("failed to lock budget %q: %w", budget.Name, err)
	}
	if locked == 0 {
		return gwerr.ErrBudgetNotFound
	}
	var stored budgetRow
	if err := tx.Select("updated_at").Where("id = ?", budget.ID).Take(&stored).Error; err != nil {
		return fmt.Errorf("failed to read budget %q: %w", budget.Name, err)
	}
	now := dbx.Now()
	if !now.After(stored.UpdatedAt) {
		now = stored.UpdatedAt.UTC().Add(time.Microsecond)
	}
	row := newBudgetRow(budget)
	row.UpdatedAt = now
	// UpdateColumns writes the revision as given; Updates would replace it with the time of the write.
	res := tx.Model(&budgetRow{}).Where("id = ? AND org_id = ?", budget.ID, budget.OrgID).
		Select(columns).UpdateColumns(&row)
	if res.Error != nil {
		return fmt.Errorf("failed to update budget %q: %w", budget.Name, res.Error)
	}
	budget.UpdatedAt = now
	return nil
}

func (r *budgetRepository) Delete(ctx context.Context, ouID, name string) error {
	return r.DeleteInTx(ctx, r.db, ouID, name)
}

func (r *budgetRepository) DeleteInTx(ctx context.Context, tx *gorm.DB, ouID, name string) error {
	if ouID == "" {
		return errNoOrganization
	}
	res := tx.WithContext(ctx).Where("org_id = ? AND name = ?", ouID, name).Delete(&budgetRow{})
	if res.Error != nil {
		return fmt.Errorf("failed to delete budget %q: %w", name, res.Error)
	}
	if res.RowsAffected == 0 {
		return gwerr.ErrBudgetNotFound
	}
	return nil
}

func (r *budgetRepository) Transaction(ctx context.Context, fn func(tx *gorm.DB) error) error {
	return r.db.WithContext(ctx).Transaction(fn)
}

func (r *budgetRepository) List(ctx context.Context, ouID string) ([]gwmodels.Budget, error) {
	if ouID == "" {
		return nil, errNoOrganization
	}
	rows := []budgetRow{}
	if err := r.db.WithContext(ctx).Where("org_id = ?", ouID).Order("name").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to list budgets: %w", err)
	}
	budgets := budgetsFromRows(rows)
	if err := r.withOwners(ctx, ouID, budgets); err != nil {
		return nil, err
	}
	return budgets, nil
}
