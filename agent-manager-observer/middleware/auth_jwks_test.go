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

package middleware

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/wso2/agent-manager/agent-manager-observer/config"
)

const testKID = "test-key-1"

// newJWKSTestServer generates an RSA key pair, serves its public half as a JWKS
// at the returned URL, and returns the private key for signing test tokens. The
// package-level JWKS cache is reset so tests don't leak keys into one another.
func newJWKSTestServer(t *testing.T) (*rsa.PrivateKey, string) {
	t.Helper()

	key := newRSAKey(t)
	jwks := JWKS{Keys: []JSONWebKey{publicJWK(testKID, key)}}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(jwks)
	}))
	t.Cleanup(srv.Close)

	resetJWKSCache()
	return key, srv.URL
}

// resetJWKSCache clears the shared cache so a previous test's JWKS can't
// satisfy the next one.
func resetJWKSCache() {
	jwksCacheMutex.Lock()
	jwksCache = nil
	jwksCacheTime = time.Time{}
	jwksCacheMutex.Unlock()
	expireJWKSRefreshInterval()
}

func expireJWKSRefreshInterval() {
	jwksFetchMutex.Lock()
	jwksLastFetch = time.Time{}
	jwksFetchMutex.Unlock()
}

func newRSAKey(t testing.TB) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("failed to generate RSA key: %v", err)
	}
	return key
}

func publicJWK(kid string, key *rsa.PrivateKey) JSONWebKey {
	return JSONWebKey{
		Kty: "RSA",
		Kid: kid,
		N:   base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
		E:   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
	}
}

func signRSAToken(t *testing.T, key *rsa.PrivateKey, claims jwt.MapClaims) string {
	t.Helper()
	return signRSATokenWithKID(t, key, testKID, claims)
}

func signRSATokenWithKID(t testing.TB, key *rsa.PrivateKey, kid string, claims jwt.MapClaims) string {
	t.Helper()
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	token.Header["kid"] = kid
	signed, err := token.SignedString(key)
	if err != nil {
		t.Fatalf("failed to sign token: %v", err)
	}
	return signed
}

func jwksTestConfig(jwksURL string) config.AuthConfig {
	return config.AuthConfig{
		JWKSUrl:  jwksURL,
		Issuer:   []string{"https://idp.example.com"},
		Audience: []string{"localhost"},
	}
}

// A validly-signed token from a trusted issuer must still be rejected when it
// carries no exp claim, so a mint-once-use-forever token can't slip through.
func TestValidateWithJWKS_RequiresExpiration(t *testing.T) {
	key, jwksURL := newJWKSTestServer(t)
	cfg := jwksTestConfig(jwksURL)

	token := signRSAToken(t, key, jwt.MapClaims{
		"iss": "https://idp.example.com",
		"aud": "localhost",
		// deliberately no "exp"
	})

	if _, err := validateWithJWKS(context.Background(), token, cfg); err == nil {
		t.Fatal("expected token without exp to be rejected, got nil error")
	}
}

func TestValidateWithJWKS_AcceptsValidToken(t *testing.T) {
	key, jwksURL := newJWKSTestServer(t)
	cfg := jwksTestConfig(jwksURL)

	token := signRSAToken(t, key, jwt.MapClaims{
		"iss": "https://idp.example.com",
		"aud": "localhost",
		"exp": time.Now().Add(time.Hour).Unix(),
		"iat": time.Now().Add(-time.Minute).Unix(),
	})

	if _, err := validateWithJWKS(context.Background(), token, cfg); err != nil {
		t.Fatalf("expected valid token to pass, got error: %v", err)
	}
}

func TestValidateWithJWKS_RejectsExpiredToken(t *testing.T) {
	key, jwksURL := newJWKSTestServer(t)
	cfg := jwksTestConfig(jwksURL)

	token := signRSAToken(t, key, jwt.MapClaims{
		"iss": "https://idp.example.com",
		"aud": "localhost",
		"exp": time.Now().Add(-time.Hour).Unix(),
	})

	if _, err := validateWithJWKS(context.Background(), token, cfg); err == nil {
		t.Fatal("expected expired token to be rejected, got nil error")
	}
}

