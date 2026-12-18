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
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
)

// JSON decoding alone would replace such bytes and save a changed name; the CSV import refuses them.
func TestDecodeBudgetKind_RefusesBytesThatAreNotUTF8(t *testing.T) {
	for name, want := range map[string]bool{"café": true, "caf\xe9": false} {
		req := httptest.NewRequest(http.MethodPost, "/budgets",
			strings.NewReader(`{"spec":{"displayName":"`+name+`"}}`))
		rec := httptest.NewRecorder()
		_, ok := decodeBudgetKind(rec, req)
		assert.Equal(t, want, ok, "%q", name)
		if !want {
			assert.Equal(t, http.StatusBadRequest, rec.Code)
		}
	}
}

func TestHandleBudgetErrors_GatewayOwnedBudget(t *testing.T) {
	tests := []struct {
		name   string
		err    *gwsvc.BudgetError
		status int
	}{
		{"read-only", &gwsvc.BudgetError{Code: gwerr.ErrCodeArtifactReadOnly, Message: "managed", Field: "spec.limit.amount"}, http.StatusForbidden},
		{"on a gateway", &gwsvc.BudgetError{Code: gwerr.ErrCodeArtifactDeployed, Message: "still on gateway gw-1"}, http.StatusConflict},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()

			handleBudgetErrors(rec, httptest.NewRequest(http.MethodPut, "/budgets/a", nil), tt.err, "failed")

			assert.Equal(t, tt.status, rec.Code)
			assert.Contains(t, rec.Body.String(), tt.err.Code)
			if tt.err.Field != "" {
				assert.Contains(t, rec.Body.String(), tt.err.Field)
			}
		})
	}
}
