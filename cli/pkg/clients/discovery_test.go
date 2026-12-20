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

package clients

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestDiscoverUsesAPIProtectedResourceScopes(t *testing.T) {
	wantScopes := []string{
		"acp:agent:create",
		"acp:agent:token_manage",
		"acp:deployment-pipeline:read",
	}

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/oauth-protected-resource":
			_ = json.NewEncoder(w).Encode(ProtectedResourceMetadata{
				Resource:             server.URL,
				AuthorizationServers: []string{server.URL},
				ScopesSupported:      wantScopes,
			})
		case "/.well-known/oauth-authorization-server":
			_ = json.NewEncoder(w).Encode(AuthorizationServerMetadata{
				Issuer:                server.URL,
				AuthorizationEndpoint: server.URL + "/oauth2/authorize",
				TokenEndpoint:         server.URL + "/oauth2/token",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	discovery, err := Discover(context.Background(), server.URL)
	if err != nil {
		t.Fatalf("Discover() error = %v", err)
	}
	if !reflect.DeepEqual(discovery.ScopesSupported, wantScopes) {
		t.Fatalf("CLI scopes = %v, want %v", discovery.ScopesSupported, wantScopes)
	}
}

func TestDiscoverNoAuthorizationServer(t *testing.T) {
	for name, tc := range map[string]struct {
		handler http.HandlerFunc
		want    bool
	}{
		"file-mode 503": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"message":"m","code":"IDENTITY_PROVIDER_REQUIRED"}`))
		}, true},
		"empty authorization_servers": {func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(ProtectedResourceMetadata{Resource: "r"})
		}, true},
		"plain 503": {func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		}, false},
		"503 with another code": {func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"code":"SERVICE_UNAVAILABLE"}`))
		}, false},
		"404": {http.NotFound, false},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(tc.handler)
			defer server.Close()
			_, err := Discover(context.Background(), server.URL)
			if err == nil {
				t.Fatal("Discover() succeeded, want an error")
			}
			if got := errors.Is(err, ErrNoAuthorizationServer); got != tc.want {
				t.Errorf("errors.Is(err, ErrNoAuthorizationServer) = %v, want %v (err = %v)", got, tc.want, err)
			}
		})
	}
}

func TestDiscoverAuthorizationServerMetadataErrors(t *testing.T) {
	for name, as := range map[string]AuthorizationServerMetadata{
		"no authorization_endpoint": {TokenEndpoint: "t"},
		"no token_endpoint":         {AuthorizationEndpoint: "a"},
	} {
		t.Run(name, func(t *testing.T) {
			var server *httptest.Server
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/.well-known/oauth-protected-resource" {
					_ = json.NewEncoder(w).Encode(ProtectedResourceMetadata{AuthorizationServers: []string{server.URL}})
					return
				}
				as.Issuer = server.URL
				_ = json.NewEncoder(w).Encode(as)
			}))
			defer server.Close()
			if _, err := Discover(context.Background(), server.URL); err == nil {
				t.Fatal("Discover() succeeded with incomplete authorization-server metadata")
			}
		})
	}
}

