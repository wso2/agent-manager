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

package keymanager_test

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/clients/keymanager"
	_ "github.com/wso2/agent-manager/agent-manager-service/clients/keymanager/drivers"
)

// fakeIdP is a token endpoint plus an RFC 7591/7592 registration endpoint.
type fakeIdP struct {
	srv           *httptest.Server
	tokenRequests atomic.Int32
	mu            sync.Mutex
	tokenAuth     []string     // Authorization header of every token request
	tokenForms    []url.Values // form of every token request
	lastAuth      string       // Authorization header of the last registration call
}

func newFakeIdP(t *testing.T) *fakeIdP {
	t.Helper()
	f := &fakeIdP{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth2/token", func(w http.ResponseWriter, r *http.Request) {
		f.tokenRequests.Add(1)
		// Not require: a handler runs off the test goroutine, where FailNow cannot stop the test.
		if !assert.NoError(t, r.ParseForm()) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request"})
			return
		}
		f.mu.Lock()
		f.tokenAuth = append(f.tokenAuth, r.Header.Get("Authorization"))
		f.tokenForms = append(f.tokenForms, r.PostForm)
		f.mu.Unlock()
		id, secret, ok := r.BasicAuth()
		if !ok {
			id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
		}
		if secret != "s3cret-value" {
			// Some servers echo a submitted parameter back in an error.
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid_client", "client_secret": secret})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"access_token": "tok-" + id, "token_type": "Bearer", "expires_in": 3600,
			"scope": r.PostForm.Get("scope"),
		})
	})
	mux.HandleFunc("POST /dcr/register", func(w http.ResponseWriter, r *http.Request) {
		f.setAuth(r)
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); !assert.NoError(t, err) || body == nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_client_metadata"})
			return
		}
		body["client_id"] = "client-1"
		body["client_secret"] = "issued-secret"
		body["registration_client_uri"] = f.srv.URL + "/dcr/register/client-1"
		body["registration_access_token"] = "rat-1"
		writeJSON(w, http.StatusCreated, body)
	})
	mux.HandleFunc("GET /dcr/register/{id}", func(w http.ResponseWriter, r *http.Request) {
		f.setAuth(r)
		if r.PathValue("id") != "client-1" {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "invalid_client_id"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"client_id": "client-1", "client_name": "app",
			"grant_types": []string{"client_credentials"}, "scope": "a b",
			"registration_access_token": "rat-1",
		})
	})
	mux.HandleFunc("DELETE /dcr/register/{id}", func(w http.ResponseWriter, r *http.Request) {
		f.setAuth(r)
		if r.PathValue("id") != "client-1" {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "invalid_client_id"})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeIdP) setAuth(r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastAuth = r.Header.Get("Authorization")
}

func (f *fakeIdP) auth() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastAuth
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeIdP) config() keymanager.Config {
	return keymanager.Config{
		TokenEndpoint:        f.srv.URL + "/oauth2/token",
		RegistrationEndpoint: f.srv.URL + "/dcr/register",
	}
}

func newDriver(t *testing.T, typ string, cfg keymanager.Config) keymanager.KeyManager {
	t.Helper()
	request, err := keymanager.NewRequester(keymanager.AuthConfig{
		Method:   keymanager.AuthClientCredentials,
		ClientID: "prov", ClientSecret: "s3cret-value",
	}, cfg.TokenEndpoint, http.DefaultClient)
	require.NoError(t, err)
	km, ok := keymanager.New(typ, cfg, request)
	require.True(t, ok)
	return km
}

func callError(t *testing.T, err error) *keymanager.CallError {
	t.Helper()
	var callErr *keymanager.CallError
	require.ErrorAs(t, err, &callErr)
	return callErr
}

