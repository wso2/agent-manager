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
	"fmt"
	"math/big"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// CostUsageRepository keeps what LLM traffic cost per organization, month, combination of values
// and source.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg repomocks -out repomocks/cost_usage_repository_mock.go . CostUsageRepository:CostUsageRepositoryMock
type CostUsageRepository interface {
	// Record keeps, for the row of each (organization, month, cost key, source), the higher of what
	// is stored and what is reported, of the cost and of each count, in one transaction: on any
	// error no row changes. A repeated or lower total changes nothing.
	Record(ctx context.Context, ouID string, rows []models.CostUsage) error
	// Since returns the organization's rows of the months starting at or after from.
	Since(ctx context.Context, ouID string, from time.Time) ([]models.CostUsage, error)
	// DeleteBefore deletes the organization's rows of months before before. It returns how many
	// rows went.
	DeleteBefore(ctx context.Context, ouID string, before time.Time) (int64, error)
	// DeleteBeforeAllOrgs deletes every organization's rows of months before before, those of
	// organizations that no longer report too. It returns how many rows went.
	DeleteBeforeAllOrgs(ctx context.Context, before time.Time) (int64, error)
}

type costUsageRepository struct {
	db *gorm.DB
}

// NewCostUsageRepository creates a CostUsageRepository.
func NewCostUsageRepository(db *gorm.DB) CostUsageRepository {
	return &costUsageRepository{db: db}
}

// costInsertBatchSize bounds one multi-row insert (9 parameters each).
const costInsertBatchSize = 200

type costRowKey struct {
	month  int64
	key    uuid.UUID
	source string
}

// highestCostRows keeps the highest total of each (month, cost key, source), as one statement may
// touch a row only once, and returns them in key order, so that two writes always lock the rows
// they share in the same order. The dimensions of the first row of a key are kept.
func highestCostRows(rows []models.CostUsage, now time.Time) ([]models.CostUsage, error) {
	highest := map[costRowKey]*models.CostUsage{}
	amounts := map[costRowKey]*big.Rat{}
	for _, u := range rows {
		u.Month = u.Month.UTC()
		k := costRowKey{u.Month.UnixMicro(), u.CostKey, u.Source}
		amount, ok := new(big.Rat).SetString(u.Cost)
		if !ok || amount.Sign() < 0 {
			return nil, fmt.Errorf("cost %s: amount is not a non-negative decimal", u.CostKey)
		}
		if kept, seen := highest[k]; seen {
			if amount.Cmp(amounts[k]) > 0 {
				amounts[k] = amount
			}
			kept.MissingPriceRequests = max(kept.MissingPriceRequests, u.MissingPriceRequests)
			kept.UsageUnavailableRequests = max(kept.UsageUnavailableRequests, u.UsageUnavailableRequests)
			continue
		}
		u.UpdatedAt = now
		highest[k] = &u
		amounts[k] = amount
	}
	out := make([]models.CostUsage, 0, len(highest))
	for k, u := range highest {
		u.Cost = utils.CanonicalDecimal(amounts[k])
		out = append(out, *u)
	}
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

func (r *costUsageRepository) Record(ctx context.Context, ouID string, rows []models.CostUsage) error {
	if ouID == "" {
		return errNoOrganization
	}
	batch, err := highestCostRows(rows, time.Now().UTC().Truncate(time.Microsecond))
	if err != nil {
		return err
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for chunk := range slices.Chunk(batch, costInsertBatchSize) {
			if err := recordCostRows(tx, ouID, chunk); err != nil {
				return err
			}
		}
		return nil
	})
}

// recordCostRows writes rows with one statement. PostgreSQL compares the cost as numeric; it is
// stored without trailing zeros, as a gateway reports it. A row that is not higher in anything is
// left as it is.
func recordCostRows(tx *gorm.DB, ouID string, rows []models.CostUsage) error {
	if len(rows) == 0 {
		return nil
	}
	var sb strings.Builder
	sb.WriteString("INSERT INTO cost_usages (ou_id, month, cost_key, source, dimensions, cost, missing_price_requests, usage_unavailable_requests, updated_at) VALUES ")
	args := make([]any, 0, len(rows)*9)
	for i, u := range rows {
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString("(?, ?, ?, ?, ?::jsonb, ?, ?, ?, ?)")
		args = append(args, ouID, u.Month, u.CostKey, u.Source, u.Dimensions, u.Cost, u.MissingPriceRequests, u.UsageUnavailableRequests, u.UpdatedAt)
	}
	sb.WriteString(` ON CONFLICT (ou_id, month, cost_key, source) DO UPDATE SET
 cost = trim_scale(GREATEST(cost_usages.cost::numeric, EXCLUDED.cost::numeric))::text,
 missing_price_requests = GREATEST(cost_usages.missing_price_requests, EXCLUDED.missing_price_requests),
 usage_unavailable_requests = GREATEST(cost_usages.usage_unavailable_requests, EXCLUDED.usage_unavailable_requests),
 updated_at = EXCLUDED.updated_at
 WHERE EXCLUDED.cost::numeric > cost_usages.cost::numeric
 OR EXCLUDED.missing_price_requests > cost_usages.missing_price_requests
 OR EXCLUDED.usage_unavailable_requests > cost_usages.usage_unavailable_requests`)
	if err := tx.Exec(sb.String(), args...).Error; err != nil {
		return fmt.Errorf("failed to record cost usage: %w", err)
	}
	return nil
}

func (r *costUsageRepository) Since(ctx context.Context, ouID string, from time.Time) ([]models.CostUsage, error) {
	if ouID == "" {
		return nil, errNoOrganization
	}
	rows := []models.CostUsage{}
	if err := r.db.WithContext(ctx).Where("ou_id = ? AND month >= ?", ouID, from.UTC()).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to read cost usage: %w", err)
	}
	return rows, nil
}

func (r *costUsageRepository) DeleteBefore(ctx context.Context, ouID string, before time.Time) (int64, error) {
	if ouID == "" {
		return 0, errNoOrganization
	}
	res := r.db.WithContext(ctx).Where("ou_id = ? AND month < ?", ouID, before.UTC()).Delete(&models.CostUsage{})
	if res.Error != nil {
		return 0, fmt.Errorf("failed to delete old cost usage: %w", res.Error)
	}
	return res.RowsAffected, nil
}

func (r *costUsageRepository) DeleteBeforeAllOrgs(ctx context.Context, before time.Time) (int64, error) {
	res := r.db.WithContext(ctx).Where("month < ?", before.UTC()).Delete(&models.CostUsage{})
	if res.Error != nil {
		return 0, fmt.Errorf("failed to delete old cost usage: %w", res.Error)
	}
	return res.RowsAffected, nil
}
