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

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// ModelPriceFilter is a page of the catalog: models whose name contains Search
// (case-insensitive), of one Provider, by model name.
type ModelPriceFilter struct {
	Search, Provider string
	// ByProvider lists providers A to Z (models without one last), then by model name.
	ByProvider    bool
	Limit, Offset int
}

// PriceChanges is what a push did to an organization's catalog: the models it added and the
// stored prices it replaced. A model listed with the price it already has is neither.
type PriceChanges struct{ Added, Updated int }

// ModelPriceRepository keeps each organization's model price catalog.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg gwrepomocks -out gwrepomocks/model_price_repository_mock.go . ModelPriceRepository:ModelPriceRepositoryMock
type ModelPriceRepository interface {
	// Upsert puts rows into the organization's catalog, in one transaction: a model not stored
	// yet is added and a stored one whose price differs is replaced, so the last push wins.
	// A model with the price it already has is not written.
	Upsert(ctx context.Context, orgID string, rows []gwmodels.ModelPrice) (PriceChanges, error)
	// List returns a page of the organization's catalog and how many models match the filter.
	List(ctx context.Context, orgID string, f ModelPriceFilter) ([]gwmodels.ModelPrice, int64, error)
	// Providers returns the distinct providers of the organization's catalog, sorted.
	Providers(ctx context.Context, orgID string) ([]string, error)
	// Newest returns when a price was last added or changed, or nil with an empty catalog.
	Newest(ctx context.Context, orgID string) (*time.Time, error)
}

type modelPriceRepository struct {
	db *gorm.DB
}

// NewModelPriceRepository creates a ModelPriceRepository.
func NewModelPriceRepository(db *gorm.DB) ModelPriceRepository {
	return &modelPriceRepository{db: db}
}

func (r *modelPriceRepository) Upsert(ctx context.Context, orgID string, rows []gwmodels.ModelPrice) (PriceChanges, error) {
	if len(rows) == 0 {
		return PriceChanges{}, nil
	}
	var changes PriceChanges
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Most pushes find every price stored as it is: read what is stored, so those cost no write.
		stored := make(map[string]gwmodels.ModelPrice, len(rows))
		names := make([]string, 0, len(rows))
		for _, row := range rows {
			names = append(names, row.Model)
		}
		for _, chunk := range dbx.Chunks(names) {
			var found []gwmodels.ModelPrice
			if err := tx.Where("org_id = ? AND model IN ?", orgID, chunk).Find(&found).Error; err != nil {
				return fmt.Errorf("failed to read stored model prices: %w", err)
			}
			for _, f := range found {
				stored[f.Model] = f
			}
		}
		if !pricesDiffer(rows, stored) {
			return nil
		}
		// Something changes: hold the organization's catalog and compare with what it holds now,
		// so that two pushes at once apply one after the other instead of mixing.
		if _, err := dbx.LockRows(tx, gwmodels.ModelPrice{}.TableName(), "updated_at", "org_id = ?", orgID); err != nil {
			return fmt.Errorf("failed to lock stored model prices: %w", err)
		}
		var held []gwmodels.ModelPrice
		if err := tx.Where("org_id = ?", orgID).Find(&held).Error; err != nil {
			return fmt.Errorf("failed to read stored model prices: %w", err)
		}
		for _, h := range held {
			stored[h.Model] = h
		}
		// Read under the lock, so a push that waited is not stamped earlier than the one it waited for.
		now := dbx.Now()
		for _, row := range rows {
			row.OrgID, row.UpdatedAt = orgID, now
			current, exists := stored[row.Model]
			if exists && samePrice(current, row) {
				continue
			}
			if !exists {
				inserted, err := dbx.InsertIfAbsent(tx, &row)
				if err != nil {
					return fmt.Errorf("failed to store model price: %w", err)
				}
				if inserted {
					changes.Added++
					continue
				}
				// Another push stored it meanwhile; this one is later, so it replaces it.
			}
			res := tx.Model(&gwmodels.ModelPrice{}).Where("org_id = ? AND model = ?", orgID, row.Model).
				Select("provider", "input_per_million", "output_per_million", "cached_input_per_million", "updated_at").Updates(&row)
			if res.Error != nil {
				return fmt.Errorf("failed to update model price: %w", res.Error)
			}
			changes.Updated++
		}
		return nil
	})
	if err != nil {
		return PriceChanges{}, err
	}
	return changes, nil
}

