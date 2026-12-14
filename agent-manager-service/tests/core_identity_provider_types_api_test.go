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
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
)

// The platform's provisioning credentials the fake identity server accepts, one per method.
const (
	provisioningClientID     = "platform"
	provisioningClientSecret = "platform-secret"
	provisioningToken        = "provisioning-token"
	provisioningUsername     = "admin"
	provisioningPassword     = "admin-secret"
	provisioningAPIKey       = "api-key-1"
)

// provisioningIdP is an identity server every registering identity provider type can work with. It mints
// the platform's provisioning token with the client credentials grant, takes any of the three
// provisioning credentials at its registration endpoint and records which one each registration
// carried, and issues a key's token only when the client presents its secret the way it registered
// to. A client registered for opaque tokens (WSO2's token_type_extension "Default"), or named
// "opaque", gets an opaque access token, and one named "browser" is registered for the
// authorization_code grant whatever it asked for, as some servers do.
type provisioningIdP struct {
	*httptest.Server
	mu            sync.Mutex
	clients       map[string]map[string]any // client id -> metadata, client_secret included
	registrations []provisioningCall
	tokenForms    []url.Values // the platform's own token requests
	next          int
}

type provisioningCall struct {
	credential string // the provisioning method that authenticated the registration
	body       map[string]any
}

