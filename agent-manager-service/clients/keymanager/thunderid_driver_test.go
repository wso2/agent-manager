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

package keymanager_test

// Unit tests for the ThunderID driver.
//
// What is asserted is the request the driver would have put on the wire (URL, method, body shape,
// and which credential authenticates it) plus how a DCR response maps back onto a Key. No network:
// the Requester is the seam every driver calls instead of an HTTP client, so a stub there exercises
// the real Call, the real status classification and the real RFC 7592 URL resolution.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/clients/keymanager"
)

// sentRequest is one request a driver handed to its requester.
type sentRequest struct {
	Method    string
	URL       string
	Header    http.Header
	Body      []byte
	Anonymous bool
}

// recorder is a Requester that records each request instead of sending it, and answers from a queue
// (the last answer repeats). An answer is a *keymanager.Response or an error.
type recorder struct {
	answers []any
	sent    []sentRequest
}

func (r *recorder) request(req *http.Request, anonymous bool) (*keymanager.Response, error) {
	var body []byte
	if req.Body != nil {
		body, _ = io.ReadAll(req.Body)
	}
	r.sent = append(r.sent, sentRequest{Method: req.Method, URL: req.URL.String(), Header: req.Header.Clone(), Body: body, Anonymous: anonymous})
	next := r.answers[0]
	if len(r.answers) > 1 {
		r.answers = r.answers[1:]
	}
	if err, ok := next.(error); ok {
		return nil, err
	}
	return next.(*keymanager.Response), nil
}

// answer is a response with a JSON body, or no body when data is nil.
func answer(status int, data any) *keymanager.Response {
	if data == nil {
		return &keymanager.Response{Status: status}
	}
	body, _ := json.Marshal(data)
	return &keymanager.Response{Status: status, Body: body}
}

func (s sentRequest) json(t *testing.T) map[string]any {
	t.Helper()
	var v map[string]any
	require.NoError(t, json.Unmarshal(s.Body, &v))
	return v
}

var thunderConfig = keymanager.Config{
	TokenEndpoint:        "https://km.example.com/oauth2/token",
	RegistrationEndpoint: "https://km.example.com/api/server/v1/applications",
}

// thunder is a ThunderID driver whose every call is recorded instead of sent.
func thunder(t *testing.T, answers ...any) (keymanager.KeyManager, *recorder) {
	t.Helper()
	r := &recorder{answers: answers}
	drv, ok := keymanager.New("thunderid", thunderConfig, r.request)
	require.True(t, ok)
	return drv, r
}

func registered() *keymanager.Response {
	return answer(http.StatusCreated, map[string]any{
		"client_id":                 "abc123",
		"client_secret":             "s3cret",
		"client_id_issued_at":       1700000000,
		"client_secret_expires_at":  0,
		"registration_client_uri":   "https://km.example.com/api/server/v1/applications/abc123",
		"registration_access_token": "rat-xyz",
		"client_name":               "My App",
		"grant_types":               []string{"client_credentials"},
	})
}

var ctx = context.Background()

func TestThunderID_Identity(t *testing.T) {
	drv, _ := thunder(t, answer(200, map[string]any{}))
	assert.Equal(t, "thunderid", drv.Type())
	assert.Equal(t, keymanager.KeyCreationRegister, drv.KeyCreation(), "this driver mints credentials")
}

func TestThunderID_OffersThePortalsPropertyList(t *testing.T) {
	drv, _ := thunder(t, answer(200, map[string]any{}))
	var names, required []string
	byName := map[string]keymanager.Property{}
	for _, p := range drv.Properties() {
		names = append(names, p.Name)
		if p.Required {
			required = append(required, p.Name)
		}
		byName[p.Name] = p
	}
	assert.Equal(t, []string{"client_name", "redirect_uris", "grant_types", "response_types", "token_endpoint_auth_method"}, names,
		"the members ThunderID's registration reads, as the API Portal's driver declares them")
	// The wider RFC 7591 set lives on the custom driver.
	for _, absent := range []string{"contacts", "scope", "jwks_uri"} {
		assert.NotContains(t, names, absent)
	}
	assert.Equal(t, []string{"client_name", "grant_types"}, required)

	values := func(p keymanager.Property) []string {
		var v []string
		for _, o := range p.Options {
			v = append(v, o.Value)
		}
		return v
	}
	assert.Equal(t, []string{"authorization_code", "refresh_token", "client_credentials"}, values(byName["grant_types"]))
	assert.Equal(t, []string{"client_secret_basic", "client_secret_post", "none"}, values(byName["token_endpoint_auth_method"]),
		"a public client can be registered; token generation explains why it cannot get a token here")
}

