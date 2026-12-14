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

package gwctl

import (
	"net/http"
	"unicode/utf8"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// PricingController serves the model price catalog (/pricing), read-only.
type PricingController interface {
	GetPricing(w http.ResponseWriter, r *http.Request)
}

type pricingController struct {
	pricing gwsvc.PricingService
}

// NewPricingController creates a PricingController.
func NewPricingController(pricing gwsvc.PricingService) PricingController {
	return &pricingController{pricing: pricing}
}

const (
	pricingMaxSearch   = 255
	pricingMaxProvider = 64
	pricingMaxLimit    = 200
)

// GetPricing handles GET /pricing: a page of the caller's organization's
// catalog by model name.
func (c *pricingController) GetPricing(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	q := gwsvc.PricingQuery{Search: query.Get("search"), Provider: query.Get("provider")}
	if utf8.RuneCountInString(q.Search) > pricingMaxSearch || utf8.RuneCountInString(q.Provider) > pricingMaxProvider {
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Query is invalid", "", httpx.ErrCodeValidation)
		return
	}
	switch sort := query.Get("sort"); sort {
	case "", "model", "provider":
		q.Sort = sort
	default:
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Query is invalid", "", httpx.ErrCodeValidation)
		return
	}
	limit, ok := budgetQueryInt(w, query.Get("limit"), "limit", 1)
	if !ok {
		return
	}
	if limit > pricingMaxLimit {
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Query is invalid", "", httpx.ErrCodeValidation)
		return
	}
	offset, ok := budgetQueryInt(w, query.Get("offset"), "offset", 0)
	if !ok {
		return
	}
	q.Limit, q.Offset = int(limit), int(offset)
	resp, err := c.pricing.Catalog(r.Context(), modkit.OrgID(r.Context()), q)
	if err != nil {
		handleBudgetErrors(w, r, err, "Failed to read model prices")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}
