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

	"github.com/wso2/agent-manager/agent-manager-service/clients/keymanager"
)

// NOT REGISTERED IN THIS BUILD. This file has no init, so "keycloak" is not an accepted type and is
// absent from the type options. The code is kept because it was written and verified against a live
// Keycloak 26.7.4 upstream; re-enable it by adding
//
//	func init() { keymanager.Register(keycloakType, keycloakLabel, newKeycloak) }
//
// Nothing else gates it: a driver is only ever reached through the registry. See the package
// documentation for how to turn it on and what to use instead.

// keycloak is Keycloak: RFC 7591 Dynamic Client Registration with RFC 7592 read, update and delete,
// against its client-registration endpoint. Endpoints come from the realm's OIDC discovery document:
//
//	https://<host>/realms/<realm>/.well-known/openid-configuration
//	registration_endpoint -> https://<host>/realms/<realm>/clients-registrations/openid-connect
//
// Every behaviour below was measured against Keycloak 26.7.4, not assumed.
//
//  1. IT ISSUES A REGISTRATION ACCESS TOKEN, AND ROTATES IT ON UPDATE. The registration response
//     carries registration_access_token and registration_client_uri. A read returns the SAME token;
//     an update returns a NEW one, and the previous token is refused from that moment (a GET with it
//     answers 401 immediately after). So the caller must write back the registration from every
//     response, which is why GetKey and UpdateKey report it from the response rather than echoing
//     what they were given. This is the key manager that makes that machinery necessary rather than
//     theoretical.
//
//  2. ITS CONFIGURATION URI IS NOT DERIVABLE. The client id is a UUID and the configuration endpoint
//     is <registration endpoint>/<client id>: the same shape, but the platform has no business
//     assuming that, which is why RFC 7592 §3 makes the URI REQUIRED in the response and why
//     clientURL prefers it.
//
//  3. THE PROVISIONING CREDENTIAL ALSO WORKS THERE. An admin bearer is accepted at the configuration
//     endpoint, so a key whose stored token was lost or rotated away is recoverable rather than
//     stranded: a caller can clear the rejected token and retry with the provisioning credential.
//
//  4. AN UNKNOWN CLIENT IS A CLEAN 404, unlike the WSO2 DCR API's 401. keymanager.ClassifyStatus
//     already reads that correctly, so there is no override here.
type keycloak struct{ keymanager.Base }

const (
	keycloakType  = "keycloak"
	keycloakLabel = "Keycloak"
)

func newKeycloak(cfg keymanager.Config, request keymanager.Requester) keymanager.KeyManager {
	return &keycloak{Base: keymanager.NewBase(keycloakType, keymanager.KeyCreationRegister, cfg, request)}
}

