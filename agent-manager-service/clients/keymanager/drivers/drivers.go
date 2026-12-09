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

// Package drivers holds the built-in key manager drivers. Each registers itself with keymanager in
// init, so a caller imports the package for that side effect:
//
//	import _ "github.com/wso2/agent-manager/agent-manager-service/clients/keymanager/drivers"
//
// To add a built-in key manager, add a file here with a type embedding keymanager.Base that
// implements Properties plus whichever key operations that key manager can actually perform (anything
// left to Base is refused as unsupported_operation), and an init calling
//
//	keymanager.Register("<yourtype>", "Your Product Name", newYourDriver)
//
// The label is required: a type is a token typed into configuration, so deriving a label from it
// gives "Wso2is" rather than a product name. No other file changes; a driver is only ever reached
// through the registry.
//
// Each driver is standalone by construction: none uses another driver's code, so a change made for
// one key manager cannot move another. The only shared code is keymanager.Base (Call, Classify and
// the DCR mapping helpers), which is the HTTP plumbing every driver uses.
//
// The keycloak driver is deliberately NOT registered. It is written, and was verified against
// Keycloak 26.7.4 upstream, but is left out of the registry, so "keycloak" is not a type this build
// accepts and does not appear among the type options. Re-enable it by adding, in keycloak.go,
//
//	func init() { keymanager.Register(keycloakType, keycloakLabel, newKeycloak) }
//
// Nothing else has to change. A Keycloak instance can still be used in the meantime through the
// custom driver, which speaks the same RFC 7591/7592 protocol. Keycloak's rotation of the
// registration access token on every call needs nothing from either driver: the caller stores the
// registration each call returns, whichever driver made it.
package drivers

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/wso2/agent-manager/agent-manager-service/clients/keymanager"
)

// tokenTypeMember is the WSO2 Identity Server and Asgardeo DCR member that chooses JWT or opaque
// access tokens.
const tokenTypeMember = "token_type_extension"

func opt(value, label string) keymanager.Option {
	return keymanager.Option{Value: value, Label: label}
}

// requiredWhen makes a property required only when property holds one of anyOf.
func requiredWhen(property string, anyOf ...string) *keymanager.RequiredWhen {
	return &keymanager.RequiredWhen{Property: property, AnyOf: anyOf}
}

// authenticatedRefusals are the answers a probe of the registration collection gets only once its
// credential is accepted.
var authenticatedRefusals = []int{http.StatusBadRequest, http.StatusNotFound, http.StatusMethodNotAllowed}

// confirmClientGone settles what a 401 on one client meant, for a key manager that answers an
// unknown client id with 401: the client is gone, or the provisioning credential was refused. Only
// the second leaves a live client behind when a delete is taken as done, so the credential is tried
// against the registration collection, where a 401 can only be about the credential. err stands only
// when that answer shows the credential got through: a success, or a refusal of the request itself
// after it was authenticated (a 400 from a collection that wants a query, such as WSO2 Identity
// Server's client_name, or a 404 or 405 from a server with no list operation). Any other answer, a
// redirect included, or none proves nothing about the client, so the probe's own failure is returned.
func confirmClientGone(ctx context.Context, b *keymanager.Base, err error) error {
	var callErr *keymanager.CallError
	// A 401 from fetching the platform's own token means the request about the client was never
	// sent: there is nothing to settle, and a probe would only fetch the token again.
	if !errors.As(err, &callErr) || callErr.UpstreamStatus != http.StatusUnauthorized || callErr.CredentialFetch {
		return err
	}
	_, probeErr := b.Call(ctx, http.MethodGet, b.RegistrationEndpoint, nil, []int{http.StatusOK}, nil)
	var probe *keymanager.CallError
	// A probe that failed while getting the platform's token never reached the collection, whatever
	// the token endpoint's status.
	if probeErr == nil || (errors.As(probeErr, &probe) && !probe.CredentialFetch &&
		slices.Contains(authenticatedRefusals, probe.UpstreamStatus)) {
		return err
	}
	return probeErr
}
