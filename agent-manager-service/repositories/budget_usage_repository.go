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
	"errors"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// BudgetUsageChange is a usage row a write changed: the row as stored after the write, and the
// total it held until then ("0" for a row that did not exist).
type BudgetUsageChange struct {
	Before string
	After  models.BudgetUsage
}

// BudgetUsageChangeHook runs inside the transaction of a usage write, once per changed row, with
// that transaction as tx. An error rolls back the whole write, so what the hook writes (a warning's
// deliveries) commits with the spend that caused it.
type BudgetUsageChangeHook func(ctx context.Context, tx *gorm.DB, change BudgetUsageChange) error

// BudgetUsageRepository keeps each budget limit's reported spend per period.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg repomocks -out repomocks/budget_usage_repository_mock.go . BudgetUsageRepository:BudgetUsageRepositoryMock
type BudgetUsageRepository interface {
	// Record merges gateways' reported totals into their rows, all in one transaction. Each
	// period has its own row. A report of a period earlier than the limit's latest is ignored, a
	// report of a new period inserts its row, and the same period keeps the higher spent and the
	// higher unpriced count: every gateway reports the shared total, and one may lag. onChange, when not nil, runs in the transaction for each row
	// that changed. A total is raised from one value to a higher one only once, so a threshold is
	// crossed by exactly one write.
	Record(ctx context.Context, rows []models.BudgetUsage, onChange BudgetUsageChangeHook) error
	// ForBudgets returns each limit's latest-period row of the organization's budgets with those IDs.
	ForBudgets(ctx context.Context, ouID string, budgetIDs []uuid.UUID) ([]models.BudgetUsage, error)
	// DeletePeriodsBefore deletes the rows the organization's budget has of periods that started
	// before before, and returns how many went.
	DeletePeriodsBefore(ctx context.Context, ouID string, budgetID uuid.UUID, before time.Time) (int64, error)
}

type budgetUsageRepository struct {
	db *gorm.DB
}

// NewBudgetUsageRepository creates a BudgetUsageRepository.
func NewBudgetUsageRepository(db *gorm.DB) BudgetUsageRepository {
	return &budgetUsageRepository{db: db}
}

// errNoOrganization refuses a caller that has no tenant: missing identity is an error.
var errNoOrganization = errors.New("organization is required")

func (r *budgetUsageRepository) DeletePeriodsBefore(ctx context.Context, ouID string, budgetID uuid.UUID, before time.Time) (int64, error) {
	if ouID == "" {
		return 0, errNoOrganization
	}
	res := r.db.WithContext(ctx).Where("ou_id = ? AND budget_id = ? AND period_start < ?", ouID, budgetID, before.UTC()).
		Delete(&models.BudgetUsage{})
	if res.Error != nil {
		return 0, fmt.Errorf("failed to delete old budget usage: %w", res.Error)
	}
	return res.RowsAffected, nil
}

func (r *budgetUsageRepository) Record(ctx context.Context, rows []models.BudgetUsage, onChange BudgetUsageChangeHook) error {
	if len(rows) == 0 {
		return nil
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	batch := make([]models.BudgetUsage, len(rows))
	for i, u := range rows {
		u.PeriodStart = u.PeriodStart.UTC()
		u.UpdatedAt = now
		batch[i] = u
	}
	// Rows are written in key order, so two batches never wait on each other's rows.
	sort.Slice(batch, func(i, j int) bool {
		a, b := batch[i], batch[j]
		if a.BudgetID != b.BudgetID {
			return a.BudgetID.String() < b.BudgetID.String()
		}
		if a.BudgetUsageID != b.BudgetUsageID {
			return a.BudgetUsageID.String() < b.BudgetUsageID.String()
		}
		return a.PeriodStart.Before(b.PeriodStart)
	})
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		changed, err := writeUsageBatch(tx, batch)
		if err != nil {
			return err
		}
		if onChange == nil {
			return nil
		}
		for _, c := range changed {
			if err := onChange(ctx, tx, c); err != nil {
				return fmt.Errorf("failed to handle a budget usage change: %w", err)
			}
		}
		return nil
	})
}

// newRowSpent is the total a row that did not exist is taken to have held.
const newRowSpent = "0"