func TestThunderID_CreateKeyPostsThePropertiesToTheRegistrationEndpoint(t *testing.T) {
	drv, r := thunder(t, registered())
	key, err := drv.CreateKey(ctx, map[string]any{
		"client_name": "My App", "grant_types": []string{"authorization_code"}, "redirect_uris": []string{"https://app.example.com/cb"},
	})
	require.NoError(t, err)

	require.Len(t, r.sent, 1)
	assert.Equal(t, thunderConfig.RegistrationEndpoint, r.sent[0].URL)
	assert.Equal(t, http.MethodPost, r.sent[0].Method)
	assert.Equal(t, "application/json", r.sent[0].Header.Get("Content-Type"))
	assert.False(t, r.sent[0].Anonymous, "the provisioning credential authenticates registration")
	assert.Equal(t, map[string]any{
		"client_name": "My App", "grant_types": []any{"authorization_code"}, "redirect_uris": []any{"https://app.example.com/cb"},
	}, r.sent[0].json(t), "the client is registered for the grants the caller chose")

	assert.Equal(t, "abc123", key.ConsumerKey)
	assert.Equal(t, "s3cret", key.ConsumerSecret)
	assert.Equal(t, keymanager.Registration{
		ClientURI: "https://km.example.com/api/server/v1/applications/abc123", AccessToken: "rat-xyz",
	}, key.Registration)
}

func TestThunderID_CreateKeyAccepts200AsWellAs201(t *testing.T) {
	// Both are seen in the wild for a successful registration.
	drv, _ := thunder(t, answer(200, map[string]any{"client_id": "ok"}))
	key, err := drv.CreateKey(ctx, map[string]any{"client_name": "x"})
	require.NoError(t, err)
	assert.Equal(t, "ok", key.ConsumerKey)
}

func TestThunderID_CreateKeyCarriesNoRegistrationAccessToken(t *testing.T) {
	drv, r := thunder(t, registered())
	_, err := drv.CreateKey(ctx, map[string]any{"client_name": "x"})
	require.NoError(t, err)
	assert.Empty(t, r.sent[0].Header.Get("Authorization"), "the platform credential is attached by the requester, not here")
}

func TestThunderID_AnArrayScopeIsSentSpaceDelimited(t *testing.T) {
	drv, r := thunder(t, registered())
	_, err := drv.CreateKey(ctx, map[string]any{"client_name": "x", "scope": []string{"openid", "profile"}})
	require.NoError(t, err)
	assert.Equal(t, "openid profile", r.sent[0].json(t)["scope"])
}

func TestThunderID_ARegistrationResponseWithNoBodyStillYieldsAKey(t *testing.T) {
	// Nothing to persist, but the caller must not have to guard for nil.
	drv, _ := thunder(t, answer(201, nil))
	key, err := drv.CreateKey(ctx, map[string]any{"client_name": "x"})
	require.NoError(t, err)
	assert.Empty(t, key.ConsumerKey)
	assert.Empty(t, key.ConsumerSecret)
	assert.Equal(t, keymanager.Registration{}, key.Registration)
}

func TestThunderID_TheClientURL(t *testing.T) {
	cases := []struct {
		name         string
		consumerKey  string
		registration *keymanager.Registration
		want         string
	}{
		{
			"the registration response's own client URI wins, per RFC 7592 §3", "abc123",
			&keymanager.Registration{ClientURI: "https://km.example.com/elsewhere/abc123"}, "https://km.example.com/elsewhere/abc123",
		},
		{
			"without one, the URL is built under the registration endpoint", "abc123", nil,
			thunderConfig.RegistrationEndpoint + "/abc123",
		},
		// A client id is the key manager's to choose; one with a slash in it must not address a
		// different path.
		{
			"a client id is percent-encoded into the fallback URL", "a/b c", nil,
			thunderConfig.RegistrationEndpoint + "/a%2Fb%20c",
		},
		{
			"an empty client URI falls back rather than dialling the empty string", "abc123",
			&keymanager.Registration{AccessToken: "t"}, thunderConfig.RegistrationEndpoint + "/abc123",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			drv, r := thunder(t, answer(200, map[string]any{}))
			_, err := drv.GetKey(ctx, c.consumerKey, c.registration)
			require.NoError(t, err)
			assert.Equal(t, c.want, r.sent[0].URL)
		})
	}
}

