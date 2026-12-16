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
	"net/http"

	"github.com/wso2/agent-manager/agent-manager-service/clients/keymanager"
)

// customDCR is a generic Dynamic Client Registration key manager: RFC 7591 registration with RFC 7592
// read, update and delete. It is the driver to point at a key manager that implements the specs and
// has no driver of its own: it assumes nothing beyond them, sends no vendor member, and declares the
// RFC 7591 §2 client metadata, so the form can offer whatever that key manager supports.
//
// How it differs from the named drivers:
//
//	thunderid  the same protocol, but a deliberately short property list tuned to one key manager.
//	wso2is     WSO2's DCR v1.1 API, which is RFC 7591-shaped but issues no registration access
//	           token and resets booleans on a partial update.
//	asgardeo   the same, for the hosted product.
//	provision  no registration at all.
//
// Three things a key manager must do for this driver to work fully:
//
// The least the provisioning credential needs is the right to register: an RFC 7591 §3 initial
// access token where the key manager issues them. With registration access tokens it is used for
// nothing else.
//
//  1. RETURN A REGISTRATION ACCESS TOKEN. RFC 7592 §3 authenticates read, update and delete of a
//     client with the registration_access_token issued alongside it, at the
//     registration_client_uri from the same response. Where a key manager returns neither, those
//     three calls fall back to the platform's provisioning credential against
//     <registration endpoint>/<client id>, which is what most non-conforming implementations expect
//     anyway, so this degrades rather than breaking.
//
//  2. ANSWER 401 FOR A CLIENT THAT IS GONE. RFC 7592 §2 has a server answer a read, update or
//     delete of a client that no longer exists with 401, the same status as a refused credential.
//     Once the platform's own credential gets that 401, the client is reported as unconfirmed, never
//     as gone, and its key is kept (see clientNotProven).
//
//  3. TREAT PUT AS A REPLACEMENT. RFC 7592 §2.2 makes update wholly destructive: the request carries
//     the client's complete metadata and any member left out is deleted. So an update reads the
//     client first and sends back the members this type does not declare. A key
//     manager that instead merges, or that silently resets some members, needs its own driver rather
//     than this one; the wso2is driver shows what that looks like in practice.
type customDCR struct{ keymanager.Base }

const customType = "custom"

func init() {
	keymanager.Register(customType, "Custom", newCustomDCR)
}

func newCustomDCR(cfg keymanager.Config, request keymanager.Requester) keymanager.KeyManager {
	return &customDCR{Base: keymanager.NewBase(customType, keymanager.KeyCreationRegister, cfg, request)}
}

// Properties is the RFC 7591 §2 client metadata, as the API Portal's custom driver declares it.
//
// Everything past client_name and grant_types is optional, because the RFC makes it optional and
// this driver cannot know which members a given key manager reads. A key manager that ignores one
// simply ignores it; one that rejects an unknown member answers 400, which surfaces as "rejected"
// with its own message in the internal log.
//
// jwks is deliberately absent even though the RFC defines it: it is an inline JWK Set, a JSON
// document rather than a form field. jwks_uri is the member to use, and the two are mutually
// exclusive under §2 in any case.
func (d *customDCR) Properties() []keymanager.Property {
	return []keymanager.Property{
		{
			Name: "client_name", Label: "Application Name", Type: keymanager.PropertyTypeString, Required: true,
			Description: "Shown to end users on the consent screen.",
		},
		{
			Name: "redirect_uris", Label: "Callback URLs", Type: keymanager.PropertyTypeStringList,
			Description:  "Where the key manager sends the user after login. Absolute URIs, no fragment. Needed only for the authorization code grant.",
			RequiredWhen: requiredWhen(keymanager.PropertyGrantTypes, "authorization_code"),
		},
		{
			Name: keymanager.PropertyGrantTypes, Label: "Grant Types", Type: keymanager.PropertyTypeMultiselect, Required: true,
			Description: "OAuth2 grants this application may use.",
			Options: []keymanager.Option{
				opt("authorization_code", "Authorization code"),
				opt("refresh_token", "Refresh token"),
				opt("client_credentials", "Client credentials"),
			},
			Default: []string{keymanager.GrantTypeClientCredentials},
		},
		{
			Name: "response_types", Label: "Response Types", Type: keymanager.PropertyTypeMultiselect,
			Description: "Authorization endpoint response types. Only code is offered: a token returned from the authorization endpoint is exposed in the browser (RFC 9700).",
			Options:     []keymanager.Option{opt("code", "code")},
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
				opt("private_key_jwt", "Private key JWT"),
				opt("none", "Public client (no secret)"),
			},
		},
		{
			Name: "jwks_uri", Label: "JWKS URL", Type: keymanager.PropertyTypeURI,
			Description:  "Where the key manager fetches this application's public keys. Needed for private_key_jwt.",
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
		{
			Name: "software_id", Label: "Software ID", Type: keymanager.PropertyTypeString,
			Description: "Identifies this piece of software across all its installations. Unchanged between versions, unlike the client id, which is per registration.",
		},
		{
			Name: "software_version", Label: "Software Version", Type: keymanager.PropertyTypeString,
			Description: "Version of the software identified by Software ID.",
		},
	}
}