func newProvisioningIdP(t *testing.T) *provisioningIdP {
	t.Helper()
	s := &provisioningIdP{clients: map[string]map[string]any{
		// Clients an administrator made at the server, for provision identity providers.
		"partner-basic": {"client_secret": "partner-secret", "grant_types": []any{"client_credentials"}},
		"partner-post": {
			"client_secret": "partner-secret", "grant_types": []any{"client_credentials"},
			"token_endpoint_auth_method": "client_secret_post",
		},
	}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

// credential names the provisioning method r is authenticated with, or "" for none it accepts.
func (s *provisioningIdP) credential(r *http.Request) string {
	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte(provisioningUsername+":"+provisioningPassword))
	switch {
	case r.Header.Get("Authorization") == "Bearer "+provisioningToken:
		return "client_credentials"
	case r.Header.Get("Authorization") == basic:
		return "basic"
	case r.Header.Get("X-Api-Key") == "Key "+provisioningAPIKey:
		return "api_key"
	}
	return ""
}

func (s *provisioningIdP) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	reply := func(status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	switch {
	case r.URL.Path == "/token":
		s.issueToken(r, reply)
	case r.URL.Path == "/register" && r.Method == http.MethodPost:
		credential := s.credential(r)
		if credential == "" {
			reply(http.StatusUnauthorized, map[string]any{"error": "invalid_token"})
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		s.registrations = append(s.registrations, provisioningCall{credential: credential, body: body})
		s.next++
		id := fmt.Sprintf("client-%d", s.next)
		metadata := map[string]any{"client_secret": "secret-" + id}
		for k, v := range body {
			metadata[k] = v
		}
		if body["client_name"] == "browser" {
			metadata["grant_types"] = []any{"authorization_code"}
		}
		s.clients[id] = metadata
		reply(http.StatusCreated, s.describe(id))
	case strings.HasPrefix(r.URL.Path, "/register/"):
		id := strings.TrimPrefix(r.URL.Path, "/register/")
		if _, ok := s.clients[id]; !ok || s.credential(r) == "" {
			reply(http.StatusNotFound, map[string]any{"error": "invalid_client"})
			return
		}
		if r.Method == http.MethodDelete {
			delete(s.clients, id)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method == http.MethodPut {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			metadata := map[string]any{"client_secret": s.clients[id]["client_secret"]}
			for k, v := range body {
				metadata[k] = v
			}
			s.clients[id] = metadata
		}
		out := s.describe(id)
		delete(out, "client_secret")
		reply(http.StatusOK, out)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// issueToken answers the client credentials grant: the platform's own provisioning token, or a
// key's token when its client presents the secret where its authentication method says.
func (s *provisioningIdP) issueToken(r *http.Request, reply func(int, any)) {
	_ = r.ParseForm()
	if r.PostForm.Get("grant_type") != "client_credentials" {
		reply(http.StatusBadRequest, map[string]any{"error": "unsupported_grant_type"})
		return
	}
	id, secret, viaHeader := r.BasicAuth()
	if id == provisioningClientID {
		if secret != provisioningClientSecret {
			reply(http.StatusUnauthorized, map[string]any{"error": "invalid_client"})
			return
		}
		s.tokenForms = append(s.tokenForms, r.PostForm)
		reply(http.StatusOK, map[string]any{"access_token": provisioningToken, "token_type": "Bearer", "expires_in": 3600})
		return
	}
	if !viaHeader {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	c, ok := s.clients[id]
	method, _ := c["token_endpoint_auth_method"].(string)
	if method == "" {
		method = "client_secret_basic"
	}
	if !ok || c["client_secret"] != secret || viaHeader != (method == "client_secret_basic") {
		reply(http.StatusUnauthorized, map[string]any{"error": "invalid_client", "error_description": "client authentication failed"})
		return
	}
	if grants, _ := c["grant_types"].([]any); !slices.Contains(grants, any("client_credentials")) {
		reply(http.StatusBadRequest, map[string]any{"error": "unauthorized_client"})
		return
	}
	accessToken := dcrJWT
	if c["client_name"] == "opaque" || c["token_type_extension"] == "Default" {
		accessToken = "an-opaque-reference"
	}
	reply(http.StatusOK, map[string]any{"access_token": accessToken, "token_type": "Bearer", "expires_in": 300})
}

func (s *provisioningIdP) describe(id string) map[string]any {
	out := map[string]any{"client_id": id}
	for k, v := range s.clients[id] {
		out[k] = v
	}
	return out
}

func (s *provisioningIdP) lastRegistration() provisioningCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.registrations[len(s.registrations)-1]
}

func (s *provisioningIdP) lastTokenForm() url.Values {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.tokenForms) == 0 {
		return nil
	}
	return s.tokenForms[len(s.tokenForms)-1]
}

func (s *provisioningIdP) has(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.clients[id]
	return ok
}

// Every provider with every way the platform authenticates to it: the stored credential reaches the
// registration endpoint, each client is registered for the grants its key chose (and, on WSO2's
// servers, for JWT access tokens unless the key chooses opaque ones), and its key gets a JWT. Then what depends on the client rather than the type: where
// its secret goes, an opaque access token, a client registered for another grant, and clients an
// administrator made at the server.
func TestCoreIdentityProviderTypesAndProvisioningMethods(t *testing.T) {
	w := newIdentityProviderWorld(t)
	idp := newProvisioningIdP(t)
	const idps, keys = "/api/v1/identity-providers", "/api/v1/oauth2-keys"
	auths := map[string]map[string]any{
		"client_credentials": {
			"method": "client_credentials", "clientId": provisioningClientID, "clientSecret": provisioningClientSecret,
			"scopes": []any{"register"}, "resource": idp.URL + "/mcp",
		},
		"basic":   {"method": "basic", "username": provisioningUsername, "password": provisioningPassword},
		"api_key": {"method": "api_key", "headerName": "X-Api-Key", "scheme": "Key", "apiKey": provisioningAPIKey},
	}
	registering := func(t *testing.T, name, provider, method string) {
		t.Helper()
		mustCall(t, w.admin, http.StatusCreated, http.MethodPost, idps, identityProviderDoc(name, map[string]any{
			"displayName": name, "type": provider, "tokenEndpoint": idp.URL + "/token",
			"provisioning": map[string]any{"registrationEndpoint": idp.URL + "/register", "auth": auths[method]},
		}))
	}
	// createKey creates a key; where the platform registers it, it is a client credentials client
	// unless properties choose its grants.
	createKey := func(t *testing.T, name, identityProvider string, properties map[string]any) apiv1.OAuth2KeyDocument {
		t.Helper()
		if _, ok := properties["consumerKey"]; !ok {
			if _, ok := properties["grant_types"]; !ok {
				properties["grant_types"] = []any{"client_credentials"}
			}
		}
		return decodeAs[apiv1.OAuth2KeyDocument](t, mustCall(t, w.admin, http.StatusCreated, http.MethodPost, keys,
			oauth2KeyDoc(name, identityProvider, properties)))
	}
	getToken := func(t *testing.T, want int, key, secret string) []byte {
		t.Helper()
		return mustCall(t, w.admin, want, http.MethodPost, keys+"/"+key+"/token", map[string]any{"consumerSecret": secret})
	}

	for _, typ := range []string{"custom", "thunderid", "wso2is", "asgardeo"} {
		for _, method := range []string{"client_credentials", "basic", "api_key"} {
			t.Run(typ+"/"+method, func(t *testing.T) {
				name := typ + "-" + strings.ReplaceAll(method, "_", "-")
				registering(t, name, typ, method)
				key := createKey(t, name, name, map[string]any{"client_name": "App"})

				reg := idp.lastRegistration()
				assert.Equal(t, method, reg.credential, "the stored credential authenticates the registration")
				assert.Equal(t, []any{"client_credentials"}, reg.body["grant_types"], "registered for the grant the key chose")
				if typ == "wso2is" || typ == "asgardeo" {
					assert.Equal(t, "JWT", reg.body["token_type_extension"], "registered for JWT access tokens")
				}
				if method == "client_credentials" {
					form := idp.lastTokenForm()
					require.NotNil(t, form, "the provisioning token is minted first")
					assert.Equal(t, "register", form.Get("scope"))
					assert.Equal(t, idp.URL+"/mcp", form.Get("resource"), "RFC 8707 resource")
				}

				token := decodeAs[apiv1.OAuth2KeyTokenResponse](t, getToken(t, http.StatusOK, name, *key.Status.ConsumerSecret))
				assert.Equal(t, dcrJWT, token.AccessToken)

				mustCall(t, w.admin, http.StatusNoContent, http.MethodDelete, keys+"/"+name, nil)
				assert.False(t, idp.has(key.Status.ConsumerKey), "the client is deleted at the server with the same credential")
				mustCall(t, w.admin, http.StatusNoContent, http.MethodDelete, idps+"/"+name, nil)
			})
		}
	}

	registering(t, "corp", "custom", "api_key")
	registering(t, "thunder", "thunderid", "client_credentials")

	t.Run("a client's secret goes where its authentication method says", func(t *testing.T) {
		for _, identityProvider := range []string{"corp", "thunder"} {
			for _, method := range []string{"client_secret_basic", "client_secret_post"} {
				name := identityProvider + "-" + strings.ReplaceAll(method, "_", "-")
				key := createKey(t, name, identityProvider, map[string]any{"client_name": "App", "token_endpoint_auth_method": method})
				getToken(t, http.StatusOK, name, *key.Status.ConsumerSecret)
			}
		}
	})

	t.Run("a client that authenticates with a private key gets no token here", func(t *testing.T) {
		createKey(t, "signed", "corp", map[string]any{
			"client_name": "App", "token_endpoint_auth_method": "private_key_jwt", "jwks_uri": "https://app.example.com/jwks.json",
		})
		body := getToken(t, http.StatusConflict, "signed", "anything")
		assert.Contains(t, errorOf(t, body).Message, "authenticates with a private key")
	})

	t.Run("an opaque access token is issued as the server issued it", func(t *testing.T) {
		key := createKey(t, "opaque", "corp", map[string]any{"client_name": "opaque"})
		token := decodeAs[apiv1.OAuth2KeyTokenResponse](t, getToken(t, http.StatusOK, "opaque", *key.Status.ConsumerSecret))
		assert.Equal(t, "an-opaque-reference", token.AccessToken)
	})

	t.Run("on WSO2's servers a key chooses JWT or opaque access tokens, JWT by default", func(t *testing.T) {
		for _, typ := range []string{"wso2is", "asgardeo"} {
			registering(t, typ+"-tokens", typ, "basic")
			doc := decodeAs[apiv1.IdentityProviderDocument](t, mustCall(t, w.admin, http.StatusOK, http.MethodGet, idps+"/"+typ+"-tokens", nil))
			for _, p := range doc.Status.KeyProperties {
				if p.Name == "token_type_extension" {
					assert.Equal(t, "JWT", p.Default, typ)
				}
			}
			opaque := createKey(t, typ+"-opaque", typ+"-tokens", map[string]any{"client_name": "App", "token_type_extension": "Default"})
			assert.Equal(t, "Default", idp.lastRegistration().body["token_type_extension"])
			token := decodeAs[apiv1.OAuth2KeyTokenResponse](t, getToken(t, http.StatusOK, typ+"-opaque", *opaque.Status.ConsumerSecret))
			assert.Equal(t, "an-opaque-reference", token.AccessToken)

			jwt := createKey(t, typ+"-jwt", typ+"-tokens", map[string]any{"client_name": "App", "token_type_extension": "JWT"})
			assert.Equal(t, "JWT", idp.lastRegistration().body["token_type_extension"])
			token = decodeAs[apiv1.OAuth2KeyTokenResponse](t, getToken(t, http.StatusOK, typ+"-jwt", *jwt.Status.ConsumerSecret))
			assert.Equal(t, dcrJWT, token.AccessToken)

			body := mustCall(t, w.admin, http.StatusBadRequest, http.MethodPost, keys,
				oauth2KeyDoc(typ+"-refused", typ+"-tokens", map[string]any{"client_name": "App", "token_type_extension": "Opaque", "grant_types": []any{"client_credentials"}}))
			assert.Contains(t, errorOf(t, body).Message, "token_type_extension", "only the server's own values are accepted")
		}
	})

	t.Run("a client the server registered for another grant gets no token", func(t *testing.T) {
		key := createKey(t, "browser", "corp", map[string]any{"client_name": "browser"})
		body := getToken(t, http.StatusConflict, "browser", *key.Status.ConsumerSecret)
		assert.Contains(t, errorOf(t, body).Message, "It is registered for: authorization_code.")
	})

	t.Run("a public client gets no token, and is told why", func(t *testing.T) {
		createKey(t, "spa", "corp", map[string]any{"client_name": "SPA", "token_endpoint_auth_method": "none"})
		body := getToken(t, http.StatusConflict, "spa", "anything")
		assert.Contains(t, errorOf(t, body).Message, "This is a public client")
	})

	t.Run("a key for a browser application registers its callback URLs and grants", func(t *testing.T) {
		props := map[string]any{"client_name": "Web", "grant_types": []any{"authorization_code", "refresh_token"}}
		body := mustCall(t, w.admin, http.StatusBadRequest, http.MethodPost, keys, oauth2KeyDoc("web", "thunder", props))
		assert.Equal(t, "redirect_uris is required when grant_types includes authorization_code.", errorOf(t, body).Message)

		props["redirect_uris"] = []any{"https://app.example.com/cb"}
		props["response_types"] = []any{"code"}
		createKey(t, "web", "thunder", props)
		reg := idp.lastRegistration()
		assert.Equal(t, []any{"authorization_code", "refresh_token"}, reg.body["grant_types"])
		assert.Equal(t, []any{"https://app.example.com/cb"}, reg.body["redirect_uris"])
		assert.Equal(t, []any{"code"}, reg.body["response_types"])
	})

	t.Run("clients made at the server get tokens however they authenticate", func(t *testing.T) {
		mustCall(t, w.admin, http.StatusCreated, http.MethodPost, idps, identityProviderDoc("partner", map[string]any{
			"displayName": "Partner", "type": "provision", "tokenEndpoint": idp.URL + "/token",
		}))
		createKey(t, "partner-basic", "partner", map[string]any{"client_name": "Basic", "consumerKey": "partner-basic"})
		getToken(t, http.StatusOK, "partner-basic", "partner-secret")
		// Its method is unknown to the platform, so the secret is tried in the body when the header fails.
		createKey(t, "partner-post", "partner", map[string]any{"client_name": "Post", "consumerKey": "partner-post"})
		getToken(t, http.StatusOK, "partner-post", "partner-secret")
		getToken(t, http.StatusBadRequest, "partner-post", "wrong")
		createKey(t, "partner-typo", "partner", map[string]any{"client_name": "Typo", "consumerKey": "no-such-client"})
		getToken(t, http.StatusBadRequest, "partner-typo", "partner-secret")
	})
}
