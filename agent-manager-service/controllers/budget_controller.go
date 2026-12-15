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
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/logger"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/spec"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// PathParamBudgetName is the budget path parameter.
const PathParamBudgetName = "budgetName"

// maxBudgetRequestBytes bounds a budget request body.
const maxBudgetRequestBytes = 1 << 20

// BudgetController serves the budgets API (/orgs/{orgName}/budgets).
type BudgetController interface {
	CreateBudget(w http.ResponseWriter, r *http.Request)
	ImportBudgets(w http.ResponseWriter, r *http.Request)
	ListBudgets(w http.ResponseWriter, r *http.Request)
	GetBudget(w http.ResponseWriter, r *http.Request)
	GetBudgetUsage(w http.ResponseWriter, r *http.Request)
	UpdateBudget(w http.ResponseWriter, r *http.Request)
	DeleteBudget(w http.ResponseWriter, r *http.Request)
}

type budgetController struct {
	budgets services.BudgetService
}

// NewBudgetController creates a BudgetController.
func NewBudgetController(budgets services.BudgetService) BudgetController {
	return &budgetController{budgets: budgets}
}

// budgetCaller is the user who made the request, recorded as the creator of a budget.
func budgetCaller(r *http.Request) string {
	if claims := jwtassertion.GetTokenClaims(r.Context()); claims != nil {
		return claims.Sub
	}
	return ""
}

func (c *budgetController) CreateBudget(w http.ResponseWriter, r *http.Request) {
	kind, ok := decodeBudgetKind(w, r)
	if !ok {
		return
	}
	resp, err := c.budgets.Create(r.Context(), middleware.OUIDFromRequest(r), middleware.OrgHandleFromRequest(r), budgetCaller(r), kind)
	if err != nil {
		writeBudgetError(w, r, err, "Failed to create budget")
		return
	}
	utils.WriteSuccessResponse(w, http.StatusCreated, resp)
}

// ImportBudgets reads a CSV file, one budget per row, saved all or none: 200 when every row passed,
// 400 with the same result when a row failed, 400 INVALID_CSV when the file cannot be read.
func (c *budgetController) ImportBudgets(w http.ResponseWriter, r *http.Request) {
	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "text/csv" {
		utils.WriteErrorResponseWithReason(w, http.StatusBadRequest, "CSV file is invalid", "", utils.ErrCodeInvalidCSV)
		return
	}
	opts := services.BudgetImportOptions{OnExisting: r.URL.Query().Get("onExisting")}
	if raw := r.URL.Query().Get("dryRun"); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			utils.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Query is invalid", "", utils.ErrCodeValidation)
			return
		}
		opts.DryRun = v
	}
	file, err := io.ReadAll(http.MaxBytesReader(w, r.Body, services.MaxBudgetImportBytes))
	if err != nil {
		utils.WriteErrorResponseWithReason(w, http.StatusBadRequest, "CSV file is invalid", "", utils.ErrCodeInvalidCSV)
		return
	}
	result, err := c.budgets.Import(r.Context(), middleware.OUIDFromRequest(r), middleware.OrgHandleFromRequest(r),
		budgetCaller(r), bytes.NewReader(file), opts)
	if err != nil {
		writeBudgetError(w, r, err, "Failed to import budgets")
		return
	}
	status := http.StatusOK
	if result.Summary.Error > 0 {
		status = http.StatusBadRequest
	}
	utils.WriteSuccessResponse(w, status, result)
}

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
	if len(labels) > services.MaxBudgetLabels {
		utils.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Query is invalid", "", utils.ErrCodeValidation)
		return
	}
	resp, err := c.budgets.List(r.Context(), middleware.OUIDFromRequest(r), middleware.OrgHandleFromRequest(r),
		services.BudgetListQuery{
			Filters: query["filter"], Labels: labels, Search: query.Get("search"), Status: query.Get("status"),
			Limit: limit, Offset: offset,
		})
	if err != nil {
		writeBudgetError(w, r, err, "Failed to list budgets")
		return
	}
	utils.WriteSuccessResponse(w, http.StatusOK, resp)
}

// budgetQueryInt reads an optional integer query parameter; 0 when absent.
func budgetQueryInt(w http.ResponseWriter, raw, name string, minimum int64) (int32, bool) {
	if raw == "" {
		return 0, true // not given: the service's default
	}
	v, err := strconv.ParseInt(raw, 10, 32)
	if err != nil {
		utils.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Query is invalid", "", utils.ErrCodeValidation)
		return 0, false
	}
	// Checked here: the service reads 0 as "not given".
	if v < minimum {
		utils.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Query is invalid", "", utils.ErrCodeValidation)
		return 0, false
	}
	return int32(v), true
}

