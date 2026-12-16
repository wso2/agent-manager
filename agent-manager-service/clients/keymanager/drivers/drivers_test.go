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

const registrationEndpoint = "https://km.example.com/register"

func build(t *testing.T, factory keymanager.Factory, answers ...*keymanager.Response) (keymanager.KeyManager, *recorder) {
	t.Helper()
	r := &recorder{answers: answers}
	return factory(keymanager.Config{RegistrationEndpoint: registrationEndpoint, TokenEndpoint: "https://km.example.com/token"}, r.request), r
}

func reason(t *testing.T, err error) string {
	t.Helper()
	var callErr *keymanager.CallError
	require.ErrorAs(t, err, &callErr)
	return callErr.Reason
}

func names(drv keymanager.KeyManager) []string {
	var n []string
	for _, p := range drv.Properties() {
		n = append(n, p.Name)
	}
	return n
}

func property(t *testing.T, drv keymanager.KeyManager, name string) keymanager.Property {
	t.Helper()
	for _, p := range drv.Properties() {
		if p.Name == name {
			return p
		}
	}
	t.Fatalf("%s declares no %s property", drv.Type(), name)
	return keymanager.Property{}
}

func values(p keymanager.Property) []string {
	var v []string
	for _, o := range p.Options {
		v = append(v, o.Value)
	}
	return v
}

// No driver offers the password grant (RFC 9700 §2.4), or the implicit grant and its token response
// type (RFC 9700 §2.1.2), so a key manager cannot register a client for them.
func TestMetadata_NoDriverOffersALegacyGrant(t *testing.T) {
	for _, factory := range []keymanager.Factory{newThunderID, newWSO2IS, newAsgardeo, newCustomDCR, newProvision} {
		drv := factory(keymanager.Config{}, nil)
		for _, p := range drv.Properties() {
			for _, o := range p.Options {
				switch p.Name {
				case "grant_types":
					assert.NotContains(t, []string{"password", "implicit"}, o.Value, "%s offers the %s grant", drv.Type(), o.Value)
				case "response_types":
					assert.NotContains(t, []string{"token", "id_token"}, o.Value, "%s offers the %s response type", drv.Type(), o.Value)
				}
			}
			assert.NotEqual(t, "ext_pkce_support_plain", p.Name, "%s offers plain PKCE", drv.Type())
			if p.Type == keymanager.PropertyTypeNumber {
				assert.Positive(t, p.Max, "%s: %s has no upper limit", drv.Type(), p.Name)
			}
		}
	}
}

