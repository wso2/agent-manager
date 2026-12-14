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

package observability

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/gatewaykeyv1"
)

// fakeKeys provides gateway.keys/v1 with keys, or err.
type fakeKeys struct {
	keys []gatewaykeyv1.JWK
	err  error
}

func (f fakeKeys) PublicKeys(context.Context) ([]gatewaykeyv1.JWK, error) { return f.keys, f.err }

// getGatewayKeys asks g for the gateway keys as workload wl ("-" for none).
func getGatewayKeys(g gatewayKeys, wl string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, "/gateway-keys", nil)
	if wl != "-" {
		r = r.WithContext(modkit.WithWorkload(r.Context(), modkit.Workload{Module: Name, Name: wl}))
	}
	w := httptest.NewRecorder()
	g.serve(w, r)
	return w
}

// provided is a lookup that finds src.
func provided(src gatewaykeyv1.Keys) func() (gatewaykeyv1.Keys, bool) {
	return func() (gatewaykeyv1.Keys, bool) { return src, true }
}

func TestGatewayKeysAreNoneWithoutAProvider(t *testing.T) {
	g := gatewayKeys{lookup: func() (gatewaykeyv1.Keys, bool) { return nil, false }, log: slog.Default()}
	w := getGatewayKeys(g, QueryWorkload)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.JSONEq(t, `{"keys":[]}`, w.Body.String())
	assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
}

func TestGatewayKeysAreTheProvidersKeys(t *testing.T) {
	key := gatewaykeyv1.JWK{Kty: "RSA", Kid: "k1", Use: "sig", Alg: "RS256", N: "bg", E: "AQAB"}
	g := gatewayKeys{lookup: provided(fakeKeys{keys: []gatewaykeyv1.JWK{key}}), log: slog.Default()}
	w := getGatewayKeys(g, QueryWorkload)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.JSONEq(t, `{"keys":[{"kty":"RSA","kid":"k1","use":"sig","alg":"RS256","n":"bg","e":"AQAB"}]}`, w.Body.String())

	g.lookup = provided(fakeKeys{})
	assert.JSONEq(t, `{"keys":[]}`, getGatewayKeys(g, QueryWorkload).Body.String(), "a provider with no keys")
}

func TestGatewayKeysThatCannotBeListedAre500WithoutTheError(t *testing.T) {
	g := gatewayKeys{lookup: provided(fakeKeys{err: errors.New("database password=s3cret unreachable")}), log: slog.New(slog.DiscardHandler)}
	w := getGatewayKeys(g, QueryWorkload)
	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.False(t, strings.Contains(w.Body.String(), "s3cret"), w.Body.String())
}

func TestGatewayKeysOnlyForObservabilityQuery(t *testing.T) {
	g := gatewayKeys{lookup: provided(fakeKeys{}), log: slog.Default()}
	for _, wl := range []string{"-", "other-workload"} {
		assert.Equal(t, http.StatusForbidden, getGatewayKeys(g, wl).Code, wl)
	}
}