// mergeAttempts bounds the re-reads of a row other writers keep changing.
const mergeAttempts = 5

type usageRowKey struct {
	budget, usage uuid.UUID
	period        int64
}

func usageRowKeyOf(u models.BudgetUsage) usageRowKey {
	return usageRowKey{u.BudgetID, u.BudgetUsageID, u.PeriodStart.UTC().UnixMicro()}
}

// writeUsageBatch writes a batch of reported totals with one read and, per row that is new or
// higher, one write: new rows by an insert that skips an existing key, higher ones by an update conditional on the
// value just read, with no row lock. A row another writer changed in between is read again and
// merged; a row another writer inserted first is merged into. It returns every row a write
// changed, as stored, with the total it replaced.
func writeUsageBatch(tx *gorm.DB, batch []models.BudgetUsage) ([]BudgetUsageChange, error) {
	stored, latest, err := storedUsage(tx, batch)
	if err != nil {
		return nil, err
	}
	var inserts []models.BudgetUsage
	type update struct{ current, merged models.BudgetUsage }
	var updates []update
	for _, u := range batch {
		if u.PeriodStart.Before(latest[limitKeyOf(u)]) {
			continue // a lagging gateway reporting a period that is over
		}
		current, ok := stored[usageRowKeyOf(u)]
		if !ok {
			inserts = append(inserts, u)
			continue
		}
		if merged, changed := mergeUsage(current, u); changed {
			updates = append(updates, update{current, merged})
		}
	}
	var changed []BudgetUsageChange
	// New rows go one by one: a multi-row insert that skips the rows another writer inserted first
	// cannot say which rows it wrote, and the warnings need exactly those.
	for _, u := range inserts {
		row := u
		inserted, err := insertIfAbsent(tx, &row)
		if err != nil {
			return nil, fmt.Errorf("failed to insert budget usage: %w", err)
		}
		if inserted {
			changed = append(changed, BudgetUsageChange{Before: newRowSpent, After: u})
			continue
		}
		// Another writer inserted it first: merge into that row.
		before, merged, ok, err := mergeUsageRetrying(tx, u)
		if err != nil {
			return nil, err
		}
		if ok {
			changed = append(changed, BudgetUsageChange{Before: before, After: merged})
		}
	}
	for _, up := range updates {
		ok, err := updateUsageIf(tx, up.current, up.merged)
		if err != nil {
			return nil, err
		}
		if ok {
			changed = append(changed, BudgetUsageChange{Before: up.current.Spent, After: up.merged})
			continue
		}
		before, merged, ok, err := mergeUsageRetrying(tx, up.merged)
		if err != nil {
			return nil, err
		}
		if ok {
			changed = append(changed, BudgetUsageChange{Before: before, After: merged})
		}
	}
	return changed, nil
}

// limitKey identifies one limit of a budget across periods.
type limitKey struct{ budget, usage uuid.UUID }

func limitKeyOf(u models.BudgetUsage) limitKey { return limitKey{u.BudgetID, u.BudgetUsageID} }

// storedUsage reads the stored rows of the batch's limits, and only those: by row, and the latest
// period of each limit, counting the batch's own. Retention keeps few periods per limit.
func storedUsage(tx *gorm.DB, batch []models.BudgetUsage) (map[usageRowKey]models.BudgetUsage, map[limitKey]time.Time, error) {
	usageSet, budgetSet := map[uuid.UUID]bool{}, map[uuid.UUID]bool{}
	latest := map[limitKey]time.Time{}
	for _, u := range batch {
		usageSet[u.BudgetUsageID] = true
		budgetSet[u.BudgetID] = true
		if k := limitKeyOf(u); u.PeriodStart.After(latest[k]) {
			latest[k] = u.PeriodStart
		}
	}
	usages := make([]uuid.UUID, 0, len(usageSet))
	for id := range usageSet {
		usages = append(usages, id)
	}
	budgets := make([]uuid.UUID, 0, len(budgetSet))
	for id := range budgetSet {
		budgets = append(budgets, id)
	}
	out := make(map[usageRowKey]models.BudgetUsage, len(batch))
	for chunk := range slices.Chunk(usages, maxInList) {
		var rows []models.BudgetUsage
		// budget_id leads the primary key, so the lookup uses it.
		if err := tx.Where("budget_id IN ? AND budget_usage_id IN ?", budgets, chunk).Find(&rows).Error; err != nil {
			return nil, nil, fmt.Errorf("failed to read budget usage: %w", err)
		}
		for _, row := range rows {
			out[usageRowKeyOf(row)] = row
			if k := limitKeyOf(row); row.PeriodStart.After(latest[k]) {
				latest[k] = row.PeriodStart
			}
		}
	}
	return out, latest, nil
}

