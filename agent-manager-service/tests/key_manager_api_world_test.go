//go:build integration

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

package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
	"github.com/wso2/agent-manager/agent-manager-service/tests/apitestutils"
	"github.com/wso2/agent-manager/agent-manager-service/wiring"
)

// The key manager and OAuth2 key API tests sign callers in with chosen permissions, in organizations
// of their own, and talk to the full app.

func kmAdminScopes() []rbac.Permission {
	return rbac.PredefinedRolePermissions[rbac.RoleAdmin]
}

// kmSignedIn signs every request in as a member of the org holding perms. Each request is a different
// user, so the per-user limit on identity server calls never throttles a test that makes many.
func kmSignedIn(ouID, handle string, perms []rbac.Permission) jwtassertion.Middleware {
	scopes := make([]string, 0, len(perms))
	for _, p := range perms {
		scopes = append(scopes, p.Scope())
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			claims := &jwtassertion.TokenClaims{
				Sub: "km-tester-" + uuid.NewString(), Scope: strings.Join(scopes, " "), OuId: ouID, OuHandle: handle,
				RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))},
			}
			ctx := jwtassertion.ContextWithTokenClaimsAndScope(r.Context(), claims)
			ctx = jwtassertion.ContextWithJWT(ctx, "test-token")
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func kmFreshOrg() (ouID, handle string) {
	ouID = uuid.NewString()
	return ouID, "km-" + ouID[len(ouID)-8:]
}

// kmApp is the app with every request signed in as auth.
func kmApp(t *testing.T, auth jwtassertion.Middleware) http.Handler {
	t.Helper()
	return apitestutils.MakeAppClientWithDeps(t, wiring.TestClients{
		OpenChoreoClient: apitestutils.CreateMockOpenChoreoClient(),
		SecretMgmtClient: apitestutils.CreateMockSecretManagementClient(),
	}, auth)
}

// kmOrgPath is an API path under the organization with handle.
func kmOrgPath(handle, format string, a ...any) string {
	return "/api/v1/orgs/" + handle + fmt.Sprintf(format, a...)
}

// kmCall sends body (marshalled unless it is a string) and returns the status and the response body.
func kmCall(t *testing.T, h http.Handler, method, path string, body any) (int, []byte) {
	t.Helper()
	var r io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		r = strings.NewReader(b)
	default:
		buf, err := json.Marshal(b)
		require.NoError(t, err)
		r = bytes.NewReader(buf)
	}
	req := httptest.NewRequest(method, path, r)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	out, err := io.ReadAll(rec.Body)
	require.NoError(t, err)
	return rec.Code, out
}

// kmMustCall is kmCall that fails the test unless the status is want.
func kmMustCall(t *testing.T, h http.Handler, want int, method, path string, body any) []byte {
	t.Helper()
	status, out := kmCall(t, h, method, path, body)
	require.Equal(t, want, status, "%s %s: %s", method, path, out)
	return out
}

func kmDecodeAs[T any](t *testing.T, body []byte) T {
	t.Helper()
	var v T
	require.NoError(t, json.Unmarshal(body, &v), string(body))
	return v
}

// kmAPIError is the error body every route answers with.
type kmAPIError struct {
	Message string `json:"message"`
	Reason  string `json:"reason"`
	Code    string `json:"code"`
}

func kmErrorOf(t *testing.T, body []byte) kmAPIError {
	t.Helper()
	return kmDecodeAs[kmAPIError](t, body)
}