// TestDiscoverAuthorizationServerLocations checks that login finds providers
// that publish RFC 8414 or only OpenID Connect metadata, with or without a
// path in the issuer.
func TestDiscoverAuthorizationServerLocations(t *testing.T) {
	for name, tc := range map[string]struct {
		issuerPath string
		// served maps a metadata path, relative to the server, to the issuer
		// path its document claims.
		served map[string]string
	}{
		"RFC 8414, issuer without a path": {
			served: map[string]string{"/.well-known/oauth-authorization-server": ""},
		},
		"RFC 8414, issuer with a path": {
			issuerPath: "/realms/acp",
			served:     map[string]string{"/.well-known/oauth-authorization-server/realms/acp": "/realms/acp"},
		},
		"OpenID Connect only, issuer without a path": {
			served: map[string]string{"/.well-known/openid-configuration": ""},
		},
		"OpenID Connect only, issuer with a path": {
			issuerPath: "/realms/acp",
			served:     map[string]string{"/realms/acp/.well-known/openid-configuration": "/realms/acp"},
		},
		"RFC 8414 document for another issuer falls back to OpenID Connect": {
			issuerPath: "/realms/acp",
			served: map[string]string{
				"/.well-known/oauth-authorization-server/realms/acp": "/realms/other",
				"/realms/acp/.well-known/openid-configuration":       "/realms/acp",
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			var server *httptest.Server
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/.well-known/oauth-protected-resource" {
					_ = json.NewEncoder(w).Encode(ProtectedResourceMetadata{AuthorizationServers: []string{server.URL + tc.issuerPath}})
					return
				}
				issuerPath, ok := tc.served[r.URL.Path]
				if !ok {
					http.NotFound(w, r)
					return
				}
				_ = json.NewEncoder(w).Encode(AuthorizationServerMetadata{
					Issuer:                server.URL + issuerPath,
					AuthorizationEndpoint: server.URL + issuerPath + "/authorize",
					TokenEndpoint:         server.URL + issuerPath + "/token",
				})
			}))
			defer server.Close()

			got, err := Discover(context.Background(), server.URL)
			if err != nil {
				t.Fatalf("Discover() error = %v", err)
			}
			issuer := server.URL + tc.issuerPath
			if got.AuthorizationServer != issuer || got.AuthorizationEndpoint != issuer+"/authorize" || got.TokenEndpoint != issuer+"/token" {
				t.Errorf("Discover() = %+v, want the endpoints of issuer %s", got, issuer)
			}
		})
	}
}

// TestDiscoverRejectsMetadataForAnotherIssuer checks that a metadata document
// cannot send the login to endpoints of an issuer ACP did not advertise.
func TestDiscoverRejectsMetadataForAnotherIssuer(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/oauth-protected-resource" {
			_ = json.NewEncoder(w).Encode(ProtectedResourceMetadata{AuthorizationServers: []string{server.URL}})
			return
		}
		_ = json.NewEncoder(w).Encode(AuthorizationServerMetadata{
			Issuer:                "https://attacker.example",
			AuthorizationEndpoint: "https://attacker.example/authorize",
			TokenEndpoint:         "https://attacker.example/token",
		})
	}))
	defer server.Close()

	if _, err := Discover(context.Background(), server.URL); err == nil {
		t.Fatal("Discover() accepted metadata whose issuer is not the advertised authorization server")
	}
}

// TestInsertWellKnown checks the RFC 8414 §3.1 URL layout, and that an
// encoded segment of the issuer's path stays encoded.
func TestInsertWellKnown(t *testing.T) {
	for issuer, want := range map[string]string{
		"https://idp.example":            "https://idp.example/.well-known/oauth-authorization-server",
		"https://idp.example/":           "https://idp.example/.well-known/oauth-authorization-server",
		"https://idp.example/realms/acp": "https://idp.example/.well-known/oauth-authorization-server/realms/acp",
		"https://idp.example/tenant/v2/": "https://idp.example/.well-known/oauth-authorization-server/tenant/v2",
		"https://idp.example/a%2Fb":      "https://idp.example/.well-known/oauth-authorization-server/a%2Fb",
	} {
		got, err := insertWellKnown(issuer, "oauth-authorization-server")
		if err != nil {
			t.Fatalf("insertWellKnown(%q) error = %v", issuer, err)
		}
		if got != want {
			t.Errorf("insertWellKnown(%q) = %q, want %q", issuer, got, want)
		}
	}
}

// TestJoinWellKnownKeepsEscapedPath checks that the OpenID Connect location
// keeps an encoded segment of the issuer's path encoded.
func TestJoinWellKnownKeepsEscapedPath(t *testing.T) {
	got, err := joinWellKnown("https://idp.example/a%2Fb/", "openid-configuration")
	if err != nil {
		t.Fatalf("joinWellKnown() error = %v", err)
	}
	if want := "https://idp.example/a%2Fb/.well-known/openid-configuration"; got != want {
		t.Errorf("joinWellKnown() = %q, want %q", got, want)
	}
}
