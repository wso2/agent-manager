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
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/clients/keymanager"
)

// provision is a key manager whose OAuth applications are created somewhere else.
//
// The developer makes the client by hand at the identity server and pastes its client id here; the
// platform records that id and associates it with an application, but never created the client and
// never manages it. WSO2 API Manager calls the same idea "provisioning out-of-band OAuth2 clients".
// It is also what a key manager with no registration endpoint or provisioning credential becomes.
//
// The four key operations divide on one question: does the platform own this client?
//
//	CreateKey  records the pasted id. No call goes anywhere.
//	GetKey     answers from what was recorded. There is nothing to read back: RFC 7592 read
//	           requires a registration this platform never made.
//	UpdateKey  refuses (unsupported_operation, inherited). The client's metadata lives at the key
//	           manager and is edited there.
//	DeleteKey  does nothing, deliberately; see the note on the method.
//
// RequestToken is inherited and works: it needs only the token endpoint, and the developer supplies
// the secret. That is the one call this driver makes, so its requester carries no credential of its
// own (keymanager.Anonymous).
type provision struct{ keymanager.Base }

const provisionType = "provision"

func init() {
	keymanager.Register(provisionType, "Provision", newProvision)
}

func newProvision(cfg keymanager.Config, request keymanager.Requester) keymanager.KeyManager {
	// The developer brings a client id; nothing is created here.
	return &provision{Base: keymanager.NewBase(provisionType, keymanager.KeyCreationProvide, cfg, request)}
}

// Properties is two properties, and they are the whole form: the key form builds itself from this
// list, so there is no second code path in a UI for this kind of key manager. client_name is the
// RFC 7591 member every driver uses, so a key's display name reads from one place whatever created
// it; consumerKey is the client id, named as the API Portal names it. Nothing is sent anywhere for this driver; it is stored so the key is recognisable.
func (d *provision) Properties() []keymanager.Property {
	return []keymanager.Property{
		{
			Name: "client_name", Label: "Name", Type: keymanager.PropertyTypeString, Required: true,
			Description: "What to call this key in the platform. Not sent anywhere — the client is already named at the identity provider.",
		},
		{
			Name: "consumerKey", Label: "Consumer Key", Type: keymanager.PropertyTypeString, Required: true,
			Description: "The client id of an application you already created in this identity provider.",
		},
	}
}

// CreateKey records a client that already exists. Nothing is registered and nothing is dialled. The
// secret is deliberately absent from the result: the platform never sees it, and token generation
// asks for it per request instead of storing it.
func (d *provision) CreateKey(_ context.Context, properties map[string]any) (*keymanager.Key, error) {
	consumerKey, _ := properties["consumerKey"].(string)
	consumerKey = strings.TrimSpace(consumerKey)
	if consumerKey == "" {
		// Caller input, so "rejected" (400), not unsupported_operation (409), which would say this key
		// manager cannot do the operation at all. It can: the request did not carry the client id it
		// needs. The property is declared in Properties, but an API schema cannot require it, because
		// properties is an open bag shared by every driver.
		return nil, &keymanager.CallError{
			Reason: keymanager.ReasonRejected,
			Detail: provisionType + `: CreateKey requires a non-empty "consumerKey" property`,
		}
	}
	return d.ToKey(properties, map[string]any{"client_id": consumerKey}), nil
}

// GetKey answers from the platform's own record. Overridden rather than left to refuse, because
// "read" means two things here and only one is impossible: the platform cannot read the client back
// from the key manager, but it can report what it stored. Refusing would leave a developer unable to
// open a key they can see in a list.
func (d *provision) GetKey(_ context.Context, consumerKey string, _ *keymanager.Registration) (*keymanager.Key, error) {
	// The consumer key is the one property the platform holds for such a client; the caller adds the
	// name it records, so the edit page opens with both.
	return d.ToKey(map[string]any{"consumerKey": consumerKey}, map[string]any{"client_id": consumerKey}), nil
}

// DeleteKey deliberately does nothing. The caller removes the platform's record after this returns;
// this is the step that would have deleted the client upstream, and must not: someone else created
// that client and other systems may depend on it.
//
// This is safe only because a key manager's type is fixed at creation: a key recorded here can never
// later be operated on by a driver that would issue a real delete. If that rule is ever relaxed, this
// stops being sufficient and the decision has to move onto the key itself.
func (d *provision) DeleteKey(context.Context, string, *keymanager.Registration) error {
	return nil
}