func TestMetadata_EveryDriverDeclaresItsUpstreamPropertySet(t *testing.T) {
	// The API Portal's property lists, driver for driver: nothing a portal driver offers is dropped, except
	// the password and implicit grants, the id_token response type and plain PKCE, which RFC 9700 rules
	// out (§2.4, §2.1.2, §2.1.1).
	wso2Set := []string{
		"client_name", "redirect_uris", "grant_types", "ext_public_client", "ext_pkce_mandatory",
		"token_type_extension", "ext_application_token_lifetime", "ext_user_token_lifetime", "ext_refresh_token_lifetime",
		"ext_id_token_lifetime",
	}
	grants := []string{"authorization_code", "refresh_token", "client_credentials"}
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
		{newWSO2IS, wso2Set, grants, nil},
		{newAsgardeo, wso2Set, grants, nil},
		{
			newCustomDCR,
			append(append([]string{
				"client_name", "redirect_uris", "grant_types", "response_types", "scope",
				"token_endpoint_auth_method", "jwks_uri", "contacts",
			}, consent...), "software_id", "software_version"),
			grants,
			[]string{"client_secret_basic", "client_secret_post", "private_key_jwt", "none"},
		},
	}
	for _, c := range cases {
		drv := c.factory(keymanager.Config{}, nil)
		t.Run(drv.Type(), func(t *testing.T) {
			assert.Equal(t, c.properties, names(drv))
			for _, p := range drv.Properties() {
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
				grants := property(t, drv, keymanager.PropertyGrantTypes)
				assert.Equal(t, c.grants, values(grants))
				assert.True(t, grants.Required)
				assert.Equal(t, []string{keymanager.GrantTypeClientCredentials}, grants.Default, "a key starts as a client credentials client")
				redirects := property(t, drv, "redirect_uris")
				assert.Equal(t, &keymanager.RequiredWhen{Property: keymanager.PropertyGrantTypes, AnyOf: []string{"authorization_code"}}, redirects.RequiredWhen)
			}
			if c.authMethod != nil {
				assert.Equal(t, c.authMethod, values(property(t, drv, "token_endpoint_auth_method")))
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
			drv, r := build(t, factory, answer(201, map[string]any{"client_id": "c1", "client_secret": "s1"}))
			key, err := drv.CreateKey(ctx, map[string]any{
				"client_name": "app", "grant_types": []any{"authorization_code"}, "redirect_uris": []any{"https://app.example.com/cb"},
				"ext_pkce_mandatory": true,
			})
			require.NoError(t, err)
			assert.Equal(t, registrationEndpoint, r.sent[0].URL)
			assert.Equal(t, map[string]any{
				"client_name": "app", "grant_types": []any{"authorization_code"}, "redirect_uris": []any{"https://app.example.com/cb"},
				"ext_pkce_mandatory": true, "token_type_extension": "JWT", "ext_pkce_support_plain": false,
			}, r.sent[0].Body, "sent as chosen, with JWT access tokens by default and plain PKCE off")
			assert.Equal(t, keymanager.Registration{}, key.Registration, "this API issues no registration access token")
		})

		t.Run(typ+"/the access token type is JWT unless opaque is chosen", func(t *testing.T) {
			for chosen, sent := range map[string]string{"Default": "Default", "JWT": "JWT", "": "JWT", "Opaque": "JWT"} {
				drv, r := build(t, factory, answer(201, map[string]any{"client_id": "c1"}))
				properties := map[string]any{"client_name": "app"}
				if chosen != "" {
					properties["token_type_extension"] = chosen
				}
				_, err := drv.CreateKey(ctx, properties)
				require.NoError(t, err)
				assert.Equal(t, sent, r.sent[0].Body["token_type_extension"], "chosen %q", chosen)
			}
		})

		t.Run(typ+"/an update that sets every boolean and the token type is a single PUT", func(t *testing.T) {
			drv, r := build(t, factory, answer(200, map[string]any{"client_id": "c1"}))
			properties := map[string]any{
				"client_name": "renamed", "ext_application_token_lifetime": float64(600), "grant_types": []any{"client_credentials"},
				"ext_public_client": false, "ext_pkce_mandatory": false, "token_type_extension": "JWT",
			}
			key, err := drv.UpdateKey(ctx, "c1", properties, nil)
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
			drv, r := build(t, factory,
				answer(200, map[string]any{"client_id": "c1", "ext_pkce_mandatory": true, "ext_public_client": false, "token_type_extension": "Default"}),
				answer(200, map[string]any{"client_id": "c1"}))
			_, err := drv.UpdateKey(ctx, "c1", map[string]any{"client_name": "renamed", "grant_types": []any{"client_credentials"}}, nil)
			require.NoError(t, err)
			require.Len(t, r.sent, 2)
			assert.Equal(t, http.MethodGet, r.sent[0].Method, "the client is read first")
			assert.Equal(t, http.MethodPut, r.sent[1].Method)
			assert.Equal(t, true, r.sent[1].Body["ext_pkce_mandatory"], "PKCE set in the identity server stays on")
			assert.Equal(t, false, r.sent[1].Body["ext_public_client"])
			assert.Equal(t, false, r.sent[1].Body["ext_pkce_support_plain"], "plain PKCE is turned off, whatever the client had")
			assert.Equal(t, "Default", r.sent[1].Body["token_type_extension"], "an opaque-token client stays opaque")
		})

		t.Run(typ+"/an update of a client with no token type asks for JWT", func(t *testing.T) {
			drv, r := build(t, factory,
				answer(200, map[string]any{"client_id": "c1"}),
				answer(200, map[string]any{"client_id": "c1"}))
			_, err := drv.UpdateKey(ctx, "c1", map[string]any{"client_name": "renamed"}, nil)
			require.NoError(t, err)
			require.Len(t, r.sent, 2)
			assert.Equal(t, "JWT", r.sent[1].Body["token_type_extension"])
		})

		t.Run(typ+"/a registration is never used", func(t *testing.T) {
			drv, r := build(t, factory, answer(200, map[string]any{"client_id": "c1"}))
			registration := &keymanager.Registration{ClientURI: "https://elsewhere.example/c1", AccessToken: "rat"}
			_, err := drv.GetKey(ctx, "c1", registration)
			require.NoError(t, err)
			require.NoError(t, drv.DeleteKey(ctx, "c1", registration))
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
			drv, _ := build(t, factory, answer(200, map[string]any{
				"id": "internal-app-id", "client_id": "c1", "client_secret": "s", "client_secret_expires_at": 0,
				"client_name": "app",
			}))
			key, err := drv.GetKey(ctx, "c1", nil)
			require.NoError(t, err)
			assert.Equal(t, map[string]any{"client_name": "app"}, key.Properties, "id and the response-only members are dropped")
		})

		t.Run(typ+"/a public client reads back as one with no secret", func(t *testing.T) {
			drv, _ := build(t, factory, answer(200, map[string]any{"client_id": "c1", "client_name": "spa", "ext_public_client": true}))
			key, err := drv.GetKey(ctx, "c1", nil)
			require.NoError(t, err)
			assert.Equal(t, "none", key.Properties["token_endpoint_auth_method"], "so token generation explains why it cannot get one")
		})

		t.Run(typ+"/a 401 on one client is unconfirmed, with no probe", func(t *testing.T) {
			// The DCR API answers a client that is gone with 401, and so it does an expired or revoked
			// credential: nothing the platform can ask settles which, so the client is never reported gone.
			drv, r := build(t, factory, answer(401, map[string]any{"error": "invalid_client"}), answer(200, nil))
			_, err := drv.GetKey(ctx, "gone", nil)
			assert.Equal(t, keymanager.ReasonClientUnconfirmed, reason(t, err))
			assert.Len(t, r.sent, 1, "the collection is not probed")

			drv, _ = build(t, factory, answer(401, nil))
			_, err = drv.UpdateKey(ctx, "c1", map[string]any{"client_name": "x"}, nil)
			assert.Equal(t, keymanager.ReasonClientUnconfirmed, reason(t, err), "an update reads the client first")
			full := map[string]any{
				"client_name": "x", "token_type_extension": "JWT", "ext_public_client": false,
				"ext_pkce_mandatory": false,
			}
			drv, _ = build(t, factory, answer(401, nil))
			_, err = drv.UpdateKey(ctx, "c1", full, nil)
			assert.Equal(t, keymanager.ReasonClientUnconfirmed, reason(t, err), "and the PUT itself")

			drv, _ = build(t, factory, answer(401, map[string]any{"error": "invalid_client"}))
			_, err = drv.CreateKey(ctx, map[string]any{"client_name": "x"})
			assert.Equal(t, keymanager.ReasonProvisioningCredentialRejected, reason(t, err), "at the collection a 401 is about the credential")
		})

		t.Run(typ+"/a 401 on delete keeps the key, with no probe", func(t *testing.T) {
			// The DCR API answers a client that is gone with 401, and so it does one the credential may
			// not manage (another owner's, or a credential changed since): no answer settles which.
			drv, r := build(t, factory, answer(401, nil), answer(200, nil))
			assert.Equal(t, keymanager.ReasonClientUnconfirmed, reason(t, drv.DeleteKey(ctx, "c1", nil)))
			assert.Len(t, r.sent, 1, "the collection is not probed")
		})

		t.Run(typ+"/a 401 while getting the platform's token is returned as it is", func(t *testing.T) {
			// A 401 while getting the platform's token for the delete itself: the delete was never sent,
			// so that refusal is returned as it is, with no probe and no second token request.
			calls := 0
			refused := func(*http.Request, bool) (*keymanager.Response, error) {
				calls++
				return nil, &keymanager.CallError{Reason: keymanager.ReasonProvisioningCredentialRejected, UpstreamStatus: 401, CredentialFetch: true}
			}
			drv := factory(keymanager.Config{RegistrationEndpoint: registrationEndpoint, TokenEndpoint: "https://km.example.com/token"}, refused)
			assert.Equal(t, keymanager.ReasonProvisioningCredentialRejected, reason(t, drv.DeleteKey(ctx, "c1", nil)))
			_, err := drv.GetKey(ctx, "c1", nil)
			assert.Equal(t, keymanager.ReasonProvisioningCredentialRejected, reason(t, err))
			assert.Equal(t, 2, calls, "no second token request")
		})
	}
}

