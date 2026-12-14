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

package drivers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/clients/keymanager"
)

var ctx = context.Background()

// sentRequest is one request a driver handed to its requester.
type sentRequest struct {
	Method string
	URL    string
	Header http.Header
	Body   map[string]any
	// Raw is the body as sent, for a body that is not JSON.
	Raw string
	// Anonymous is whether the request was sent without the provisioning credential.
	Anonymous bool
}

// recorder is a Requester that records each request instead of sending it, and answers from a queue
// (the last answer repeats).
type recorder struct {
	answers []*keymanager.Response
	sent    []sentRequest
}

func (r *recorder) request(req *http.Request, anonymous bool) (*keymanager.Response, error) {
	s := sentRequest{Method: req.Method, URL: req.URL.String(), Header: req.Header.Clone(), Anonymous: anonymous}
	if req.Body != nil {
		raw, _ := io.ReadAll(req.Body)
		s.Raw = string(raw)
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &s.Body)
		}
	}
	r.sent = append(r.sent, s)
	next := r.answers[0]
	if len(r.answers) > 1 {
		r.answers = r.answers[1:]
	}
	return next, nil
}

func answer(status int, data any) *keymanager.Response {
	if data == nil {
		return &keymanager.Response{Status: status}
	}
	body, _ := json.Marshal(data)
	return &keymanager.Response{Status: status, Body: body}
}

const registrationEndpoint = "https://idp.example.com/register"

func build(t *testing.T, factory keymanager.Factory, answers ...*keymanager.Response) (keymanager.KeyManager, *recorder) {
	t.Helper()
	r := &recorder{answers: answers}
	return factory(keymanager.Config{RegistrationEndpoint: registrationEndpoint, TokenEndpoint: "https://idp.example.com/token"}, r.request), r
}

func reason(t *testing.T, err error) string {
	t.Helper()
	var callErr *keymanager.CallError
	require.ErrorAs(t, err, &callErr)
	return callErr.Reason
}

func names(km keymanager.KeyManager) []string {
	var n []string
	for _, p := range km.Properties() {
		n = append(n, p.Name)
	}
	return n
}

func property(t *testing.T, km keymanager.KeyManager, name string) keymanager.Property {
	t.Helper()
	for _, p := range km.Properties() {
		if p.Name == name {
			return p
		}
	}
	t.Fatalf("%s declares no %s property", km.Type(), name)
	return keymanager.Property{}
}

func values(p keymanager.Property) []string {
	var v []string
	for _, o := range p.Options {
		v = append(v, o.Value)
	}
	return v
}