func TestCustomDriver_RegistersReadsAndDeletesAClientOverHTTP(t *testing.T) {
	f := newFakeIdP(t)
	km := newDriver(t, "custom", f.config())
	ctx := context.Background()

	key, err := km.CreateKey(ctx, map[string]any{"client_name": "app"})
	require.NoError(t, err)
	assert.Equal(t, "client-1", key.ConsumerKey)
	assert.Equal(t, "issued-secret", key.ConsumerSecret)
	assert.Equal(t, keymanager.Registration{ClientURI: f.srv.URL + "/dcr/register/client-1", AccessToken: "rat-1"}, key.Registration)
	assert.Equal(t, "Bearer tok-prov", f.auth(), "registration is authenticated with the provisioning token")

	got, err := km.GetKey(ctx, "client-1", &key.Registration)
	require.NoError(t, err)
	assert.Equal(t, "Bearer rat-1", f.auth(), "a registration access token replaces the provisioning credential")
	assert.Equal(t, []string{"a", "b"}, got.Properties["scope"], "scope comes back as a list")
	assert.NotContains(t, got.Properties, "client_id")
	assert.NotContains(t, got.Properties, "registration_access_token")
	assert.Equal(t, "rat-1", got.Registration.AccessToken, "the registration is reported from the response")

	// Without a registration, the client URL is built under the registration endpoint and the
	// provisioning credential authenticates the call.
	_, err = km.GetKey(ctx, "client-1", nil)
	require.NoError(t, err)
	assert.Equal(t, "Bearer tok-prov", f.auth())

	require.NoError(t, km.DeleteKey(ctx, "client-1", &key.Registration))
	// At the client URL the server returned, a 404 means the client is gone.
	err = km.DeleteKey(ctx, "missing", &keymanager.Registration{ClientURI: f.srv.URL + "/dcr/register/missing"})
	assert.Equal(t, keymanager.ReasonClientNotFound, callError(t, err).Reason)
	// At one the platform built, it may only mean the server does not manage clients (RFC 7591
	// without RFC 7592), so the client is not reported gone.
	err = km.DeleteKey(ctx, "missing", nil)
	assert.Equal(t, keymanager.ReasonClientUnconfirmed, callError(t, err).Reason)

	assert.Equal(t, int32(1), f.tokenRequests.Load(), "the provisioning token is cached across calls")
}

func TestToDcrBody_PassesThePropertiesThroughAndJoinsScope(t *testing.T) {
	properties := map[string]any{
		"grant_types": []any{"authorization_code"}, "redirect_uris": []any{"https://app.example.com/cb"},
		"response_types": []any{"code"}, "scope": []any{"a", "b"}, "x_vendor": true,
	}
	body := keymanager.ToDcrBody(properties)
	assert.Equal(t, map[string]any{
		"grant_types": []any{"authorization_code"}, "redirect_uris": []any{"https://app.example.com/cb"},
		"response_types": []any{"code"}, "scope": "a b", "x_vendor": true,
	}, body, "the grants and callback URLs the key chose reach the key manager")
	assert.Equal(t, []any{"a", "b"}, properties["scope"], "the caller's map is not modified")

	assert.Equal(t, "openid profile", keymanager.ToDcrBody(map[string]any{"scope": []string{"openid", "profile"}})["scope"])
	assert.Equal(t, "already joined", keymanager.ToDcrBody(map[string]any{"scope": "already joined"})["scope"])
	assert.Empty(t, keymanager.ToDcrBody(nil))
}

func TestNarrowGrantTypes(t *testing.T) {
	declared := []keymanager.Property{
		{Name: "client_name"},
		{
			Name: keymanager.PropertyGrantTypes, Options: []keymanager.Option{{Value: "authorization_code"}, {Value: "client_credentials"}},
			Default: []string{"client_credentials"},
		},
	}
	assert.Equal(t, declared, keymanager.NarrowGrantTypes(declared, nil), "no restriction keeps every grant")

	narrowed := keymanager.NarrowGrantTypes(declared, []string{"authorization_code"})
	assert.Equal(t, []keymanager.Option{{Value: "authorization_code"}}, narrowed[1].Options)
	assert.Nil(t, narrowed[1].Default, "a default outside the allowed grants is dropped")
	assert.Len(t, declared[1].Options, 2, "the driver's own list is not modified")

	assert.Equal(t, declared, keymanager.NarrowGrantTypes(declared, []string{"password"}),
		"a restriction matching nothing is ignored rather than leaving no grant to choose")
}