func TestThunderID_GetKeyAuthenticatesWithTheRegistrationAccessToken(t *testing.T) {
	drv, r := thunder(t, answer(200, map[string]any{"client_id": "abc123"}))
	_, err := drv.GetKey(ctx, "abc123", &keymanager.Registration{AccessToken: "rat-xyz"})
	require.NoError(t, err)
	assert.Equal(t, http.MethodGet, r.sent[0].Method)
	assert.Equal(t, "Bearer rat-xyz", r.sent[0].Header.Get("Authorization"))
	assert.Empty(t, r.sent[0].Body, "a GET carries no body")
}

func TestThunderID_GetKeyStripsTheResponseOnlyMembers(t *testing.T) {
	drv, _ := thunder(t, answer(200, map[string]any{
		"client_id": "abc123", "client_secret": "s3cret", "client_id_issued_at": 1, "client_secret_expires_at": 0,
		"registration_client_uri": "https://km.example.com/x", "registration_access_token": "rat",
		"client_name": "My App", "grant_types": []string{"client_credentials"},
	}))
	key, err := drv.GetKey(ctx, "abc123", nil)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"client_name": "My App", "grant_types": []any{"client_credentials"}}, key.Properties)
	assert.Equal(t, "abc123", key.ConsumerKey, "the id is still reported, just not as a property")
	assert.Equal(t, keymanager.Registration{ClientURI: "https://km.example.com/x", AccessToken: "rat"}, key.Registration,
		"the registration is reported from the response, for the caller to store")
}

func TestThunderID_ScopeComesBackAsAList(t *testing.T) {
	drv, _ := thunder(t, answer(200, map[string]any{"client_id": "x", "scope": "openid  profile email"}))
	key, err := drv.GetKey(ctx, "x", nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"openid", "profile", "email"}, key.Properties["scope"], "repeated whitespace yields no empty entries")

	drv, _ = thunder(t, answer(200, map[string]any{"client_id": "x"}))
	key, err = drv.GetKey(ctx, "x", nil)
	require.NoError(t, err)
	assert.NotContains(t, key.Properties, "scope", "an absent scope stays absent rather than becoming an empty list")
}

func TestThunderID_UpdateKeyPutsTheNewPropertiesToTheClientURL(t *testing.T) {
	drv, r := thunder(t,
		answer(200, map[string]any{"client_id": "abc123", "client_name": "Old", "software_statement": "jwt"}),
		answer(200, map[string]any{"client_id": "abc123", "client_name": "Echoed"}))
	properties := map[string]any{"client_name": "Renamed", "grant_types": []any{"client_credentials"}}
	key, err := drv.UpdateKey(ctx, "abc123", properties,
		&keymanager.Registration{ClientURI: "https://km.example.com/c/abc123", AccessToken: "rat"})
	require.NoError(t, err)
	assert.Equal(t, http.MethodGet, r.sent[0].Method, "the client is read first")
	assert.Equal(t, http.MethodPut, r.sent[1].Method)
	assert.Equal(t, "https://km.example.com/c/abc123", r.sent[1].URL)
	assert.Equal(t, map[string]any{
		"client_id": "abc123", "client_name": "Renamed", "grant_types": []any{"client_credentials"}, "software_statement": "jwt",
	}, r.sent[1].json(t),
		"an RFC 7592 PUT replaces the client and names it, so the client id is restated and what the form does not show is kept")
	assert.Equal(t, "Bearer rat", r.sent[1].Header.Get("Authorization"))
	// Compared with a map of their own: the PUT adds client_id, which must reach neither the caller's
	// properties nor the key's.
	want := map[string]any{"client_name": "Renamed", "grant_types": []any{"client_credentials"}}
	assert.Equal(t, want, key.Properties, "the request is authoritative for properties, not the echo")
	assert.Equal(t, want, properties, "the caller's properties are not changed")
}

