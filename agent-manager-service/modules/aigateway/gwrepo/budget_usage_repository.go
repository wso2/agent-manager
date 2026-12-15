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
	"log/slog"
	"math/big"
	"slices"
	"sort"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/notifyv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// BudgetUsageRepository keeps each budget usage's spend in its current period and
// raises the warnings the spend crosses.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg gwrepomocks -out gwrepomocks/budget_usage_repository_mock.go . BudgetUsageRepository:BudgetUsageRepositoryMock
type BudgetUsageRepository interface {
	// Record merges a gateway's reports into their usages' rows, all in one
	// transaction: each period and source has its own row, and the same period and
	// source keeps the higher totals (each gateway reports its counter's total; one may
	// lag). The budgets written are locked until the transaction ends, so writes of one
	// budget follow each other. warn gets each usage that changed, with the spend it held
	// before (0 for none) and the row with the spend after, both summed over the usage's
	// sources, and returns the warnings that change crosses; Record calls publish for each
	// in the same transaction, under a savepoint, so a warning is queued if and only if the
	// spend that crossed it is stored. A warning that cannot be published does not undo the
	// spend: the error is a *WarningsNotSentError listing them, for the caller to send again.
	// A usage's spend rises from one value to a higher one in one write, so a threshold is
	// crossed by exactly one write. A usage for a period that starts more than
	// usageClockTolerance after the current time is not stored; the other usages of the call
	// are.
	Record(ctx context.Context, rows []gwmodels.BudgetUsage, warn WarnFunc, publish WarningPublisher) error
	// ForBudget returns the usages of the organization's budget: each in its latest period,
	// with its spend and unpriced count summed over its sources.
	ForBudget(ctx context.Context, orgID string, budgetID uuid.UUID) ([]gwmodels.BudgetUsage, error)
	// ForBudgets returns the usages of the organization's budgets with those IDs, as ForBudget.
	ForBudgets(ctx context.Context, ouID string, budgetIDs []uuid.UUID) ([]gwmodels.BudgetUsage, error)
	// DeletePeriodsBefore deletes the usages the organization's budget has of periods that
	// started before before, and returns how many went. It deletes nothing when before is
	// more than usageClockTolerance after the current time.
	DeletePeriodsBefore(ctx context.Context, orgID string, budgetID uuid.UUID, before time.Time) (int64, error)
}

// WarnFunc returns the warnings a changed usage calls for: before is the spend it held
// until this write (a decimal string, "0" for none), after is the row written with the
// usage's spend after the write in Spent and UnpricedRequests, summed over its sources.
type WarnFunc func(before string, after gwmodels.BudgetUsage) []notifyv1.Notification

// WarningPublisher sends a warning inside tx: a savepoint of the usage write's transaction when
// Record calls it, nil when the caller sends a warning again later, so that the notifier uses its
// own database.
type WarningPublisher func(ctx context.Context, tx *gorm.DB, n notifyv1.Notification) error

// WarningsNotSentError says Record wrote the spend but could not publish some of its warnings.
// An event's ID makes a repeat reach a channel once, so the caller can publish them again.
type WarningsNotSentError struct {
	Warnings []notifyv1.Notification
	Err      error
}

func (e *WarningsNotSentError) Error() string {
	return fmt.Sprintf("failed to publish %d budget warnings: %v", len(e.Warnings), e.Err)
}

func (e *WarningsNotSentError) Unwrap() error { return e.Err }

// errNoOrganization refuses a caller that has no tenant: missing identity is an error.
var errNoOrganization = errors.New("organization is required")

// usageClockTolerance is how far ahead of this server's clock a period may start and still be
// stored, or be the cut-off of a cleanup, to allow for a gateway whose clock runs ahead.
const usageClockTolerance = 10 * time.Minute

type budgetUsageRepository struct {
	db *gorm.DB
}

// NewBudgetUsageRepository creates a BudgetUsageRepository.
func NewBudgetUsageRepository(db *gorm.DB) BudgetUsageRepository {
	return &budgetUsageRepository{db: db}
}

