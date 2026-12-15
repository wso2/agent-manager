// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package repositories

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// BudgetRepository stores the control plane's budgets. Names are unique in the organization.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg repomocks -out repomocks/budget_repository_mock.go . BudgetRepository:BudgetRepositoryMock
type BudgetRepository interface {
	// CreateForControlPlane creates a control-plane budget. budget.ID is set when nil, and the
	// timestamps are filled in. budget.Key is made (the name cut to 55 characters, a dash and 8
	// random hexadecimal characters) when empty, and kept as set otherwise. It returns
	// utils.ErrBudgetAlreadyExists when another budget of the organization holds the name, and a
	// *BudgetKeyTakenError when one holds the key.
	CreateForControlPlane(ctx context.Context, budget *models.Budget) error
	// CreateManyForControlPlane creates control-plane budgets (each gets a key as above) and
	// updates stored ones (which keep theirs) in one transaction, all or none. When a name is held
	// by another budget nothing is saved and the error is a *BudgetNameTakenError naming it; a key
	// held by another budget gives a *BudgetKeyTakenError.
	CreateManyForControlPlane(ctx context.Context, creates []*models.Budget, updates []*models.Budget) error
	// TakenNames returns which of names a budget of the organization holds.
	TakenNames(ctx context.Context, ouID string, names []string) ([]string, error)
	// Get returns the organization's budget named name, or utils.ErrBudgetNotFound.
	Get(ctx context.Context, ouID, name string) (*models.Budget, error)
	// Update replaces a budget's configuration and touches its updated_at. It returns
	// utils.ErrBudgetNotFound when the budget is gone.
	Update(ctx context.Context, budget *models.Budget) error
	// Delete deletes the organization's budget named name, or returns utils.ErrBudgetNotFound.
	Delete(ctx context.Context, ouID, name string) error
	// List returns the organization's budgets, ordered by name.
	List(ctx context.Context, ouID string) ([]models.Budget, error)
	// Search returns the organization's budgets that match, ordered by display name ignoring
	// case, then by name, and how many match before paging.
	Search(ctx context.Context, ouID string, search BudgetSearch) ([]models.Budget, int64, error)
}

// BudgetSearch narrows and pages a budget search. An empty field does not narrow.
type BudgetSearch struct {
	// Text is contained, ignoring case, in the name, the display name or a label. Lowercase.
	Text string
	// Status is the budget's status.
	Status string
	// Labels are all on the budget.
	Labels []string
	// Naming are each named by a filter or exemption of the budget; a project is also matched by
	// a budget on any agent that names no project.
	Naming []BudgetRef
	// Limit is the page size and Offset the matches skipped; a Limit of 0 returns every match.
	Limit, Offset int
}

// BudgetRef is a value a budget's filters or exemptions can name. A project is also named by a
// filter or exemption of that project's agent.
type BudgetRef struct{ Type, ID string }

type budgetRepository struct {
	db *gorm.DB
}

// NewBudgetRepository creates a BudgetRepository.
func NewBudgetRepository(db *gorm.DB) BudgetRepository {
	return &budgetRepository{db: db}
}

// BudgetNameTakenError is a budget name another budget of the organization holds.
type BudgetNameTakenError struct{ Name string }

func (e *BudgetNameTakenError) Error() string { return fmt.Sprintf("budget name %q is taken", e.Name) }

// Unwrap makes it utils.ErrBudgetAlreadyExists.
func (e *BudgetNameTakenError) Unwrap() error { return utils.ErrBudgetAlreadyExists }

// BudgetKeyTakenError is a budget key another budget of the organization holds. It is not a taken
// name, so it does not unwrap to utils.ErrBudgetAlreadyExists, which the service reports for the name.
type BudgetKeyTakenError struct{ Key string }

func (e *BudgetKeyTakenError) Error() string { return fmt.Sprintf("budget key %q is taken", e.Key) }

const (
	// maxBudgetKeyName is how much of the name a generated key keeps: with the dash and 8
	// characters it fits the gateway's 64-character key (a name is up to 63).
	maxBudgetKeyName = 55
	// budgetKeyRandomBytes are the random bytes of a generated key, written as 8 hexadecimal characters.
	budgetKeyRandomBytes = 4
)

// newBudgetKey makes the key of a new budget: the name cut to maxBudgetKeyName characters, a dash and
// 8 lowercase hexadecimal characters from a secure random source.
func newBudgetKey(name string) (string, error) {
	random := make([]byte, budgetKeyRandomBytes)
	if _, err := rand.Read(random); err != nil {
		return "", fmt.Errorf("failed to read random bytes: %w", err)
	}
	return name[:min(len(name), maxBudgetKeyName)] + "-" + hex.EncodeToString(random), nil
}

func (r *budgetRepository) CreateForControlPlane(ctx context.Context, budget *models.Budget) error {
	if budget.OUID == "" {
		return errNoOrganization
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return createBudget(tx, budget)
	})
}

