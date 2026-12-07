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

package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wso2/agent-manager/cli/pkg/iostreams"
)

// fakeFileLogin serves /auth/login with handler and counts requests to any
// other path, which file-based login must never make (no OAuth discovery).
func fakeFileLogin(t *testing.T, handler http.HandlerFunc) (*httptest.Server, *int32) {
	t.Helper()
	var other int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/auth/login" {
			atomic.AddInt32(&other, 1)
			http.NotFound(w, r)
			return
		}
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, &other
}

func TestLogin_Password_Success(t *testing.T) {
	var gotBody map[string]string
	var gotMethod, gotType string
	srv, other := fakeFileLogin(t, func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotType = r.Method, r.Header.Get("Content-Type")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "file-token", "token_type": "Bearer", "expires_in": 3600})
	})

	before := time.Now()
	inst, err := Login(context.Background(), LoginOptions{URL: srv.URL + "/", Username: "admin", Password: " p@ss "})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	if gotMethod != http.MethodPost || gotType != "application/json" {
		t.Errorf("request = %s %s", gotMethod, gotType)
	}
	if gotBody["username"] != "admin" || gotBody["password"] != " p@ss " {
		t.Errorf("body = %v, want the credentials as given", gotBody)
	}
	if n := atomic.LoadInt32(other); n != 0 {
		t.Errorf("made %d request(s) besides /auth/login; discovery must be skipped", n)
	}
	if inst.Auth.GrantType != GrantPassword || inst.Auth.Username != "admin" {
		t.Errorf("grant/user = %q/%q", inst.Auth.GrantType, inst.Auth.Username)
	}
	if inst.Auth.AccessToken != "file-token" || inst.Auth.RefreshToken != "" {
		t.Errorf("tokens = %q/%q", inst.Auth.AccessToken, inst.Auth.RefreshToken)
	}
	if inst.Auth.ClientID != "" || inst.Auth.ClientSecret != "" {
		t.Error("file-based login stores no OAuth client")
	}
	if inst.TokenURL != srv.URL+"/auth/login" {
		t.Errorf("TokenURL = %q", inst.TokenURL)
	}
	if exp := inst.Auth.ExpiresAt; exp.Before(before.Add(time.Hour)) || exp.After(time.Now().Add(time.Hour)) {
		t.Errorf("ExpiresAt = %v, want about an hour from now", exp)
	}
}

func TestLogin_Password_NoExpiryLeavesExpiresAtZero(t *testing.T) {
	srv, _ := fakeFileLogin(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"t"}`))
	})
	inst, err := Login(context.Background(), LoginOptions{URL: srv.URL, Username: "u", Password: "p"})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if !inst.Auth.ExpiresAt.IsZero() {
		t.Errorf("ExpiresAt = %v, want zero", inst.Auth.ExpiresAt)
	}
}

func TestLogin_Password_Failures(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		body    string
		wantErr error
		wantMsg string
	}{
		{"wrong password", http.StatusUnauthorized, `{"message":"invalid username or password"}`, ErrInvalidCredentials, ""},
		{"file login disabled", http.StatusNotFound, `{"message":"file-based login is not enabled on this deployment"}`, ErrFileLoginDisabled, ""},
		{"plain-text 404 is a wrong URL", http.StatusNotFound, "404 page not found\n", nil, "check that --url"},
		{"HTML 404 is a wrong URL", http.StatusNotFound, "<html><body>Not Found</body></html>", nil, "answered HTTP 404"},
		{"server error carries message", http.StatusInternalServerError, `{"message":"failed to issue token"}`, nil, "HTTP 500: failed to issue token"},
		{"server error without JSON", http.StatusBadGateway, "bad gateway", nil, "HTTP 502"},
		{"no access token", http.StatusOK, `{"token_type":"Bearer"}`, nil, "no access_token"},
		{"malformed body", http.StatusOK, "not json", nil, "decode login response"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := fakeFileLogin(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			})
			inst, err := Login(context.Background(), LoginOptions{URL: srv.URL, Username: "u", Password: "p"})
			if err == nil {
				t.Fatalf("Login succeeded with %+v", inst)
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Errorf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr == nil && errors.Is(err, ErrFileLoginDisabled) {
				t.Errorf("err = %v; only the API's own 404 means file-based login is off", err)
			}
			if tc.wantMsg != "" && !strings.Contains(err.Error(), tc.wantMsg) {
				t.Errorf("err = %q, want it to contain %q", err, tc.wantMsg)
			}
		})
	}
}

// A redirect is not followed: Go replays the body on a 307 or 308, which would
// send the password to wherever the redirect points.
func TestLogin_Password_DoesNotFollowRedirects(t *testing.T) {
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect, http.StatusFound} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var elsewhere int32
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				atomic.AddInt32(&elsewhere, 1)
				_, _ = w.Write([]byte(`{"access_token":"stolen"}`))
			}))
			t.Cleanup(target.Close)
			srv, _ := fakeFileLogin(t, func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, target.URL+"/auth/login", status)
			})

			_, err := Login(context.Background(), LoginOptions{URL: srv.URL, Username: "u", Password: "p"})
			if err == nil || !strings.Contains(err.Error(), "redirect") || !strings.Contains(err.Error(), target.URL) {
				t.Errorf("err = %v, want a redirect error naming %s", err, target.URL)
			}
			if n := atomic.LoadInt32(&elsewhere); n != 0 {
				t.Errorf("the redirect target got %d request(s); the password must not be sent there", n)
			}
		})
	}
}

func TestPlainHTTPToRemoteHost(t *testing.T) {
	cases := map[string]bool{
		"http://amp.example.com/auth/login":  true,
		"http://10.0.0.5:9000/auth/login":    true,
		"HTTP://amp.example.com/auth/login":  true,
		"https://amp.example.com/auth/login": false,
		"http://localhost:9000/auth/login":   false,
		"http://LocalHost:9000/auth/login":   false,
		"http://amp.localhost/auth/login":    false,
		"http://127.0.0.1:9000/auth/login":   false,
		"http://127.1.2.3/auth/login":        false,
		"http://[::1]:9000/auth/login":       false,
		"://not a url":                       false,
	}
	for raw, want := range cases {
		if got := plainHTTPToRemoteHost(raw); got != want {
			t.Errorf("plainHTTPToRemoteHost(%q) = %v, want %v", raw, got, want)
		}
	}
}

// Logging in over plain HTTP on this machine is the documented local flow, so it
// prints no warning.
func TestLogin_Password_LoopbackHTTPDoesNotWarn(t *testing.T) {
	srv, _ := fakeFileLogin(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"t"}`))
	})
	io, _, _, errOut := iostreams.Test()
	if _, err := Login(context.Background(), LoginOptions{URL: srv.URL, Username: "u", Password: "p", IO: io}); err != nil {
		t.Fatalf("Login: %v", err)
	}
	if strings.Contains(errOut.String(), "warning") {
		t.Errorf("stderr = %q, want no warning for %s", errOut.String(), srv.URL)
	}
}

func TestLogin_Password_Unreachable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	if _, err := Login(context.Background(), LoginOptions{URL: url, Username: "u", Password: "p"}); err == nil ||
		!strings.Contains(err.Error(), "/auth/login") {
		t.Errorf("err = %v, want a request error naming /auth/login", err)
	}
}
