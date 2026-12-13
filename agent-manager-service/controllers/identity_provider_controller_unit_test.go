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

package controllers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// TestIdentityProviderController_RefusesBadDocuments checks the envelope before the service is reached: the
// controller has no service, so reaching it would panic.
func TestIdentityProviderController_RefusesBadDocuments(t *testing.T) {
	const spec = `"spec":{"displayName":"Prod","tokenEndpoint":"https://idp.example.com/token"}`
	cases := []struct {
		name, method, body, want string
	}{
		{"not JSON", http.MethodPost, `{`, "Invalid request body"},
		{"wrong apiVersion", http.MethodPost, `{"apiVersion":"v1","kind":"IdentityProvider","metadata":{"name":"prod"},` + spec + `}`, "apiVersion"},
		{"wrong kind", http.MethodPost, `{"apiVersion":"` + utils.DocumentGroupVersion + `","kind":"Agent","metadata":{"name":"prod"},` + spec + `}`, "kind"},
		{"no name", http.MethodPost, `{"apiVersion":"` + utils.DocumentGroupVersion + `","kind":"IdentityProvider","metadata":{},` + spec + `}`, "metadata.name"},
		{"rename", http.MethodPut, `{"apiVersion":"` + utils.DocumentGroupVersion + `","kind":"IdentityProvider","metadata":{"name":"other"},` + spec + `}`, "does not match"},
	}
	ctrl := NewIdentityProviderController(nil)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, "/identity-providers/prod", strings.NewReader(tc.body))
			r.SetPathValue(utils.PathParamIdentityProviderName, "prod")
			w := httptest.NewRecorder()
			if tc.method == http.MethodPut {
				ctrl.UpdateIdentityProvider(w, r)
			} else {
				ctrl.CreateIdentityProvider(w, r)
			}
			assert.Equal(t, http.StatusBadRequest, w.Code)
			assert.Contains(t, w.Body.String(), tc.want)
		})
	}
}
