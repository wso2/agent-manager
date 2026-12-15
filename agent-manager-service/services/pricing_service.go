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

package services

import (
	"context"
	"fmt"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/spec"
)

// Page sizes of the catalog.
const (
	pricingDefaultLimit = 50
	pricingMaxLimit     = 200
)

// PricingQuery is a page of the catalog: models whose name contains Search, of one Provider. Sort
// is "model" (the default) or "provider". A Limit of 0 is the default page size.
type PricingQuery struct {
	Search, Provider, Sort string
	Limit, Offset          int
}

// PricingSaved is what a pushed price file did: the entries it listed, the entries it skipped as
// unusable, the models it added to the organization's catalog and the stored prices it replaced.
type PricingSaved struct{ Sent, Skipped, Added, Updated int }

// PricingService keeps each organization's model price catalog from the price files its gateways
// send.
type PricingService interface {
	// Save sanitizes a gateway's price file and puts it into the organization's catalog: new models
	// are added and changed prices replace the stored ones, so the last push wins, and models the
	// file lacks stay (the catalog is the union of the organization's gateways). A file it refuses is
	// an error wrapping utils.ErrInvalidPricing.
	Save(ctx context.Context, ouID string, body []byte) (PricingSaved, error)
	// Catalog returns a page of the organization's catalog, with every provider in it and when a
	// price was last added or changed.
	Catalog(ctx context.Context, ouID string, q PricingQuery) (*spec.ModelPriceList, error)
}

type pricingService struct {
	repo repositories.ModelPriceRepository
}

// NewPricingService creates a PricingService.
func NewPricingService(repo repositories.ModelPriceRepository) PricingService {
	return &pricingService{repo: repo}
}

func (s *pricingService) Save(ctx context.Context, ouID string, body []byte) (PricingSaved, error) {
	clean, err := SanitizePricing(body)
	if err != nil {
		return PricingSaved{}, err
	}
	changes, err := s.repo.Upsert(ctx, ouID, clean.Rows)
	if err != nil {
		return PricingSaved{Sent: clean.Sent, Skipped: clean.Skipped}, fmt.Errorf("failed to store model prices: %w", err)
	}
	return PricingSaved{Sent: clean.Sent, Skipped: clean.Skipped, Added: changes.Added, Updated: changes.Updated}, nil
}

func (s *pricingService) Catalog(ctx context.Context, ouID string, q PricingQuery) (*spec.ModelPriceList, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = pricingDefaultLimit
	}
	limit = min(limit, pricingMaxLimit)
	offset := max(q.Offset, 0)
	rows, total, err := s.repo.List(ctx, ouID, repositories.ModelPriceFilter{
		Search: q.Search, Provider: q.Provider, ByProvider: q.Sort == "provider", Limit: limit, Offset: offset,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list model prices: %w", err)
	}
	providers, err := s.repo.Providers(ctx, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to list price providers: %w", err)
	}
	newest, err := s.repo.Newest(ctx, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to read when prices last changed: %w", err)
	}
	prices := make([]spec.ModelPrice, 0, len(rows))
	for _, r := range rows {
		prices = append(prices, modelPriceResponse(r))
	}
	// total is bounded by the catalog size, limit and offset by the checks above.
	out := spec.NewModelPriceList(append([]string{}, providers...), int32(total), int32(limit), int32(offset), prices) //nolint:gosec // paging bounds
	out.UpdatedAt = *spec.NewNullableTime(newest)
	return out, nil
}

// modelPriceResponse is a stored model in the API's shape: a price the file lacked is null.
func modelPriceResponse(r models.ModelPrice) spec.ModelPrice {
	m := spec.NewModelPrice(r.Model)
	m.Provider = *spec.NewNullableString(r.Provider)
	m.InputPer1M = *spec.NewNullableString(r.InputPerMillion)
	m.OutputPer1M = *spec.NewNullableString(r.OutputPerMillion)
	m.CachedInputPer1M = *spec.NewNullableString(r.CachedInputPerMillion)
	return *m
}