// updateUsageIf raises a row to merged only if it still holds current; false when another writer
// changed it in between.
func updateUsageIf(tx *gorm.DB, current, merged models.BudgetUsage) (bool, error) {
	res := tx.Model(&models.BudgetUsage{}).
		Where("budget_id = ? AND budget_usage_id = ? AND period_start = ? AND spent = ? AND unpriced_requests = ?",
			current.BudgetID, current.BudgetUsageID, current.PeriodStart, current.Spent, current.UnpricedRequests).
		Select("budget_usage", "spent", "unpriced_requests", "updated_at").Updates(&merged)
	if res.Error != nil {
		return false, fmt.Errorf("failed to update budget usage: %w", res.Error)
	}
	return res.RowsAffected == 1, nil
}

// mergeUsageRetrying reads a row another writer just changed and merges the report into it, a few
// times; false when the stored row is already as high. It returns the total the write replaced and
// the row as stored.
func mergeUsageRetrying(tx *gorm.DB, report models.BudgetUsage) (string, models.BudgetUsage, bool, error) {
	for range mergeAttempts {
		var current models.BudgetUsage
		err := tx.Where("budget_id = ? AND budget_usage_id = ? AND period_start = ?",
			report.BudgetID, report.BudgetUsageID, report.PeriodStart).Take(&current).Error
		if err != nil {
			return "", report, false, fmt.Errorf("failed to read budget usage: %w", err)
		}
		merged, changed := mergeUsage(current, report)
		if !changed {
			return current.Spent, current, false, nil
		}
		ok, err := updateUsageIf(tx, current, merged)
		if err != nil || ok {
			return current.Spent, merged, ok, err
		}
	}
	return "", report, false, fmt.Errorf("budget usage %s/%s kept changing while it was written", report.BudgetID, report.BudgetUsageID)
}

// mergeUsage returns the row a report of the same limit and period turns the stored one into, and
// whether it differs: each of spent and the unpriced count keeps its higher value.
func mergeUsage(current, report models.BudgetUsage) (models.BudgetUsage, bool) {
	merged, changed := current, false
	if utils.DecimalGreater(report.Spent, current.Spent) {
		merged.Spent, changed = report.Spent, true
	}
	if report.UnpricedRequests > current.UnpricedRequests {
		merged.UnpricedRequests, changed = report.UnpricedRequests, true
	}
	if changed {
		merged.UpdatedAt = report.UpdatedAt
		if len(report.Usage) > 0 {
			merged.Usage = report.Usage
		}
	}
	return merged, changed
}

func (r *budgetUsageRepository) ForBudgets(ctx context.Context, ouID string, budgetIDs []uuid.UUID) ([]models.BudgetUsage, error) {
	rows := []models.BudgetUsage{}
	for chunk := range slices.Chunk(budgetIDs, maxInList) {
		var page []models.BudgetUsage
		if err := r.db.WithContext(ctx).Where("ou_id = ? AND budget_id IN ?", ouID, chunk).Find(&page).Error; err != nil {
			return nil, fmt.Errorf("failed to read budget usage: %w", err)
		}
		rows = append(rows, page...)
	}
	return latestPeriods(rows), nil
}

// latestPeriods keeps each limit's latest period, in the order the rows came.
func latestPeriods(rows []models.BudgetUsage) []models.BudgetUsage {
	latest := map[limitKey]int{}
	out := make([]models.BudgetUsage, 0, len(rows))
	for _, row := range rows {
		k := limitKeyOf(row)
		if i, seen := latest[k]; seen {
			if row.PeriodStart.After(out[i].PeriodStart) {
				out[i] = row
			}
			continue
		}
		latest[k] = len(out)
		out = append(out, row)
	}
	return out
}