func (r *budgetRepository) CreateManyForControlPlane(ctx context.Context, creates []*models.Budget, updates []*models.Budget) error {
	for _, b := range slices.Concat(creates, updates) {
		if b.OUID == "" {
			return errNoOrganization
		}
	}
	// In name order, so two bulk creates of the same new names cannot each hold one the other waits for.
	inNameOrder := slices.SortedFunc(slices.Values(creates), func(a, b *models.Budget) int {
		return strings.Compare(a.Name, b.Name)
	})
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, b := range inNameOrder {
			if err := createBudget(tx, b); err != nil {
				return err
			}
		}
		// In key order, the order recording usage locks budgets in, so the two cannot deadlock.
		ordered := slices.Clone(updates)
		slices.SortFunc(ordered, func(a, b *models.Budget) int { return slices.Compare(a.ID[:], b.ID[:]) })
		for _, b := range ordered {
			if err := updateBudget(tx, b); err != nil {
				return err
			}
		}
		return nil
	})
}

// createBudget inserts a budget unless its name or its key is taken in the organization. A budget
// without a key gets one next to its id.
func createBudget(tx *gorm.DB, budget *models.Budget) error {
	if budget.ID == uuid.Nil {
		id, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("failed to generate a budget id: %w", err)
		}
		budget.ID = id
	}
	if budget.Key == "" {
		key, err := newBudgetKey(budget.Name)
		if err != nil {
			return fmt.Errorf("failed to generate a key for budget %q: %w", budget.Name, err)
		}
		budget.Key = key
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	budget.CreatedAt, budget.UpdatedAt = now, now
	row := newBudgetRow(budget)
	inserted, err := insertIfAbsent(tx, &row)
	if err != nil {
		return fmt.Errorf("failed to create budget %q: %w", budget.Name, err)
	}
	if inserted {
		return nil
	}
	// The insert skipped the row without saying which of the unique name and the unique key held it.
	var named int64
	if err := tx.Model(&budgetRow{}).Where("ou_id = ? AND name = ?", budget.OUID, budget.Name).Count(&named).Error; err != nil {
		return fmt.Errorf("failed to create budget %q: %w", budget.Name, err)
	}
	if named == 0 {
		return &BudgetKeyTakenError{Key: budget.Key}
	}
	return &BudgetNameTakenError{Name: budget.Name}
}

func (r *budgetRepository) TakenNames(ctx context.Context, ouID string, names []string) ([]string, error) {
	if ouID == "" {
		return nil, errNoOrganization
	}
	taken := []string{}
	for chunk := range slices.Chunk(names, maxInList) {
		var found []string
		if err := r.db.WithContext(ctx).Model(&budgetRow{}).
			Where("ou_id = ? AND name IN ?", ouID, chunk).Pluck("name", &found).Error; err != nil {
			return nil, fmt.Errorf("failed to check budget names: %w", err)
		}
		taken = append(taken, found...)
	}
	return taken, nil
}

func (r *budgetRepository) Get(ctx context.Context, ouID, name string) (*models.Budget, error) {
	if ouID == "" {
		return nil, errNoOrganization
	}
	var row budgetRow
	err := r.db.WithContext(ctx).Where("ou_id = ? AND name = ?", ouID, name).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, utils.ErrBudgetNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get budget %q: %w", name, err)
	}
	b := row.budget()
	return &b, nil
}

func (r *budgetRepository) Update(ctx context.Context, budget *models.Budget) error {
	if budget.OUID == "" {
		return errNoOrganization
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return updateBudget(tx, budget)
	})
}

// updateBudget replaces a budget's configuration columns and touches its updated_at in tx. A gateway
// ignores a revision that is not newer, so the row is locked before the clock is read, revisions
// following commit order, and the new one is later than the stored one whatever the instances' clocks
// say.
func updateBudget(tx *gorm.DB, budget *models.Budget) error {
	var stored budgetRow
	err := tx.Clauses(clause.Locking{Strength: "NO KEY UPDATE"}).Select("updated_at").
		Where("id = ? AND ou_id = ?", budget.ID, budget.OUID).Take(&stored).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return utils.ErrBudgetNotFound
	}
	if err != nil {
		return fmt.Errorf("failed to lock budget %q: %w", budget.Name, err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	if !now.After(stored.UpdatedAt) {
		now = stored.UpdatedAt.UTC().Add(time.Microsecond)
	}
	changed := *budget
	changed.UpdatedAt = now
	row := newBudgetRow(&changed)
	// UpdateColumns writes the revision as given; Updates would replace it with the time of the write.
	res := tx.Model(&budgetRow{}).Where("id = ? AND ou_id = ?", budget.ID, budget.OUID).
		Select(budgetConfigColumns).UpdateColumns(&row)
	if res.Error != nil {
		return fmt.Errorf("failed to update budget %q: %w", budget.Name, res.Error)
	}
	budget.UpdatedAt = now
	return nil
}

func (r *budgetRepository) Delete(ctx context.Context, ouID, name string) error {
	if ouID == "" {
		return errNoOrganization
	}
	res := r.db.WithContext(ctx).Where("ou_id = ? AND name = ?", ouID, name).Delete(&budgetRow{})
	if res.Error != nil {
		return fmt.Errorf("failed to delete budget %q: %w", name, res.Error)
	}
	if res.RowsAffected == 0 {
		return utils.ErrBudgetNotFound
	}
	return nil
}

func (r *budgetRepository) List(ctx context.Context, ouID string) ([]models.Budget, error) {
	if ouID == "" {
		return nil, errNoOrganization
	}
	var rows []budgetRow
	if err := r.db.WithContext(ctx).Where("ou_id = ?", ouID).Order("name").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to list budgets: %w", err)
	}
	return budgetsFromRows(rows), nil
}

