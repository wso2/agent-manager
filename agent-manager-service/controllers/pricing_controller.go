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

package controllers

import (
	"net/http"
	"unicode/utf8"

	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// Limits of the pricing query.
const (
	pricingMaxSearch   = 255
	pricingMaxProvider = 64
	pricingMaxLimit    = 200
)

// PricingController serves the model price catalog (/orgs/{orgName}/pricing), read-only.
type PricingController interface {
	GetPricing(w http.ResponseWriter, r *http.Request)
}

type pricingController struct {
	pricing services.PricingService
}

// NewPricingController creates a PricingController.
func NewPricingController(pricing services.PricingService) PricingController {
	return &pricingController{pricing: pricing}
}

func (c *pricingController) GetPricing(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	q := services.PricingQuery{Search: query.Get("search"), Provider: query.Get("provider"), Sort: query.Get("sort")}
	if utf8.RuneCountInString(q.Search) > pricingMaxSearch || utf8.RuneCountInString(q.Provider) > pricingMaxProvider {
		utils.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Query is invalid", "", utils.ErrCodeValidation)
		return
	}
	for _, value := range []string{q.Search, q.Provider} {
		if utils.HasUnstorableText(value) {
			utils.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Query is invalid", "", utils.ErrCodeValidation)
			return
		}
	}
	if q.Sort != "" && q.Sort != "model" && q.Sort != "provider" {
		utils.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Query is invalid", "", utils.ErrCodeValidation)
		return
	}
	limit, ok := budgetQueryInt(w, query.Get("limit"), "limit", 1)
	if !ok {
		return
	}
	if limit > pricingMaxLimit {
		utils.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Query is invalid", "", utils.ErrCodeValidation)
		return
	}
	offset, ok := budgetQueryInt(w, query.Get("offset"), "offset", 0)
	if !ok {
		return
	}
	q.Limit, q.Offset = int(limit), int(offset)
	resp, err := c.pricing.Catalog(r.Context(), middleware.OUIDFromRequest(r), q)
	if err != nil {
		writeBudgetError(w, r, err, "Failed to read model prices")
		return
	}
	utils.WriteSuccessResponse(w, http.StatusOK, resp)
}
