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
	"fmt"
	"maps"
	"math/big"
	"slices"
	"sort"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// CostUsageRepository keeps what LLM traffic cost per month, combination of values and
// source (AI cost stats).
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg gwrepomocks -out gwrepomocks/cost_usage_repository_mock.go . CostUsageRepository:CostUsageRepositoryMock
type CostUsageRepository interface {
	// Record keeps, for the row of each (organization, month, cost key, source), the higher
	// of what is stored and what is reported, of the cost and of each count, in one
	// transaction: on any error no row changes. A repeated or lower total changes nothing.
	Record(ctx context.Context, ouID string, rows []gwmodels.CostUsage) error
	// Since returns the organization's rows from the month starting at from.
	Since(ctx context.Context, ouID string, from time.Time) ([]gwmodels.CostUsage, error)
	// DeleteBefore deletes the organization's rows of months before before, and returns
	// how many went.
	DeleteBefore(ctx context.Context, ouID string, before time.Time) (int64, error)
	// DeleteBeforeAllOrgs deletes every organization's rows of months before before, and
	// returns how many went.
	DeleteBeforeAllOrgs(ctx context.Context, before time.Time) (int64, error)
}

type costUsageRepository struct {
	db *gorm.DB
}

// NewCostUsageRepository creates a CostUsageRepository.
func NewCostUsageRepository(db *gorm.DB) CostUsageRepository {
	return &costUsageRepository{db: db}
}

// costBatchSize bounds one read slice and one multi-row insert (9 columns; SQL Server
// allows 2,100 parameters).
const costBatchSize = 200

type costRowKey struct {
	month  int64
	key    uuid.UUID
	source string
}

func costRowKeyOf(u gwmodels.CostUsage) costRowKey {
	return costRowKey{u.Month.UTC().UnixMicro(), u.CostKey, u.Source}
}

func (r *costUsageRepository) Record(ctx context.Context, ouID string, rows []gwmodels.CostUsage) error {
	if ouID == "" {
		return errNoOrganization
	}
	if len(rows) == 0 {
		return nil
	}
	batch, err := highestCostTotals(ouID, rows, dbx.Now())
	if err != nil {
		return err
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return writeCostTotals(tx, ouID, batch)
	})
}

// highestCostTotals keeps the highest total of each (month, cost key, source) and returns
// them in key order, so two batches write the rows they share in the same order and never
// wait on each other in a cycle.
func highestCostTotals(ouID string, rows []gwmodels.CostUsage, now time.Time) ([]gwmodels.CostUsage, error) {
	byKey := map[costRowKey]gwmodels.CostUsage{}
	for _, u := range rows {
		cost, ok := new(big.Rat).SetString(u.Cost)
		if !ok {
			return nil, fmt.Errorf("cost %q of %s is not a decimal", u.Cost, u.CostKey)
		}
		u.OUID, u.Month, u.Cost, u.UpdatedAt = ouID, u.Month.UTC(), gwutil.CanonicalDecimal(cost), now
		k := costRowKeyOf(u)
		if kept, seen := byKey[k]; seen {
			u, _ = HigherCost(kept, u)
		}
		byKey[k] = u
	}
	out := slices.Collect(maps.Values(byKey))
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if !a.Month.Equal(b.Month) {
			return a.Month.Before(b.Month)
		}
		if a.CostKey != b.CostKey {
			return a.CostKey.String() < b.CostKey.String()
		}
		return a.Source < b.Source
	})
	return out, nil
}

// HigherCost is current raised by report: the cost and each count keep their higher value.
// False when report raises nothing.
func HigherCost(current, report gwmodels.CostUsage) (gwmodels.CostUsage, bool) {
	merged, changed := current, false
	if gwutil.DecimalGreater(report.Cost, current.Cost) {
		merged.Cost, changed = report.Cost, true
	}
	if report.MissingPriceRequests > current.MissingPriceRequests {
		merged.MissingPriceRequests, changed = report.MissingPriceRequests, true
	}
	if report.UsageUnavailableRequests > current.UsageUnavailableRequests {
		merged.UsageUnavailableRequests, changed = report.UsageUnavailableRequests, true
	}
	if changed {
		merged.UpdatedAt = report.UpdatedAt
	}
	return merged, changed
}

// writeCostTotals writes a batch of totals as writeUsageBatch writes budget spend: one read
// and, per row that is new or higher, one write: new rows in multi-row inserts, higher ones
// by a conditional update on the values just read, with no row lock. A row another writer
// inserted or changed in between is read again and raised.
func writeCostTotals(tx *gorm.DB, ouID string, batch []gwmodels.CostUsage) error {
	stored, err := storedCosts(tx, ouID, batch)
	if err != nil {
		return err
	}
	var inserts []gwmodels.CostUsage
	type update struct{ current, merged gwmodels.CostUsage }
	var updates []update
	for _, u := range batch {
		current, ok := stored[costRowKeyOf(u)]
		if !ok {
			inserts = append(inserts, u)
			continue
		}
		if merged, changed := HigherCost(current, u); changed {
			updates = append(updates, update{current, merged})
		}
	}
	for chunk := range slices.Chunk(inserts, costBatchSize) {
		inserted, err := dbx.InsertIfAbsent(tx, &chunk)
		if err != nil {
			return fmt.Errorf("failed to insert cost usage: %w", err)
		}
		if inserted {
			continue
		}
		// Another writer inserted one of them first: row by row, raising those.
		for _, u := range chunk {
			row := u
			inserted, err := dbx.InsertIfAbsent(tx, &row)
			if err != nil {
				return fmt.Errorf("failed to insert cost usage: %w", err)
			}
			if inserted {
				continue
			}
			if err := raiseCost(tx, u); err != nil {
				return err
			}
		}
	}
	for _, up := range updates {
		ok, err := updateCostIf(tx, up.current, up.merged)
		if err != nil {
			return fmt.Errorf("failed to update cost usage: %w", err)
		}
		if ok {
			continue
		}
		if err := raiseCost(tx, up.merged); err != nil {
			return err
		}
	}
	return nil
}

