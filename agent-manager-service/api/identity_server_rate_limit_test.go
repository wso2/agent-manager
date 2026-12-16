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

package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
)

func TestLimitIdentityServerCallsThrottlesEachUserOnTheirOwn(t *testing.T) {
	original := identityServerCallsLimiter
	identityServerCallsLimiter = newUserRateLimiter(identityServerCallsRefillPerSecond, identityServerCallsBurst)
	t.Cleanup(func() { identityServerCallsLimiter = original })

	calls := 0
	handler := limitIdentityServerCalls(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(http.StatusOK)
	})
	as := func(user string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/orgs/acme/oauth2-keys", nil)
		r = r.WithContext(jwtassertion.ContextWithTokenClaims(context.Background(), &jwtassertion.TokenClaims{Sub: user}))
		w := httptest.NewRecorder()
		handler(w, r)
		return w
	}

	for range identityServerCallsBurst {
		assert.Equal(t, http.StatusOK, as("alice").Code)
	}
	refused := as("alice")
	assert.Equal(t, http.StatusTooManyRequests, refused.Code, "past the burst")
	assert.Equal(t, "1", refused.Header().Get("Retry-After"))
	assert.Contains(t, refused.Body.String(), "identity server")
	assert.Equal(t, identityServerCallsBurst, calls, "a refused request never reaches the handler")

	assert.Equal(t, http.StatusOK, as("bob").Code, "another user has a budget of their own")
}
