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

package drivers

import (
	"context"
	"errors"
	"maps"
	"net/http"

	"github.com/wso2/agent-manager/agent-manager-service/clients/keymanager"
)

// tokenTypeMember is the WSO2 Identity Server and Asgardeo DCR member that chooses JWT or opaque
// access tokens.
const tokenTypeMember = "token_type_extension"

// pkcePlainMember is the WSO2 Identity Server and Asgardeo DCR member that also allows the "plain"
// PKCE code challenge method.
const pkcePlainMember = "ext_pkce_support_plain"

// The longest token lifetimes, in seconds, a key may ask for: a day for access and ID tokens, 90 days
// for refresh tokens.
const (
	maxTokenLifetime        = 86400
	maxRefreshTokenLifetime = 90 * 86400
)

// refusePlainPKCE turns off the "plain" PKCE method, which leaves the code verifier as guessable as
// an intercepted challenge (RFC 9700 §2.1.1): S256 is the only method a key gets. It is always sent,
// so an update also turns it off on a client that had it.
func refusePlainPKCE(body map[string]any) {
	body[pkcePlainMember] = false
}

func opt(value, label string) keymanager.Option {
	return keymanager.Option{Value: value, Label: label}
}

// requiredWhen makes a property required only when property holds one of anyOf.
func requiredWhen(property string, anyOf ...string) *keymanager.RequiredWhen {
	return &keymanager.RequiredWhen{Property: property, AnyOf: anyOf}
}

// clientNotProven reports a 401 on one client, to a read, an update or a delete, as unconfirmed.
// RFC 7592 §2 has a server answer a client that no longer exists with 401 (WSO2 Identity Server and
// Asgardeo do the same), but the same 401 answers a credential that may not manage that client:
// another owner's client, a provisioning credential changed since, or a token that expired before the
// request. Nothing the platform can ask settles which: a successful read of the registration
// collection proves only the credential, not that this client is gone. So the client is never
// reported gone on a 401, and its key is kept. A key manager administrator can still remove the
// record on purpose with keepClient.
func clientNotProven(err error) error {
	var callErr *keymanager.CallError
	if !errors.As(err, &callErr) || callErr.CredentialFetch || callErr.UpstreamStatus != http.StatusUnauthorized {
		return err
	}
	return unconfirmed(callErr)
}

// builtURLNotProven reports a 404 at a client URL the platform built, the key manager having returned
// none, as unconfirmed. Such a URL (<registration endpoint>/<client id>) is a guess: a server that
// registers clients without managing them (RFC 7591 without RFC 7592), ThunderID 1.0 among them,
// answers it with 404 while the client is live.
func builtURLNotProven(err error, registration *keymanager.Registration) error {
	var callErr *keymanager.CallError
	if !errors.As(err, &callErr) || callErr.CredentialFetch || callErr.UpstreamStatus != http.StatusNotFound {
		return err
	}
	if registration != nil && registration.ClientURI != "" {
		return err
	}
	return unconfirmed(callErr)
}

// replaceClient updates a client over RFC 7592 §2.2, where the update replaces the client's whole
// configuration and deletes any member it leaves out. It reads the client first and carries over the
// members the type does not declare, which only the identity server sets, so an edit here does not
// delete them; a declared member the update leaves out is cleared, as the form asked. The body
// carries the key's own client_id (§2.2), so properties cannot move the update onto another client.
// A registration access token the read rotated (§3) authorizes the update, and is returned when the
// update issues none, so it is stored.
func replaceClient(ctx context.Context, b *keymanager.Base, declared []keymanager.Property, target, consumerKey string, properties map[string]any, registration *keymanager.Registration) (*keymanager.Key, error) {
	current, err := b.Call(ctx, http.MethodGet, target, nil, []int{200}, registration)
	if err != nil {
		return nil, err
	}
	body := keymanager.WithoutResponseMembers(current)
	for _, p := range declared {
		delete(body, p.Name)
	}
	maps.Copy(body, keymanager.ToDcrBody(properties))
	body["client_id"] = consumerKey
	put := registration
	if rotated := b.ToKey(nil, current).Registration.AccessToken; registration != nil && rotated != "" && rotated != registration.AccessToken {
		next := *registration
		next.AccessToken = rotated
		put = &next
	}
	dcr, err := b.Call(ctx, http.MethodPut, target, body, []int{200}, put)
	if err != nil {
		return nil, err
	}
	key := b.ToKey(properties, dcr)
	if key.Registration.AccessToken == "" && put != registration {
		key.Registration.AccessToken = put.AccessToken
	}
	return key, nil
}

// unconfirmed is callErr reported as a client whose existence could not be confirmed.
func unconfirmed(callErr *keymanager.CallError) error {
	c := *callErr
	c.Reason = keymanager.ReasonClientUnconfirmed
	return &c
}

// deleteStatuses are the answers that confirm a client was deleted: 204, as RFC 7592 §2.3 specifies,
// and 200, which HTTP also gives a delete that was carried out (RFC 9110 §9.3.5). A 202 is not one:
// see deletePending.
var deleteStatuses = []int{http.StatusOK, http.StatusNoContent}

// deletePending reports a 202 to a delete as keymanager.ReasonDeletePending. A 202 only accepts the
// delete for later, and it may never be carried out, so the client may still be live. The key is then
// kept, and a later delete removes it once the key manager answers that the client is gone.
func deletePending(err error) error {
	var callErr *keymanager.CallError
	if !errors.As(err, &callErr) || callErr.CredentialFetch || callErr.UpstreamStatus != http.StatusAccepted {
		return err
	}
	c := *callErr
	c.Reason = keymanager.ReasonDeletePending
	return &c
}