func (c *budgetController) GetBudget(w http.ResponseWriter, r *http.Request) {
	resp, err := c.budgets.Get(r.Context(), middleware.OUIDFromRequest(r), middleware.OrgHandleFromRequest(r), r.PathValue(PathParamBudgetName))
	if err != nil {
		writeBudgetError(w, r, err, "Failed to get budget")
		return
	}
	utils.WriteSuccessResponse(w, http.StatusOK, resp)
}

// GetBudgetUsage returns each usage's spend this period, highest first.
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
	resp, err := c.budgets.Usage(r.Context(), middleware.OUIDFromRequest(r), r.PathValue(PathParamBudgetName), limit, offset)
	if err != nil {
		writeBudgetError(w, r, err, "Failed to read budget usage")
		return
	}
	utils.WriteSuccessResponse(w, http.StatusOK, resp)
}

// UpdateBudget takes the whole Budget kind, with the fields fixed after creation unchanged.
func (c *budgetController) UpdateBudget(w http.ResponseWriter, r *http.Request) {
	kind, ok := decodeBudgetKind(w, r)
	if !ok {
		return
	}
	resp, err := c.budgets.Update(r.Context(), middleware.OUIDFromRequest(r), middleware.OrgHandleFromRequest(r),
		r.PathValue(PathParamBudgetName), kind)
	if err != nil {
		writeBudgetError(w, r, err, "Failed to update budget")
		return
	}
	utils.WriteSuccessResponse(w, http.StatusOK, resp)
}

func (c *budgetController) DeleteBudget(w http.ResponseWriter, r *http.Request) {
	if err := c.budgets.Delete(r.Context(), middleware.OUIDFromRequest(r), r.PathValue(PathParamBudgetName)); err != nil {
		writeBudgetError(w, r, err, "Failed to delete budget")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// decodeBudgetKind reads the Budget kind of a create or update, as JSON or, like the gateway's API,
// as YAML (application/yaml). Unknown fields are rejected; status is ignored.
func decodeBudgetKind(w http.ResponseWriter, r *http.Request) (spec.Budget, bool) {
	var kind spec.Budget
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBudgetRequestBytes))
	// Decoding would replace bytes that are not UTF-8 and save a changed text.
	if err != nil || !utf8.Valid(body) {
		utils.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Budget is invalid", "", utils.ErrCodeValidation)
		return kind, false
	}
	if isYAMLRequest(r) {
		// YAML is read into plain values and re-encoded, so the JSON field names and checks apply.
		var doc any
		if err := yaml.Unmarshal(body, &doc); err != nil {
			utils.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Budget is invalid", "", utils.ErrCodeValidation)
			return kind, false
		}
		if body, err = json.Marshal(doc); err != nil {
			utils.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Budget is invalid", "", utils.ErrCodeValidation)
			return kind, false
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&kind); err != nil {
		utils.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Budget is invalid", "", utils.ErrCodeValidation)
		return kind, false
	}
	if _, end := decoder.Token(); !errors.Is(end, io.EOF) {
		utils.WriteErrorResponseWithReason(w, http.StatusBadRequest, "Budget is invalid", "", utils.ErrCodeValidation)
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

// writeBudgetError writes the response for a budget request's error: a refusal
// (*services.BudgetError) sets the status by its class and gives its code and message, with the
// field it is about as additionalData.field so a form can show the message beside it; anything
// else is a 500, logged.
func writeBudgetError(w http.ResponseWriter, r *http.Request, err error, fallback string) {
	if errors.Is(err, utils.ErrForbidden) {
		utils.WriteErrorResponseWithReason(w, http.StatusForbidden, "Forbidden", utils.PublicReason(err), utils.ErrCodeForbidden)
		return
	}
	var be *services.BudgetError
	if !errors.As(err, &be) {
		logger.GetLogger(r.Context()).Error(fallback, "error", err)
		utils.WriteErrorResponse(w, http.StatusInternalServerError, fallback)
		return
	}
	status := http.StatusBadRequest
	switch be.Code {
	case utils.ErrCodeBudgetAlreadyExists:
		status = http.StatusConflict
	case utils.ErrCodeBudgetNotFound:
		status = http.StatusNotFound
	}
	if be.Field == "" {
		utils.WriteErrorResponseWithReason(w, status, be.Message, "", be.Code)
		return
	}
	body := spec.NewErrorResponse(be.Message, be.Code)
	body.AdditionalData = map[string]interface{}{"field": be.Field}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