func TestThunderID_DeleteKeyAcceptsTheStatusesThatConfirmADelete(t *testing.T) {
	for _, status := range []int{200, 204} {
		drv, r := thunder(t, answer(status, nil))
		require.NoError(t, drv.DeleteKey(ctx, "abc123", &keymanager.Registration{AccessToken: "rat"}), status)
		assert.Equal(t, http.MethodDelete, r.sent[0].Method)
		assert.Equal(t, thunderConfig.RegistrationEndpoint+"/abc123", r.sent[0].URL)
		assert.Empty(t, r.sent[0].Body, "DELETE (%d) carries no body", status)
	}
}

// A 202 accepts the delete for later, which may never come: the client may still be live.
func TestThunderID_DeleteKeyAcceptedButNotDoneIsPending(t *testing.T) {
	drv, _ := thunder(t, answer(http.StatusAccepted, nil))
	callErr := callError(t, drv.DeleteKey(ctx, "abc123", &keymanager.Registration{AccessToken: "rat"}))
	assert.Equal(t, keymanager.ReasonDeletePending, callErr.Reason)
	assert.Equal(t, http.StatusAccepted, callErr.UpstreamStatus)
}

func TestThunderID_AnUpstreamStatusMapsToACoarseReason(t *testing.T) {
	cases := map[int]string{
		400: keymanager.ReasonRejected, 422: keymanager.ReasonRejected,
		401: keymanager.ReasonProvisioningCredentialRejected, 403: keymanager.ReasonProvisioningCredentialRejected,
		404: keymanager.ReasonClientNotFound, 409: keymanager.ReasonConflict, 429: keymanager.ReasonRateLimited,
		500: keymanager.ReasonUpstreamError, 503: keymanager.ReasonUpstreamError, 302: keymanager.ReasonUpstreamError,
	}
	for status, reason := range cases {
		drv, _ := thunder(t, answer(status, map[string]any{"error": "invalid_request"}))
		_, err := drv.CreateKey(ctx, map[string]any{"client_name": "x"})
		callErr := callError(t, err)
		assert.Equal(t, reason, callErr.Reason, "HTTP %d", status)
		assert.Equal(t, status, callErr.UpstreamStatus)
	}
}

func TestThunderID_TheUpstreamURLAndBodyStayInDetail(t *testing.T) {
	// The reason a REST layer maps to a status must not name an internal host or echo what the key
	// manager returned.
	drv, _ := thunder(t, answer(500, map[string]any{"error_description": "internal db down on node-7"}))
	_, err := drv.CreateKey(ctx, map[string]any{"client_name": "x"})
	callErr := callError(t, err)
	assert.Equal(t, keymanager.ReasonUpstreamError, callErr.Reason)
	assert.Equal(t, keymanager.ReasonUpstreamError, err.Error())
	assert.Contains(t, callErr.Detail, "km.example.com", "the diagnosis is kept for the log")
	assert.Contains(t, callErr.Detail, "node-7")
}

func TestThunderID_TheRegistrationAccessTokenIsRedactedFromDetail(t *testing.T) {
	drv, _ := thunder(t, answer(400, map[string]any{
		"error": "bad", "error_description": "token rat-long-secret-value refused", "echo": "rat-long-secret-value",
	}))
	_, err := drv.UpdateKey(ctx, "abc123", map[string]any{}, &keymanager.Registration{AccessToken: "rat-long-secret-value"})
	callErr := callError(t, err)
	assert.NotContains(t, callErr.Detail, "rat-long-secret-value")
	assert.Contains(t, callErr.Detail, "bad: token [REDACTED] refused", "an allowlisted field is logged, redacted")
}

func TestThunderID_ATransportFailureIsUnreachable(t *testing.T) {
	// DNS failure, refused connection, TLS mismatch, or the destination refused at dial time.
	drv, _ := thunder(t, errors.New("dial tcp: lookup km.example.com: no such host"))
	_, err := drv.CreateKey(ctx, map[string]any{"client_name": "x"})
	callErr := callError(t, err)
	assert.Equal(t, keymanager.ReasonUnreachable, callErr.Reason)
	assert.Zero(t, callErr.UpstreamStatus)
}

