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

package jwtassertion

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/wso2/agent-manager/agent-manager-service/config"
)

// signedJWKSToken serves a JWKS for a fresh key, points the config at it, and
// returns claims signed with that key.
func signedJWKSToken(t *testing.T, claims jwt.MapClaims) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	jwks := JWKS{Keys: []JSONWebKey{{
		Kty: "RSA",
		Kid: "test-key",
		Use: "sig",
		N:   base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
		E:   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
	}}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(jwks)
	}))
	t.Cleanup(srv.Close)

	cfg := config.GetConfig()
	orig := cfg.KeyManagerConfigurations
	cfg.KeyManagerConfigurations = config.KeyManagerConfigurations{
		Issuer:   []string{"https://idp.example.com"},
		Audience: []string{"amp"},
		JWKSUrl:  srv.URL,
	}
	t.Cleanup(func() { cfg.KeyManagerConfigurations = orig })

	resetCache := func() {
		jwksCacheMutex.Lock()
		jwksCache, jwksCacheTime = nil, time.Time{}
		jwksCacheMutex.Unlock()
	}
	resetCache()
	t.Cleanup(resetCache)

	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	token.Header["kid"] = "test-key"
	signed, err := token.SignedString(key)
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	return signed
}

func TestValidateJWTWithJWKS_RequiresExpiration(t *testing.T) {
	claims := jwt.MapClaims{"iss": "https://idp.example.com", "aud": "amp"}

	if _, err := validateJWTWithJWKS(signedJWKSToken(t, claims)); err == nil {
		t.Fatal("signed token without exp accepted")
	}

	claims["exp"] = time.Now().Add(time.Hour).Unix()
	if _, err := validateJWTWithJWKS(signedJWKSToken(t, claims)); err != nil {
		t.Fatalf("signed token with exp rejected: %v", err)
	}
}

// A signed token is accepted only with an exp in the future and a trusted issuer and audience.
func FuzzValidateJWTWithJWKS_Claims(f *testing.F) {
	f.Add(true, int64(3600), true, true)
	f.Add(false, int64(3600), true, true)
	f.Add(true, int64(-60), true, true)
	f.Add(true, int64(3600), false, true)
	f.Add(true, int64(3600), true, false)
	f.Fuzz(func(t *testing.T, hasExp bool, expIn int64, trustedIssuer, trustedAudience bool) {
		expIn %= 1 << 32
		if hasExp && expIn > 0 && expIn <= 5 {
			return // too close to now to judge
		}
		claims := jwt.MapClaims{"iss": "https://idp.example.com", "aud": "amp"}
		if !trustedIssuer {
			claims["iss"] = "https://other.example.com"
		}
		if !trustedAudience {
			claims["aud"] = "other"
		}
		if hasExp {
			claims["exp"] = time.Now().Unix() + expIn
		}

		_, err := validateJWTWithJWKS(signedJWKSToken(t, claims))

		if want := hasExp && expIn > 0 && trustedIssuer && trustedAudience; (err == nil) != want {
			t.Fatalf("claims %v: err = %v, want accepted %v", claims, err, want)
		}
	})
}
