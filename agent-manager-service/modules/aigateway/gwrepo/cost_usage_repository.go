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
	"math/big"
	"sort"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// CostUsageRepository keeps what LLM traffic cost per month and combination of values
// (AI cost stats).
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg gwrepomocks -out gwrepomocks/cost_usage_repository_mock.go . CostUsageRepository:CostUsageRepositoryMock
type CostUsageRepository interface {
	// ApplyBatch adds a gateway's cost increments, exactly once per (organization, source,
	// seq), in one transaction: it takes the source's cursor, and when seq is above the
	// cursor's last_seq adds each row's cost and counters to the row of its (organization,
	// month, cost key) (exact decimal addition) and sets last_seq to seq. A seq at or below
	// last_seq was applied already: nothing is added and it reports false. A gap above
	// last_seq+1 is accepted. Any error rolls the transaction back, cursor included, so the
	// same batch can be sent again.
	ApplyBatch(ctx context.Context, ouID, source string, seq int64, rows []gwmodels.CostUsage) (applied bool, err error)
	// Since returns the organization's rows from the month starting at from.
	Since(ctx context.Context, ouID string, from time.Time) ([]gwmodels.CostUsage, error)
	// DeleteBefore deletes the organization's rows of months before before, and returns
	// how many went.
	DeleteBefore(ctx context.Context, ouID string, before time.Time) (int64, error)
	// DeleteCursorsBefore deletes the organization's cursors not updated since before, and
	// returns how many went.
	DeleteCursorsBefore(ctx context.Context, ouID string, before time.Time) (int64, error)
}

type costUsageRepository struct {
	db *gorm.DB
}

// NewCostUsageRepository creates a CostUsageRepository.
func NewCostUsageRepository(db *gorm.DB) CostUsageRepository {
	return &costUsageRepository{db: db}
}

type costRowKey struct {
	month int64
	key   uuid.UUID
}

func costRowKeyOf(u gwmodels.CostUsage) costRowKey {
	return costRowKey{u.Month.UTC().UnixMicro(), u.CostKey}
}

func (r *costUsageRepository) ApplyBatch(ctx context.Context, ouID, source string, seq int64, rows []gwmodels.CostUsage) (bool, error) {
	now := dbx.Now()
	merged, err := mergeCostIncrements(ouID, rows, now)
	if err != nil {
		return false, err
	}
	applied := false
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		applied = false
		// The cursor first: the conditional update takes its row lock, so a second delivery of
		// the same (source, seq) waits here and then finds last_seq already at seq.
		if _, err := dbx.InsertIfAbsent(tx, &gwmodels.CostReportCursor{OUID: ouID, Source: source, UpdatedAt: now}); err != nil {
			return fmt.Errorf("failed to create the cost report cursor: %w", err)
		}
		res := tx.Model(&gwmodels.CostReportCursor{}).
			Where("org_id = ? AND source = ? AND last_seq < ?", ouID, source, seq).
			Updates(map[string]any{"last_seq": seq, "updated_at": now})
		if res.Error != nil {
			return fmt.Errorf("failed to advance the cost report cursor: %w", res.Error)
		}
		if res.RowsAffected == 0 {
			return nil // applied before
		}
		if err := addCostIncrements(tx, merged); err != nil {
			return err
		}
		applied = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return applied, nil
}

// mergeCostIncrements sums the rows that share a key and returns them in key order, so
// two batches lock rows in the same order and never wait on each other in a cycle.
func mergeCostIncrements(ouID string, rows []gwmodels.CostUsage, now time.Time) ([]gwmodels.CostUsage, error) {
	byKey := map[costRowKey]*gwmodels.CostUsage{}
	sums := map[costRowKey]*big.Rat{}
	for _, u := range rows {
		inc, ok := new(big.Rat).SetString(u.Cost)
		if !ok {
			return nil, fmt.Errorf("cost %q of %s is not a decimal", u.Cost, u.CostKey)
		}
		u.OUID, u.Month, u.UpdatedAt = ouID, u.Month.UTC(), now
		k := costRowKeyOf(u)
		if m, seen := byKey[k]; seen {
			sums[k].Add(sums[k], inc)
			m.MissingPriceRequests += u.MissingPriceRequests
			m.UsageUnavailableRequests += u.UsageUnavailableRequests
			continue
		}
		byKey[k] = &u
		sums[k] = inc
	}
	out := make([]gwmodels.CostUsage, 0, len(byKey))
	for k, m := range byKey {
		m.Cost = FormatCostDecimal(sums[k])
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Month.Equal(out[j].Month) {
			return out[i].Month.Before(out[j].Month)
		}
		return out[i].CostKey.String() < out[j].CostKey.String()
	})
	return out, nil
}