// Properties is RFC 7591 client metadata. Keycloak reads the standard members, so this is the standard
// set rather than a vendor one: the difference from the custom driver is the documentation above, not
// the fields.
func (d *keycloak) Properties() []keymanager.Property {
	return []keymanager.Property{
		{
			Name: "client_name", Label: "Application Name", Type: keymanager.PropertyTypeString, Required: true,
			Description: "Shown to end users on the consent screen.",
		},
		{
			Name: "redirect_uris", Label: "Callback URLs", Type: keymanager.PropertyTypeStringList,
			Description:  "Where the identity provider sends the user after login. Absolute URIs, no fragment. Needed only for the authorization code grant.",
			RequiredWhen: requiredWhen(keymanager.PropertyGrantTypes, "authorization_code"),
		},
		{
			Name: keymanager.PropertyGrantTypes, Label: "Grant Types", Type: keymanager.PropertyTypeMultiselect, Required: true,
			Description: "OAuth2 grants this application may use.",
			Options: []keymanager.Option{
				opt("authorization_code", "Authorization code"),
				opt("refresh_token", "Refresh token"),
				opt("client_credentials", "Client credentials"),
				opt("implicit", "Implicit"),
				opt("password", "Resource owner password"),
			},
			Default: []string{keymanager.GrantTypeClientCredentials},
		},
		{
			Name: "response_types", Label: "Response Types", Type: keymanager.PropertyTypeMultiselect,
			Description: "Authorization endpoint response types. Must match the selected grants.",
			Options:     []keymanager.Option{opt("code", "code"), opt("token", "token"), opt("id_token", "id_token")},
		},
		{
			Name: "scope", Label: "Scopes", Type: keymanager.PropertyTypeStringList,
			Description: "Scopes this application may request. Sent space-delimited, as RFC 7591 defines it.",
		},
		{
			Name: "token_endpoint_auth_method", Label: "Client Authentication Method", Type: keymanager.PropertyTypeSelect,
			Description: "How the application authenticates at the token endpoint.",
			Options: []keymanager.Option{
				opt("client_secret_basic", "Client secret (Basic header)"),
				opt("client_secret_post", "Client secret (POST body)"),
				opt("client_secret_jwt", "Client secret JWT"),
				opt("private_key_jwt", "Private key JWT"),
				opt("none", "Public client (no secret)"),
			},
		},
		{
			Name: "jwks_uri", Label: "JWKS URL", Type: keymanager.PropertyTypeURI,
			Description:  "Where the identity provider fetches this application's public keys. Needed for private_key_jwt.",
			RequiredWhen: requiredWhen("token_endpoint_auth_method", "private_key_jwt"),
		},
		{
			Name: "contacts", Label: "Contact Emails", Type: keymanager.PropertyTypeStringList,
			Description: "People responsible for this application.",
		},
		{
			Name: "client_uri", Label: "Application Home Page", Type: keymanager.PropertyTypeURI,
			Description: "Public home page of the application.",
		},
		{
			Name: "logo_uri", Label: "Logo URL", Type: keymanager.PropertyTypeURI,
			Description: "Logo shown on the consent screen.",
		},
		{
			Name: "tos_uri", Label: "Terms of Service URL", Type: keymanager.PropertyTypeURI,
			Description: "Link shown on the consent screen.",
		},
		{
			Name: "policy_uri", Label: "Privacy Policy URL", Type: keymanager.PropertyTypeURI,
			Description: "Link shown on the consent screen.",
		},
	}
}

func (d *keycloak) CreateKey(ctx context.Context, properties map[string]any) (*keymanager.Key, error) {
	dcr, err := d.Call(ctx, http.MethodPost, d.RegistrationEndpoint, keymanager.ToDcrBody(properties), []int{200, 201}, nil)
	if err != nil {
		return nil, err
	}
	return d.ToKey(properties, dcr), nil
}

func (d *keycloak) GetKey(ctx context.Context, consumerKey string, registration *keymanager.Registration) (*keymanager.Key, error) {
	dcr, err := d.Call(ctx, http.MethodGet, d.clientURL(consumerKey, registration), nil, []int{200}, registration)
	if err != nil {
		return nil, err
	}
	return d.ToKey(d.propertiesFromDcr(dcr), dcr), nil
}

// UpdateKey carries the client's own id. RFC 7592 §2.2 requires client_id in the request, and
// Keycloak's own PUT expects it. Taken from the key being updated rather than from properties, so a
// caller cannot move a client onto another id by putting one in the bag. The returned Registration
// holds the NEW registration access token Keycloak rotated to.
func (d *keycloak) UpdateKey(ctx context.Context, consumerKey string, properties map[string]any, registration *keymanager.Registration) (*keymanager.Key, error) {
	body := keymanager.ToDcrBody(properties)
	body["client_id"] = consumerKey
	dcr, err := d.Call(ctx, http.MethodPut, d.clientURL(consumerKey, registration), body, []int{200}, registration)
	if err != nil {
		return nil, err
	}
	return d.ToKey(properties, dcr), nil
}

func (d *keycloak) DeleteKey(ctx context.Context, consumerKey string, registration *keymanager.Registration) error {
	_, err := d.Call(ctx, http.MethodDelete, d.clientURL(consumerKey, registration), nil, []int{200, 202, 204}, registration)
	return err
}

// clientURL is the RFC 7592 client configuration endpoint. The server-supplied
// registration_client_uri is authoritative; the constructed form is the fallback for a call made
// before one was stored, or after a rejected token was cleared.
func (d *keycloak) clientURL(consumerKey string, registration *keymanager.Registration) string {
	if registration != nil && registration.ClientURI != "" {
		return registration.ClientURI
	}
	return d.ClientURL(consumerKey)
}

// propertiesFromDcr strips the response-only members, leaving the properties bag the API defines.
func (d *keycloak) propertiesFromDcr(dcr map[string]any) map[string]any {
	properties := keymanager.WithoutResponseMembers(dcr)
	keymanager.ScopeAsList(properties)
	return properties
}