func TestThunderID_AnErrorTheRequesterAlreadyClassifiedIsReturnedUnchanged(t *testing.T) {
	// Relabelling it as a connectivity problem would hide a rejected provisioning credential behind
	// "the key manager is down".
	original := &keymanager.CallError{Reason: keymanager.ReasonProvisioningCredentialRejected, Detail: "token request 401", UpstreamStatus: 401}
	drv, _ := thunder(t, original)
	_, err := drv.CreateKey(ctx, map[string]any{"client_name": "x"})
	assert.Same(t, original, err)
}

func TestThunderID_A404AtTheApplicationIsAClientThatIsGone(t *testing.T) {
	drv, _ := thunder(t, answer(404, nil))
	_, err := drv.GetKey(ctx, "gone", &keymanager.Registration{ClientURI: "https://km.example.com/applications/app-1"})
	assert.Equal(t, keymanager.ReasonClientNotFound, callError(t, err).Reason)
}

func TestThunderID_A404AtABuiltClientURLProvesNothing(t *testing.T) {
	// ThunderID 1.0 serves no <registration endpoint>/<client id>, so its 404 there says nothing about
	// the client: a delete is not taken as done, nor a read as a client that is gone.
	drv, r := thunder(t, answer(404, nil))
	assert.Equal(t, keymanager.ReasonClientUnconfirmed, callError(t, drv.DeleteKey(ctx, "c1", nil)).Reason)
	assert.Equal(t, thunderConfig.RegistrationEndpoint+"/c1", r.sent[0].URL, "the URL the platform built")
	drv, _ = thunder(t, answer(404, nil))
	_, err := drv.GetKey(ctx, "c1", nil)
	assert.Equal(t, keymanager.ReasonClientUnconfirmed, callError(t, err).Reason)
}

func TestThunderID_ABodyThatIsNotJSONIsAnUpstreamError(t *testing.T) {
	drv, _ := thunder(t, &keymanager.Response{Status: 201, Body: []byte("<html>ok</html>")})
	_, err := drv.CreateKey(ctx, map[string]any{"client_name": "x"})
	assert.Equal(t, keymanager.ReasonUpstreamError, callError(t, err).Reason)
}

// ThunderID 1.0 answers registration with the app_id of the application it created and serves no
// RFC 7592 endpoint; the client is managed through its /applications API instead.
func thunderV1(t *testing.T, answers ...any) (keymanager.KeyManager, *recorder) {
	t.Helper()
	r := &recorder{answers: answers}
	cfg := thunderConfig
	cfg.RegistrationEndpoint = "https://km.example.com/t/acme/oauth2/dcr/register"
	drv, ok := keymanager.New("thunderid", cfg, r.request)
	require.True(t, ok)
	return drv, r
}

func TestThunderID_AnApplicationIsManagedThroughTheApplicationsAPI(t *testing.T) {
	const appURL = "https://km.example.com/t/acme/applications/app-1"
	drv, _ := thunderV1(t, answer(201, map[string]any{"client_id": "abc123", "client_secret": "s3cret", "app_id": "app-1"}))
	key, err := drv.CreateKey(ctx, map[string]any{"client_name": "My App"})
	require.NoError(t, err)
	assert.Equal(t, keymanager.Registration{ClientURI: appURL}, key.Registration, "the application's URL, and no access token")

	drv, r := thunderV1(t, answer(200, map[string]any{
		"id": "app-1", "name": "My App", "clientId": "abc123",
		"inboundAuthConfig": []any{map[string]any{"type": "oauth2", "config": map[string]any{
			"grantTypes": []any{"client_credentials"}, "tokenEndpointAuthMethod": "client_secret_post",
		}}},
	}))
	key, err = drv.GetKey(ctx, "abc123", &key.Registration)
	require.NoError(t, err)
	assert.Equal(t, appURL, r.sent[0].URL)
	assert.Equal(t, "abc123", key.ConsumerKey)
	assert.Equal(t, map[string]any{
		"client_name": "My App", "grant_types": []any{"client_credentials"}, "token_endpoint_auth_method": "client_secret_post",
	}, key.Properties, "read from the application document")

	drv, r = thunderV1(t, answer(204, nil))
	require.NoError(t, drv.DeleteKey(ctx, "abc123", &keymanager.Registration{ClientURI: appURL}))
	assert.Equal(t, http.MethodDelete, r.sent[0].Method)
	assert.Equal(t, appURL, r.sent[0].URL)
}