func TestRequestToken_PresentsTheClientSecretByAuthMethod(t *testing.T) {
	f := newFakeIdP(t)
	km, ok := keymanager.New("provision", f.config(), keymanager.Anonymous(http.DefaultClient))
	require.True(t, ok)
	ctx := context.Background()

	for _, method := range []string{"", "client_secret_basic", "client_secret_post"} {
		token, err := km.RequestToken(ctx, "client-1", "s3cret-value", keymanager.TokenOptions{
			Scopes: []string{"read", "write"}, AuthMethod: method,
			Resources: []string{"https://api.example.com/mcp", "https://api.example.com/other"}, ValidityPeriod: 600,
		})
		require.NoError(t, err, method)
		assert.Equal(t, "tok-client-1", token.AccessToken, method)
		assert.Equal(t, "Bearer", token.TokenType, method)
		assert.Equal(t, 3600, token.ExpiresIn, method)
		assert.Equal(t, "read write", token.Scope, method)
	}
	f.mu.Lock()
	form, basicAuth, postAuth := f.tokenForms[0], f.tokenAuth[1], f.tokenAuth[2]
	basicForm, postForm := f.tokenForms[1], f.tokenForms[2]
	f.mu.Unlock()
	assert.Equal(t, "client_credentials", form.Get("grant_type"))
	assert.Equal(t, []string{"https://api.example.com/mcp", "https://api.example.com/other"}, form["resource"],
		"RFC 8707 resource is repeated, not joined")
	assert.Equal(t, "600", form.Get("expiry_time"))
	assert.NotEmpty(t, basicAuth, "client_secret_basic sends the secret in the header")
	assert.Empty(t, form.Get("client_secret"))
	assert.Empty(t, basicForm.Get("client_secret"), "client_secret_basic sends the secret only in the header")
	assert.Empty(t, postAuth, "client_secret_post sends no Authorization header")
	assert.Equal(t, "s3cret-value", postForm.Get("client_secret"))

	_, err := km.RequestToken(ctx, "client-1", "wrong-secret-that-must-not-leak", keymanager.TokenOptions{})
	callErr := callError(t, err)
	assert.Equal(t, keymanager.ReasonTokenRequestRejected, callErr.Reason)
	assert.Equal(t, http.StatusUnauthorized, callErr.UpstreamStatus)
	assert.NotContains(t, callErr.Detail, "wrong-secret-that-must-not-leak", "an echoed secret is redacted from the log detail")
	assert.Contains(t, callErr.Detail, "[REDACTED]")

	for method, reason := range map[string]string{
		"private_key_jwt": keymanager.ReasonClientAuthMethodUnsupported,
		"none":            keymanager.ReasonPublicClientNoCredentials,
	} {
		before := f.tokenRequests.Load()
		_, err := km.RequestToken(ctx, "client-1", "s3cret-value", keymanager.TokenOptions{AuthMethod: method})
		assert.Equal(t, reason, callError(t, err).Reason, method)
		assert.Equal(t, before, f.tokenRequests.Load(), "%s is refused before anything is dialled", method)
	}

	noEndpoint, _ := keymanager.New("provision", keymanager.Config{}, nil)
	_, err = noEndpoint.RequestToken(ctx, "c", "s", keymanager.TokenOptions{})
	assert.Equal(t, keymanager.ReasonUnsupportedOperation, callError(t, err).Reason)
}

func TestRequestToken_NeverCarriesTheProvisioningCredential(t *testing.T) {
	// The token request carries the developer's credential; with client_secret_post that is in the
	// body, and the platform's provisioning token must not be added beside it.
	f := newFakeIdP(t)
	km := newDriver(t, "custom", f.config())
	_, err := km.RequestToken(context.Background(), "client-1", "s3cret-value", keymanager.TokenOptions{AuthMethod: "client_secret_post"})
	require.NoError(t, err)
	f.mu.Lock()
	defer f.mu.Unlock()
	assert.Equal(t, []string{""}, f.tokenAuth, "one token request, the developer's, with no provisioning token minted or attached")
}

