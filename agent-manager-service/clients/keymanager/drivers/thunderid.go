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
	"net/url"
	"slices"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/clients/keymanager"
)

// thunderID is the ThunderID identity server: RFC 7591 Dynamic Client Registration, with RFC 7592
// read, update and delete of a client whose registration carries a registration_client_uri.
//
// ThunderID 1.0 serves no RFC 7592 client configuration endpoint. Its registration answers with the
// app_id of the application it created instead, and that application is read and deleted through
// ThunderID's /applications API, with the same provisioning credential. A registration that carries
// a registration_client_uri is still managed over RFC 7592.
//
// That API manages every application in ThunderID, not only the clients registered here, so the
// provisioning credential reaches all of them: give it to a client used for nothing else.
type thunderID struct{ keymanager.Base }

const (
	thunderIDType = "thunderid"
	// thunderIDRegistrationPath is where ThunderID serves registration, below its base URL.
	thunderIDRegistrationPath = "/oauth2/dcr/register"
)

func init() {
	keymanager.Register(thunderIDType, "ThunderID", newThunderID)
}

func newThunderID(cfg keymanager.Config, request keymanager.Requester) keymanager.KeyManager {
	return &thunderID{Base: keymanager.NewBase(thunderIDType, keymanager.KeyCreationRegister, cfg, request)}
}

// Properties is a deliberately short list: the members ThunderID's registration reads, as the API
// Portal's ThunderID driver declares them.
//
// RFC 7591 defines more (scope, contacts, software_id and the like). The custom driver declares
// them, for a key manager that uses them.
//
// The list is also what the API accepts: a key carrying a property it does not declare is refused
// before anything reaches ThunderID.
func (d *thunderID) Properties() []keymanager.Property {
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
			Name: "token_endpoint_auth_method", Label: "Client Authentication Method", Type: keymanager.PropertyTypeSelect,
			Description: "How the application authenticates at the token endpoint.",
			Options: []keymanager.Option{
				opt("client_secret_basic", "Client secret (Basic header)"),
				opt("client_secret_post", "Client secret (POST body)"),
				opt("none", "Public client (no secret)"),
			},
		},
	}
}

func (d *thunderID) CreateKey(ctx context.Context, properties map[string]any) (*keymanager.Key, error) {
	dcr, err := d.Call(ctx, http.MethodPost, d.RegistrationEndpoint, keymanager.ToDcrBody(properties), []int{200, 201}, nil)
	if err != nil {
		return nil, err
	}
	key := d.ToKey(properties, dcr)
	if appID, _ := dcr["app_id"].(string); key.Registration.ClientURI == "" && appID != "" {
		key.Registration.ClientURI = d.applicationURL(appID)
	}
	return key, nil
}

func (d *thunderID) GetKey(ctx context.Context, consumerKey string, registration *keymanager.Registration) (*keymanager.Key, error) {
	dcr, err := d.Call(ctx, http.MethodGet, d.clientURL(consumerKey, registration), nil, []int{200}, registration)
	if err != nil {
		return nil, builtURLNotProven(err, registration)
	}
	if properties, ok := applicationProperties(dcr); ok {
		return d.ToKey(properties, map[string]any{"client_id": consumerKey}), nil
	}
	return d.ToKey(d.propertiesFromDcr(dcr), dcr), nil
}

// UpdateKey replaces the client at its client configuration endpoint (see replaceClient). The request
// is authoritative for the key's properties, not the key manager's echo of them.
func (d *thunderID) UpdateKey(ctx context.Context, consumerKey string, properties map[string]any, registration *keymanager.Registration) (*keymanager.Key, error) {
	// An application takes ThunderID's own document, not RFC 7591 metadata.
	if registration != nil && strings.HasPrefix(registration.ClientURI, d.applicationURL("")) {
		return d.updateApplication(ctx, consumerKey, properties, registration)
	}
	key, err := replaceClient(ctx, &d.Base, d.Properties(), d.clientURL(consumerKey, registration), consumerKey, properties, registration)
	if err != nil {
		return nil, builtURLNotProven(err, registration)
	}
	return key, nil
}