func (d *customDCR) CreateKey(ctx context.Context, properties map[string]any) (*keymanager.Key, error) {
	dcr, err := d.Call(ctx, http.MethodPost, d.RegistrationEndpoint, keymanager.ToDcrBody(properties), []int{200, 201}, nil)
	if err != nil {
		return nil, err
	}
	return d.ToKey(properties, dcr), nil
}

func (d *customDCR) GetKey(ctx context.Context, consumerKey string, registration *keymanager.Registration) (*keymanager.Key, error) {
	dcr, err := d.Call(ctx, http.MethodGet, d.clientURL(consumerKey, registration), nil, []int{200}, registration)
	if err != nil {
		return nil, d.settle(err, registration)
	}
	return d.ToKey(d.propertiesFromDcr(dcr), dcr), nil
}

// UpdateKey reads the client and replaces it (see replaceClient), keeping the members set at the key
// manager that the form does not show.
func (d *customDCR) UpdateKey(ctx context.Context, consumerKey string, properties map[string]any, registration *keymanager.Registration) (*keymanager.Key, error) {
	key, err := replaceClient(ctx, &d.Base, d.Properties(), d.clientURL(consumerKey, registration), consumerKey, properties, registration)
	if err != nil {
		return nil, d.settle(err, registration)
	}
	return key, nil
}

func (d *customDCR) DeleteKey(ctx context.Context, consumerKey string, registration *keymanager.Registration) error {
	_, err := d.Call(ctx, http.MethodDelete, d.clientURL(consumerKey, registration), nil, deleteStatuses, registration)
	return d.settle(deletePending(err), registration)
}

// settle reads the failure of a call on one client (see note 2 on the type). A 401 to a registration
// access token is left as it is: the caller retries with the platform's credential, and a 401 to that
// credential is unconfirmed.
func (d *customDCR) settle(err error, registration *keymanager.Registration) error {
	err = builtURLNotProven(err, registration)
	if registration != nil && registration.AccessToken != "" {
		return err
	}
	return clientNotProven(err)
}

// clientURL is the RFC 7592 client configuration endpoint. The registration response's own
// registration_client_uri is authoritative when present (RFC 7592 §3 says to use it rather than
// construct one, because it may sit on a different host or path than the registration endpoint);
// <registration endpoint>/<client id> covers a key manager that omits it.
func (d *customDCR) clientURL(consumerKey string, registration *keymanager.Registration) string {
	if registration != nil && registration.ClientURI != "" {
		return registration.ClientURI
	}
	return d.ClientURL(consumerKey)
}

// propertiesFromDcr strips the response-only members of a read, leaving the properties bag the API
// defines, with RFC 7591's space-delimited scope turned back into a list.
func (d *customDCR) propertiesFromDcr(dcr map[string]any) map[string]any {
	properties := keymanager.WithoutResponseMembers(dcr)
	keymanager.ScopeAsList(properties)
	return properties
}
