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

package gwsvc

import (
	"context"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

const (
	pricingDefaultLimit = 50
	pricingMaxLimit     = 200
)

// PricingSaved is what a pushed price file did: the entries it listed, the entries it
// skipped as unusable, the models it added to the organization's catalog and the stored
// prices it replaced.
type PricingSaved struct{ Sent, Skipped, Added, Updated int }

// PricingQuery is a page of the catalog: models whose name contains Search, of one Provider.
// A Limit of 0 is the default page size.
type PricingQuery struct {
	Search, Provider string
	// Sort is "model" (the default) or "provider".
	Sort          string
	Limit, Offset int
}

// PricingService keeps each organization's model price catalog from the price files its
// gateways send, and serves it read-only.
type PricingService interface {
	// Save sanitizes a gateway's price file and puts it into the organization's catalog: new
	// models are added and changed prices replace the stored ones, so the last push wins. It
	// returns a *BudgetError for a file it refuses.
	Save(ctx context.Context, orgID string, body []byte) (PricingSaved, error)
	// Catalog returns a page of the organization's catalog by model name, with every provider
	// and when a price was last added or changed.
	Catalog(ctx context.Context, orgID string, q PricingQuery) (*apiv1.ModelPriceList, error)
}

type pricingService struct {
	repo gwrepo.ModelPriceRepository
}

// NewPricingService creates a PricingService.
func NewPricingService(repo gwrepo.ModelPriceRepository) PricingService {
	return &pricingService{repo: repo}
}

func (s *pricingService) Save(ctx context.Context, orgID string, body []byte) (PricingSaved, error) {
	clean, err := SanitizePricing(body)
	if err != nil {
		return PricingSaved{}, err
	}
	changes, err := s.repo.Upsert(ctx, orgID, clean.Rows)
	if err != nil {
		return PricingSaved{}, err
	}
	return PricingSaved{Sent: clean.Sent, Skipped: clean.Skipped, Added: changes.Added, Updated: changes.Updated}, nil
}

func (s *pricingService) Catalog(ctx context.Context, orgID string, q PricingQuery) (*apiv1.ModelPriceList, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = pricingDefaultLimit
	}
	limit = min(limit, pricingMaxLimit)
	offset := max(q.Offset, 0)
	rows, total, err := s.repo.List(ctx, orgID, gwrepo.ModelPriceFilter{Search: q.Search, Provider: q.Provider, ByProvider: q.Sort == "provider", Limit: limit, Offset: offset})
	if err != nil {
		return nil, err
	}
	providers, err := s.repo.Providers(ctx, orgID)
	if err != nil {
		return nil, err
	}
	newest, err := s.repo.Newest(ctx, orgID)
	if err != nil {
		return nil, err
	}
	models := make([]apiv1.ModelPrice, 0, len(rows))
	for _, r := range rows {
		models = append(models, modelPriceResponse(r))
	}
	out := apiv1.NewModelPriceList(append([]string{}, providers...), int32(total), int32(limit), int32(offset), models) //nolint:gosec // paging bounds
	out.UpdatedAt = *apiv1.NewNullableTime(newest)
	return out, nil
}

// modelPriceResponse is a stored model in the API's shape: a price the file lacked is null.
func modelPriceResponse(r gwmodels.ModelPrice) apiv1.ModelPrice {
	m := apiv1.NewModelPrice(r.Model)
	m.Provider = *apiv1.NewNullableString(r.Provider)
	m.InputPer1M = *apiv1.NewNullableString(r.InputPerMillion)
	m.OutputPer1M = *apiv1.NewNullableString(r.OutputPerMillion)
	m.CachedInputPer1M = *apiv1.NewNullableString(r.CachedInputPerMillion)
	return *m
}