func validJWKSClaims() jwt.MapClaims {
	return jwt.MapClaims{
		"iss": "https://idp.example.com",
		"aud": "localhost",
		"exp": time.Now().Add(time.Hour).Unix(),
	}
}

// countingJWKSServer serves *keys and counts downloads.
func countingJWKSServer(t testing.TB, keys *atomic.Pointer[JWKS], hits *atomic.Int32, handle func()) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if hits.Add(1) > 1 && handle != nil {
			handle()
		}
		_ = json.NewEncoder(w).Encode(keys.Load())
	}))
	t.Cleanup(srv.Close)
	resetJWKSCache()
	return srv.URL
}

func TestValidateWithJWKS_UnknownKidsShareOneRefresh(t *testing.T) {
	key := newRSAKey(t)
	var keys atomic.Pointer[JWKS]
	keys.Store(&JWKS{Keys: []JSONWebKey{publicJWK(testKID, key)}})
	var hits atomic.Int32
	cfg := jwksTestConfig(countingJWKSServer(t, &keys, &hits, nil))

	if _, err := validateWithJWKS(context.Background(), signRSAToken(t, key, validJWKSClaims()), cfg); err != nil {
		t.Fatalf("warm-up token rejected: %v", err)
	}
	expireJWKSRefreshInterval()

	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			token := signRSATokenWithKID(t, key, fmt.Sprintf("unknown-%d", i), validJWKSClaims())
			if _, err := validateWithJWKS(context.Background(), token, cfg); err == nil {
				t.Error("token with unknown kid accepted")
			}
		}()
	}
	wg.Wait()

	if got := hits.Load(); got != 2 {
		t.Errorf("JWKS downloads = %d, want 2 (warm-up plus one refresh)", got)
	}
}

func TestValidateWithJWKS_MalformedKidSkipsRefresh(t *testing.T) {
	key := newRSAKey(t)
	var keys atomic.Pointer[JWKS]
	keys.Store(&JWKS{Keys: []JSONWebKey{publicJWK(testKID, key)}})
	var hits atomic.Int32
	cfg := jwksTestConfig(countingJWKSServer(t, &keys, &hits, nil))

	if _, err := validateWithJWKS(context.Background(), signRSAToken(t, key, validJWKSClaims()), cfg); err != nil {
		t.Fatalf("warm-up token rejected: %v", err)
	}
	expireJWKSRefreshInterval()

	token := signRSATokenWithKID(t, key, "not a kid", validJWKSClaims())
	if _, err := validateWithJWKS(context.Background(), token, cfg); err == nil {
		t.Fatal("token with malformed kid accepted")
	}
	if got := hits.Load(); got != 1 {
		t.Errorf("JWKS downloads = %d, want 1", got)
	}
}

func TestValidateWithJWKS_RefreshPicksUpRotatedKey(t *testing.T) {
	oldKey, newKey := newRSAKey(t), newRSAKey(t)
	var keys atomic.Pointer[JWKS]
	keys.Store(&JWKS{Keys: []JSONWebKey{publicJWK(testKID, oldKey)}})
	var hits atomic.Int32
	cfg := jwksTestConfig(countingJWKSServer(t, &keys, &hits, nil))

	if _, err := validateWithJWKS(context.Background(), signRSAToken(t, oldKey, validJWKSClaims()), cfg); err != nil {
		t.Fatalf("warm-up token rejected: %v", err)
	}
	keys.Store(&JWKS{Keys: []JSONWebKey{publicJWK("rotated", newKey)}})
	expireJWKSRefreshInterval()

	token := signRSATokenWithKID(t, newKey, "rotated", validJWKSClaims())
	if _, err := validateWithJWKS(context.Background(), token, cfg); err != nil {
		t.Fatalf("token signed with rotated key rejected: %v", err)
	}
}

