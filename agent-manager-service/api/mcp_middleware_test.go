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

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
)

// Tools take the organization from the token alone, so /mcp refuses a token without a usable organization ID before
// any tool runs, as the REST routes do.
func TestMCPMiddlewareRefusesTokenWithoutOrganization(t *testing.T) {
	const orgID = "8d1f7a52-3c3b-4b7e-9a3e-2f0b6f1c9e10"
	for _, tc := range []struct {
		name   string
		claims *jwtassertion.TokenClaims
		want   int
	}{
		{"organization", &jwtassertion.TokenClaims{OuId: orgID, OuHandle: "acme"}, http.StatusOK},
		{"no claims", nil, http.StatusForbidden},
		{"no ouId", &jwtassertion.TokenClaims{OuHandle: "acme"}, http.StatusForbidden},
		// Tools find the organization by its ID, so a token naming no handle is served, as before the check.
		{"no ouHandle", &jwtassertion.TokenClaims{OuId: orgID}, http.StatusOK},
		{"ouId not a UUID", &jwtassertion.TokenClaims{OuId: "acme", OuHandle: "acme"}, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Stands in for the JWT middleware: the token checked, its claims on the context.
			auth := func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if tc.claims != nil {
						r = r.WithContext(jwtassertion.ContextWithTokenClaims(r.Context(), tc.claims))
					}
					next.ServeHTTP(w, r)
				})
			}
			reached := false
			tool := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				reached = true
				w.WriteHeader(http.StatusOK)
			})
			rec := httptest.NewRecorder()
			mcpMiddlewareOf(auth, nil)(tool).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/mcp", nil))
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d", rec.Code, tc.want)
			}
			if reached != (tc.want == http.StatusOK) {
				t.Errorf("tool reached = %v, want %v", reached, tc.want == http.StatusOK)
			}
		})
	}
}
