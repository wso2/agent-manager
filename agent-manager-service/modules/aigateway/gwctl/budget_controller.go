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
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// maxBudgetRequestBytes bounds a budget request body.
const maxBudgetRequestBytes = 1 << 20

// BudgetController serves the budgets API (/budgets).
type BudgetController interface {
	CreateBudget(w http.ResponseWriter, r *http.Request)
	ImportBudgets(w http.ResponseWriter, r *http.Request)
	ListBudgets(w http.ResponseWriter, r *http.Request)
	GetBudget(w http.ResponseWriter, r *http.Request)
	GetBudgetUsage(w http.ResponseWriter, r *http.Request)
	UpdateBudget(w http.ResponseWriter, r *http.Request)
	DeleteBudget(w http.ResponseWriter, r *http.Request)
}

// PathParamBudgetName is the budget path parameter.
const PathParamBudgetName = "budgetName"

type budgetController struct {
	budgets gwsvc.BudgetService
}

// NewBudgetController creates a BudgetController.
func NewBudgetController(budgets gwsvc.BudgetService) BudgetController {
	return &budgetController{budgets: budgets}
}

// CreateBudget handles POST /budgets.
func (c *budgetController) CreateBudget(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeBudgetKind(w, r)
	if !ok {
		return
	}
	createdBy := modkit.PrincipalFrom(r.Context()).User
	resp, err := c.budgets.Create(r.Context(), modkit.OrgID(r.Context()), createdBy, req)
	if err != nil {
		handleBudgetErrors(w, r, err, "Failed to create budget")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusCreated, resp)
}

// ImportBudgets handles POST /budgets/import: a CSV file, one budget per
// row, saved all or none. 200 when every row passed, 400 with the same
// result when a row failed, 400 INVALID_CSV when the file cannot be read.
func (c *budgetController) ImportBudgets(w http.ResponseWriter, r *http.Request) {
	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "text/csv" {
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "CSV file is invalid", "", gwerr.ErrCodeInvalidCSV)
		return
	}
	dryRun := false
	if raw := r.URL.Query().Get("dryRun"); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Query is invalid", "", httpx.ErrCodeValidation)
			return
		}
		dryRun = v
	}
	file, err := io.ReadAll(http.MaxBytesReader(w, r.Body, gwsvc.MaxBudgetImportBytes))
	if err != nil {
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "CSV file is invalid", "", gwerr.ErrCodeInvalidCSV)
		return
	}
	createdBy := modkit.PrincipalFrom(r.Context()).User
	result, err := c.budgets.Import(r.Context(), modkit.OrgID(r.Context()), createdBy, bytes.NewReader(file), dryRun,
		r.URL.Query().Get("onExisting"))
	if err != nil {
		handleBudgetErrors(w, r, err, "Failed to import budgets")
		return
	}
	status := http.StatusOK
	if result.Summary.Error > 0 {
		status = http.StatusBadRequest
	}
	httpx.WriteSuccessResponse(w, status, result)
}

