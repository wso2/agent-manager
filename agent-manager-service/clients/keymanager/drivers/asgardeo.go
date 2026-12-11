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
	"net/http"
	"slices"

	"github.com/wso2/agent-manager/agent-manager-service/clients/keymanager"
)

// asgardeo is WSO2 Asgardeo: Dynamic Client Registration via its DCR v1.1 API. Endpoints come from
// the organisation's OIDC discovery document:
//
//	https://api.asgardeo.io/t/<org>/oauth2/token/.well-known/openid-configuration
//	registration_endpoint -> https://api.asgardeo.io/t/<org>/api/identity/oauth2/dcr/v1.1/register
//
// The provisioning credential is a MACHINE-TO-MACHINE application in the same organisation, using
// the client_credentials grant and authorized for the DCR management scopes:
//
//	internal_dcr_create  internal_dcr_view  internal_dcr_update  internal_dcr_delete
//
// That authorization is the step most easily missed, and it fails quietly: Asgardeo issues a token
// for an unauthorized M2M application happily (same 200, same token shape, no scope member in the
// response, no error) and nothing goes wrong until the first DCR call returns 403, which this driver
// reports as provisioning_credential_rejected. The credential is fine; the authorization is what is
// missing.
//
// Asgardeo is built on WSO2 Identity Server and the two speak the same DCR API today, but they are
// separate products on separate release cadences, and Identity Server has its own driver. The two are
// deliberately independent: neither uses the other's code, so a change made for one cannot move the
// other.
//
// Two things make this different from the thunderid driver, and they are the reason this is a
// separate driver rather than a second key manager pointed at that one.
//
//  1. NO REGISTRATION ACCESS TOKEN. The DCR API is RFC 7591-shaped but does not implement RFC 7592:
//     the registration response carries neither registration_access_token nor
//     registration_client_uri. Read, update and delete are plain calls to
//     <registration endpoint>/<client id>, all authenticated with the platform's own provisioning
//     credential.
//
//  2. A NARROWER, EXTENDED METADATA SET. It accepts a subset of RFC 7591 (no scope, no
//     response_types, no token_endpoint_auth_method) plus its own ext_* members for things the RFC
//     has no word for. Declaring RFC members Asgardeo ignores would be worse than omitting them: the
//     form would collect values that silently do nothing.
type asgardeo struct{ keymanager.Base }

const asgardeoType = "asgardeo"

// The access token types its DCR API takes as token_type_extension. "Default" is its name for
// opaque tokens; a key that does not choose gets JWTs.
const (
	asgardeoTokenTypeJWT    = "JWT"
	asgardeoTokenTypeOpaque = "Default"
)

// asgardeoBooleanMembers are the members this API types as primitive booleans: a PUT that leaves one
// out sets it to false.
var asgardeoBooleanMembers = []string{"ext_pkce_mandatory", "ext_pkce_support_plain", "ext_public_client"}

func init() {
	keymanager.Register(asgardeoType, "Asgardeo", newAsgardeo)
}

func newAsgardeo(cfg keymanager.Config, request keymanager.Requester) keymanager.KeyManager {
	d := &asgardeo{Base: keymanager.NewBase(asgardeoType, keymanager.KeyCreationRegister, cfg, request)}
	d.Classify = d.classifyStatus
	return d
}