func TestRequestToken_ClassifiesTheTokenEndpointsAnswer(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		reason string
	}{
		{"server error", http.StatusInternalServerError, `{"error":"server_error"}`, keymanager.ReasonUpstreamError},
		{"forbidden is ours, not the developer's", http.StatusForbidden, ``, keymanager.ReasonUpstreamError},
		{"bad request", http.StatusBadRequest, `{"error":"invalid_scope"}`, keymanager.ReasonTokenRequestRejected},
		{"no access token", http.StatusOK, `{"token_type":"Bearer"}`, keymanager.ReasonUpstreamError},
		{"not JSON", http.StatusOK, `<html></html>`, keymanager.ReasonUpstreamError},
		{"rate limited", http.StatusTooManyRequests, `{"error":"slow_down"}`, keymanager.ReasonRateLimited},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(c.status)
				_, _ = io.WriteString(w, c.body)
			}))
			defer srv.Close()
			km, _ := keymanager.New("provision", keymanager.Config{TokenEndpoint: srv.URL}, keymanager.Anonymous(http.DefaultClient))
			_, err := km.RequestToken(context.Background(), "c", "secret", keymanager.TokenOptions{})
			assert.Equal(t, c.reason, callError(t, err).Reason)
		})
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"access_token": "t", "expires_in": "120"})
	}))
	defer srv.Close()
	km, _ := keymanager.New("provision", keymanager.Config{TokenEndpoint: srv.URL}, keymanager.Anonymous(http.DefaultClient))
	token, err := km.RequestToken(context.Background(), "c", "secret", keymanager.TokenOptions{})
	require.NoError(t, err)
	assert.Equal(t, keymanager.Token{AccessToken: "t", TokenType: "Bearer", ExpiresIn: 120}, *token,
		"token_type defaults to Bearer, and a string lifetime is read")

	srv.Close()
	_, err = km.RequestToken(context.Background(), "c", "secret", keymanager.TokenOptions{})
	assert.Equal(t, keymanager.ReasonUnreachable, callError(t, err).Reason)
}

func TestCallError_CarriesTheKeyManagersOwnExplanation(t *testing.T) {
	long := strings.Repeat("x", 600)
	cases := []struct {
		name, body, message string
	}{
		{
			"RFC 6749", `{"error":"invalid_client","error_description":"Client authentication failed."}`,
			"invalid_client: Client authentication failed.",
		},
		{
			"WSO2", `{"code":"DCR-60001","message":"Invalid client metadata","description":"grant type x is not allowed"}`,
			"DCR-60001: Invalid client metadata: grant type x is not allowed",
		},
		{"Okta", `{"errorCode":"E0000011","errorSummary":"Invalid token provided","errorId":"oae1"}`, "E0000011: Invalid token provided"},
		{
			"an echoed secret is redacted", `{"error":"invalid_client","error_description":"bad secret s3cr3t-value"}`,
			"invalid_client: bad secret [REDACTED]",
		},
		{"plain text", "Service Unavailable", "Service Unavailable"},
		{"a page is dropped, leaving the status", "<html><body>Bad Gateway</body></html>", "HTTP 400 Bad Request"},
		{"nothing to read leaves the status", "", "HTTP 400 Bad Request"},
		{
			"ThunderID's localised members", `{"code":"APP-1001","message":{"key":"k","defaultValue":"Application not found"},` +
				`"description":{"key":"d","defaultValue":"The requested application could not be found"}}`,
			"APP-1001: Application not found: The requested application could not be found",
		},
		{"bounded", `{"error":"` + long + `"}`, strings.Repeat("x", 500) + "..."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, c.body)
			}))
			defer srv.Close()
			km, _ := keymanager.New("provision", keymanager.Config{TokenEndpoint: srv.URL}, keymanager.Anonymous(http.DefaultClient))
			_, err := km.RequestToken(context.Background(), "c", "s3cr3t-value", keymanager.TokenOptions{})
			assert.Equal(t, c.message, callError(t, err).Message)
		})
	}

	t.Run("no answer is described without the transport detail", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		srv.Close()
		km, _ := keymanager.New("provision", keymanager.Config{TokenEndpoint: srv.URL}, keymanager.Anonymous(http.DefaultClient))
		_, err := km.RequestToken(context.Background(), "c", "s", keymanager.TokenOptions{})
		callErr := callError(t, err)
		assert.Equal(t, keymanager.ReasonUnreachable, callErr.Reason)
		assert.Equal(t, "The identity provider refused the connection. Check the endpoint's address and port.", callErr.Message)
		assert.NotContains(t, callErr.Message, "127.0.0.1", "addresses stay in Detail")
		assert.Contains(t, callErr.Detail, "connection refused")
	})

	// A transport failure the caller can act on is named, without the address it was made to.
	untrusted := httptest.NewTLSServer(http.NotFoundHandler())
	defer untrusted.Close()
	// The resolver's answer is given, not looked up: a proxy in the environment would answer for it.
	unresolved := &http.Client{Transport: failingTransport{&net.DNSError{Err: "no such host", Name: "idp.nonexistent.invalid", IsNotFound: true}}}
	for name, c := range map[string]struct {
		client            *http.Client
		endpoint, message string
	}{
		"an untrusted certificate": {
			http.DefaultClient, untrusted.URL,
			"The identity provider's TLS certificate is not signed by a trusted certificate authority.",
		},
		"a name that does not resolve": {
			unresolved, "https://idp.nonexistent.invalid/token",
			"The identity provider's host name does not resolve. Check the endpoint's address.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			km, _ := keymanager.New("provision", keymanager.Config{TokenEndpoint: c.endpoint}, keymanager.Anonymous(c.client))
			_, err := km.RequestToken(context.Background(), "c", "s", keymanager.TokenOptions{})
			callErr := callError(t, err)
			assert.Equal(t, keymanager.ReasonUnreachable, callErr.Reason)
			assert.Equal(t, c.message, callErr.Message)
		})
	}
}