// FormatCostDecimal is a decimal exactly as stored: no trailing zeros, up to 12 decimals.
func FormatCostDecimal(r *big.Rat) string {
	s := r.FloatString(12)
	for s[len(s)-1] == '0' {
		s = s[:len(s)-1]
	}
	if s[len(s)-1] == '.' {
		s = s[:len(s)-1]
	}
	return s
}

// addCostIncrements adds each row's cost and counters to the stored row, inserting the
// row when it is new. Rows are handled one by one in key order: the stored row is locked
// first (dbx.LockRows), so a concurrent batch of another source waits for this transaction
// instead of overwriting its sum, and two batches never wait on each other in a cycle.
func addCostIncrements(tx *gorm.DB, rows []gwmodels.CostUsage) error {
	const table = "mod_ai_gateway_cost_usage"
	const where = "org_id = ? AND month = ? AND cost_key = ?"
	for _, u := range rows {
		locked, err := dbx.LockRows(tx, table, "cost", where, u.OUID, u.Month, u.CostKey)
		if err != nil {
			return fmt.Errorf("failed to lock cost usage: %w", err)
		}
		if locked == 0 {
			row := u
			inserted, err := dbx.InsertIfAbsent(tx, &row)
			if err != nil {
				return fmt.Errorf("failed to insert cost usage: %w", err)
			}
			if inserted {
				continue
			}
			// Another batch inserted it first and has committed: lock it now.
			if locked, err = dbx.LockRows(tx, table, "cost", where, u.OUID, u.Month, u.CostKey); err != nil || locked == 0 {
				if err == nil {
					err = fmt.Errorf("cost usage %s disappeared while it was written", u.CostKey)
				}
				return fmt.Errorf("failed to lock cost usage: %w", err)
			}
		}
		var cur gwmodels.CostUsage
		if err := tx.Where(where, u.OUID, u.Month, u.CostKey).Take(&cur).Error; err != nil {
			return fmt.Errorf("failed to read cost usage: %w", err)
		}
		sum, ok := new(big.Rat).SetString(cur.Cost)
		if !ok {
			sum = new(big.Rat)
		}
		inc, _ := new(big.Rat).SetString(u.Cost)
		res := tx.Model(&gwmodels.CostUsage{}).Where(where, u.OUID, u.Month, u.CostKey).
			Updates(map[string]any{
				"cost":                       FormatCostDecimal(sum.Add(sum, inc)),
				"missing_price_requests":     cur.MissingPriceRequests + u.MissingPriceRequests,
				"usage_unavailable_requests": cur.UsageUnavailableRequests + u.UsageUnavailableRequests,
				"updated_at":                 u.UpdatedAt,
			})
		if res.Error != nil {
			return fmt.Errorf("failed to update cost usage: %w", res.Error)
		}
	}
	return nil
}

func (r *costUsageRepository) Since(ctx context.Context, ouID string, from time.Time) ([]gwmodels.CostUsage, error) {
	rows := []gwmodels.CostUsage{}
	if err := r.db.WithContext(ctx).Where("org_id = ? AND month >= ?", ouID, from.UTC()).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to read cost usage: %w", err)
	}
	return rows, nil
}

func (r *costUsageRepository) DeleteBefore(ctx context.Context, ouID string, before time.Time) (int64, error) {
	res := r.db.WithContext(ctx).Where("org_id = ? AND month < ?", ouID, before.UTC()).Delete(&gwmodels.CostUsage{})
	if res.Error != nil {
		return 0, fmt.Errorf("failed to delete old cost usage: %w", res.Error)
	}
	return res.RowsAffected, nil
}

func (r *costUsageRepository) DeleteCursorsBefore(ctx context.Context, ouID string, before time.Time) (int64, error) {
	res := r.db.WithContext(ctx).Where("org_id = ? AND updated_at < ?", ouID, before.UTC()).Delete(&gwmodels.CostReportCursor{})
	if res.Error != nil {
		return 0, fmt.Errorf("failed to delete old cost report cursors: %w", res.Error)
	}
	return res.RowsAffected, nil
}