// The applications API sits beside the registration path, under the prefix a proxy adds, whether or
// not the registration endpoint ends in a slash; one elsewhere falls back to the server's root.
func TestThunderID_TheApplicationsAPIKeepsTheRegistrationPrefix(t *testing.T) {
	for endpoint, want := range map[string]string{
		"https://km.example.com/t/acme/oauth2/dcr/register":   "https://km.example.com/t/acme/applications/app-1",
		"https://km.example.com/t/acme/oauth2/dcr/register/":  "https://km.example.com/t/acme/applications/app-1",
		"https://km.example.com/oauth2/dcr/register":          "https://km.example.com/applications/app-1",
		"https://km.example.com/custom/register":              "https://km.example.com/applications/app-1",
		"https://km.example.com/t%2Facme/oauth2/dcr/register": "https://km.example.com/t%2Facme/applications/app-1",
	} {
		r := &recorder{answers: []any{answer(201, map[string]any{"client_id": "abc123", "client_secret": "s", "app_id": "app-1"})}}
		cfg := thunderConfig
		cfg.RegistrationEndpoint = endpoint
		drv, ok := keymanager.New("thunderid", cfg, r.request)
		require.True(t, ok)
		key, err := drv.CreateKey(ctx, map[string]any{"client_name": "My App"})
		require.NoError(t, err, endpoint)
		assert.Equal(t, want, key.Registration.ClientURI, endpoint)
	}
}

func TestThunderID_AnUpdateWithoutAnAuthMethodKeepsTheApplications(t *testing.T) {
	const appURL = "https://km.example.com/t/acme/applications/app-1"
	app := map[string]any{
		"id": "app-1", "name": "My App", "clientId": "abc123",
		"inboundAuthConfig": []any{map[string]any{"type": "oauth2", "config": map[string]any{
			"clientId": "abc123", "grantTypes": []any{"client_credentials"}, "tokenEndpointAuthMethod": "client_secret_post",
		}}},
	}
	drv, r := thunderV1(t, answer(200, app), answer(200, app))
	_, err := drv.UpdateKey(ctx, "abc123", map[string]any{"client_name": "My App", "grant_types": []any{"client_credentials"}},
		&keymanager.Registration{ClientURI: appURL})
	require.NoError(t, err)
	cfg := r.sent[1].json(t)["inboundAuthConfig"].([]any)[0].(map[string]any)["config"].(map[string]any)
	assert.Equal(t, "client_secret_post", cfg["tokenEndpointAuthMethod"], "not reset to client_secret_basic")
}