func TestCustomDriver_A401ForOneClientIsUnconfirmed(t *testing.T) {
	gone := answer(401, map[string]any{"error": "invalid_token"})

	t.Run("on a read or an update, the platform's credential refused is not a client that is gone", func(t *testing.T) {
		drv, r := build(t, newCustomDCR, gone, answer(200, nil))
		_, err := drv.GetKey(ctx, "c1", nil)
		assert.Equal(t, keymanager.ReasonClientUnconfirmed, reason(t, err))
		assert.Len(t, r.sent, 1, "the collection is not probed")
		drv, _ = build(t, newCustomDCR, gone)
		_, err = drv.UpdateKey(ctx, "c1", map[string]any{"client_name": "x"}, nil)
		assert.Equal(t, keymanager.ReasonClientUnconfirmed, reason(t, err))
	})

	t.Run("on a delete, a 401 to the platform's credential keeps the key, with no probe", func(t *testing.T) {
		drv, r := build(t, newCustomDCR, gone, answer(200, nil))
		assert.Equal(t, keymanager.ReasonClientUnconfirmed, reason(t, drv.DeleteKey(ctx, "c1", nil)))
		assert.Len(t, r.sent, 1, "the collection is not probed")
	})

	t.Run("a 401 while getting the platform's token is not a client that is gone", func(t *testing.T) {
		calls := 0
		refused := func(*http.Request, bool) (*keymanager.Response, error) {
			calls++
			return nil, &keymanager.CallError{Reason: keymanager.ReasonProvisioningCredentialRejected, UpstreamStatus: 401, CredentialFetch: true}
		}
		drv := newCustomDCR(keymanager.Config{RegistrationEndpoint: registrationEndpoint, TokenEndpoint: "https://km.example.com/token"}, refused)
		assert.Equal(t, keymanager.ReasonProvisioningCredentialRejected, reason(t, drv.DeleteKey(ctx, "c1", nil)),
			"a delete must not be taken as done while the client may be live")
		_, err := drv.GetKey(ctx, "c1", nil)
		assert.Equal(t, keymanager.ReasonProvisioningCredentialRejected, reason(t, err))
		_, err = drv.UpdateKey(ctx, "c1", map[string]any{"client_name": "x"}, nil)
		assert.Equal(t, keymanager.ReasonProvisioningCredentialRejected, reason(t, err))
		assert.Equal(t, 3, calls, "no probe after any of them")
	})

	t.Run("a 401 to a registration access token is left for the caller to retry", func(t *testing.T) {
		drv, r := build(t, newCustomDCR, gone)
		err := drv.DeleteKey(ctx, "c1", &keymanager.Registration{ClientURI: registrationEndpoint + "/c1", AccessToken: "rat"})
		assert.Equal(t, keymanager.ReasonProvisioningCredentialRejected, reason(t, err))
		assert.Len(t, r.sent, 1, "nothing probed")
	})
}