func TestMetadata_EveryDriverDeclaresItsUpstreamPropertySet(t *testing.T) {
	// The API Portal's property lists, driver for driver: nothing a portal driver offers is dropped.
	wso2Set := []string{
		"client_name", "redirect_uris", "grant_types", "ext_public_client", "ext_pkce_mandatory", "ext_pkce_support_plain",
		"token_type_extension", "ext_application_token_lifetime", "ext_user_token_lifetime", "ext_refresh_token_lifetime",
		"ext_id_token_lifetime",
	}
	allGrants := []string{"authorization_code", "refresh_token", "client_credentials", "password", "implicit"}
	rfcGrants := []string{"authorization_code", "refresh_token", "client_credentials", "implicit", "password"}
	consent := []string{"client_uri", "logo_uri", "tos_uri", "policy_uri"}
	cases := []struct {
		factory    keymanager.Factory
		properties []string
		grants     []string
		authMethod []string
	}{
		{newProvision, []string{"client_name", "consumerKey"}, nil, nil},
		{
			newThunderID,
			[]string{"client_name", "redirect_uris", "grant_types", "response_types", "token_endpoint_auth_method"},
			[]string{"authorization_code", "refresh_token", "client_credentials"},
			[]string{"client_secret_basic", "client_secret_post", "none"},
		},
		{newWSO2IS, wso2Set, allGrants, nil},
		{newAsgardeo, wso2Set, allGrants, nil},
		{
			newCustomDCR,
			append(append([]string{
				"client_name", "redirect_uris", "grant_types", "response_types", "scope",
				"token_endpoint_auth_method", "jwks_uri", "contacts",
			}, consent...), "software_id", "software_version"),
			rfcGrants,
			[]string{"client_secret_basic", "client_secret_post", "private_key_jwt", "none"},
		},
		{
			newKeycloak,
			append([]string{
				"client_name", "redirect_uris", "grant_types", "response_types", "scope",
				"token_endpoint_auth_method", "jwks_uri", "contacts",
			}, consent...),
			rfcGrants,
			[]string{"client_secret_basic", "client_secret_post", "client_secret_jwt", "private_key_jwt", "none"},
		},
	}
	for _, c := range cases {
		km := c.factory(keymanager.Config{}, nil)
		t.Run(km.Type(), func(t *testing.T) {
			assert.Equal(t, c.properties, names(km))
			for _, p := range km.Properties() {
				assert.NotEmpty(t, p.Label, p.Name)
				assert.NotEmpty(t, p.Description, p.Name)
				assert.False(t, p.Required && p.RequiredWhen != nil, "%s: required and requiredWhen are mutually exclusive", p.Name)
				if p.Type == keymanager.PropertyTypeSelect || p.Type == keymanager.PropertyTypeMultiselect {
					assert.NotEmpty(t, p.Options, p.Name)
				}
				switch d := p.Default.(type) {
				case string:
					assert.Contains(t, values(p), d, "%s: the default is one of the options", p.Name)
				case []string:
					for _, v := range d {
						assert.Contains(t, values(p), v, "%s: the default is among the options", p.Name)
					}
				}
			}
			if c.grants != nil {
				grants := property(t, km, keymanager.PropertyGrantTypes)
				assert.Equal(t, c.grants, values(grants))
				assert.True(t, grants.Required)
				assert.Equal(t, []string{keymanager.GrantTypeClientCredentials}, grants.Default, "a key starts as a client credentials client")
				redirects := property(t, km, "redirect_uris")
				assert.Equal(t, &keymanager.RequiredWhen{Property: keymanager.PropertyGrantTypes, AnyOf: []string{"authorization_code"}}, redirects.RequiredWhen)
			}
			if c.authMethod != nil {
				assert.Equal(t, c.authMethod, values(property(t, km, "token_endpoint_auth_method")))
			}
		})
	}

	for _, factory := range []keymanager.Factory{newWSO2IS, newAsgardeo} {
		tokenType := property(t, factory(keymanager.Config{}, nil), "token_type_extension")
		assert.Equal(t, []string{"JWT", "Default"}, values(tokenType), "JWT, or the server's opaque tokens")
		assert.Equal(t, "JWT", tokenType.Default)
		assert.False(t, tokenType.Required, "a key that does not choose gets the default")
	}

	jwks := property(t, newCustomDCR(keymanager.Config{}, nil), "jwks_uri")
	assert.Equal(t, &keymanager.RequiredWhen{Property: "token_endpoint_auth_method", AnyOf: []string{"private_key_jwt"}}, jwks.RequiredWhen)
}