// ListBudgets handles GET /budgets.
func (c *budgetController) ListBudgets(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	limit, ok := budgetQueryInt(w, query.Get("limit"), "limit", 1)
	if !ok {
		return
	}
	offset, ok := budgetQueryInt(w, query.Get("offset"), "offset", 0)
	if !ok {
		return
	}
	labels := query["label"]
	// A budget has at most MaxBudgetLabels labels, so more filters can never match.
	if len(labels) > gwsvc.MaxBudgetLabels {
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Query is invalid", "", httpx.ErrCodeValidation)
		return
	}
	resp, err := c.budgets.List(r.Context(), modkit.OrgID(r.Context()), query["filter"],
		labels, query.Get("search"), query.Get("status"), limit, offset)
	if err != nil {
		handleBudgetErrors(w, r, err, "Failed to list budgets")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

// budgetQueryInt reads an optional integer query parameter; 0 when absent.
func budgetQueryInt(w http.ResponseWriter, raw, name string, min int64) (int32, bool) {
	if raw == "" {
		return 0, true // not given: the service's default
	}
	v, err := strconv.ParseInt(raw, 10, 32)
	if err != nil {
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Query is invalid", "", httpx.ErrCodeValidation)
		return 0, false
	}
	// Checked here: the service reads 0 as "not given".
	if v < min {
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Query is invalid", "", httpx.ErrCodeValidation)
		return 0, false
	}
	return int32(v), true
}

// GetBudget handles GET /budgets/{budgetName}.
func (c *budgetController) GetBudget(w http.ResponseWriter, r *http.Request) {
	resp, err := c.budgets.Get(r.Context(), modkit.OrgID(r.Context()), r.PathValue(PathParamBudgetName))
	if err != nil {
		handleBudgetErrors(w, r, err, "Failed to get budget")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

// GetBudgetUsage handles GET /budgets/{budgetName}/usage: each
// usage's spend this period, highest first.
func (c *budgetController) GetBudgetUsage(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	limit, ok := budgetQueryInt(w, query.Get("limit"), "limit", 1)
	if !ok {
		return
	}
	offset, ok := budgetQueryInt(w, query.Get("offset"), "offset", 0)
	if !ok {
		return
	}
	resp, err := c.budgets.Usage(r.Context(), modkit.OrgID(r.Context()), r.PathValue(PathParamBudgetName), limit, offset)
	if err != nil {
		handleBudgetErrors(w, r, err, "Failed to read budget usage")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

// UpdateBudget handles PUT /budgets/{budgetName}: the whole Budget kind,
// with the fields fixed after creation unchanged. Unknown fields are rejected.
func (c *budgetController) UpdateBudget(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeBudgetKind(w, r)
	if !ok {
		return
	}
	resp, err := c.budgets.Update(r.Context(), modkit.OrgID(r.Context()), r.PathValue(PathParamBudgetName), req)
	if err != nil {
		handleBudgetErrors(w, r, err, "Failed to update budget")
		return
	}
	httpx.WriteSuccessResponse(w, http.StatusOK, resp)
}

// DeleteBudget handles DELETE /budgets/{budgetName}.
func (c *budgetController) DeleteBudget(w http.ResponseWriter, r *http.Request) {
	if err := c.budgets.Delete(r.Context(), modkit.OrgID(r.Context()), r.PathValue(PathParamBudgetName)); err != nil {
		handleBudgetErrors(w, r, err, "Failed to delete budget")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// decodeBudgetKind reads the Budget kind of a create or update, as JSON or, like the
// gateway's API, as YAML (application/yaml). Unknown fields are rejected; status is ignored.
func decodeBudgetKind(w http.ResponseWriter, r *http.Request) (apiv1.Budget, bool) {
	var kind apiv1.Budget
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBudgetRequestBytes))
	// JSON decoding would replace bytes that are not UTF-8 instead of refusing them.
	if err != nil || !utf8.Valid(body) {
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Budget is invalid", "", httpx.ErrCodeValidation)
		return kind, false
	}
	if isYAMLRequest(r) {
		// YAML is read into plain values and re-encoded, so the JSON field names and checks apply.
		var doc any
		if err := yaml.Unmarshal(body, &doc); err != nil {
			httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Budget is invalid", "", httpx.ErrCodeValidation)
			return kind, false
		}
		if body, err = json.Marshal(doc); err != nil {
			httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Budget is invalid", "", httpx.ErrCodeValidation)
			return kind, false
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	err = decoder.Decode(&kind)
	if err == nil {
		// Decode reads one value and accepts whatever follows it.
		if _, end := decoder.Token(); !errors.Is(end, io.EOF) {
			err = errors.New("content after the budget")
		}
	}
	if err != nil {
		httpx.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Budget is invalid", "", httpx.ErrCodeValidation)
		return kind, false
	}
	kind.Status = nil
	return kind, true
}

// isYAMLRequest reports whether the request body is YAML.
func isYAMLRequest(r *http.Request) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return false
	}
	switch mediaType {
	case "application/yaml", "application/x-yaml", "text/yaml":
		return true
	}
	return false
}
