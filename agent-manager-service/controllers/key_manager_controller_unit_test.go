// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// TestKeyManagerController_RefusesBadRequests checks the request before the service is reached: the
// controller has no service, so reaching it would panic.
func TestKeyManagerController_RefusesBadRequests(t *testing.T) {
	const fields = `"displayName":"Prod","type":"custom","tokenEndpoint":"https://km.example.com/token"`
	cases := []struct {
		name, method, body, want string
	}{
		{"not JSON", http.MethodPost, `{`, "Invalid request body"},
		{"wrong type", http.MethodPost, `{"name":"prod","displayName":7}`, "displayName must be string"},
		{"no name", http.MethodPost, `{` + fields + `}`, "name is required"},
		{"rename", http.MethodPut, `{"name":"other",` + fields + `}`, "does not match"},
	}
	ctrl := NewKeyManagerController(nil)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, "/key-managers/prod", strings.NewReader(tc.body))
			r.SetPathValue(utils.PathParamKeyManagerName, "prod")
			w := httptest.NewRecorder()
			if tc.method == http.MethodPut {
				ctrl.UpdateKeyManager(w, r)
			} else {
				ctrl.CreateKeyManager(w, r)
			}
			assert.Equal(t, http.StatusBadRequest, w.Code)
			assert.Contains(t, w.Body.String(), tc.want)
		})
	}
}
