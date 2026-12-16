//go:build integration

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

package tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
	"github.com/wso2/agent-manager/agent-manager-service/spec"
)

// dcrServer is an RFC 7591/7592 identity server. It takes the platform's API key at the
// registration endpoint, rotates each client's registration access token on every call, as
// Keycloak does, answers a client that no longer exists with 401, as RFC 7592 §2 says, and reads a
// client back with members of its own beside the ones registered.
type dcrServer struct {
	*httptest.Server
	mu      sync.Mutex
	clients map[string]*dcrClient
	next    int
	// The resource indicators of the last token request.
	resources []string
	// The Authorization header of each call to a client's configuration endpoint, so a test can see
	// which credential a call used rather than only that it succeeded.
	clientAuth []string
}

type dcrClient struct {
	secret, rat string
	metadata    map[string]any
}

// dcrJWT is a JWT-shaped access token: {"alg":"RS256","typ":"JWT"}.{"sub":"c"}.signature
const dcrJWT = "eyJhbGciOiJSUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiJjIn0.c2lnbmF0dXJl"

func newDCRServer(t *testing.T) *dcrServer {
	t.Helper()
	s := &dcrServer{clients: map[string]*dcrClient{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

func (s *dcrServer) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	reply := func(status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	auth := r.Header.Get("Authorization")
	switch {
	case r.URL.Path == "/.well-known/openid-configuration":
		reply(http.StatusOK, map[string]any{
			"issuer": s.URL, "token_endpoint": s.URL + "/token", "registration_endpoint": s.URL + "/register",
			"authorization_endpoint": s.URL + "/authorize",
		})
	case r.URL.Path == "/register" && r.Method == http.MethodPost:
		if auth != "Bearer platform-key" {
			reply(http.StatusUnauthorized, map[string]any{"error": "invalid_token", "error_description": "the API key is not accepted"})
			return
		}
		var metadata map[string]any
		_ = json.NewDecoder(r.Body).Decode(&metadata)
		s.next++
		id := fmt.Sprintf("client-%d", s.next)
		c := &dcrClient{secret: "secret-" + id, rat: "rat-0", metadata: metadata}
		s.clients[id] = c
		reply(http.StatusCreated, s.describe(id, c, true))
	case r.URL.Path == "/register":
		// GET at the collection: a list, which only an accepted credential gets. Only a 2xx there
		// proves the credential; a 405 could come before authentication.
		if auth != "Bearer platform-key" {
			reply(http.StatusUnauthorized, nil)
			return
		}
		reply(http.StatusOK, []any{})
	case strings.HasPrefix(r.URL.Path, "/register/"):
		s.clientAuth = append(s.clientAuth, auth)
		id := strings.TrimPrefix(r.URL.Path, "/register/")
		c, ok := s.clients[id]
		if !ok || (auth != "Bearer "+c.rat && auth != "Bearer platform-key") {
			reply(http.StatusUnauthorized, map[string]any{"error": "invalid_token"})
			return
		}
		if r.Method == http.MethodDelete {
			delete(s.clients, id)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method == http.MethodPut {
			var metadata map[string]any
			_ = json.NewDecoder(r.Body).Decode(&metadata)
			delete(metadata, "client_id")
			c.metadata = metadata
		}
		c.rat = c.rat + "+"
		reply(http.StatusOK, s.describe(id, c, false))
	case r.URL.Path == "/token":
		_ = r.ParseForm()
		id, secret, _ := r.BasicAuth()
		c, ok := s.clients[id]
		if !ok || c.secret != secret {
			reply(http.StatusUnauthorized, map[string]any{"error": "invalid_client", "error_description": "client authentication failed"})
			return
		}
		s.resources = r.PostForm["resource"]
		reply(http.StatusOK, map[string]any{"access_token": dcrJWT, "token_type": "Bearer", "expires_in": 300, "scope": r.PostForm.Get("scope")})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (s *dcrServer) describe(id string, c *dcrClient, withSecret bool) map[string]any {
	out := map[string]any{
		"client_id": id, "registration_client_uri": s.URL + "/register/" + id, "registration_access_token": c.rat,
		"subject_type": "public", "require_pushed_authorization_requests": false,
	}
	for k, v := range c.metadata {
		out[k] = v
	}
	if withSecret {
		out["client_secret"] = c.secret
	}
	return out
}

// takeClientAuth returns the credentials the client configuration calls used since the last take.
func (s *dcrServer) takeClientAuth() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	used := s.clientAuth
	s.clientAuth = nil
	return used
}

// forget drops a client, as an administrator deleting it at the identity server would.
func (s *dcrServer) forget(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.clients, id)
}

func (s *dcrServer) has(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.clients[id]
	return ok
}

// keyManagerWorld is the key manager and OAuth2 key API over the real database, with endpoints on
// loopback allowed as a development install allows them. developer holds the read permissions and
// getting tokens only (not the Developer role, which also manages keys); member holds the Developer
// role; stranger is an admin of another organization.
type keyManagerWorld struct {
	handle, otherHandle                string
	admin, developer, member, stranger http.Handler
}

func newKeyManagerWorld(t *testing.T) keyManagerWorld {
	t.Helper()
	cfg := config.GetConfig()
	prevPrivate, prevHTTP := cfg.KeyManagerAllowPrivateEndpoints, cfg.KeyManagerAllowHTTPEndpoints
	cfg.KeyManagerAllowPrivateEndpoints, cfg.KeyManagerAllowHTTPEndpoints = true, true
	t.Cleanup(func() {
		cfg.KeyManagerAllowPrivateEndpoints, cfg.KeyManagerAllowHTTPEndpoints = prevPrivate, prevHTTP
	})
	org, handle := kmFreshOrg()
	other, otherHandle := kmFreshOrg()
	build := func(auth jwtassertion.Middleware) http.Handler { return kmApp(t, auth) }
	return keyManagerWorld{
		handle: handle, otherHandle: otherHandle,
		admin:     build(kmSignedIn(org, handle, kmAdminScopes())),
		developer: build(kmSignedIn(org, handle, []rbac.Permission{rbac.OrgView, rbac.KeyManagerRead, rbac.OAuth2KeyRead, rbac.OAuth2KeyTokenManage})),
		member:    build(kmSignedIn(org, handle, rbac.PredefinedRolePermissions[rbac.RoleDeveloper])),
		stranger:  build(kmSignedIn(other, otherHandle, kmAdminScopes())),
	}
}

// keyManagerDoc is a key manager request body: its name and fields.
func keyManagerDoc(name string, fields map[string]any) map[string]any {
	body := map[string]any{"name": name}
	for k, v := range fields {
		body[k] = v
	}
	return body
}

// oauth2KeyDoc is an OAuth2 key request body.
func oauth2KeyDoc(name, keyManager string, properties map[string]any) map[string]any {
	return map[string]any{"name": name, "keyManager": keyManager, "properties": properties}
}

// The key manager and OAuth2 key routes end to end: a key manager registered from its discovery
// document, keys registered on it over DCR and read back live, tokens issued with the secret
// shown once, the guards on who may do what, and a client deleted at the identity server.
func TestCoreKeyManagersAndOAuth2KeysAPI(t *testing.T) {
	w := newKeyManagerWorld(t)
	km := newDCRServer(t)
	kms, keys := kmOrgPath(w.handle, "/key-managers"), kmOrgPath(w.handle, "/oauth2-keys")

	t.Run("discovery fills the endpoints, and says why when it cannot", func(t *testing.T) {
		found := kmDecodeAs[spec.KeyManagerDiscoveryResponse](t, kmMustCall(t, w.admin, http.StatusOK, http.MethodPost, kms+"/discover", map[string]any{"url": km.URL}))
		assert.Equal(t, km.URL+"/token", *found.TokenEndpoint)
		assert.Equal(t, km.URL+"/register", *found.RegistrationEndpoint)
		assert.Equal(t, km.URL+"/authorize", *found.AuthorizationEndpoint)

		body := kmMustCall(t, w.admin, http.StatusBadRequest, http.MethodPost, kms+"/discover", map[string]any{"url": km.URL + "/nowhere"})
		assert.Contains(t, kmErrorOf(t, body).Message, "discovery endpoint returned status 404")
		assert.Empty(t, kmErrorOf(t, body).Reason)
		kmMustCall(t, w.developer, http.StatusForbidden, http.MethodPost, kms+"/discover", map[string]any{"url": km.URL})
	})

	custom := map[string]any{
		"displayName": "Corporate key manager", "type": "custom", "tokenEndpoint": km.URL + "/token",
		"authorizationEndpoint": km.URL + "/authorize", "description": "The corporate identity server.",
		"provisioning": map[string]any{
			"registrationEndpoint": km.URL + "/register",
			"auth":                 map[string]any{"method": "api_key", "scheme": "Bearer", "apiKey": "platform-key"},
		},
	}
	t.Run("register key managers", func(t *testing.T) {
		created := kmMustCall(t, w.admin, http.StatusCreated, http.MethodPost, kms, keyManagerDoc("corp", custom))
		assert.NotContains(t, string(created), "platform-key", "the credential is never returned")
		doc := kmDecodeAs[spec.KeyManager](t, created)
		assert.True(t, doc.CredentialStored)
		assert.Equal(t, "custom", doc.Type)
		assert.Equal(t, km.URL+"/authorize", doc.GetAuthorizationEndpoint())
		assert.Equal(t, "The corporate identity server.", doc.GetDescription())
		assert.NotEmpty(t, doc.KeyProperties, "the key form is built from these")

		kmMustCall(t, w.admin, http.StatusCreated, http.MethodPost, kms, keyManagerDoc("partner", map[string]any{
			"displayName": "Partner", "type": "provision", "tokenEndpoint": km.URL + "/token",
		}))
		settings := kmDecodeAs[spec.Settings](t, kmMustCall(t, w.developer, http.StatusOK, http.MethodGet, kmOrgPath(w.handle, "/settings"), nil))
		assert.Len(t, settings.KeyManagerConfiguration, 4)

		page := kmDecodeAs[spec.KeyManagerListResponse](t, kmMustCall(t, w.developer, http.StatusOK, http.MethodGet, kms+"?limit=1&offset=1", nil))
		require.Len(t, page.List, 1)
		assert.Equal(t, int32(2), *page.Pagination.Total)
		kmMustCall(t, w.developer, http.StatusBadRequest, http.MethodGet, kms+"?limit=0", nil)
		body := kmMustCall(t, w.admin, http.StatusConflict, http.MethodPost, kms, keyManagerDoc("corp", custom))
		assert.Equal(t, "A key manager with that name already exists in this organization.", kmErrorOf(t, body).Message)
		kmMustCall(t, w.developer, http.StatusForbidden, http.MethodPost, kms, keyManagerDoc("dev", custom))
		kmMustCall(t, w.stranger, http.StatusNotFound, http.MethodGet, kms+"/corp", nil)
	})

	t.Run("a replace keeps the credential and refuses a new type", func(t *testing.T) {
		provisioning := map[string]any{"registrationEndpoint": km.URL + "/register", "auth": map[string]any{"method": "api_key", "scheme": "Bearer"}}
		renamed := keyManagerDoc("corp", map[string]any{
			"displayName": "Corporate", "type": "custom", "tokenEndpoint": km.URL + "/token",
			"provisioning": provisioning,
		})
		doc := kmDecodeAs[spec.KeyManager](t, kmMustCall(t, w.admin, http.StatusOK, http.MethodPut, kms+"/corp", renamed))
		assert.Equal(t, "Corporate", doc.DisplayName)
		assert.True(t, doc.CredentialStored, "a secret left out is kept")
		assert.Nil(t, doc.AuthorizationEndpoint, "a replace that leaves it out clears it")

		for _, spec := range []map[string]any{
			{"displayName": "Corporate", "type": "wso2is", "tokenEndpoint": km.URL + "/token", "provisioning": provisioning},
			{"displayName": "Corporate", "type": "provision", "tokenEndpoint": km.URL + "/token"},
		} {
			body := kmMustCall(t, w.admin, http.StatusConflict, http.MethodPut, kms+"/corp", keyManagerDoc("corp", spec))
			assert.Contains(t, kmErrorOf(t, body).Message, "cannot be changed after it is created")
		}
	})

	var key spec.OAuth2Key
	t.Run("a key is registered, its secret shown once", func(t *testing.T) {
		key = kmDecodeAs[spec.OAuth2Key](t, kmMustCall(t, w.admin, http.StatusCreated, http.MethodPost, keys,
			oauth2KeyDoc("orders", "corp", map[string]any{"client_name": "Orders", "scope": []any{"read"}, "grant_types": []any{"client_credentials"}})))
		require.NotNil(t, key.ConsumerSecret)
		assert.Equal(t, "secret-"+key.ConsumerKey, *key.ConsumerSecret)
		assert.Equal(t, km.URL+"/token", *key.TokenEndpoint)
		assert.True(t, km.has(key.ConsumerKey))

		list := kmDecodeAs[spec.OAuth2KeyListResponse](t, kmMustCall(t, w.developer, http.StatusOK, http.MethodGet, keys, nil))
		require.Len(t, list.List, 1)
		assert.Nil(t, list.List[0].ConsumerSecret)
		kmMustCall(t, w.developer, http.StatusForbidden, http.MethodPost, keys, oauth2KeyDoc("dev", "corp", map[string]any{"client_name": "x"}))
	})

	t.Run("key refusals name the problem", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			properties map[string]any
			status     int
			message    string
		}{
			{
				"required when",
				map[string]any{"client_name": "x", "token_endpoint_auth_method": "private_key_jwt", "grant_types": []any{"client_credentials"}},
				http.StatusBadRequest,
				"jwks_uri is required when token_endpoint_auth_method includes private_key_jwt.",
			},
			{"wrong type", map[string]any{"client_name": "x", "scope": "read write", "grant_types": []any{"client_credentials"}}, http.StatusBadRequest, "The scope property must be a list of strings."},
			{"undeclared", map[string]any{"client_name": "x", "colour": "red", "grant_types": []any{"client_credentials"}}, http.StatusBadRequest, "This key manager does not accept the properties: colour."},
			{"no grant", map[string]any{"client_name": "x"}, http.StatusBadRequest, "Missing required properties: grant_types."},
			{"taken name", map[string]any{"client_name": "x"}, http.StatusConflict, "An OAuth2 key with that name already exists in this organization."},
		} {
			t.Run(tc.name, func(t *testing.T) {
				name := "orders"
				if tc.status != http.StatusConflict {
					name = "refused"
				}
				body := kmMustCall(t, w.admin, tc.status, http.MethodPost, keys, oauth2KeyDoc(name, "corp", tc.properties))
				assert.Equal(t, tc.message, kmErrorOf(t, body).Message)
			})
		}
		kmMustCall(t, w.admin, http.StatusNotFound, http.MethodPost, keys, oauth2KeyDoc("nowhere", "absent", map[string]any{"client_name": "x"}))
	})

	t.Run("a key is read back live, with only the declared properties", func(t *testing.T) {
		km.takeClientAuth()
		for range 2 { // the registration access token rotates on each read
			got := kmDecodeAs[spec.OAuth2Key](t, kmMustCall(t, w.developer, http.StatusOK, http.MethodGet, keys+"/orders", nil))
			assert.Equal(t, "Orders", got.Properties["client_name"])
			assert.Equal(t, []any{"read"}, got.Properties["scope"])
			assert.Equal(t, []any{"client_credentials"}, got.Properties["grant_types"])
			assert.NotContains(t, got.Properties, "subject_type", "the identity server's own members stay out")
		}
		// Each read used the token the one before it was issued: the rotation was stored, and nothing
		// fell back to the platform's credential.
		used := km.takeClientAuth()
		require.Len(t, used, 2)
		for _, auth := range used {
			assert.True(t, strings.HasPrefix(auth, "Bearer rat-"), "a registration access token, not the platform's key: %q", auth)
		}
		assert.Equal(t, used[0]+"+", used[1], "the second read used the token the first one returned")
		kmMustCall(t, w.stranger, http.StatusNotFound, http.MethodGet, keys+"/orders", nil)
	})

	t.Run("tokens", func(t *testing.T) {
		if key.ConsumerSecret == nil {
			// The subtests are the steps of one lifecycle, in order; this one uses the key an earlier step registers.
			t.Skip(`needs the key "a key is registered, its secret shown once" creates: run the whole test`)
		}
		secret := *key.ConsumerSecret
		token := kmDecodeAs[spec.OAuth2KeyTokenResponse](t, kmMustCall(t, w.developer, http.StatusOK, http.MethodPost, keys+"/orders/token",
			map[string]any{"consumerSecret": secret, "scopes": []string{"read"}, "resources": []string{"https://api.example.com/orders"}}))
		assert.Equal(t, dcrJWT, token.AccessToken)
		assert.Equal(t, []string{"read"}, token.Scopes)
		assert.Equal(t, []string{"https://api.example.com/orders"}, km.resources, "RFC 8707 resource indicators reach the token endpoint")
		kmMustCall(t, w.developer, http.StatusBadRequest, http.MethodPost, keys+"/orders/token",
			map[string]any{"consumerSecret": secret, "resources": []string{"relative/path"}})

		body := kmMustCall(t, w.developer, http.StatusBadRequest, http.MethodPost, keys+"/orders/token", map[string]any{"consumerSecret": "wrong"})
		assert.Contains(t, kmErrorOf(t, body).Message, "invalid_client: client authentication failed")
		kmMustCall(t, w.developer, http.StatusBadRequest, http.MethodPost, keys+"/orders/token", map[string]any{"consumerSecret": secret, "validityPeriod": 0})
		kmMustCall(t, w.stranger, http.StatusNotFound, http.MethodPost, keys+"/orders/token", map[string]any{"consumerSecret": secret})
	})

	t.Run("a key is updated at the key manager", func(t *testing.T) {
		update := oauth2KeyDoc("orders", "corp", map[string]any{"client_name": "Orders v2", "scope": []any{"read", "write"}, "grant_types": []any{"client_credentials"}})
		kmMustCall(t, w.developer, http.StatusForbidden, http.MethodPut, keys+"/orders", update)
		got := kmDecodeAs[spec.OAuth2Key](t, kmMustCall(t, w.admin, http.StatusOK, http.MethodPut, keys+"/orders", update))
		assert.Equal(t, "Orders v2", got.DisplayName)
		assert.Equal(t, []any{"read", "write"}, got.Properties["scope"])
		read := kmDecodeAs[spec.OAuth2Key](t, kmMustCall(t, w.developer, http.StatusOK, http.MethodGet, keys+"/orders", nil))
		assert.Equal(t, "Orders v2", read.Properties["client_name"], "the identity server holds the new properties")

		body := kmMustCall(t, w.admin, http.StatusConflict, http.MethodPut, keys+"/orders",
			oauth2KeyDoc("orders", "partner", map[string]any{"client_name": "x", "consumerKey": "p-9"}))
		assert.Contains(t, kmErrorOf(t, body).Message, "stays on the key manager it was created on")
		// A valid update in every other way, so only the name in the document can refuse it.
		renamed := kmMustCall(t, w.admin, http.StatusBadRequest, http.MethodPut, keys+"/orders", oauth2KeyDoc("other", "corp",
			map[string]any{"client_name": "Orders v2", "scope": []any{"read", "write"}, "grant_types": []any{"client_credentials"}}))
		assert.Contains(t, kmErrorOf(t, renamed).Message, "name does not match")
	})

	t.Run("a provision key manager records clients by ID", func(t *testing.T) {
		kmMustCall(t, w.admin, http.StatusCreated, http.MethodPost, keys, oauth2KeyDoc("partner-sync", "partner", map[string]any{"client_name": "Sync", "consumerKey": "p-1"}))
		kmMustCall(t, w.admin, http.StatusConflict, http.MethodPost, keys, oauth2KeyDoc("partner-again", "partner", map[string]any{"client_name": "Again", "consumerKey": "p-1"}))

		filtered := kmDecodeAs[spec.OAuth2KeyListResponse](t, kmMustCall(t, w.developer, http.StatusOK, http.MethodGet, keys+"?keyManager=partner", nil))
		require.Len(t, filtered.List, 1)
		assert.Equal(t, "partner-sync", filtered.List[0].Name)
		assert.Equal(t, int32(1), *filtered.Pagination.Total)

		renamed := kmDecodeAs[spec.OAuth2Key](t, kmMustCall(t, w.admin, http.StatusOK, http.MethodPut, keys+"/partner-sync",
			oauth2KeyDoc("partner-sync", "partner", map[string]any{"client_name": "Sync (EU)", "consumerKey": "p-1"})))
		assert.Equal(t, "Sync (EU)", renamed.DisplayName)
		kmMustCall(t, w.admin, http.StatusNoContent, http.MethodDelete, keys+"/partner-sync", nil)
	})

	t.Run("a client deleted at the identity server", func(t *testing.T) {
		gone := kmDecodeAs[spec.OAuth2Key](t, kmMustCall(t, w.admin, http.StatusCreated, http.MethodPost, keys,
			oauth2KeyDoc("gone", "corp", map[string]any{"client_name": "Gone", "grant_types": []any{"client_credentials"}})))
		km.forget(gone.ConsumerKey)

		// The 401 an RFC 7592 server gives a client that is gone proves nothing (the same answer as a
		// credential that may not manage the client), so the key is unconfirmed on every call and kept
		// until its record is removed on purpose.
		body := kmMustCall(t, w.admin, http.StatusConflict, http.MethodGet, keys+"/gone", nil)
		assert.Contains(t, kmErrorOf(t, body).Message, "could not confirm whether the client still exists")
		kmMustCall(t, w.admin, http.StatusBadRequest, http.MethodPost, keys+"/gone/token", map[string]any{"consumerSecret": *gone.ConsumerSecret})
		body = kmMustCall(t, w.admin, http.StatusConflict, http.MethodDelete, keys+"/gone", nil)
		assert.Contains(t, kmErrorOf(t, body).Message, "could not confirm whether the client still exists")
		kmMustCall(t, w.admin, http.StatusOK, http.MethodGet, keys, nil)
		// Keeping the client leaves a credential nothing here can revoke: a key manager administrator's call.
		body = kmMustCall(t, w.member, http.StatusForbidden, http.MethodDelete, keys+"/gone?keepClient=true", nil)
		assert.Equal(t, "Only a key manager administrator can delete an OAuth2 key and keep its client at the key manager.",
			kmErrorOf(t, body).Message)
		body = kmMustCall(t, w.member, http.StatusConflict, http.MethodGet, keys+"/gone", nil)
		assert.Contains(t, kmErrorOf(t, body).Message, "could not confirm whether the client still exists", "the key is kept")
		kmMustCall(t, w.admin, http.StatusNoContent, http.MethodDelete, keys+"/gone?keepClient=true", nil)
	})

	t.Run("deleting", func(t *testing.T) {
		body := kmMustCall(t, w.admin, http.StatusConflict, http.MethodDelete, kms+"/corp", nil)
		assert.Equal(t, "OAuth2 keys still use this key manager. Delete them first.", kmErrorOf(t, body).Message)
		kmMustCall(t, w.developer, http.StatusForbidden, http.MethodDelete, keys+"/orders", nil)

		kmMustCall(t, w.admin, http.StatusNoContent, http.MethodDelete, keys+"/orders", nil)
		assert.False(t, km.has(key.ConsumerKey), "the client is deleted at the identity server first")
		kmMustCall(t, w.admin, http.StatusNotFound, http.MethodDelete, keys+"/orders", nil)

		kmMustCall(t, w.admin, http.StatusNoContent, http.MethodDelete, kms+"/corp", nil)
		kmMustCall(t, w.admin, http.StatusNoContent, http.MethodDelete, kms+"/partner", nil)
		kmMustCall(t, w.admin, http.StatusNotFound, http.MethodGet, kms+"/corp", nil)
	})
}