func (r *budgetUsageRepository) DeletePeriodsBefore(ctx context.Context, orgID string, budgetID uuid.UUID,
	before time.Time,
) (int64, error) {
	if orgID == "" {
		return 0, errNoOrganization
	}
	if before.After(dbx.Now().Add(usageClockTolerance)) {
		return 0, nil
	}
	var deleted int64
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Under the budget's lock, as a write of its usage is, so that no row a write has read
		// and is adding up goes in between.
		if _, err := dbx.LockRows(tx, budgetRow{}.TableName(), "updated_at", "id = ? AND org_id = ?", budgetID, orgID); err != nil {
			return fmt.Errorf("failed to lock a budget for cleanup: %w", err)
		}
		res := tx.Where("budget_id = ? AND org_id = ? AND period_start < ?", budgetID, orgID, before.UTC()).
			Delete(&gwmodels.BudgetUsage{})
		deleted = res.RowsAffected
		return res.Error
	})
	if err != nil {
		return 0, fmt.Errorf("failed to delete a budget's old usage: %w", err)
	}
	return deleted, nil
}

func (r *budgetUsageRepository) Record(ctx context.Context, rows []gwmodels.BudgetUsage,
	warn WarnFunc, publish WarningPublisher,
) error {
	if len(rows) == 0 {
		return nil
	}
	now := dbx.Now()
	limit := now.Add(usageClockTolerance)
	batch := make([]gwmodels.BudgetUsage, 0, len(rows))
	var skipped *gwmodels.BudgetUsage
	for _, u := range rows {
		if u.OUID == "" {
			return errNoOrganization
		}
		u.PeriodStart = u.PeriodStart.UTC()
		if u.PeriodStart.After(limit) {
			if skipped == nil {
				skipped = &u
			}
			continue
		}
		u.UpdatedAt = now
		batch = append(batch, u)
	}
	if skipped != nil {
		slog.Warn("Skipped budget usage for a period that has not started",
			"budgetID", skipped.BudgetID, "periodStart", skipped.PeriodStart.Format(time.DateOnly))
	}
	if len(batch) == 0 {
		return nil
	}
	// Rows are locked in key order, so two batches never wait on each other's rows.
	sort.Slice(batch, func(i, j int) bool {
		a, b := batch[i], batch[j]
		if a.BudgetID != b.BudgetID {
			return a.BudgetID.String() < b.BudgetID.String()
		}
		if a.BudgetUsageID != b.BudgetUsageID {
			return a.BudgetUsageID.String() < b.BudgetUsageID.String()
		}
		if !a.PeriodStart.Equal(b.PeriodStart) {
			return a.PeriodStart.Before(b.PeriodStart)
		}
		return a.Source < b.Source
	})
	var unsent []notifyv1.Notification
	var failure error
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		held, err := lockBudgets(tx, batch)
		if err != nil {
			return err
		}
		changed, err := writeUsageBatch(tx, held)
		if err != nil {
			return err
		}
		if warn == nil || publish == nil {
			return nil
		}
		for _, c := range changed {
			for _, n := range warn(c.before, c.after) {
				// Each warning under a savepoint, so that one that cannot be queued is rolled back
				// alone: the spend stays, and the warning is handed back to be sent again.
				if err := tx.Transaction(func(sp *gorm.DB) error { return publish(ctx, sp, n) }); err != nil {
					unsent = append(unsent, n)
					failure = err
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(unsent) > 0 {
		return &WarningsNotSentError{Warnings: unsent, Err: failure}
	}
	return nil
}

// usageChange is a usage a write changed: the row written with the usage's spend after it, and
// the spend it held before.
type usageChange struct {
	before string
	after  gwmodels.BudgetUsage
}

// newRowSpent is the total a row that did not exist is taken to have held.
const newRowSpent = "0"

// usageBatchSize bounds one multi-row insert (8 columns; SQL Server allows 2,100 parameters).
const usageBatchSize = 200

type usageRowKey struct {
	budget, usage uuid.UUID
	period        int64
	source        string
}

func usageRowKeyOf(u gwmodels.BudgetUsage) usageRowKey {
	return usageRowKey{u.BudgetID, u.BudgetUsageID, u.PeriodStart.UTC().UnixMicro(), u.Source}
}

// groupKey is one usage in one period, whatever the source: what a spend is the sum of.
type groupKey struct {
	budget, usage uuid.UUID
	period        int64
}

func groupKeyOf(u gwmodels.BudgetUsage) groupKey {
	return groupKey{u.BudgetID, u.BudgetUsageID, u.PeriodStart.UTC().UnixMicro()}
}

// spendSums tracks each usage's spend in each period as the sum of what its sources reported,
// as the rows stand in the transaction.
type spendSums map[groupKey]map[string]gwmodels.BudgetUsage

func newSpendSums(stored map[usageRowKey]gwmodels.BudgetUsage) spendSums {
	s := spendSums{}
	for _, row := range stored {
		s.record(row)
	}
	return s
}

func (s spendSums) record(row gwmodels.BudgetUsage) {
	g := groupKeyOf(row)
	if s[g] == nil {
		s[g] = map[string]gwmodels.BudgetUsage{}
	}
	s[g][row.Source] = row
}

// set puts a row's totals in and returns the usage's spend before, and the row with the usage's
// spend after, in Spent and UnpricedRequests.
func (s spendSums) set(row gwmodels.BudgetUsage) (string, gwmodels.BudgetUsage) {
	g := groupKeyOf(row)
	before := sumOf(s[g])
	s.record(row)
	after := row
	after.Spent, after.UnpricedRequests = sumOf(s[g]), unpricedOf(s[g])
	return before, after
}

// sumOf is the spend of rows that are sources of one usage and period: the total of one source
// as it was reported, the exact sum of several.
func sumOf(rows map[string]gwmodels.BudgetUsage) string {
	switch len(rows) {
	case 0:
		return newRowSpent
	case 1:
		for _, r := range rows {
			return r.Spent
		}
	}
	total := new(big.Rat)
	for _, r := range rows {
		if v, ok := new(big.Rat).SetString(r.Spent); ok {
			total.Add(total, v)
		}
	}
	return gwutil.CanonicalDecimal(total)
}

func unpricedOf(rows map[string]gwmodels.BudgetUsage) int64 {
	var n int64
	for _, r := range rows {
		n += r.UnpricedRequests
	}
	return n
}

// lockBudgets holds the budgets a batch writes until the transaction ends, one at a time in key
// order, so that writes of one budget follow each other and each sees what the last one wrote: a
// threshold is crossed by exactly one of them. It returns the rows whose budget it holds: one of a
// budget that is gone, or is not in the row's organization, is left out.
func lockBudgets(tx *gorm.DB, batch []gwmodels.BudgetUsage) ([]gwmodels.BudgetUsage, error) {
	type owned struct {
		budget uuid.UUID
		org    string
	}
	ownerOf := func(u gwmodels.BudgetUsage) owned { return owned{u.BudgetID, u.OUID} }
	held := map[owned]bool{}
	var wanted []owned
	for _, u := range batch {
		if _, seen := held[ownerOf(u)]; !seen {
			held[ownerOf(u)] = false
			wanted = append(wanted, ownerOf(u))
		}
	}
	slices.SortFunc(wanted, func(a, b owned) int { return slices.Compare(a.budget[:], b.budget[:]) })
	for _, o := range wanted {
		n, err := dbx.LockRows(tx, budgetRow{}.TableName(), "updated_at", "id = ? AND org_id = ?", o.budget, o.org)
		if err != nil {
			return nil, fmt.Errorf("failed to lock a budget for usage: %w", err)
		}
		held[o] = n > 0
	}
	return slices.DeleteFunc(slices.Clone(batch), func(u gwmodels.BudgetUsage) bool { return !held[ownerOf(u)] }), nil
}

// writeUsageBatch writes a batch of reported totals with one read and, per row that is
// new or higher, one write: new rows in multi-row inserts, higher ones by a conditional
// update on the value just read, with no row lock. A row another writer changed in
// between is read again and merged; a row another writer inserted first is merged into.
// It returns every row as stored after a change, with the total it replaced, for the
// warnings.
func writeUsageBatch(tx *gorm.DB, batch []gwmodels.BudgetUsage) ([]usageChange, error) {
	stored, err := storedUsage(tx, batch)
	if err != nil {
		return nil, err
	}
	sums := newSpendSums(stored)
	var inserts []gwmodels.BudgetUsage
	type update struct{ current, merged, report gwmodels.BudgetUsage }
	var updates []update
	for _, u := range batch {
		current, ok := stored[usageRowKeyOf(u)]
		if !ok {
			inserts = append(inserts, u)
			continue
		}
		if merged, changed := mergeUsage(current, u); changed {
			updates = append(updates, update{current, merged, u})
		}
	}
	var changed []usageChange
	for start := 0; start < len(inserts); start += usageBatchSize {
		chunk := inserts[start:min(start+usageBatchSize, len(inserts))]
		inserted, err := dbx.InsertIfAbsent(tx, &chunk)
		if err != nil {
			return nil, err
		}
		if inserted {
			for _, u := range chunk {
				before, after := sums.set(u)
				changed = append(changed, usageChange{before: before, after: after})
			}
			continue
		}
		// Another writer inserted one of them first: row by row, merging into those.
		for _, u := range chunk {
			row := u
			inserted, err := dbx.InsertIfAbsent(tx, &row)
			if err != nil {
				return nil, err
			}
			if inserted {
				before, after := sums.set(row)
				changed = append(changed, usageChange{before: before, after: after})
				continue
			}
			current, merged, ok, err := mergeUsageRetrying(tx, u)
			if err != nil {
				return nil, err
			}
			if ok {
				sums.set(current)
				before, after := sums.set(merged)
				changed = append(changed, usageChange{before: before, after: after})
			}
		}
	}
	for _, up := range updates {
		ok, err := updateUsageIf(tx, up.current, up.merged)
		if err != nil {
			return nil, err
		}
		if ok {
			before, after := sums.set(up.merged)
			changed = append(changed, usageChange{before: before, after: after})
			continue
		}
		// The report, not the merged row: that row holds labels read before the other write.
		current, merged, ok, err := mergeUsageRetrying(tx, up.report)
		if err != nil {
			return nil, err
		}
		if ok {
			sums.set(current)
			before, after := sums.set(merged)
			changed = append(changed, usageChange{before: before, after: after})
		}
	}
	return changed, nil
}

// storedUsage reads the stored rows of the batch's usages, and only those: a budget split
// many ways is not read whole for one change. The batch is read in slices of
// usageBatchSize rows, each with its own budgets, usages and periods, so a query never
// holds more than 3 * usageBatchSize parameters (SQL Server allows 2,100) or more values in
// one IN list than the database allows (Oracle allows 1,000).
func storedUsage(tx *gorm.DB, batch []gwmodels.BudgetUsage) (map[usageRowKey]gwmodels.BudgetUsage, error) {
	out := make(map[usageRowKey]gwmodels.BudgetUsage, len(batch))
	for start := 0; start < len(batch); start += usageBatchSize {
		slice := batch[start:min(start+usageBatchSize, len(batch))]
		usageSet, budgetSet := map[uuid.UUID]bool{}, map[uuid.UUID]bool{}
		periodSet := map[int64]time.Time{}
		for _, u := range slice {
			usageSet[u.BudgetUsageID] = true
			budgetSet[u.BudgetID] = true
			periodSet[u.PeriodStart.UTC().UnixMicro()] = u.PeriodStart.UTC()
		}
		usages := make([]uuid.UUID, 0, len(usageSet))
		for id := range usageSet {
			usages = append(usages, id)
		}
		budgets := make([]uuid.UUID, 0, len(budgetSet))
		for id := range budgetSet {
			budgets = append(budgets, id)
		}
		periods := make([]time.Time, 0, len(periodSet))
		for _, t := range periodSet {
			periods = append(periods, t)
		}
		var rows []gwmodels.BudgetUsage
		// budget_id leads the primary key, so the lookup uses it.
		if err := tx.Where("budget_id IN ? AND budget_usage_id IN ? AND period_start IN ?", budgets, usages, periods).
			Find(&rows).Error; err != nil {
			return nil, fmt.Errorf("failed to read budget usage: %w", err)
		}
		for _, row := range rows {
			out[usageRowKeyOf(row)] = row
		}
	}
	return out, nil
}

// updateUsageIf raises a row to merged only if it still holds current; false when another
// writer changed it in between.
func updateUsageIf(tx *gorm.DB, current, merged gwmodels.BudgetUsage) (bool, error) {
	res := tx.Model(&gwmodels.BudgetUsage{}).
		Where("budget_id = ? AND budget_usage_id = ? AND period_start = ? AND source = ? AND spent = ? AND unpriced_requests = ?",
			current.BudgetID, current.BudgetUsageID, current.PeriodStart, current.Source, current.Spent, current.UnpricedRequests).
		Updates(map[string]any{
			"budget_usage":      dbx.JSON(merged.Usage),
			"spent":             merged.Spent,
			"unpriced_requests": merged.UnpricedRequests,
			"updated_at":        merged.UpdatedAt,
		})
	return res.RowsAffected == 1, res.Error
}

// mergeUsageRetrying reads a row another writer just changed and merges the report into
// it, a few times; false when the stored row is already as high. It returns the row as it
// was read and the row as stored after the write.
func mergeUsageRetrying(tx *gorm.DB, report gwmodels.BudgetUsage) (gwmodels.BudgetUsage, gwmodels.BudgetUsage, bool, error) {
	for range 5 {
		var current gwmodels.BudgetUsage
		err := tx.Where("budget_id = ? AND budget_usage_id = ? AND period_start = ? AND source = ?",
			report.BudgetID, report.BudgetUsageID, report.PeriodStart, report.Source).Take(&current).Error
		if err != nil {
			return report, report, false, err
		}
		merged, changed := mergeUsage(current, report)
		if !changed {
			return current, current, false, nil
		}
		ok, err := updateUsageIf(tx, current, merged)
		if err != nil || ok {
			return current, merged, ok, err
		}
	}
	return report, report, false, fmt.Errorf("budget usage %s/%s kept changing while it was written", report.BudgetID, report.BudgetUsageID)
}

func mergeUsage(current, report gwmodels.BudgetUsage) (gwmodels.BudgetUsage, bool) {
	switch {
	case report.PeriodStart.Before(current.PeriodStart):
		return current, false
	case report.PeriodStart.After(current.PeriodStart):
		return report, true
	}
	merged, changed := current, false
	if gwutil.DecimalGreater(report.Spent, current.Spent) {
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

// ForBudget returns each of a budget's usages in its latest period.
func (r *budgetUsageRepository) ForBudget(ctx context.Context, orgID string, budgetID uuid.UUID) ([]gwmodels.BudgetUsage, error) {
	if orgID == "" {
		return nil, errNoOrganization
	}
	var rows []gwmodels.BudgetUsage
	err := r.db.WithContext(ctx).Where("budget_id = ? AND org_id = ?", budgetID, orgID).Order("budget_usage_id").Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("failed to read a budget's usage: %w", err)
	}
	return latestPeriods(rows), nil
}

// latestPeriods keeps each usage's latest period, in the order the usages came, as one row with
// the spend and the unpriced count of its sources added up.
func latestPeriods(rows []gwmodels.BudgetUsage) []gwmodels.BudgetUsage {
	type key struct{ budget, usage uuid.UUID }
	latest := map[key]time.Time{}
	order := []key{}
	for _, row := range rows {
		k := key{row.BudgetID, row.BudgetUsageID}
		at, seen := latest[k]
		if !seen {
			order = append(order, k)
		}
		if !seen || row.PeriodStart.After(at) {
			latest[k] = row.PeriodStart
		}
	}
	sources := map[key]map[string]gwmodels.BudgetUsage{}
	for _, row := range rows {
		k := key{row.BudgetID, row.BudgetUsageID}
		if !row.PeriodStart.Equal(latest[k]) {
			continue
		}
		if sources[k] == nil {
			sources[k] = map[string]gwmodels.BudgetUsage{}
		}
		sources[k][row.Source] = row
	}
	out := make([]gwmodels.BudgetUsage, 0, len(order))
	for _, k := range order {
		rows := sources[k]
		sum := gwmodels.BudgetUsage{}
		for _, row := range rows {
			if row.UpdatedAt.After(sum.UpdatedAt) || sum.BudgetID == uuid.Nil {
				sum = row
			}
		}
		sum.Source = ""
		sum.Spent, sum.UnpricedRequests = sumOf(rows), unpricedOf(rows)
		out = append(out, sum)
	}
	return out
}

func (r *budgetUsageRepository) ForBudgets(ctx context.Context, ouID string, budgetIDs []uuid.UUID) ([]gwmodels.BudgetUsage, error) {
	if ouID == "" {
		return nil, errNoOrganization
	}
	rows := []gwmodels.BudgetUsage{}
	for _, chunk := range dbx.Chunks(budgetIDs) {
		var page []gwmodels.BudgetUsage
		if err := r.db.WithContext(ctx).Where("org_id = ? AND budget_id IN ?", ouID, chunk).Find(&page).Error; err != nil {
			return nil, fmt.Errorf("failed to read budget usage: %w", err)
		}
		rows = append(rows, page...)
	}
	return latestPeriods(rows), nil
}