func TestCustomDriver_UpdateCarriesTheClientsOwnID(t *testing.T) {
	drv, r := build(t, newCustomDCR,
		answer(200, map[string]any{"client_id": "c1"}),
		answer(200, map[string]any{"client_id": "c1", "registration_access_token": "rat-2"}))
	key, err := drv.UpdateKey(ctx, "c1", map[string]any{"client_name": "renamed", "client_id": "someone-else"},
		&keymanager.Registration{ClientURI: "https://config.example.com/clients/c1", AccessToken: "rat-1"})
	require.NoError(t, err)
	require.Len(t, r.sent, 2)
	assert.Equal(t, http.MethodPut, r.sent[1].Method)
	assert.Equal(t, "https://config.example.com/clients/c1", r.sent[1].URL, "registration_client_uri may sit on another host")
	assert.Equal(t, "Bearer rat-1", r.sent[1].Header.Get("Authorization"))
	assert.Equal(t, map[string]any{"client_name": "renamed", "client_id": "c1"}, r.sent[1].Body,
		"client_id is the key's own, so the bag cannot move the update onto another client")
	assert.Equal(t, "rat-2", key.Registration.AccessToken)
}

func TestCustomDriver_UpdateKeepsWhatOnlyTheKeyManagerSets(t *testing.T) {
	// RFC 7592 §2.2: an update replaces the client, deleting every member it leaves out.
	drv, r := build(t, newCustomDCR,
		answer(200, map[string]any{
			"client_id": "c1", "client_secret": "s1", "registration_access_token": "rat-1",
			"client_name": "app", "contacts": []any{"a@example.com"}, "scope": "read write",
			"tls_client_certificate_bound_access_tokens": true, "id_token_signed_response_alg": "PS256",
		}),
		answer(200, map[string]any{"client_id": "c1"}))
	properties := map[string]any{"client_name": "renamed", "grant_types": []any{"client_credentials"}}
	_, err := drv.UpdateKey(ctx, "c1", properties, nil)
	require.NoError(t, err)
	require.Len(t, r.sent, 2)
	assert.Equal(t, http.MethodGet, r.sent[0].Method, "the client is read first")
	assert.Equal(t, map[string]any{
		"client_id": "c1", "client_name": "renamed", "grant_types": []any{"client_credentials"},
		"tls_client_certificate_bound_access_tokens": true, "id_token_signed_response_alg": "PS256",
	}, r.sent[1].Body, "members the form does not show are kept; declared ones it left out (contacts, scope) are "+
		"cleared, and response-only members are not sent back")
	assert.Equal(t, map[string]any{"client_name": "renamed", "grant_types": []any{"client_credentials"}}, properties,
		"the caller's properties are not changed")
}