// pricesDiffer reports whether a row adds a model to the stored prices or changes one.
func pricesDiffer(rows []gwmodels.ModelPrice, stored map[string]gwmodels.ModelPrice) bool {
	return slices.ContainsFunc(rows, func(row gwmodels.ModelPrice) bool {
		current, exists := stored[row.Model]
		return !exists || !samePrice(current, row)
	})
}

// samePrice reports whether two rows of one model carry the same provider and prices.
func samePrice(a, b gwmodels.ModelPrice) bool {
	return equalPtr(a.Provider, b.Provider) && equalPtr(a.InputPerMillion, b.InputPerMillion) &&
		equalPtr(a.OutputPerMillion, b.OutputPerMillion) && equalPtr(a.CachedInputPerMillion, b.CachedInputPerMillion)
}

func equalPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// likeEscape is the escape character of a search's LIKE pattern.
const likeEscape = "!"

func (r *modelPriceRepository) filtered(ctx context.Context, orgID string, f ModelPriceFilter) *gorm.DB {
	q := r.db.WithContext(ctx).Model(&gwmodels.ModelPrice{}).Where("org_id = ?", orgID)
	if search := strings.ToLower(strings.TrimSpace(f.Search)); search != "" {
		escaped := strings.NewReplacer(likeEscape, likeEscape+likeEscape, "%", likeEscape+"%", "_", likeEscape+"_").Replace(search)
		q = q.Where("LOWER(model) LIKE ? ESCAPE '"+likeEscape+"'", "%"+escaped+"%")
	}
	if provider := strings.TrimSpace(f.Provider); provider != "" {
		q = q.Where("provider = ?", provider)
	}
	return q
}

func (r *modelPriceRepository) List(ctx context.Context, orgID string, f ModelPriceFilter) ([]gwmodels.ModelPrice, int64, error) {
	var total int64
	if err := r.filtered(ctx, orgID, f).Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count model prices: %w", err)
	}
	var rows []gwmodels.ModelPrice
	q := r.filtered(ctx, orgID, f)
	if f.ByProvider {
		q = q.Order("CASE WHEN provider IS NULL OR provider = '' THEN 1 ELSE 0 END ASC").Order("COALESCE(provider, '') ASC")
	}
	q = q.Order("model ASC")
	if f.Limit > 0 {
		q = q.Limit(f.Limit)
	}
	if f.Offset > 0 {
		q = q.Offset(f.Offset)
	}
	if err := q.Find(&rows).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to list model prices: %w", err)
	}
	return rows, total, nil
}

func (r *modelPriceRepository) Providers(ctx context.Context, orgID string) ([]string, error) {
	var out []string
	err := r.db.WithContext(ctx).Model(&gwmodels.ModelPrice{}).
		Where("org_id = ? AND provider IS NOT NULL AND provider <> ''", orgID).Distinct().Order("provider ASC").Pluck("provider", &out).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list model price providers: %w", err)
	}
	return out, nil
}

func (r *modelPriceRepository) Newest(ctx context.Context, orgID string) (*time.Time, error) {
	var row gwmodels.ModelPrice
	err := r.db.WithContext(ctx).Where("org_id = ?", orgID).Order("updated_at DESC").Limit(1).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil //nolint:nilnil // no model price is stored yet
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read the newest model price: %w", err)
	}
	t := row.UpdatedAt.UTC()
	return &t, nil
}