func TestWSO2DCRDrivers(t *testing.T) {
	for _, factory := range []keymanager.Factory{newWSO2IS, newAsgardeo} {
		typ := factory(keymanager.Config{}, nil).Type()

		t.Run(typ+"/registration is for the grants the key chose", func(t *testing.T) {
			km, r := build(t, factory, answer(201, map[string]any{"client_id": "c1", "client_secret": "s1"}))
			key, err := km.CreateKey(ctx, map[string]any{
				"client_name": "app", "grant_types": []any{"authorization_code"}, "redirect_uris": []any{"https://app.example.com/cb"},
				"ext_pkce_mandatory": true,
			})
			require.NoError(t, err)
			assert.Equal(t, registrationEndpoint, r.sent[0].URL)
			assert.Equal(t, map[string]any{
				"client_name": "app", "grant_types": []any{"authorization_code"}, "redirect_uris": []any{"https://app.example.com/cb"},
				"ext_pkce_mandatory": true, "token_type_extension": "JWT",
			}, r.sent[0].Body, "sent as chosen, with JWT access tokens by default")
			assert.Equal(t, keymanager.Registration{}, key.Registration, "this API issues no registration access token")
		})

		t.Run(typ+"/the access token type is JWT unless opaque is chosen", func(t *testing.T) {
			for chosen, sent := range map[string]string{"Default": "Default", "JWT": "JWT", "": "JWT", "Opaque": "JWT"} {
				km, r := build(t, factory, answer(201, map[string]any{"client_id": "c1"}))
				properties := map[string]any{"client_name": "app"}
				if chosen != "" {
					properties["token_type_extension"] = chosen
				}
				_, err := km.CreateKey(ctx, properties)
				require.NoError(t, err)
				assert.Equal(t, sent, r.sent[0].Body["token_type_extension"], "chosen %q", chosen)
			}
		})

		t.Run(typ+"/an update that sets every boolean and the token type is a single PUT", func(t *testing.T) {
			km, r := build(t, factory, answer(200, map[string]any{"client_id": "c1"}))
			properties := map[string]any{
				"client_name": "renamed", "ext_application_token_lifetime": float64(600), "grant_types": []any{"client_credentials"},
				"ext_public_client": false, "ext_pkce_mandatory": false, "ext_pkce_support_plain": false, "token_type_extension": "JWT",
			}
			key, err := km.UpdateKey(ctx, "c1", properties, nil)
			require.NoError(t, err)
			require.Len(t, r.sent, 1)
			assert.Equal(t, http.MethodPut, r.sent[0].Method)
			assert.Equal(t, registrationEndpoint+"/c1", r.sent[0].URL)
			assert.Equal(t, map[string]any{
				"client_name": "renamed", "ext_application_token_lifetime": float64(600), "grant_types": []any{"client_credentials"},
				"ext_public_client": false, "ext_pkce_mandatory": false, "ext_pkce_support_plain": false, "token_type_extension": "JWT",
			}, r.sent[0].Body)
			assert.NotContains(t, r.sent[0].Body, "client_id", "this API takes no client_id in the body")
			assert.Equal(t, properties, key.Properties)
		})

		t.Run(typ+"/an update keeps the booleans and token type it leaves out", func(t *testing.T) {
			km, r := build(t, factory,
				answer(200, map[string]any{"client_id": "c1", "ext_pkce_mandatory": true, "ext_public_client": false, "token_type_extension": "Default"}),
				answer(200, map[string]any{"client_id": "c1"}))
			_, err := km.UpdateKey(ctx, "c1", map[string]any{"client_name": "renamed", "grant_types": []any{"client_credentials"}}, nil)
			require.NoError(t, err)
			require.Len(t, r.sent, 2)
			assert.Equal(t, http.MethodGet, r.sent[0].Method, "the client is read first")
			assert.Equal(t, http.MethodPut, r.sent[1].Method)
			assert.Equal(t, true, r.sent[1].Body["ext_pkce_mandatory"], "PKCE set in the identity server stays on")
			assert.Equal(t, false, r.sent[1].Body["ext_public_client"])
			assert.NotContains(t, r.sent[1].Body, "ext_pkce_support_plain", "a member the client does not have is not invented")
			assert.Equal(t, "Default", r.sent[1].Body["token_type_extension"], "an opaque-token client stays opaque")
		})

		t.Run(typ+"/an update of a client with no token type asks for JWT", func(t *testing.T) {
			km, r := build(t, factory,
				answer(200, map[string]any{"client_id": "c1"}),
				answer(200, map[string]any{"client_id": "c1"}))
			_, err := km.UpdateKey(ctx, "c1", map[string]any{"client_name": "renamed"}, nil)
			require.NoError(t, err)
			require.Len(t, r.sent, 2)
			assert.Equal(t, "JWT", r.sent[1].Body["token_type_extension"])
		})

		t.Run(typ+"/a registration is never used", func(t *testing.T) {
			km, r := build(t, factory, answer(200, map[string]any{"client_id": "c1"}))
			registration := &keymanager.Registration{ClientURI: "https://elsewhere.example/c1", AccessToken: "rat"}
			_, err := km.GetKey(ctx, "c1", registration)
			require.NoError(t, err)
			require.NoError(t, km.DeleteKey(ctx, "c1", registration))
			require.Len(t, r.sent, 2, "a read, then a delete")
			assert.Equal(t, http.MethodGet, r.sent[0].Method)
			assert.Equal(t, http.MethodDelete, r.sent[1].Method)
			for _, s := range r.sent {
				assert.Equal(t, registrationEndpoint+"/c1", s.URL)
				assert.False(t, s.Anonymous, "the provisioning credential authenticates every call")
				assert.Empty(t, s.Header.Get("Authorization"), "the registration token is not attached")
			}
		})

		t.Run(typ+"/a read maps the response back onto the properties", func(t *testing.T) {
			km, _ := build(t, factory, answer(200, map[string]any{
				"id": "internal-app-id", "client_id": "c1", "client_secret": "s", "client_secret_expires_at": 0,
				"client_name": "app",
			}))
			key, err := km.GetKey(ctx, "c1", nil)
			require.NoError(t, err)
			assert.Equal(t, map[string]any{"client_name": "app"}, key.Properties, "id and the response-only members are dropped")
		})

		t.Run(typ+"/a public client reads back as one with no secret", func(t *testing.T) {
			km, _ := build(t, factory, answer(200, map[string]any{"client_id": "c1", "client_name": "spa", "ext_public_client": true}))
			key, err := km.GetKey(ctx, "c1", nil)
			require.NoError(t, err)
			assert.Equal(t, "none", key.Properties["token_endpoint_auth_method"], "so token generation explains why it cannot get one")
		})

		t.Run(typ+"/a 401 on one client means the client is gone once the credential is confirmed", func(t *testing.T) {
			// The credential is accepted at the collection, so the client is gone.
			km, r := build(t, factory, answer(401, map[string]any{"error": "invalid_client"}), answer(200, nil))
			_, err := km.GetKey(ctx, "gone", nil)
			assert.Equal(t, keymanager.ReasonClientNotFound, reason(t, err))
			require.Len(t, r.sent, 2)
			assert.Equal(t, registrationEndpoint, r.sent[1].URL, "confirmed at the collection")

			// An expired or revoked provisioning credential is refused there too: the client is not
			// reported gone, so nobody is told to delete a live key.
			km, _ = build(t, factory, answer(401, nil), answer(401, nil))
			_, err = km.GetKey(ctx, "c1", nil)
			assert.Equal(t, keymanager.ReasonProvisioningCredentialRejected, reason(t, err))
			_, err = km.UpdateKey(ctx, "c1", map[string]any{"client_name": "x"}, nil)
			assert.Equal(t, keymanager.ReasonProvisioningCredentialRejected, reason(t, err), "an update reads the client first")
			full := map[string]any{
				"client_name": "x", "token_type_extension": "JWT", "ext_public_client": false,
				"ext_pkce_mandatory": false, "ext_pkce_support_plain": false,
			}
			km, _ = build(t, factory, answer(401, nil), answer(401, nil))
			_, err = km.UpdateKey(ctx, "c1", full, nil)
			assert.Equal(t, keymanager.ReasonProvisioningCredentialRejected, reason(t, err), "and the PUT itself")
			km, _ = build(t, factory, answer(401, nil), answer(200, nil))
			_, err = km.UpdateKey(ctx, "gone", full, nil)
			assert.Equal(t, keymanager.ReasonClientNotFound, reason(t, err))

			km, _ = build(t, factory, answer(401, map[string]any{"error": "invalid_client"}))
			_, err = km.CreateKey(ctx, map[string]any{"client_name": "x"})
			assert.Equal(t, keymanager.ReasonProvisioningCredentialRejected, reason(t, err), "at the collection a 401 is about the credential")
		})

		t.Run(typ+"/a 401 on delete is confirmed against the credential", func(t *testing.T) {
			// The credential is accepted at the collection, so the client is gone.
			km, r := build(t, factory, answer(401, nil), answer(200, nil))
			assert.Equal(t, keymanager.ReasonClientNotFound, reason(t, km.DeleteKey(ctx, "gone", nil)))
			require.Len(t, r.sent, 2)
			assert.Equal(t, http.MethodGet, r.sent[1].Method)
			assert.Equal(t, registrationEndpoint, r.sent[1].URL)

			// The credential is refused there too: the client may well be live, so it is not reported gone.
			km, _ = build(t, factory, answer(401, nil), answer(401, nil))
			assert.Equal(t, keymanager.ReasonProvisioningCredentialRejected, reason(t, km.DeleteKey(ctx, "c1", nil)))

			// What WSO2 Identity Server 7.1 answers a list without client_name, once it accepted the
			// credential: its DCR API's own refusal confirms the credential, so the client is gone.
			insufficient := map[string]any{"error": "invalid_client_metadata", "error_description": "Insufficient data in the request"}
			km, _ = build(t, factory, answer(401, nil), answer(400, insufficient))
			assert.Equal(t, keymanager.ReasonClientNotFound, reason(t, km.DeleteKey(ctx, "gone", nil)))
			km, _ = build(t, factory, answer(401, nil), answer(400, insufficient))
			_, err := km.GetKey(ctx, "gone", nil)
			assert.Equal(t, keymanager.ReasonClientNotFound, reason(t, err))

			// An answer that proves nothing about the credential is not taken as the client being gone:
			// any but a 2xx, since many servers route a request, and refuse it, before authenticating it.
			for status, want := range map[int]string{
				302: keymanager.ReasonUpstreamError,
				400: keymanager.ReasonClientUnconfirmed,
				404: keymanager.ReasonClientUnconfirmed,
				405: keymanager.ReasonClientUnconfirmed,
				403: keymanager.ReasonProvisioningCredentialRejected,
				429: keymanager.ReasonRateLimited,
				503: keymanager.ReasonUpstreamError,
			} {
				km, _ = build(t, factory, answer(401, nil), answer(status, nil))
				assert.Equal(t, want, reason(t, km.DeleteKey(ctx, "c1", nil)), "probe answered %d", status)
			}
			// A probe that fails while getting the platform's token never reached the collection, so
			// none of the token endpoint's answers proves anything.
			for _, status := range []int{400, 404, 405} {
				calls := 0
				tokenFails := func(*http.Request, bool) (*keymanager.Response, error) {
					calls++
					if calls == 1 {
						return answer(401, nil), nil
					}
					return nil, &keymanager.CallError{Reason: keymanager.ReasonUpstreamError, UpstreamStatus: status, CredentialFetch: true}
				}
				km = factory(keymanager.Config{RegistrationEndpoint: registrationEndpoint, TokenEndpoint: "https://idp.example.com/token"}, tokenFails)
				assert.Equal(t, keymanager.ReasonUpstreamError, reason(t, km.DeleteKey(ctx, "c1", nil)), "token endpoint answered %d", status)
			}

			// A 401 while getting the platform's token for the delete itself: the delete was never sent,
			// so that refusal is returned as it is, with no probe and no second token request.
			calls := 0
			refused := func(*http.Request, bool) (*keymanager.Response, error) {
				calls++
				return nil, &keymanager.CallError{Reason: keymanager.ReasonProvisioningCredentialRejected, UpstreamStatus: 401, CredentialFetch: true}
			}
			km = factory(keymanager.Config{RegistrationEndpoint: registrationEndpoint, TokenEndpoint: "https://idp.example.com/token"}, refused)
			assert.Equal(t, keymanager.ReasonProvisioningCredentialRejected, reason(t, km.DeleteKey(ctx, "c1", nil)))
			assert.Equal(t, 1, calls, "no probe")
		})
	}
}

