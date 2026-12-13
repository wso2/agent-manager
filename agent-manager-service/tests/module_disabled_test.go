//go:build integration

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

package tests

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway"
	"github.com/wso2/agent-manager/agent-manager-service/tests/apitestutils"
	"github.com/wso2/agent-manager/agent-manager-service/wiring"
)

const moduleDisabledBody = `{"code":"module_disabled","module":"ai-gateway","message":"The ai-gateway module is not on in this deployment."}`

// signInRequired stands in for the sign-in middleware: a request without a
// token gets 401 before any route is matched.
func signInRequired(next jwtassertion.Middleware) jwtassertion.Middleware {
	return func(h http.Handler) http.Handler {
		inner := next(h)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") == "" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			inner.ServeHTTP(w, r)
		})
	}
}

func appWithGateway(t *testing.T, scopes string, compiled, on []string) http.Handler {
	t.Helper()
	auth := signInRequired(jwtassertion.NewMockMiddlewareWithScopes(t, jwtassertion.MockOUID, scopes))
	app, _ := apitestutils.MakeAppClientOn(t, wiring.TestClients{
		PlatformRepository: apitestutils.CreateMockPlatformRepository(),
		SecretMgmtClient:   apitestutils.CreateMockSecretManagementClient(),
	}, auth, compiled, on)
	return app
}

func getGateways(t *testing.T, app http.Handler, signedIn bool) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/gateways", nil)
	if signedIn {
		req.Header.Set("Authorization", "Bearer test")
	}
	rr := httptest.NewRecorder()
	app.ServeHTTP(rr, req)
	return rr
}

// An off module's operations answer 501 to any signed-in caller, without a
// permission check: the caller learns the feature is off, not that they may
// not use it.
func TestOffModuleOperationAnswers501(t *testing.T) {
	aigateway.SetCurrent(nil)
	app := appWithGateway(t, "", []string{aigateway.Name}, nil)
	rr := getGateways(t, app, true)
	require.Equal(t, http.StatusNotImplemented, rr.Code, rr.Body.String())
	assert.JSONEq(t, moduleDisabledBody, rr.Body.String())
}

// The 501 sits behind sign-in: an anonymous caller still gets 401.
func TestOffModuleOperationNeedsSignIn(t *testing.T) {
	aigateway.SetCurrent(nil)
	app := appWithGateway(t, "", []string{aigateway.Name}, nil)
	assert.Equal(t, http.StatusUnauthorized, getGateways(t, app, false).Code)
}

// With the module on, the operation's permission is checked as for any route.
func TestOnModuleOperationChecksPermission(t *testing.T) {
	aigateway.SetCurrent(nil)
	app := appWithGateway(t, "", []string{aigateway.Name}, []string{aigateway.Name})
	assert.Equal(t, http.StatusForbidden, getGateways(t, app, true).Code)
}

// A build without the module (amp-core) answers its operations the same way.
func TestModuleNotCompiledInAnswers501(t *testing.T) {
	aigateway.SetCurrent(nil)
	app := appWithGateway(t, "", nil, nil)
	rr := getGateways(t, app, true)
	require.Equal(t, http.StatusNotImplemented, rr.Code, rr.Body.String())
	assert.JSONEq(t, moduleDisabledBody, rr.Body.String())
}