// updateApplication applies properties to a ThunderID application. ThunderID serves a client it
// registered only as an application, so the update reads that document, sets the members the
// properties map to, as its registration endpoint derives them, and writes the document back.
func (d *thunderID) updateApplication(ctx context.Context, consumerKey string, properties map[string]any, registration *keymanager.Registration) (*keymanager.Key, error) {
	doc, err := d.Call(ctx, http.MethodGet, registration.ClientURI, nil, []int{200}, registration)
	if err != nil {
		return nil, err
	}
	cfg := oauth2Config(doc)
	if cfg == nil {
		return nil, &keymanager.CallError{Reason: keymanager.ReasonUnsupportedOperation, Detail: thunderIDType + ": application without an OAuth2 configuration"}
	}
	if name, _ := properties["client_name"].(string); name != "" {
		doc["name"] = name
	}
	grants := stringList(properties[keymanager.PropertyGrantTypes])
	cfg["grantTypes"] = grants
	cfg["redirectUris"] = stringList(properties["redirect_uris"])
	responseTypes := stringList(properties["response_types"])
	if len(responseTypes) == 0 && slices.Contains(grants, "authorization_code") {
		responseTypes = []string{"code"}
	}
	cfg["responseTypes"] = responseTypes
	// A method left out keeps the application's own: ThunderID's registration default applies only to
	// an application that has none.
	method, _ := properties["token_endpoint_auth_method"].(string)
	if method == "" {
		method, _ = cfg["tokenEndpointAuthMethod"].(string)
	}
	if method == "" {
		method = "client_secret_basic"
	}
	cfg["tokenEndpointAuthMethod"] = method
	cfg["publicClient"] = method == "none"
	if method == "none" {
		cfg["pkceRequired"] = true
	}
	if _, err := d.Call(ctx, http.MethodPut, registration.ClientURI, doc, []int{200}, registration); err != nil {
		return nil, err
	}
	return d.ToKey(properties, map[string]any{"client_id": consumerKey}), nil
}

func (d *thunderID) DeleteKey(ctx context.Context, consumerKey string, registration *keymanager.Registration) error {
	_, err := d.Call(ctx, http.MethodDelete, d.clientURL(consumerKey, registration), nil, deleteStatuses, registration)
	// ThunderID 1.0 serves no client configuration endpoint, so a 404 at the URL the platform built
	// for a registration that returned none is not proof (see builtURLNotProven).
	return builtURLNotProven(deletePending(err), registration)
}

// clientURL is the RFC 7592 client configuration endpoint. The registration response's own
// registration_client_uri is authoritative when present (RFC 7592 §3 says to use it rather than
// construct one); <registration endpoint>/<client id> covers a key manager that omits it.
func (d *thunderID) clientURL(consumerKey string, registration *keymanager.Registration) string {
	if registration != nil && registration.ClientURI != "" {
		return registration.ClientURI
	}
	return d.ClientURL(consumerKey)
}

// applicationURL is where ThunderID's /applications API serves the application with the given id.
// The applications API sits beside the registration path, under any prefix a proxy adds (a trailing
// slash included); a registration endpoint elsewhere falls back to the server's root.
func (d *thunderID) applicationURL(appID string) string {
	u, err := url.Parse(d.RegistrationEndpoint)
	if err != nil {
		return strings.TrimRight(d.RegistrationEndpoint, "/") + "/applications/" + url.PathEscape(appID)
	}
	// Cut from the path as written, so an escaped segment in the prefix stays escaped.
	prefix, found := strings.CutSuffix(strings.TrimRight(u.EscapedPath(), "/"), thunderIDRegistrationPath)
	if !found {
		prefix = ""
	}
	return u.Scheme + "://" + u.Host + strings.TrimRight(prefix, "/") + "/applications/" + url.PathEscape(appID)
}

// applicationProperties reads the client properties from a ThunderID application document, and
// reports whether doc is one.
func applicationProperties(doc map[string]any) (map[string]any, bool) {
	if _, ok := doc["inboundAuthConfig"].([]any); !ok {
		return nil, false
	}
	properties := map[string]any{"client_name": doc["name"]}
	if cfg := oauth2Config(doc); cfg != nil {
		properties["grant_types"] = cfg["grantTypes"]
		properties["token_endpoint_auth_method"] = cfg["tokenEndpointAuthMethod"]
		if uris := stringList(cfg["redirectUris"]); len(uris) > 0 {
			properties["redirect_uris"] = uris
		}
		if types := stringList(cfg["responseTypes"]); len(types) > 0 {
			properties["response_types"] = types
		}
	}
	return properties, true
}

// oauth2Config is the OAuth2 configuration of a ThunderID application document, or nil.
func oauth2Config(doc map[string]any) map[string]any {
	inbound, _ := doc["inboundAuthConfig"].([]any)
	for _, entry := range inbound {
		e, _ := entry.(map[string]any)
		if cfg, _ := e["config"].(map[string]any); e["type"] == "oauth2" && cfg != nil {
			return cfg
		}
	}
	return nil
}

// stringList reads a list of strings from a property or document value, which JSON decoding
// leaves as []any.
func stringList(v any) []string {
	switch list := v.(type) {
	case []string:
		return list
	case []any:
		out := make([]string, 0, len(list))
		for _, x := range list {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return []string{}
}

// propertiesFromDcr strips the response-only members of a read, leaving the properties bag the API
// defines, with RFC 7591's space-delimited scope turned back into a list.
func (d *thunderID) propertiesFromDcr(dcr map[string]any) map[string]any {
	properties := keymanager.WithoutResponseMembers(dcr)
	keymanager.ScopeAsList(properties)
	return properties
}