func TestCustomDriver_A401ForOneClientIsSettledAtTheCollection(t *testing.T) {
	gone := answer(401, map[string]any{"error": "invalid_token"})

	t.Run("the platform's credential is accepted there, so the client is gone", func(t *testing.T) {
		km, r := build(t, newCustomDCR, gone, answer(200, nil))
		assert.Equal(t, keymanager.ReasonClientNotFound, reason(t, km.DeleteKey(ctx, "c1", nil)))
		require.Len(t, r.sent, 2)
		assert.Equal(t, http.MethodGet, r.sent[1].Method)
		assert.Equal(t, registrationEndpoint, r.sent[1].URL)

		km, _ = build(t, newCustomDCR, gone, answer(200, nil))
		_, err := km.GetKey(ctx, "c1", nil)
		assert.Equal(t, keymanager.ReasonClientNotFound, reason(t, err))
	})

	t.Run("a 405 proves nothing: Keycloak answers it before authenticating", func(t *testing.T) {
		km, _ := build(t, newCustomDCR, gone, answer(405, nil))
		assert.NotEqual(t, keymanager.ReasonClientNotFound, reason(t, km.DeleteKey(ctx, "c1", nil)),
			"the key is not removed while its client may be live")
	})

	t.Run("a DCR refusal with 400 proves nothing either: only the WSO2 drivers know their server authenticates first", func(t *testing.T) {
		km, _ := build(t, newCustomDCR, gone, answer(400, map[string]any{"error": "invalid_client_metadata"}))
		assert.Equal(t, keymanager.ReasonClientUnconfirmed, reason(t, km.DeleteKey(ctx, "c1", nil)))
	})

	t.Run("refused there too, it is the credential", func(t *testing.T) {
		km, _ := build(t, newCustomDCR, gone, answer(401, nil))
		assert.Equal(t, keymanager.ReasonProvisioningCredentialRejected, reason(t, km.DeleteKey(ctx, "c1", nil)))
	})

	t.Run("a 401 while getting the platform's token is not a client that is gone", func(t *testing.T) {
		calls := 0
		refused := func(*http.Request, bool) (*keymanager.Response, error) {
			calls++
			return nil, &keymanager.CallError{Reason: keymanager.ReasonProvisioningCredentialRejected, UpstreamStatus: 401, CredentialFetch: true}
		}
		km := newCustomDCR(keymanager.Config{RegistrationEndpoint: registrationEndpoint, TokenEndpoint: "https://idp.example.com/token"}, refused)
		assert.Equal(t, keymanager.ReasonProvisioningCredentialRejected, reason(t, km.DeleteKey(ctx, "c1", nil)),
			"a delete must not be taken as done while the client may be live")
		_, err := km.GetKey(ctx, "c1", nil)
		assert.Equal(t, keymanager.ReasonProvisioningCredentialRejected, reason(t, err))
		_, err = km.UpdateKey(ctx, "c1", map[string]any{"client_name": "x"}, nil)
		assert.Equal(t, keymanager.ReasonProvisioningCredentialRejected, reason(t, err))
		assert.Equal(t, 3, calls, "no probe after any of them")
	})

	t.Run("a 401 to a registration access token is left for the caller to retry", func(t *testing.T) {
		km, r := build(t, newCustomDCR, gone)
		err := km.DeleteKey(ctx, "c1", &keymanager.Registration{ClientURI: registrationEndpoint + "/c1", AccessToken: "rat"})
		assert.Equal(t, keymanager.ReasonProvisioningCredentialRejected, reason(t, err))
		assert.Len(t, r.sent, 1, "nothing probed")
	})
}