// A refresh whose caller goes away must still finish, so the next caller gets
// the rotated key instead of waiting out jwksMinRefreshInterval.
func TestValidateWithJWKS_CancelledCallerDoesNotAbortRefresh(t *testing.T) {
	oldKey, newKey := newRSAKey(t), newRSAKey(t)
	var keys atomic.Pointer[JWKS]
	keys.Store(&JWKS{Keys: []JSONWebKey{publicJWK(testKID, oldKey)}})
	var hits atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	var startOnce, releaseOnce sync.Once
	cfg := jwksTestConfig(countingJWKSServer(t, &keys, &hits, func() {
		startOnce.Do(func() { close(started) })
		<-release
	}))
	// Registered after the server, so it runs before the server is closed.
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })

	if _, err := validateWithJWKS(context.Background(), signRSAToken(t, oldKey, validJWKSClaims()), cfg); err != nil {
		t.Fatalf("warm-up token rejected: %v", err)
	}
	keys.Store(&JWKS{Keys: []JSONWebKey{publicJWK("rotated", newKey)}})
	expireJWKSRefreshInterval()
	rotated := signRSATokenWithKID(t, newKey, "rotated", validJWKSClaims())

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = validateWithJWKS(ctx, rotated, cfg)
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("refresh never reached the JWKS server")
	}
	cancel()
	// Give a download tied to the cancelled caller time to be abandoned.
	select {
	case <-done:
	case <-time.After(100 * time.Millisecond):
	}
	releaseOnce.Do(func() { close(release) })
	<-done

	if _, err := validateWithJWKS(context.Background(), rotated, cfg); err != nil {
		t.Fatalf("rotated key missing after its refresh's caller went away: %v", err)
	}
	if got := hits.Load(); got != 2 {
		t.Errorf("JWKS downloads = %d, want 2 (warm-up plus one refresh)", got)
	}
}

// A slow refresh must not block tokens whose key is already cached.
func TestValidateWithJWKS_RefreshDoesNotBlockCachedKeys(t *testing.T) {
	key := newRSAKey(t)
	var keys atomic.Pointer[JWKS]
	keys.Store(&JWKS{Keys: []JSONWebKey{publicJWK(testKID, key)}})
	var hits atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	cfg := jwksTestConfig(countingJWKSServer(t, &keys, &hits, func() {
		close(started)
		<-release
	}))

	if _, err := validateWithJWKS(context.Background(), signRSAToken(t, key, validJWKSClaims()), cfg); err != nil {
		t.Fatalf("warm-up token rejected: %v", err)
	}
	expireJWKSRefreshInterval()

	refreshDone := make(chan struct{})
	go func() {
		defer close(refreshDone)
		token := signRSATokenWithKID(t, key, "unknown", validJWKSClaims())
		_, _ = validateWithJWKS(context.Background(), token, cfg)
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("unknown kid did not trigger a JWKS refresh")
	}

	validated := make(chan error, 1)
	go func() {
		_, err := validateWithJWKS(context.Background(), signRSAToken(t, key, validJWKSClaims()), cfg)
		validated <- err
	}()
	select {
	case err := <-validated:
		if err != nil {
			t.Errorf("cached-key token rejected during refresh: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Error("cached-key token blocked behind an in-flight JWKS refresh")
	}

	close(release)
	<-refreshDone
}

// A refresh that fails must keep the cached keys.
func TestValidateWithJWKS_FailedRefreshKeepsCachedKeys(t *testing.T) {
	for name, fail := range map[string]struct {
		status int
		body   string
	}{
		"error status": {http.StatusInternalServerError, `{"keys":[]}`},
		"invalid body": {http.StatusOK, `not json`},
	} {
		t.Run(name, func(t *testing.T) {
			key := newRSAKey(t)
			var failing atomic.Bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if failing.Load() {
					w.WriteHeader(fail.status)
					_, _ = w.Write([]byte(fail.body))
					return
				}
				_ = json.NewEncoder(w).Encode(JWKS{Keys: []JSONWebKey{publicJWK(testKID, key)}})
			}))
			t.Cleanup(srv.Close)
			resetJWKSCache()
			cfg := jwksTestConfig(srv.URL)
			valid := signRSAToken(t, key, validJWKSClaims())

			if _, err := validateWithJWKS(context.Background(), valid, cfg); err != nil {
				t.Fatalf("warm-up token rejected: %v", err)
			}
			failing.Store(true)
			expireJWKSRefreshInterval()

			if _, err := validateWithJWKS(context.Background(), signRSATokenWithKID(t, key, "unknown", validJWKSClaims()), cfg); err == nil {
				t.Fatal("token with unknown kid accepted")
			}
			if _, err := validateWithJWKS(context.Background(), valid, cfg); err != nil {
				t.Fatalf("cached key lost after a failed refresh: %v", err)
			}
		})
	}
}

