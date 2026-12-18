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

package middleware

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// ErrCodeIdentityProviderRequired marks a request for an identity provider's users, groups, roles, profiles or agent
// identities made while none is connected.
const ErrCodeIdentityProviderRequired = "IDENTITY_PROVIDER_REQUIRED"

// RequireIdentityProvider refuses the routes ThunderID's admin API serves unless idp sign-in goes through a ThunderID:
// /identities/... (users, groups, roles, profiles), /agents/{agent}/identities/... (agent identities),
// /agents/{agent}/roles and /groups, and /thunder-instances. With file sign-in, or another OpenID Connect provider
// (idp.provider: oidc), there is no ThunderID to answer, so the request gets a reason instead of failing against one
// that isn't there. It runs before routing, so a path under them that no route serves gets the same 409, not 404.
func RequireIdentityProvider(authMode, provider string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if authMode == config.AuthModeIDP && provider == config.IdentityProviderThunderID {
			return next
		}
		message := "Users, groups, roles and agent identities need an identity provider; this deployment signs in from a file (auth.mode: file)."
		if authMode == config.AuthModeIDP {
			message = "Users, groups, roles and agent identities are kept in ThunderID; this deployment signs in through another identity provider (idp.provider: oidc)."
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if isIdentityRoute(r.URL) {
				httpx.WriteErrorResponseWithReason(w, http.StatusConflict, message, "", ErrCodeIdentityProviderRequired)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// isIdentityRoute reports whether u is under /identities (users, groups, roles, profiles), is an agent's
// identity (/agents/{agent}/identities and below), roles or groups, or is /thunder-instances. It splits the escaped path, as the router matches segments, so an
// encoded slash stays inside its segment; each segment is unescaped before comparing. A segment that does not unescape
// counts as an identity route, so it is refused rather than passed on.
func isIdentityRoute(u *url.URL) bool {
	raw := strings.Split(strings.Trim(u.EscapedPath(), "/"), "/")
	seg := make([]string, len(raw))
	for i, r := range raw {
		s, err := url.PathUnescape(r)
		if err != nil {
			return true
		}
		seg[i] = s
	}
	switch {
	case len(seg) >= 1 && (seg[0] == "identities" || seg[0] == "thunder-instances"):
		return true
	case len(seg) >= 3 && seg[0] == "agents" && (seg[2] == "identities" || seg[2] == "roles" || seg[2] == "groups"):
		return true
	}
	return false
}