func TestCustomDriver_UpdateCarriesTheClientsOwnID(t *testing.T) {
	km, r := build(t, newCustomDCR, answer(200, map[string]any{"client_id": "c1", "registration_access_token": "rat-2"}))
	key, err := km.UpdateKey(ctx, "c1", map[string]any{"client_name": "renamed", "client_id": "someone-else"},
		&keymanager.Registration{ClientURI: "https://config.example.com/clients/c1", AccessToken: "rat-1"})
	require.NoError(t, err)
	assert.Equal(t, "https://config.example.com/clients/c1", r.sent[0].URL, "registration_client_uri may sit on another host")
	assert.Equal(t, "Bearer rat-1", r.sent[0].Header.Get("Authorization"))
	assert.Equal(t, map[string]any{"client_name": "renamed", "client_id": "c1"}, r.sent[0].Body,
		"client_id is the key's own, so the bag cannot move the update onto another client")
	assert.Equal(t, "rat-2", key.Registration.AccessToken)
}

func TestKeycloak_IsWrittenButNotRegistered(t *testing.T) {
	assert.NotContains(t, keymanager.Types(), keycloakType)
	_, ok := keymanager.New(keycloakType, keymanager.Config{}, nil)
	assert.False(t, ok)
	km := newKeycloak(keymanager.Config{}, nil)
	assert.Equal(t, keycloakType, km.Type())
	assert.Equal(t, keymanager.KeyCreationRegister, km.KeyCreation())
	assert.Equal(t, "Keycloak", keycloakLabel)
}