func TestProvisionDriver_RecordsWithoutDialling(t *testing.T) {
	// A nil requester: any call that tried to leave the process would fail.
	km, ok := keymanager.New("provision", keymanager.Config{}, nil)
	require.True(t, ok)
	ctx := context.Background()
	assert.Equal(t, keymanager.KeyCreationProvide, km.KeyCreation())

	key, err := km.CreateKey(ctx, map[string]any{"client_name": "x", "consumerKey": " abc "})
	require.NoError(t, err)
	assert.Equal(t, "abc", key.ConsumerKey)
	assert.Empty(t, key.ConsumerSecret, "the platform never sees the secret")

	got, err := km.GetKey(ctx, "abc", nil)
	require.NoError(t, err)
	assert.Equal(t, "abc", got.ConsumerKey)
	assert.Equal(t, map[string]any{"consumerKey": "abc"}, got.Properties, "the consumer key is reported, so the edit page shows it")

	require.NoError(t, km.DeleteKey(ctx, "abc", nil), "deleting a recorded client touches nothing")

	_, err = km.UpdateKey(ctx, "abc", map[string]any{}, nil)
	assert.Equal(t, keymanager.ReasonUnsupportedOperation, callError(t, err).Reason, "the client is edited where it lives")

	for _, properties := range []map[string]any{{"client_name": "x"}, {"consumerKey": "  "}, {"consumerKey": 42}} {
		_, err = km.CreateKey(ctx, properties)
		assert.Equal(t, keymanager.ReasonRejected, callError(t, err).Reason, "%v", properties)
	}

	names := []string{}
	for _, p := range km.Properties() {
		names = append(names, p.Name)
		assert.True(t, p.Required, p.Name)
	}
	assert.Equal(t, []string{"client_name", "consumerKey"}, names)
}

func TestRegistry_ListsTheBuiltInDrivers(t *testing.T) {
	assert.Equal(t, []string{"asgardeo", "custom", "provision", "thunderid", "wso2is"}, keymanager.Types())

	labels := map[string]string{}
	keyCreation := map[string]string{}
	for _, o := range keymanager.TypeOptions() {
		labels[o.Type] = o.Label
		keyCreation[o.Type] = o.KeyCreation
	}
	assert.Equal(t, map[string]string{
		"asgardeo": "Asgardeo", "custom": "Custom", "provision": "Provision", "thunderid": "ThunderID", "wso2is": "WSO2 Identity Server",
	}, labels)
	assert.Equal(t, keymanager.KeyCreationProvide, keyCreation["provision"])
	assert.Equal(t, keymanager.KeyCreationRegister, keyCreation["thunderid"])
}

func TestRegistry_KeycloakIsDeliberatelyNotRegistered(t *testing.T) {
	assert.NotContains(t, keymanager.Types(), "keycloak")
	_, ok := keymanager.New("keycloak", keymanager.Config{}, nil)
	assert.False(t, ok, "keycloak is not a type this build accepts")
}

func TestRegister_RefusesADuplicateOrUnlabelledType(t *testing.T) {
	factory := func(keymanager.Config, keymanager.Requester) keymanager.KeyManager { return nil }
	assert.Panics(t, func() { keymanager.Register("custom", "Again", factory) })
	assert.Panics(t, func() { keymanager.Register("unlabelled-test-driver", "", factory) })
	assert.Panics(t, func() { keymanager.Register("factoryless-test-driver", "Factoryless", nil) })
}

// failingTransport fails every request with err, as a transport that could not connect does.
type failingTransport struct{ err error }

func (f failingTransport) RoundTrip(*http.Request) (*http.Response, error) { return nil, f.err }
