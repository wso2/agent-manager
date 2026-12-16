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

package oidc

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/utils"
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
			name:    "user information is refused: it would be sent as basic authentication",
			in:      "https://admin:s3cret@example.com/realms/acme",
			wantErr: true,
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
			in:   "https://km.example.com/.well-known/openid-configuration",
			want: "https://km.example.com/.well-known/openid-configuration",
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
			in:      "ftp://km.example.com",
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
	var base string
	base = discoveryServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, wellKnownPath, r.URL.Path)
		assert.Equal(t, "application/json", r.Header.Get("Accept"))
		_, _ = fmt.Fprintf(w, `{"issuer":%q,"token_endpoint":"https://km.example.com/token",`+
			`"authorization_endpoint":"https://km.example.com/authorize","registration_endpoint":"https://km.example.com/register",`+
			`"jwks_uri":"https://km.example.com/jwks"}`, base)
	}))
	doc, err := Discover(context.Background(), base, true)
	require.NoError(t, err)
	assert.Equal(t, &Document{
		Issuer: base, JWKSURI: "https://km.example.com/jwks", TokenEndpoint: "https://km.example.com/token",
		AuthorizationEndpoint: "https://km.example.com/authorize", RegistrationEndpoint: "https://km.example.com/register",
	}, doc)
}

func TestDiscoverReadsEachMemberOnItsOwn(t *testing.T) {
	// The gateway reads only issuer and jwks_uri: a malformed member it does not use must not fail them.
	var base string
	base = discoveryServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, `{"issuer":%q,"jwks_uri":"https://km.example.com/jwks",`+
			`"registration_endpoint":42,"token_endpoint":{"url":"https://km.example.com/token"}}`, base)
	}))
	doc, err := Discover(context.Background(), base, true)
	require.NoError(t, err)
	assert.Equal(t, &Document{Issuer: base, JWKSURI: "https://km.example.com/jwks"}, doc,
		"a member that is not a string reads as absent")
}

func TestDiscoverWantsTheIssuerItWasAskedFor(t *testing.T) {
	// Served under a path, as a tenant of a shared host is: /t/acme.
	var base string
	issuer := func() string { return base + "/t/acme" }
	served := issuer
	base = discoveryServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/t/acme"+wellKnownPath {
			http.NotFound(w, r)
			return
		}
		if served() == "" {
			_, _ = w.Write([]byte(`{"token_endpoint":"https://km.example.com/token"}`))
			return
		}
		_, _ = fmt.Fprintf(w, `{"issuer":%q,"token_endpoint":"https://km.example.com/token"}`, served())
	}))

	for _, asked := range []string{issuer(), issuer() + "/", issuer() + wellKnownPath, issuer() + wellKnownPath + "?x=1"} {
		doc, err := Discover(context.Background(), asked, true)
		require.NoError(t, err, asked)
		assert.Equal(t, issuer(), doc.Issuer)
	}
	served = func() string { return issuer() + "/" }
	_, err := Discover(context.Background(), issuer(), true)
	require.NoError(t, err, "a trailing slash on the issuer is no other issuer")

	for name, other := range map[string]func() string{
		"another tenant": func() string { return base + "/t/other" },
		"another host":   func() string { return "https://km.example.com/t/acme" },
		"the host alone": func() string { return base },
		"none":           func() string { return "" },
	} {
		served = other
		_, err := Discover(context.Background(), issuer(), true)
		require.ErrorIs(t, err, errIssuerMismatch, name)
		require.ErrorIs(t, err, utils.ErrInvalidURL, name)
		assert.NotContains(t, err.Error(), "://", "%s: the error names no URL", name)
	}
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
			require.ErrorIs(t, err, utils.ErrInvalidURL)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestDiscoverDoesNotNameWhyAHostCouldNotBeReached(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	base := srv.URL
	srv.Close()
	_, err := Discover(context.Background(), base, true)
	require.ErrorIs(t, err, utils.ErrInvalidURL)
	assert.Equal(t, "invalid URL: could not reach the discovery endpoint", err.Error())
}

func TestDiscoverChecksTheHostUnlessPrivateAddressesAreAllowed(t *testing.T) {
	_, err := Discover(context.Background(), discoveryServer(t, http.NotFoundHandler()), false)
	require.ErrorIs(t, err, utils.ErrInvalidURL)
	assert.Contains(t, err.Error(), "not a public address")

	// A public address is fetched through the SSRF-checked client; cancelled here, so nothing is dialled.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = Discover(ctx, "https://93.184.216.34", false)
	require.ErrorIs(t, err, utils.ErrInvalidURL)
}

func TestDiscoverCanRequireHTTPS(t *testing.T) {
	_, err := Discover(context.Background(), discoveryServer(t, http.NotFoundHandler()), true, RequireHTTPS())
	require.ErrorIs(t, err, utils.ErrInvalidURL)
	assert.Equal(t, "invalid URL: the URL must be https", err.Error())

	check := httpsRedirectsOnly(nil)
	toHTTP, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://km.example.com/x", nil)
	toHTTPS, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://km.example.com/x", nil)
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

func TestDiscoverFollowsRedirectsOnlyWithinTheOrigin(t *testing.T) {
	// The issuer is checked against the URL asked for, so a document served from another origin is
	// refused, whatever issuer it names.
	elsewhere := discoveryServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"issuer":"https://unused.example.com"}`)
	}))
	var base string
	base = discoveryServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case wellKnownPath:
			http.Redirect(w, r, elsewhere+wellKnownPath, http.StatusFound)
		case "/moved" + wellKnownPath:
			_, _ = fmt.Fprintf(w, `{"issuer":%q}`, base+"/old")
		default:
			http.Redirect(w, r, "/moved"+wellKnownPath, http.StatusFound)
		}
	}))
	_, err := Discover(context.Background(), base, true)
	require.ErrorIs(t, err, errRedirectElsewhere)
	assert.Equal(t, "invalid URL: the discovery URL redirects to another origin", err.Error())

	doc, err := Discover(context.Background(), base+"/old"+wellKnownPath, true)
	require.NoError(t, err, "a redirect within the origin is followed")
	assert.Equal(t, base+"/old", doc.Issuer, "still the issuer the URL asked for names")
}