func TestKeycloak_FollowsTheRegistrationAccessTokenAsItRotates(t *testing.T) {
	clientURI := "https://kc.example.com/realms/r/clients-registrations/openid-connect/0b6f-uuid"
	km, r := build(t, newKeycloak,
		answer(201, map[string]any{"client_id": "0b6f-uuid", "client_secret": "s", "registration_client_uri": clientURI, "registration_access_token": "rat-1"}),
		// A read returns the same token.
		answer(200, map[string]any{"client_id": "0b6f-uuid", "client_name": "app", "scope": "openid email", "registration_client_uri": clientURI, "registration_access_token": "rat-1"}),
		// An update returns a new one, and the old one is refused from then on.
		answer(200, map[string]any{"client_id": "0b6f-uuid", "registration_client_uri": clientURI, "registration_access_token": "rat-2"}),
		answer(204, nil))

	key, err := km.CreateKey(ctx, map[string]any{"client_name": "app"})
	require.NoError(t, err)
	assert.Equal(t, keymanager.Registration{ClientURI: clientURI, AccessToken: "rat-1"}, key.Registration)

	read, err := km.GetKey(ctx, key.ConsumerKey, &key.Registration)
	require.NoError(t, err)
	assert.Equal(t, "Bearer rat-1", r.sent[1].Header.Get("Authorization"))
	assert.Equal(t, clientURI, r.sent[1].URL, "the server-supplied configuration URI is used, never derived")
	assert.Equal(t, map[string]any{"client_name": "app", "scope": []string{"openid", "email"}}, read.Properties)
	assert.Equal(t, "rat-1", read.Registration.AccessToken)

	updated, err := km.UpdateKey(ctx, key.ConsumerKey, map[string]any{"client_name": "renamed"}, &read.Registration)
	require.NoError(t, err)
	assert.Equal(t, "Bearer rat-1", r.sent[2].Header.Get("Authorization"))
	assert.Equal(t, "0b6f-uuid", r.sent[2].Body["client_id"])
	assert.Equal(t, keymanager.Registration{ClientURI: clientURI, AccessToken: "rat-2"}, updated.Registration,
		"the rotated token is reported for the caller to store")

	require.NoError(t, km.DeleteKey(ctx, key.ConsumerKey, &updated.Registration))
	assert.Equal(t, "Bearer rat-2", r.sent[3].Header.Get("Authorization"), "the next call uses the rotated token")
}