// Properties lists only members Asgardeo's DCR v1.1 API actually reads. This drives the key form, not
// what the API accepts: ToDcrBody passes the whole properties bag through, so an ext_* member not
// listed here still reaches Asgardeo. What the list decides is what a developer is offered, and
// offering a field the key manager discards is how a form comes to lie about what it configured.
func (d *asgardeo) Properties() []keymanager.Property {
	return []keymanager.Property{
		{
			Name: "client_name", Label: "Application Name", Type: keymanager.PropertyTypeString, Required: true,
			Description: "Shown to end users on the consent screen.",
		},
		{
			Name: "redirect_uris", Label: "Callback URLs", Type: keymanager.PropertyTypeStringList,
			Description:  "Where Asgardeo sends the user after login. Absolute URIs, no fragment. Needed only for the authorization code grant.",
			RequiredWhen: requiredWhen(keymanager.PropertyGrantTypes, "authorization_code"),
		},
		{
			Name: keymanager.PropertyGrantTypes, Label: "Grant Types", Type: keymanager.PropertyTypeMultiselect, Required: true,
			Description: "OAuth2 grants this application may use.",
			Options: []keymanager.Option{
				opt("authorization_code", "Authorization code"),
				opt("refresh_token", "Refresh token"),
				opt("client_credentials", "Client credentials"),
				opt("password", "Password"),
				opt("implicit", "Implicit"),
			},
			Default: []string{keymanager.GrantTypeClientCredentials},
		},
		{
			Name: "ext_public_client", Label: "Public Client", Type: keymanager.PropertyTypeBoolean,
			Description: "Register without a client secret. A public client cannot use the client credentials grant, so tokens for it cannot be generated from this platform.",
		},
		{
			Name: "ext_pkce_mandatory", Label: "Require PKCE", Type: keymanager.PropertyTypeBoolean,
			Description: "Rejects authorization code requests that carry no code challenge.",
		},
		{
			Name: "ext_pkce_support_plain", Label: "Allow Plain PKCE", Type: keymanager.PropertyTypeBoolean,
			Description: "Permits the \"plain\" code challenge method as well as S256. S256 only is stronger.",
		},
		{
			Name: "token_type_extension", Label: "Access Token Type", Type: keymanager.PropertyTypeSelect,
			Description: "The token format Asgardeo issues to this application.",
			Options:     []keymanager.Option{opt(asgardeoTokenTypeJWT, "JWT (self-contained)"), opt(asgardeoTokenTypeOpaque, "Opaque")},
			Default:     asgardeoTokenTypeJWT,
		},
		{
			Name: "ext_application_token_lifetime", Label: "Application Token Lifetime", Type: keymanager.PropertyTypeNumber,
			Description: "Seconds an application (client credentials) access token stays valid.",
		},
		{
			Name: "ext_user_token_lifetime", Label: "User Token Lifetime", Type: keymanager.PropertyTypeNumber,
			Description: "Seconds a user access token stays valid.",
		},
		{
			Name: "ext_refresh_token_lifetime", Label: "Refresh Token Lifetime", Type: keymanager.PropertyTypeNumber,
			Description: "Seconds a refresh token stays valid.",
		},
		{
			Name: "ext_id_token_lifetime", Label: "ID Token Lifetime", Type: keymanager.PropertyTypeNumber,
			Description: "Seconds an ID token stays valid.",
		},
	}
}

func (d *asgardeo) CreateKey(ctx context.Context, properties map[string]any) (*keymanager.Key, error) {
	dcr, err := d.Call(ctx, http.MethodPost, d.RegistrationEndpoint, d.dcrBody(properties), []int{200, 201}, nil)
	if err != nil {
		return nil, err
	}
	return d.ToKey(properties, dcr), nil
}

// GetKey reads the client. A 401 is confirmed before it is reported as a client that is gone: an
// expired or revoked provisioning credential gets the same answer (see confirmWSO2ClientGone).
func (d *asgardeo) GetKey(ctx context.Context, consumerKey string, _ *keymanager.Registration) (*keymanager.Key, error) {
	dcr, err := d.Call(ctx, http.MethodGet, d.clientURL(consumerKey), nil, []int{200}, nil)
	if err != nil {
		return nil, confirmWSO2ClientGone(ctx, &d.Base, err)
	}
	return d.ToKey(d.propertiesFromDcr(dcr), dcr), nil
}

