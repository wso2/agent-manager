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

package oidc

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/ssrf"
)

func TestBuildDiscoveryURL(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		want    string
		wantErr bool
	}{
		{
			name: "issuer base url",
			in:   "https://accounts.google.com",
			want: "https://accounts.google.com/.well-known/openid-configuration",
		},
		{
			name: "issuer base url with trailing slash",
			in:   "https://accounts.google.com/",
			want: "https://accounts.google.com/.well-known/openid-configuration",
		},
		{
			name: "issuer with path",
			in:   "https://example.com/realms/acme",
			want: "https://example.com/realms/acme/.well-known/openid-configuration",
		},
		{
			name: "issuer with an escaped slash keeps it escaped",
			in:   "https://example.com/tenant%2Fa",
			want: "https://example.com/tenant%2Fa/.well-known/openid-configuration",
		},
		{
			name: "issuer with an escaped slash differs from one with a real slash",
			in:   "https://example.com/tenant/a",
			want: "https://example.com/tenant/a/.well-known/openid-configuration",
		},
		{
			name: "an escaped slash before the suffix is no separator",
			in:   "https://example.com/a%2F.well-known/openid-configuration",
			want: "https://example.com/a%2F.well-known/openid-configuration/.well-known/openid-configuration",
		},
		{
			name: "already a well-known url",
			in:   "https://idp.example.com/.well-known/openid-configuration",
			want: "https://idp.example.com/.well-known/openid-configuration",
		},
		{
			name:    "empty",
			in:      "   ",
			wantErr: true,
		},
		{
			name:    "not a url",
			in:      "not-a-url",
			wantErr: true,
		},
		{
			name:    "missing host",
			in:      "https://",
			wantErr: true,
		},
		{
			name:    "not http(s)",
			in:      "ftp://idp.example.com",
			wantErr: true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := buildDiscoveryURL(c.in)
			if (err != nil) != c.wantErr {
				t.Fatalf("buildDiscoveryURL(%q) err = %v, wantErr %v", c.in, err, c.wantErr)
			}
			if !c.wantErr && got != c.want {
				t.Errorf("buildDiscoveryURL(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func discoveryServer(t *testing.T, handler http.Handler) string {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestDiscoverReadsTheDocument(t *testing.T) {
	base := discoveryServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, wellKnownPath, r.URL.Path)
		assert.Equal(t, "application/json", r.Header.Get("Accept"))
		_, _ = w.Write([]byte(`{"issuer":"https://idp.example.com","token_endpoint":"https://idp.example.com/token",` +
			`"authorization_endpoint":"https://idp.example.com/authorize","registration_endpoint":"https://idp.example.com/register",` +
			`"jwks_uri":"https://idp.example.com/jwks"}`))
	}))
	doc, err := Discover(context.Background(), base, true)
	require.NoError(t, err)
	assert.Equal(t, &Document{
		Issuer: "https://idp.example.com", JWKSURI: "https://idp.example.com/jwks", TokenEndpoint: "https://idp.example.com/token",
		AuthorizationEndpoint: "https://idp.example.com/authorize", RegistrationEndpoint: "https://idp.example.com/register",
	}, doc)
}

func TestDiscoverReadsEachMemberOnItsOwn(t *testing.T) {
	// The gateway reads only issuer and jwks_uri: a malformed member it does not use must not fail them.
	base := discoveryServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"issuer":"https://idp.example.com","jwks_uri":"https://idp.example.com/jwks",` +
			`"registration_endpoint":42,"token_endpoint":{"url":"https://idp.example.com/token"}}`))
	}))
	doc, err := Discover(context.Background(), base, true)
	require.NoError(t, err)
	assert.Equal(t, &Document{Issuer: "https://idp.example.com", JWKSURI: "https://idp.example.com/jwks"}, doc,
		"a member that is not a string reads as absent")
}

func TestDiscoverRefusesWhatItCannotUse(t *testing.T) {
	cases := map[string]struct {
		handler http.HandlerFunc
		want    string
	}{
		"not found": {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) }, "returned status 404"},
		"too large": {func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(strings.Repeat(" ", maxDiscoveryBody+1)))
		}, "larger than"},
		"not JSON":  {func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>login</html>")) }, "not valid JSON"},
		"JSON null": {func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("null")) }, "not a JSON object"},
		"cut short": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "100")
			_, _ = w.Write([]byte(`{"issuer":`))
		}, "could not read the discovery document"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Discover(context.Background(), discoveryServer(t, tc.handler), true)
			require.ErrorIs(t, err, ssrf.ErrInvalidURL)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestDiscoverDoesNotNameWhyAHostCouldNotBeReached(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	base := srv.URL
	srv.Close()
	_, err := Discover(context.Background(), base, true)
	require.ErrorIs(t, err, ssrf.ErrInvalidURL)
	assert.Equal(t, "invalid URL: could not reach the discovery endpoint", err.Error())
}

func TestDiscoverChecksTheHostUnlessPrivateAddressesAreAllowed(t *testing.T) {
	_, err := Discover(context.Background(), discoveryServer(t, http.NotFoundHandler()), false)
	require.ErrorIs(t, err, ssrf.ErrInvalidURL)
	assert.Contains(t, err.Error(), "not a public address")

	// A public address is fetched through the SSRF-checked client; cancelled here, so nothing is dialled.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = Discover(ctx, "https://93.184.216.34", false)
	require.ErrorIs(t, err, ssrf.ErrInvalidURL)
}

func TestDiscoverCanRequireHTTPS(t *testing.T) {
	_, err := Discover(context.Background(), discoveryServer(t, http.NotFoundHandler()), true, RequireHTTPS())
	require.ErrorIs(t, err, ssrf.ErrInvalidURL)
	assert.Equal(t, "invalid URL: the URL must be https", err.Error())

	check := httpsRedirectsOnly(nil)
	toHTTP, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://idp.example.com/x", nil)
	toHTTPS, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://idp.example.com/x", nil)
	require.ErrorIs(t, check(toHTTP, nil), errNotHTTPS, "a redirect to http is refused")
	require.NoError(t, check(toHTTPS, nil))

	refused := errors.New("refused by the next check")
	chained := httpsRedirectsOnly(func(*http.Request, []*http.Request) error { return refused })
	require.ErrorIs(t, chained(toHTTPS, nil), refused, "the SSRF redirect check still runs")

	// Without a check of its own to apply, the default limit on redirects still holds.
	via := make([]*http.Request, maxRedirects)
	require.Error(t, check(toHTTPS, via), "the usual limit of redirects")
	require.NoError(t, check(toHTTPS, via[:maxRedirects-1]))
}