func TestKeycloak_AnUnknownClientIsACleanNotFound(t *testing.T) {
	km, r := build(t, newKeycloak, answer(404, map[string]any{"error": "invalid_client"}))
	_, err := km.GetKey(ctx, "gone", nil)
	assert.Equal(t, keymanager.ReasonClientNotFound, reason(t, err))
	assert.Equal(t, registrationEndpoint+"/gone", r.sent[0].URL, "the constructed URL is the fallback when none was stored")
}

func TestDrivers_AFailedCreateOrUpdateIsReported(t *testing.T) {
	refused := answer(400, map[string]any{"error": "invalid_client_metadata", "error_description": "redirect_uris is required"})

	t.Run("keycloak", func(t *testing.T) {
		km, _ := build(t, newKeycloak, refused)
		_, err := km.CreateKey(ctx, map[string]any{"client_name": "app"})
		assert.Equal(t, keymanager.ReasonRejected, reason(t, err))
		_, err = km.UpdateKey(ctx, "c1", map[string]any{"client_name": "app"}, nil)
		assert.Equal(t, keymanager.ReasonRejected, reason(t, err))
	})

	t.Run("custom", func(t *testing.T) {
		km, _ := build(t, newCustomDCR, refused)
		_, err := km.UpdateKey(ctx, "c1", map[string]any{"client_name": "app"}, nil)
		assert.Equal(t, keymanager.ReasonRejected, reason(t, err))
	})

	for _, factory := range []keymanager.Factory{newWSO2IS, newAsgardeo} {
		typ := factory(keymanager.Config{}, nil).Type()

		t.Run(typ+"/reading the booleans it leaves out fails", func(t *testing.T) {
			km, r := build(t, factory, answer(404, nil))
			_, err := km.UpdateKey(ctx, "gone", map[string]any{"client_name": "app"}, nil)
			assert.Equal(t, keymanager.ReasonClientNotFound, reason(t, err))
			assert.Len(t, r.sent, 1, "nothing written")
		})

		t.Run(typ+"/the update is refused", func(t *testing.T) {
			km, _ := build(t, factory, answer(200, map[string]any{"client_id": "c1"}), refused)
			_, err := km.UpdateKey(ctx, "c1", map[string]any{"client_name": "app"}, nil)
			assert.Equal(t, keymanager.ReasonRejected, reason(t, err))
		})
	}
}