// With no key set cached, callers that already went away start no downloads; a caller that is
// still waiting does.
func TestValidateWithJWKS_CancelledCallersStartNoDownload(t *testing.T) {
	key := newRSAKey(t)
	var keys atomic.Pointer[JWKS]
	keys.Store(&JWKS{Keys: []JSONWebKey{publicJWK(testKID, key)}})
	var hits atomic.Int32
	cfg := jwksTestConfig(countingJWKSServer(t, &keys, &hits, nil))
	token := signRSAToken(t, key, validJWKSClaims())

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for range 5 {
		if _, err := validateWithJWKS(cancelled, token, cfg); err == nil {
			t.Fatal("token accepted for a caller that went away, with no key set cached")
		}
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("JWKS downloads for callers that went away = %d, want 0", got)
	}

	if _, err := validateWithJWKS(context.Background(), token, cfg); err != nil {
		t.Fatalf("token rejected for a waiting caller: %v", err)
	}
	if got := hits.Load(); got != 1 {
		t.Errorf("JWKS downloads = %d, want 1", got)
	}
}

func TestValidateWithJWKS_UnreachableKeySet(t *testing.T) {
	key := newRSAKey(t)
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	resetJWKSCache()

	if _, err := validateWithJWKS(context.Background(), signRSAToken(t, key, validJWKSClaims()), jwksTestConfig(srv.URL)); err == nil {
		t.Fatal("token accepted with no reachable JWKS")
	}
}

func TestValidateWithJWKS_ExpiredCacheIsRefreshed(t *testing.T) {
	key := newRSAKey(t)
	var keys atomic.Pointer[JWKS]
	keys.Store(&JWKS{Keys: []JSONWebKey{publicJWK(testKID, key)}})
	var hits atomic.Int32
	cfg := jwksTestConfig(countingJWKSServer(t, &keys, &hits, nil))
	token := signRSAToken(t, key, validJWKSClaims())

	if _, err := validateWithJWKS(context.Background(), token, cfg); err != nil {
		t.Fatalf("warm-up token rejected: %v", err)
	}
	jwksCacheMutex.Lock()
	jwksCacheTime = time.Now().Add(-jwksCacheTTL - time.Minute)
	jwksCacheMutex.Unlock()

	if _, err := validateWithJWKS(context.Background(), token, cfg); err != nil {
		t.Fatalf("token rejected after cache expiry: %v", err)
	}
	if got := hits.Load(); got != 2 {
		t.Errorf("JWKS downloads = %d, want 2", got)
	}
}

func TestValidateWithJWKS_RejectsUntrustedIssuerOrAudience(t *testing.T) {
	key, jwksURL := newJWKSTestServer(t)
	cfg := jwksTestConfig(jwksURL)
	for name, override := range map[string]jwt.MapClaims{
		"issuer":   {"iss": "https://other.example.com"},
		"audience": {"aud": "someone-else"},
	} {
		t.Run(name, func(t *testing.T) {
			claims := validJWKSClaims()
			for k, v := range override {
				claims[k] = v
			}
			if _, err := validateWithJWKS(context.Background(), signRSAToken(t, key, claims), cfg); err == nil {
				t.Fatalf("token with untrusted %s accepted", name)
			}
		})
	}
}