func (r *budgetRepository) Search(ctx context.Context, ouID string, search BudgetSearch) ([]models.Budget, int64, error) {
	if ouID == "" {
		return nil, 0, errNoOrganization
	}
	var rows []budgetRow
	var total int64
	if search.Limit > 0 {
		q, err := r.matching(ctx, ouID, search)
		if err != nil {
			return nil, 0, err
		}
		if err := q.Count(&total).Error; err != nil {
			return nil, 0, fmt.Errorf("failed to count budgets: %w", err)
		}
	}
	q, err := r.matching(ctx, ouID, search)
	if err != nil {
		return nil, 0, err
	}
	// Compared byte by byte, so the order does not depend on the database's collation.
	q = q.Order(`LOWER(display_name) COLLATE "C", name COLLATE "C"`)
	if search.Limit > 0 {
		q = q.Limit(search.Limit).Offset(search.Offset)
	}
	if err := q.Find(&rows).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to search budgets: %w", err)
	}
	if search.Limit == 0 {
		total = int64(len(rows))
	}
	return budgetsFromRows(rows), total, nil
}

// countsEveryAgent matches a budget with a filter on any agent and none that names an agent or a
// project: it counts the agents of every project.
const countsEveryAgent = `(filters @> '[{"type":"agent"}]'::jsonb AND NOT EXISTS (` +
	`SELECT 1 FROM jsonb_array_elements(filters) AS f ` +
	`WHERE f->>'type' IN ('agent', 'project') AND f->>'id' IS NOT NULL))`

// matching is a query of the organization's budgets that match search, before order and paging.
func (r *budgetRepository) matching(ctx context.Context, ouID string, search BudgetSearch) (*gorm.DB, error) {
	q := r.db.WithContext(ctx).Model(&budgetRow{}).Where("ou_id = ?", ouID)
	if search.Status != "" {
		q = q.Where("status = ?", search.Status)
	}
	if len(search.Labels) > 0 {
		labels, err := json.Marshal(search.Labels)
		if err != nil {
			return nil, fmt.Errorf("failed to encode the labels searched for: %w", err)
		}
		q = q.Where("labels @> ?::jsonb", string(labels))
	}
	for _, ref := range search.Naming {
		wanted := []map[string]string{{"type": ref.Type, "id": ref.ID}}
		if ref.Type == models.BudgetTypeProject {
			wanted = append(wanted, map[string]string{"project": ref.ID})
		}
		var conditions []string
		var args []interface{}
		for _, w := range wanted {
			element, err := json.Marshal([]map[string]string{w})
			if err != nil {
				return nil, fmt.Errorf("failed to encode the filter searched for: %w", err)
			}
			conditions = append(conditions, "filters @> ?::jsonb", "exemptions @> ?::jsonb")
			args = append(args, string(element), string(element))
		}
		if ref.Type == models.BudgetTypeProject {
			conditions = append(conditions, countsEveryAgent)
		}
		q = q.Where("("+strings.Join(conditions, " OR ")+")", args...)
	}
	if search.Text != "" {
		pattern := containsPattern(search.Text)
		like := " LIKE ? ESCAPE '" + likeEscape + "'"
		q = q.Where("(LOWER(name)"+like+" OR LOWER(display_name)"+like+
			" OR EXISTS (SELECT 1 FROM jsonb_array_elements_text(labels) AS label WHERE LOWER(label)"+like+"))",
			pattern, pattern, pattern)
	}
	return q, nil
}

// maxInList bounds the values of one IN list, well under PostgreSQL's 65535 bind parameters.
const maxInList = 1000

// onConflictDoNothing makes an insert skip rows whose key or unique name exists, without an error.
var onConflictDoNothing = clause.OnConflict{DoNothing: true}

// insertIfAbsent inserts value (a struct pointer) and reports whether it did: a row whose key or
// unique name exists already is not an error, it reports false and writes nothing.
func insertIfAbsent(tx *gorm.DB, value any) (bool, error) {
	res := tx.Clauses(onConflictDoNothing).Create(value)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}