// UpdateKey PUTs the properties to the client configuration endpoint. This API resets any boolean
// member a PUT leaves out to false (its booleans are Java primitives), and the token type to its
// default, so the omitted ones are read back from the client first: a partial update must not turn
// off a PKCE or public client setting, or change the token type, that nobody touched.
func (d *asgardeo) UpdateKey(ctx context.Context, consumerKey string, properties map[string]any, _ *keymanager.Registration) (*keymanager.Key, error) {
	body := keymanager.ToDcrBody(properties)
	var missing []string
	for _, member := range append(slices.Clone(asgardeoBooleanMembers), tokenTypeMember) {
		if _, ok := body[member]; !ok {
			missing = append(missing, member)
		}
	}
	if len(missing) > 0 {
		current, err := d.Call(ctx, http.MethodGet, d.clientURL(consumerKey), nil, []int{200}, nil)
		if err != nil {
			return nil, confirmWSO2ClientGone(ctx, &d.Base, err)
		}
		for _, member := range missing {
			if v, ok := current[member]; ok {
				body[member] = v
			}
		}
	}
	d.defaultTokenType(body)
	dcr, err := d.Call(ctx, http.MethodPut, d.clientURL(consumerKey), body, []int{200}, nil)
	if err != nil {
		return nil, confirmWSO2ClientGone(ctx, &d.Base, err)
	}
	return d.ToKey(properties, dcr), nil
}

// DeleteKey deletes the client. A 401 is confirmed before it is reported as a client already gone:
// see classifyStatus and confirmWSO2ClientGone.
func (d *asgardeo) DeleteKey(ctx context.Context, consumerKey string, _ *keymanager.Registration) error {
	_, err := d.Call(ctx, http.MethodDelete, d.clientURL(consumerKey), nil, []int{200, 202, 204}, nil)
	return confirmWSO2ClientGone(ctx, &d.Base, err)
}

// clientURL is the client configuration endpoint. Always constructed, never read from the
// registration response: RFC 7592's registration_client_uri is what a driver would normally prefer,
// and this API does not return one.
func (d *asgardeo) clientURL(consumerKey string) string {
	return d.ClientURL(consumerKey)
}

// classifyStatus reads a 401 on one client as an unknown client: the DCR API answers a client id that
// does not exist with 401, not 404. Verified against the live API: the same provisioning token that
// had just created and deleted a client returns 401 for a client id that never existed. Left to the
// base reading, a developer opening a key whose client was removed at the identity server would be
// told the platform's provisioning credential was rejected, sending whoever reads that log to
// re-check a credential that is fine. At the registration collection a 401 really is about the
// credential, so that keeps the base meaning.
func (d *asgardeo) classifyStatus(status int, perClient bool) string {
	if status == http.StatusUnauthorized && perClient {
		return keymanager.ReasonClientNotFound
	}
	return keymanager.ClassifyStatus(status, perClient)
}

// dcrBody registers the client for JWT access tokens unless the key chose opaque ones.
func (d *asgardeo) dcrBody(properties map[string]any) map[string]any {
	body := keymanager.ToDcrBody(properties)
	d.defaultTokenType(body)
	return body
}

// defaultTokenType makes body ask for JWT access tokens unless it asks for opaque ones.
func (d *asgardeo) defaultTokenType(body map[string]any) {
	if body[tokenTypeMember] != asgardeoTokenTypeOpaque {
		body[tokenTypeMember] = asgardeoTokenTypeJWT
	}
}

// propertiesFromDcr turns a DCR read response back into the properties bag the API defines. One
// response-only member to drop beyond the RFC's own: id, the server's internal application
// identifier. This API has no token_endpoint_auth_method; it says the same with ext_public_client, so
// a public client is reported as none, which token generation refuses with its reason.
func (d *asgardeo) propertiesFromDcr(dcr map[string]any) map[string]any {
	properties := keymanager.WithoutResponseMembers(dcr, "id")
	if properties["ext_public_client"] == true {
		properties["token_endpoint_auth_method"] = "none"
	}
	return properties
}
