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
	"net/http"
	"strconv"

	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/logger"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// Each request on these routes makes the platform call an organization's identity server (discovery,
// client registration, reads, updates, deletes and tokens), with a provisioning credential or a
// client's own. The bucket bounds how fast one user can drive those calls: a burst for a busy form,
// then one call a second.
const (
	identityServerCallsRefillPerSecond = 1
	identityServerCallsBurst           = 20
)

// identityServerCallsLimiter bounds, per user, the requests that call an identity server.
// Package-level: the limit is meaningless if it is rebuilt per request.
var identityServerCallsLimiter = newUserRateLimiter(identityServerCallsRefillPerSecond, identityServerCallsBurst)

// limitIdentityServerCalls answers 429 when the caller has used up their identity server calls.
// It runs after authentication, so a request without token claims never reaches it.
func limitIdentityServerCalls(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		claims := jwtassertion.GetTokenClaims(r.Context())
		if claims == nil {
			next(w, r)
			return
		}
		allowed, newlyThrottled := identityServerCallsLimiter.AllowWithTransition(claims.Sub)
		if !allowed {
			if newlyThrottled {
				logger.GetLogger(r.Context()).Warn("identity server calls rate-limited", "userId", claims.Sub, "path", r.URL.Path)
			}
			w.Header().Set("Retry-After", strconv.Itoa(int(1/identityServerCallsRefillPerSecond)))
			utils.WriteErrorResponse(w, http.StatusTooManyRequests,
				"Too many requests that call an identity server. Wait a moment and try again.")
			return
		}
		next(w, r)
	}
}