// storedCosts reads the stored rows of a batch's totals, in slices of costBatchSize rows, so
// a query never holds more parameters (SQL Server allows 2,100) or more values in one IN
// list (Oracle allows 1,000) than the database allows.
func storedCosts(tx *gorm.DB, ouID string, batch []gwmodels.CostUsage) (map[costRowKey]gwmodels.CostUsage, error) {
	out := make(map[costRowKey]gwmodels.CostUsage, len(batch))
	for part := range slices.Chunk(batch, costBatchSize) {
		months, keys, sources := map[int64]time.Time{}, map[uuid.UUID]bool{}, map[string]bool{}
		for _, u := range part {
			months[u.Month.UnixMicro()], keys[u.CostKey], sources[u.Source] = u.Month, true, true
		}
		var rows []gwmodels.CostUsage
		if err := tx.Where("org_id = ? AND month IN ? AND cost_key IN ? AND source IN ?", ouID,
			slices.Collect(maps.Values(months)), slices.Collect(maps.Keys(keys)), slices.Collect(maps.Keys(sources))).
			Find(&rows).Error; err != nil {
			return nil, fmt.Errorf("failed to read cost usage: %w", err)
		}
		for _, row := range rows {
			out[costRowKeyOf(row)] = row
		}
	}
	return out, nil
}

const costRowWhere = "org_id = ? AND month = ? AND cost_key = ? AND source = ?"

// updateCostIf raises a row to merged only if it still holds current; false when another
// writer changed it in between.
func updateCostIf(tx *gorm.DB, current, merged gwmodels.CostUsage) (bool, error) {
	res := tx.Model(&gwmodels.CostUsage{}).
		Where(costRowWhere+" AND cost = ? AND missing_price_requests = ? AND usage_unavailable_requests = ?",
			current.OUID, current.Month, current.CostKey, current.Source,
			current.Cost, current.MissingPriceRequests, current.UsageUnavailableRequests).
		Updates(map[string]any{
			"cost":                       merged.Cost,
			"missing_price_requests":     merged.MissingPriceRequests,
			"usage_unavailable_requests": merged.UsageUnavailableRequests,
			"updated_at":                 merged.UpdatedAt,
		})
	return res.RowsAffected == 1, res.Error
}

// raiseCost reads a row another writer just changed and raises it by report, a few times.
func raiseCost(tx *gorm.DB, report gwmodels.CostUsage) error {
	for range 5 {
		var current gwmodels.CostUsage
		if err := tx.Where(costRowWhere, report.OUID, report.Month, report.CostKey, report.Source).
			Take(&current).Error; err != nil {
			return fmt.Errorf("failed to read cost usage: %w", err)
		}
		merged, changed := HigherCost(current, report)
		if !changed {
			return nil
		}
		ok, err := updateCostIf(tx, current, merged)
		if err != nil {
			return fmt.Errorf("failed to update cost usage: %w", err)
		}
		if ok {
			return nil
		}
	}
	return fmt.Errorf("cost usage %s of source %q kept changing while it was written", report.CostKey, report.Source)
}

func (r *costUsageRepository) Since(ctx context.Context, ouID string, from time.Time) ([]gwmodels.CostUsage, error) {
	if ouID == "" {
		return nil, errNoOrganization
	}
	rows := []gwmodels.CostUsage{}
	if err := r.db.WithContext(ctx).Where("org_id = ? AND month >= ?", ouID, from.UTC()).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to read cost usage: %w", err)
	}
	return rows, nil
}

func (r *costUsageRepository) DeleteBefore(ctx context.Context, ouID string, before time.Time) (int64, error) {
	if ouID == "" {
		return 0, errNoOrganization
	}
	res := r.db.WithContext(ctx).Where("org_id = ? AND month < ?", ouID, before.UTC()).Delete(&gwmodels.CostUsage{})
	if res.Error != nil {
		return 0, fmt.Errorf("failed to delete old cost usage: %w", res.Error)
	}
	return res.RowsAffected, nil
}

func (r *costUsageRepository) DeleteBeforeAllOrgs(ctx context.Context, before time.Time) (int64, error) {
	res := r.db.WithContext(ctx).Where("month < ?", before.UTC()).Delete(&gwmodels.CostUsage{})
	if res.Error != nil {
		return 0, fmt.Errorf("failed to delete old cost usage: %w", res.Error)
	}
	return res.RowsAffected, nil
}
