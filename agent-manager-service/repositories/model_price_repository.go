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
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wso2/agent-manager/agent-manager-service/models"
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
//go:generate moq -rm -fmt goimports -skip-ensure -pkg repomocks -out repomocks/model_price_repository_mock.go . ModelPriceRepository:ModelPriceRepositoryMock
type ModelPriceRepository interface {
	// Upsert puts rows into the organization's catalog, in one transaction: a model not stored
	// yet is added and a stored one whose price differs is replaced, so the last push wins.
	// A model with the price it already has is not written.
	Upsert(ctx context.Context, ouID string, rows []models.ModelPrice) (PriceChanges, error)
	// List returns a page of the organization's catalog and how many models match the filter.
	List(ctx context.Context, ouID string, f ModelPriceFilter) ([]models.ModelPrice, int64, error)
	// Providers returns the distinct providers of the organization's catalog, sorted.
	Providers(ctx context.Context, ouID string) ([]string, error)
	// Newest returns when a price was last added or changed, or nil with an empty catalog.
	Newest(ctx context.Context, ouID string) (*time.Time, error)
}

type modelPriceRepository struct {
	db *gorm.DB
}

// NewModelPriceRepository creates a ModelPriceRepository.
func NewModelPriceRepository(db *gorm.DB) ModelPriceRepository {
	return &modelPriceRepository{db: db}
}

func (r *modelPriceRepository) Upsert(ctx context.Context, ouID string, rows []models.ModelPrice) (PriceChanges, error) {
	if ouID == "" {
		return PriceChanges{}, errNoOrganization
	}
	if len(rows) == 0 {
		return PriceChanges{}, nil
	}
	// In model order: a catalog with no row yet has none to lock, so two pushes that add models insert
	// them in the same order and one never waits on the other's row while that one waits on its own.
	rows = slices.SortedFunc(slices.Values(rows), func(a, b models.ModelPrice) int { return strings.Compare(a.Model, b.Model) })
	var changes PriceChanges
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Most pushes find every price stored as it is: read what is stored, so those cost no write.
		stored := make(map[string]models.ModelPrice, len(rows))
		names := make([]string, 0, len(rows))
		for _, row := range rows {
			names = append(names, row.Model)
		}
		for chunk := range slices.Chunk(names, maxInList) {
			var found []models.ModelPrice
			if err := tx.Where("ou_id = ? AND model IN ?", ouID, chunk).Find(&found).Error; err != nil {
				return fmt.Errorf("failed to read stored model prices: %w", err)
			}
			for _, f := range found {
				stored[f.Model] = f
			}
		}
		if !pricesDiffer(rows, stored) {
			return nil
		}
		// Something changes: hold the organization's catalog, in one order, and compare with what it
		// holds now, so that two pushes at once apply one after the other instead of mixing.
		var held []models.ModelPrice
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("ou_id = ?", ouID).Order("model").Find(&held).Error; err != nil {
			return fmt.Errorf("failed to lock stored model prices: %w", err)
		}
		for _, h := range held {
			stored[h.Model] = h
		}
		// Read under the lock, so a push that waited is not stamped earlier than the one it waited for.
		now := time.Now().UTC().Truncate(time.Microsecond)
		for _, row := range rows {
			row.OUID, row.UpdatedAt = ouID, now
			current, exists := stored[row.Model]
			if exists && samePrice(current, row) {
				continue
			}
			if !exists {
				inserted, err := insertIfAbsent(tx, &row)
				if err != nil {
					return fmt.Errorf("failed to store model price: %w", err)
				}
				if inserted {
					changes.Added++
					continue
				}
				// Another push stored it meanwhile; this one is later, so it replaces it.
			}
			res := tx.Model(&models.ModelPrice{}).Where("ou_id = ? AND model = ?", ouID, row.Model).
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
func pricesDiffer(rows []models.ModelPrice, stored map[string]models.ModelPrice) bool {
	return slices.ContainsFunc(rows, func(row models.ModelPrice) bool {
		current, exists := stored[row.Model]
		return !exists || !samePrice(current, row)
	})
}

// samePrice reports whether two rows of one model carry the same provider and prices.
func samePrice(a, b models.ModelPrice) bool {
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

// containsPattern is the LIKE pattern, escaped with likeEscape, of the values that contain text.
func containsPattern(text string) string {
	escaped := strings.NewReplacer(likeEscape, likeEscape+likeEscape, "%", likeEscape+"%", "_", likeEscape+"_").Replace(text)
	return "%" + escaped + "%"
}

func (r *modelPriceRepository) filtered(ctx context.Context, ouID string, f ModelPriceFilter) *gorm.DB {
	q := r.db.WithContext(ctx).Model(&models.ModelPrice{}).Where("ou_id = ?", ouID)
	if search := strings.ToLower(strings.TrimSpace(f.Search)); search != "" {
		q = q.Where("LOWER(model) LIKE ? ESCAPE '"+likeEscape+"'", containsPattern(search))
	}
	if provider := strings.TrimSpace(f.Provider); provider != "" {
		q = q.Where("provider = ?", provider)
	}
	return q
}

func (r *modelPriceRepository) List(ctx context.Context, ouID string, f ModelPriceFilter) ([]models.ModelPrice, int64, error) {
	if ouID == "" {
		return nil, 0, errNoOrganization
	}
	var total int64
	if err := r.filtered(ctx, ouID, f).Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count model prices: %w", err)
	}
	var rows []models.ModelPrice
	q := r.filtered(ctx, ouID, f)
	if f.ByProvider {
		q = q.Order("(provider IS NULL OR provider = '') ASC").Order("COALESCE(provider, '') ASC")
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

func (r *modelPriceRepository) Providers(ctx context.Context, ouID string) ([]string, error) {
	if ouID == "" {
		return nil, errNoOrganization
	}
	var out []string
	err := r.db.WithContext(ctx).Model(&models.ModelPrice{}).
		Where("ou_id = ? AND provider IS NOT NULL AND provider <> ''", ouID).Distinct().Order("provider ASC").Pluck("provider", &out).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list model price providers: %w", err)
	}
	return out, nil
}

func (r *modelPriceRepository) Newest(ctx context.Context, ouID string) (*time.Time, error) {
	if ouID == "" {
		return nil, errNoOrganization
	}
	var row models.ModelPrice
	err := r.db.WithContext(ctx).Where("ou_id = ?", ouID).Order("updated_at DESC").Limit(1).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil //nolint:nilnil // no model price is stored yet
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read the newest model price: %w", err)
	}
	t := row.UpdatedAt.UTC()
	return &t, nil
}
