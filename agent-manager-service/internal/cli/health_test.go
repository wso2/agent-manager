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

package cli

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/config"
)

func TestHealthURL(t *testing.T) {
	for _, tc := range []struct {
		host string
		port int
		want string
	}{
		{"", 8080, "http://127.0.0.1:8080/healthz"},
		{"0.0.0.0", 9000, "http://127.0.0.1:9000/healthz"},
		{"::", 9000, "http://127.0.0.1:9000/healthz"},
		{"10.1.2.3", 8080, "http://10.1.2.3:8080/healthz"},
		{"fd00::1", 8080, "http://[fd00::1]:8080/healthz"},
	} {
		if got := healthURL(tc.host, tc.port); got != tc.want {
			t.Errorf("healthURL(%q, %d) = %q, want %q", tc.host, tc.port, got, tc.want)
		}
	}
}

func TestHealthCmd(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			http.NotFound(w, r)
		}
	}))
	defer ok.Close()
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer failing.Close()

	if err := healthCmd([]string{"--url", ok.URL + "/healthz"}); err != nil {
		t.Errorf("healthy server: %v", err)
	}
	if err := healthCmd([]string{"--url", failing.URL + "/healthz"}); err == nil {
		t.Error("a 500 must fail the check")
	}
	failing.Close()
	if err := healthCmd([]string{"--url", failing.URL + "/healthz"}); err == nil {
		t.Error("a server that is not listening must fail the check")
	}
	if err := healthCmd([]string{"extra"}); !errors.Is(err, errUsage) {
		t.Errorf("extra argument: got %v, want errUsage", err)
	}
}

func TestHealthCmdDefaultsToTheServerPort(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	u, err := url.Parse(srv.URL)
	require.NoError(t, err)

	// Registered first, so it runs after Setenv restores the environment.
	t.Cleanup(func() { _ = config.LoadUnchecked("") })
	t.Setenv("SERVER_HOST", "")
	t.Setenv("SERVER_PORT", u.Port())
	require.NoError(t, config.LoadUnchecked(""))

	require.NoError(t, healthCmd(nil))
}

func TestHealthCmdRejectsABadURL(t *testing.T) {
	err := healthCmd([]string{"--url", "http://[::1"})
	require.ErrorContains(t, err, "invalid --url")
}