func TestThunderID_AnApplicationIsUpdatedByRewritingItsDocument(t *testing.T) {
	const appURL = "https://km.example.com/t/acme/applications/app-1"
	app := func() map[string]any {
		return map[string]any{
			"id": "app-1", "name": "My App", "clientId": "abc123", "authFlowId": "flow-1",
			"inboundAuthConfig": []any{map[string]any{"type": "oauth2", "config": map[string]any{
				"clientId": "abc123", "grantTypes": []any{"client_credentials"}, "tokenEndpointAuthMethod": "client_secret_post",
				"publicClient": false, "pkceRequired": false, "token": map[string]any{"idToken": map[string]any{"validityPeriod": 3600}},
			}}},
		}
	}
	drv, r := thunderV1(t, answer(200, app()), answer(200, app()))
	properties := map[string]any{
		"client_name": "Renamed", "grant_types": []any{"client_credentials", "authorization_code"},
		"redirect_uris": []any{"https://app.example.com/cb"}, "token_endpoint_auth_method": "client_secret_basic",
	}
	key, err := drv.UpdateKey(ctx, "abc123", properties, &keymanager.Registration{ClientURI: appURL})
	require.NoError(t, err)
	require.Len(t, r.sent, 2)
	assert.Equal(t, http.MethodGet, r.sent[0].Method)
	assert.Equal(t, http.MethodPut, r.sent[1].Method)
	assert.Equal(t, appURL, r.sent[1].URL)
	doc := r.sent[1].json(t)
	assert.Equal(t, "Renamed", doc["name"])
	assert.Equal(t, "flow-1", doc["authFlowId"], "members the properties do not map to are kept")
	cfg := doc["inboundAuthConfig"].([]any)[0].(map[string]any)["config"].(map[string]any)
	assert.Equal(t, []any{"client_credentials", "authorization_code"}, cfg["grantTypes"])
	assert.Equal(t, []any{"https://app.example.com/cb"}, cfg["redirectUris"])
	assert.Equal(t, []any{"code"}, cfg["responseTypes"], "derived from the authorization code grant, as registration does")
	assert.Equal(t, "client_secret_basic", cfg["tokenEndpointAuthMethod"])
	assert.Equal(t, false, cfg["publicClient"])
	assert.Equal(t, map[string]any{"idToken": map[string]any{"validityPeriod": float64(3600)}}, cfg["token"], "token settings are kept")
	assert.Equal(t, "abc123", key.ConsumerKey)
	assert.Equal(t, properties, key.Properties)

	// A public client: no secret at the token endpoint, and PKCE, as registration sets it. The
	// application starts with a callback URL, which the update, naming none, removes.
	withCallback := app()
	withCallback["inboundAuthConfig"].([]any)[0].(map[string]any)["config"].(map[string]any)["redirectUris"] = []any{"https://app.example.com/old"}
	drv, r = thunderV1(t, answer(200, withCallback), answer(200, app()))
	public := map[string]any{"client_name": "My App", "grant_types": []any{"authorization_code"}, "token_endpoint_auth_method": "none"}
	_, err = drv.UpdateKey(ctx, "abc123", public, &keymanager.Registration{ClientURI: appURL})
	require.NoError(t, err)
	cfg = r.sent[1].json(t)["inboundAuthConfig"].([]any)[0].(map[string]any)["config"].(map[string]any)
	assert.Equal(t, true, cfg["publicClient"])
	assert.Equal(t, true, cfg["pkceRequired"])
	assert.Equal(t, []any{}, cfg["redirectUris"], "the update replaces the callback URLs")

	// The callback URLs and response types are read back, so the edit page shows them.
	drv, _ = thunderV1(t, answer(200, map[string]any{"name": "My App", "inboundAuthConfig": []any{map[string]any{"type": "oauth2", "config": map[string]any{
		"grantTypes": []any{"authorization_code"}, "redirectUris": []any{"https://app.example.com/cb"}, "responseTypes": []any{"code"},
		"tokenEndpointAuthMethod": "client_secret_basic",
	}}}}))
	got, err := drv.GetKey(ctx, "abc123", &keymanager.Registration{ClientURI: appURL})
	require.NoError(t, err)
	assert.Equal(t, []string{"https://app.example.com/cb"}, got.Properties["redirect_uris"])
	assert.Equal(t, []string{"code"}, got.Properties["response_types"])

	// An application with no OAuth2 configuration cannot take client properties.
	drv, r = thunderV1(t, answer(200, map[string]any{"id": "app-1", "name": "My App", "inboundAuthConfig": []any{}}))
	_, err = drv.UpdateKey(ctx, "abc123", map[string]any{"client_name": "x"}, &keymanager.Registration{ClientURI: appURL})
	var callErr *keymanager.CallError
	require.ErrorAs(t, err, &callErr)
	assert.Equal(t, keymanager.ReasonUnsupportedOperation, callErr.Reason)
	assert.Len(t, r.sent, 1, "nothing is written")

	// A failed read is reported, and nothing is written.
	drv, r = thunderV1(t, answer(404, map[string]any{"message": "not found"}))
	_, err = drv.UpdateKey(ctx, "abc123", map[string]any{"client_name": "x"}, &keymanager.Registration{ClientURI: appURL})
	require.Error(t, err)
	assert.Len(t, r.sent, 1)
}