func TestCustomDriver_ATokenTheReadRotatedAuthorizesTheUpdate(t *testing.T) {
	registration := &keymanager.Registration{ClientURI: registrationEndpoint + "/c1", AccessToken: "rat-1"}

	drv, r := build(t, newCustomDCR,
		answer(200, map[string]any{"client_id": "c1", "registration_access_token": "rat-2"}),
		answer(200, map[string]any{"client_id": "c1"}))
	key, err := drv.UpdateKey(ctx, "c1", map[string]any{"client_name": "app"}, registration)
	require.NoError(t, err)
	assert.Equal(t, "Bearer rat-1", r.sent[0].Header.Get("Authorization"))
	assert.Equal(t, "Bearer rat-2", r.sent[1].Header.Get("Authorization"))
	assert.Equal(t, "rat-2", key.Registration.AccessToken, "returned so that it is stored")
	assert.Equal(t, "rat-1", registration.AccessToken, "the caller's registration is not changed")

	drv, _ = build(t, newCustomDCR,
		answer(200, map[string]any{"client_id": "c1", "registration_access_token": "rat-2"}),
		answer(200, map[string]any{"client_id": "c1", "registration_access_token": "rat-3"}))
	key, err = drv.UpdateKey(ctx, "c1", map[string]any{"client_name": "app"}, registration)
	require.NoError(t, err)
	assert.Equal(t, "rat-3", key.Registration.AccessToken, "the update's own token wins")
}

func TestDrivers_AFailedCreateOrUpdateIsReported(t *testing.T) {
	refused := answer(400, map[string]any{"error": "invalid_client_metadata", "error_description": "redirect_uris is required"})

	t.Run("custom", func(t *testing.T) {
		drv, _ := build(t, newCustomDCR, refused, refused)
		_, err := drv.CreateKey(ctx, map[string]any{"client_name": "app"})
		assert.Equal(t, keymanager.ReasonRejected, reason(t, err))
		_, err = drv.UpdateKey(ctx, "c1", map[string]any{"client_name": "app"}, nil)
		assert.Equal(t, keymanager.ReasonRejected, reason(t, err))
	})

	for _, factory := range []keymanager.Factory{newWSO2IS, newAsgardeo} {
		typ := factory(keymanager.Config{}, nil).Type()

		t.Run(typ+"/reading the booleans it leaves out fails", func(t *testing.T) {
			drv, r := build(t, factory, answer(404, nil))
			_, err := drv.UpdateKey(ctx, "gone", map[string]any{"client_name": "app"}, nil)
			assert.Equal(t, keymanager.ReasonClientNotFound, reason(t, err))
			assert.Len(t, r.sent, 1, "nothing written")
		})

		t.Run(typ+"/the update is refused", func(t *testing.T) {
			drv, _ := build(t, factory, answer(200, map[string]any{"client_id": "c1"}), refused)
			_, err := drv.UpdateKey(ctx, "c1", map[string]any{"client_name": "app"}, nil)
			assert.Equal(t, keymanager.ReasonRejected, reason(t, err))
		})
	}
}
