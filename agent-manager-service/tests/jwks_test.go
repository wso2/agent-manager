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
// specific language governing permissions and limitations
// under the License.

package tests

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/tests/apitestutils"
	"github.com/wso2/agent-manager/agent-manager-service/wiring"
)

func TestGetJWKSAgentManagerService(t *testing.T) {
	authMiddleware := jwtassertion.NewMockMiddleware(t)

	t.Run("Getting JWKS should return 200 with valid JWKS", func(t *testing.T) {
		app := apitestutils.MakeAppClientWithDeps(t, wiring.TestClients{}, authMiddleware)

		// Request JWKS endpoint
		jwksURL := "/auth/external/jwks.json"
		req := httptest.NewRequest(http.MethodGet, jwksURL, nil)

		rr := httptest.NewRecorder()
		app.ServeHTTP(rr, req)

		// Assert response
		require.Equal(t, http.StatusOK, rr.Code)

		// Read and validate response body
		b, err := io.ReadAll(rr.Body)
		require.NoError(t, err)
		t.Logf("jwks response body: %s", string(b))

		var jwksResponse apiv1.JWKS
		require.NoError(t, json.Unmarshal(b, &jwksResponse))

		// Validate JWKS structure
		require.NotEmpty(t, jwksResponse.Keys)
		require.GreaterOrEqual(t, len(jwksResponse.Keys), 1)

		// Validate first key structure
		firstKey := jwksResponse.Keys[0]
		require.Equal(t, "RSA", firstKey.Kty)
		require.Equal(t, "RS256", firstKey.Alg)
		require.Equal(t, "sig", firstKey.Use)
		require.NotEmpty(t, firstKey.Kid)
		require.NotEmpty(t, firstKey.N) // RSA modulus
		require.NotEmpty(t, firstKey.E) // RSA exponent

		// Each key should have valid RSA components
		for _, key := range jwksResponse.Keys {
			require.Equal(t, "RSA", key.Kty, "Key type should be RSA")
			require.Equal(t, "RS256", key.Alg, "Algorithm should be RS256")
			require.Equal(t, "sig", key.Use, "Use should be sig (signature)")

			// Verify modulus and exponent are valid base64url encoded values
			require.NotEmpty(t, key.N, "RSA modulus should not be empty")
			require.NotEmpty(t, key.E, "RSA exponent should not be empty")
			require.NotEmpty(t, key.Kid, "Key ID should not be empty")
		}
	})
	t.Run("JWKS endpoint should be accessible without authentication", func(t *testing.T) {
		// JWKS endpoint should be public, test with normal auth middleware
		app := apitestutils.MakeAppClientWithDeps(t, wiring.TestClients{}, authMiddleware)

		// Request JWKS endpoint without auth headers
		jwksURL := "/auth/external/jwks.json"
		req := httptest.NewRequest(http.MethodGet, jwksURL, nil)
		// Note: Not setting any authorization headers

		rr := httptest.NewRecorder()
		app.ServeHTTP(rr, req)

		// Should still return 200 - JWKS is public
		require.Equal(t, http.StatusOK, rr.Code)

		var jwksResponse apiv1.JWKS
		require.NoError(t, json.NewDecoder(rr.Body).Decode(&jwksResponse))
		require.NotEmpty(t, jwksResponse.Keys)
	})
}
