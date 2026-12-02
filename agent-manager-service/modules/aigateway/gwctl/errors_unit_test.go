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
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

func budgetErrorResponse(t *testing.T, err error) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	w := httptest.NewRecorder()
	handleBudgetErrors(w, httptest.NewRequest(http.MethodGet, "/", nil), err, "Failed")
	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body), w.Body.String())
	return w, body
}

func TestHandleBudgetErrorsGivesTheFieldOfARefusal(t *testing.T) {
	w, body := budgetErrorResponse(t, fmt.Errorf("wrapped: %w",
		&gwsvc.BudgetError{Code: httpx.ErrCodeValidation, Message: "limit.amount is bad", Field: "limit.amount"}))
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "limit.amount is bad", body["message"])
	assert.Equal(t, httpx.ErrCodeValidation, body["code"])
	assert.Equal(t, map[string]any{"field": "limit.amount"}, body["additionalData"])
}

func TestHandleBudgetErrorsOmitsTheFieldWhenThereIsNone(t *testing.T) {
	w, body := budgetErrorResponse(t, &gwsvc.BudgetError{Code: gwerr.ErrCodeInvalidPricing, Message: "bad file"})
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, gwerr.ErrCodeInvalidPricing, body["code"])
	assert.NotContains(t, body, "additionalData")
}

func TestHandleBudgetErrorsMapsTheClassToTheStatus(t *testing.T) {
	w, _ := budgetErrorResponse(t, &gwsvc.BudgetError{Code: gwerr.ErrCodeBudgetAlreadyExists, Message: "exists"})
	assert.Equal(t, http.StatusConflict, w.Code)
	w, _ = budgetErrorResponse(t, &gwsvc.BudgetError{Code: gwerr.ErrCodeBudgetNotFound, Message: "missing"})
	assert.Equal(t, http.StatusNotFound, w.Code)
}

func TestHandleBudgetErrorsLeavesOtherErrorsToTheCommonMapper(t *testing.T) {
	w, body := budgetErrorResponse(t, gwerr.ErrOrganizationNotFound)
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Equal(t, gwerr.ErrCodeOrganizationNotFound, body["code"])

	w, body = budgetErrorResponse(t, errors.New("database is down"))
	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Equal(t, "Failed", body["message"])
	assert.NotContains(t, w.Body.String(), "database is down")
}
