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

package kvv2

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeBao is a KV v2 server with AppRole login, token self-service and a
// KV v2 read of one key. Each token it issues is "t1", "t2", ...
type fakeBao struct {
	mu sync.Mutex
	// lease and renewLease are the lease_duration of logins and renewals.
	lease, renewLease int64
	loginStatus       int
	renewStatus       int
	// revoked tokens answer 403 everywhere, lookup-self included.
	revoked map[string]bool
	// denyKV makes KV reads answer 403 for valid tokens, as a policy would.
	denyKV    bool
	secretIDs []string // the secret ID sent with each login
	issued    int
	calls     []string
}

func newFakeBao() *fakeBao {
	return &fakeBao{lease: 60, renewLease: 60, loginStatus: http.StatusOK, renewStatus: http.StatusOK, revoked: map[string]bool{}}
}

func (f *fakeBao) count(call string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == call {
			n++
		}
	}
	return n
}

func (f *fakeBao) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	tok := r.Header.Get("X-Vault-Token")
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	writeAuth := func(token string, lease int64) {
		_ = json.NewEncoder(w).Encode(map[string]any{"auth": map[string]any{"client_token": token, "lease_duration": lease, "renewable": true}})
	}
	switch r.URL.Path {
	case "/v1/auth/approle/login":
		if tok != "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var body struct {
			RoleID   string `json:"role_id"`
			SecretID string `json:"secret_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.secretIDs = append(f.secretIDs, body.SecretID)
		if body.RoleID != "role" || f.loginStatus != http.StatusOK {
			w.WriteHeader(max(f.loginStatus, http.StatusBadRequest))
			return
		}
		f.issued++
		writeAuth(fmt.Sprintf("t%d", f.issued), f.lease)
		return
	}
	if tok == "" || f.revoked[tok] {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	switch r.URL.Path {
	case "/v1/auth/token/renew-self":
		if f.renewStatus != http.StatusOK {
			w.WriteHeader(f.renewStatus)
			return
		}
		writeAuth(tok, f.renewLease)
	case "/v1/auth/token/lookup-self":
		_, _ = w.Write([]byte(`{"data":{}}`))
	case "/v1/secret/data/amp/healthz":
		if f.denyKV {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`{"data":{"data":{"value":"` + "YW1wLWhlYWx0aHo=" + `"},"metadata":{"version":1}}}`))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }
func writeSecretID(t *testing.T, p, v string) {
	require.NoError(t, os.WriteFile(p, []byte(v+"\n"), 0o600))
}

func newAppRoleVault(t *testing.T, flavor Flavor, f *fakeBao) (*Vault, *clock, string) {
	t.Helper()
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	secretFile := filepath.Join(t.TempDir(), "secret-id")
	writeSecretID(t, secretFile, "s1")
	auth, err := AppRole(flavor, AppRoleConfig{RoleID: "role", SecretIDFile: secretFile})
	require.NoError(t, err)
	c := &clock{t: time.Unix(1_700_000_000, 0)}
	auth.(*appRole).now = c.now
	v, err := New(flavor, server.URL, auth, "")
	require.NoError(t, err)
	return v, c, secretFile
}

func TestAppRoleLogsInOnceAndReusesTheToken(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		f := newFakeBao()
		v, _, _ := newAppRoleVault(t, flavor, f)
		require.NoError(t, v.Check(t.Context()))
		require.NoError(t, v.Check(t.Context()))
		assert.Equal(t, 1, f.count("POST /v1/auth/approle/login"))
		assert.Equal(t, []string{"s1"}, f.secretIDs, "the secret ID file's trailing newline is trimmed")
	})
}

func TestAppRoleRenewsBeforeTheLeaseEnds(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		f := newFakeBao()
		v, c, _ := newAppRoleVault(t, flavor, f)
		require.NoError(t, v.Check(t.Context()))
		c.advance(39 * time.Second)
		require.NoError(t, v.Check(t.Context()))
		assert.Zero(t, f.count("POST /v1/auth/token/renew-self"), "no renewal before two thirds of the lease")
		c.advance(2 * time.Second)
		require.NoError(t, v.Check(t.Context()))
		assert.Equal(t, 1, f.count("POST /v1/auth/token/renew-self"))
		assert.Equal(t, 1, f.count("POST /v1/auth/approle/login"))
	})
}

func TestAppRoleLogsInAgainNearTheMaxTTLOrWhenRenewalFails(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		f := newFakeBao()
		v, c, _ := newAppRoleVault(t, flavor, f)
		require.NoError(t, v.Check(t.Context()))

		f.renewLease = 5 // capped by the token's max TTL
		c.advance(41 * time.Second)
		require.NoError(t, v.Check(t.Context()))
		assert.Equal(t, 2, f.count("POST /v1/auth/approle/login"))

		f.renewStatus = http.StatusInternalServerError
		c.advance(41 * time.Second)
		require.NoError(t, v.Check(t.Context()))
		assert.Equal(t, 3, f.count("POST /v1/auth/approle/login"))
		assert.Equal(t, 2, f.count("POST /v1/auth/token/renew-self"))
	})
}

func TestAppRoleLogsInAfterTheLeaseEndedWithoutRenewing(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		f := newFakeBao()
		v, c, _ := newAppRoleVault(t, flavor, f)
		require.NoError(t, v.Check(t.Context()))
		c.advance(2 * time.Minute)
		require.NoError(t, v.Check(t.Context()))
		assert.Zero(t, f.count("POST /v1/auth/token/renew-self"), "an expired token is not renewed")
		assert.Equal(t, 2, f.count("POST /v1/auth/approle/login"))
	})
}

func TestAppRoleReplacesARevokedTokenAndRetriesOnce(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		f := newFakeBao()
		v, _, _ := newAppRoleVault(t, flavor, f)
		require.NoError(t, v.Check(t.Context()))
		f.mu.Lock()
		f.revoked["t1"] = true
		f.mu.Unlock()
		require.NoError(t, v.Check(t.Context()))
		assert.Equal(t, 2, f.count("POST /v1/auth/approle/login"))
		assert.Equal(t, 1, f.count("GET /v1/auth/token/lookup-self"))
	})
}

func TestAppRoleDoesNotLogInAgainForAPolicyDenial(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		f := newFakeBao()
		v, _, _ := newAppRoleVault(t, flavor, f)
		f.denyKV = true
		err := v.Check(t.Context())
		var status requestError
		require.ErrorAs(t, err, &status)
		assert.Equal(t, http.StatusForbidden, status.code)
		assert.Equal(t, 1, f.count("POST /v1/auth/approle/login"))
		assert.Equal(t, 1, f.count("GET /v1/secret/data/amp/healthz"), "a policy denial is not retried")
	})
}

func TestAppRoleKeepsTheCachedTokenWhenAnEarlyLoginFails(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		f := newFakeBao()
		v, c, _ := newAppRoleVault(t, flavor, f)
		require.NoError(t, v.Check(t.Context()))
		f.renewStatus = http.StatusServiceUnavailable
		f.loginStatus = http.StatusServiceUnavailable
		c.advance(41 * time.Second)
		require.NoError(t, v.Check(t.Context()), "the cached token is still within its lease")
		c.advance(time.Second)
		require.NoError(t, v.Check(t.Context()))
		assert.Equal(t, 2, f.count("POST /v1/auth/approle/login"), "a failed refresh is retried only after a pause")

		c.advance(time.Minute)
		err := v.Check(t.Context())
		require.ErrorContains(t, err, "AppRole login")
	})
}

func TestAppRoleReadsTheSecretIDFileOnEveryLogin(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		f := newFakeBao()
		v, c, secretFile := newAppRoleVault(t, flavor, f)
		require.NoError(t, v.Check(t.Context()))
		writeSecretID(t, secretFile, "s2")
		c.advance(2 * time.Minute)
		require.NoError(t, v.Check(t.Context()))
		assert.Equal(t, []string{"s1", "s2"}, f.secretIDs)

		require.NoError(t, os.Remove(secretFile))
		c.advance(2 * time.Minute)
		require.ErrorContains(t, v.Check(t.Context()), "secret ID file")
		writeSecretID(t, secretFile, "  ")
		require.ErrorContains(t, v.Check(t.Context()), "secret ID file is empty")
	})
}

func TestAppRoleConcurrentRequestsLogInOnce(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		f := newFakeBao()
		v, _, _ := newAppRoleVault(t, flavor, f)
		var wg sync.WaitGroup
		errs := make(chan error, 16)
		for range 16 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs <- v.Check(t.Context())
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			require.NoError(t, err)
		}
		assert.Equal(t, 1, f.count("POST /v1/auth/approle/login"))
	})
}

func TestStaticTokenIsNeverReplaced(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		f := newFakeBao()
		server := httptest.NewServer(f)
		t.Cleanup(server.Close)
		v, err := New(flavor, server.URL, staticToken("dead"), "")
		require.NoError(t, err)
		f.revoked["dead"] = true
		require.Error(t, v.Check(t.Context()))
		assert.Zero(t, f.count("GET /v1/auth/token/lookup-self"))
		assert.Zero(t, f.count("POST /v1/auth/approle/login"))
	})
}

func TestShortRenewalSupersedesPreviousExpiry(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		f := newFakeBao()
		v, c, _ := newAppRoleVault(t, flavor, f)
		require.NoError(t, v.Check(t.Context()))
		c.advance(55 * time.Second)
		f.renewLease = 15
		f.loginStatus = http.StatusServiceUnavailable
		require.NoError(t, v.Check(t.Context()))
		f.renewStatus = http.StatusServiceUnavailable
		c.advance(6 * time.Second)
		require.NoError(t, v.Check(t.Context()))
		c.advance(10 * time.Second)
		require.Error(t, v.Check(t.Context()))
	})
}

func TestAppRoleConfigValidation(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		_, err := AppRole(flavor, AppRoleConfig{RoleID: "", SecretIDFile: "/f"})
		require.ErrorContains(t, err, "ROLE_ID")
		_, err = AppRole(flavor, AppRoleConfig{RoleID: "role", SecretIDFile: ""})
		require.ErrorContains(t, err, "SECRET_ID_FILE")
		_, err = AppRole(flavor, AppRoleConfig{Mount: "bad mount", RoleID: "role", SecretIDFile: "/f"})
		require.ErrorContains(t, err, "MOUNT")
		_, err = readSecretID(t.TempDir())
		require.ErrorContains(t, err, "regular file")
		secretFile := filepath.Join(t.TempDir(), "secret-id")
		_, err = AppRole(flavor, AppRoleConfig{Mount: "/team/approle/", RoleID: "role", SecretIDFile: secretFile})
		require.Error(t, err)
		writeSecretID(t, secretFile, "  ")
		_, err = AppRole(flavor, AppRoleConfig{Mount: "/team/approle/", RoleID: "role", SecretIDFile: secretFile})
		require.ErrorContains(t, err, "empty")
		writeSecretID(t, secretFile, "id")
		auth, err := AppRole(flavor, AppRoleConfig{Mount: "/team/approle/", RoleID: "role", SecretIDFile: secretFile})
		require.NoError(t, err)
		assert.Equal(t, "team/approle", auth.(*appRole).cfg.Mount)
		_, err = New(flavor, "http://127.0.0.1:8200", nil, "")
		require.Error(t, err)
	})
}

func TestAuthFromConfig(t *testing.T) {
	secretFile := filepath.Join(t.TempDir(), "secret-id")
	writeSecretID(t, secretFile, "id")
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		for _, tt := range []struct {
			name               string
			method, token, rid string
			wantMethod, errSub string
		}{
			{name: "default token", token: "tok", wantMethod: AuthToken},
			{name: "approle", method: "AppRole", rid: "role", wantMethod: AuthAppRole},
			{name: "approle with token", method: "approle", token: "tok", rid: "role", errSub: flavor.key("TOKEN") + " must be empty"},
			{name: "token with approle settings", method: "token", token: "tok", rid: "role", errSub: "need " + flavor.key("AUTH_METHOD") + "=approle"},
			{name: "unknown", method: "kubernetes", errSub: "token or approle"},
		} {
			t.Run(tt.name, func(t *testing.T) {
				t.Setenv(flavor.key("AUTH_METHOD"), tt.method)
				t.Setenv(flavor.key("TOKEN"), tt.token)
				t.Setenv(flavor.key("APPROLE_ROLE_ID"), tt.rid)
				t.Setenv(flavor.key("APPROLE_SECRET_ID_FILE"), map[bool]string{true: secretFile}[tt.rid != ""])
				auth, err := authFromConfig(flavor)
				if tt.errSub != "" {
					require.ErrorContains(t, err, tt.errSub)
					return
				}
				require.NoError(t, err)
				assert.Equal(t, tt.wantMethod, auth.method())
			})
		}
	})
}

func TestAppRoleInvalidationHonorsCancellation(t *testing.T) {
	a := &appRole{lock: make(chan struct{}, 1)}
	a.lock <- struct{}{}
	defer func() { <-a.lock }()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	done := make(chan bool, 1)
	go func() { done <- a.invalidate(ctx, "previous") }()
	select {
	case invalidated := <-done:
		assert.False(t, invalidated)
	case <-time.After(time.Second):
		t.Fatal("invalidation kept waiting after the context ended")
	}
}

func TestAppRoleConfigurationCreatesIndependentClientCaches(t *testing.T) {
	forEachFlavor(t, func(t *testing.T, flavor Flavor) {
		first, second := newFakeBao(), newFakeBao()
		v, _, _ := newAppRoleVault(t, flavor, first)
		server := httptest.NewServer(second)
		t.Cleanup(server.Close)
		require.NoError(t, v.Check(t.Context()))
		other, err := New(flavor, server.URL, v.auth, "")
		require.NoError(t, err)
		require.NoError(t, other.Check(t.Context()))
		assert.Equal(t, 1, first.count("POST /v1/auth/approle/login"))
		assert.Equal(t, 1, second.count("POST /v1/auth/approle/login"))
	})
}

func TestAppRoleCacheDuringRefresh(t *testing.T) {
	now := time.Now()
	a := &appRole{now: func() time.Time { return now }, lock: make(chan struct{}, 1), refreshing: make(chan struct{})}
	a.cached = "cached"
	a.refreshAt = now.Add(-time.Second)
	a.expiresAt = now.Add(time.Minute)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	tok, err := a.token(ctx, nil)
	require.NoError(t, err)
	require.Equal(t, "cached", tok)
	require.True(t, a.invalidate(ctx, tok))
	require.Empty(t, a.cached)
}

func TestAppRoleDoesNotFallBackAfterLeaseExpiry(t *testing.T) {
	now := time.Now()
	a := &appRole{cfg: AppRoleConfig{SecretIDFile: filepath.Join(t.TempDir(), "missing")}, now: func() time.Time {
		now = now.Add(time.Second)
		return now
	}}
	a.cached = "cached"
	a.expiresAt = now.Add(2 * time.Second)
	tok, err := a.refresh(t.Context(), &Vault{})
	require.Error(t, err)
	require.Empty(t, tok)
}
