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

package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// KeySigner answers the channel's key.sign messages: it signs each span key or gateway key and sends it back sealed to the request's seal key. It also carries out key.cancel messages. No key is logged.
type KeySigner struct {
	channel *Channel
	signer  *Signer
	orgs    *Orgs
	log     *slog.Logger
}

// NewKeySigner signs with signer and answers on channel.
func NewKeySigner(channel *Channel, signer *Signer, log *slog.Logger) *KeySigner {
	return &KeySigner{channel: channel, signer: signer, log: log}
}

// ServeOnly has k sign keys only for the organizations the plane serves; it cancels keys for any.
func (k *KeySigner) ServeOnly(orgs *Orgs) *KeySigner {
	k.orgs = orgs
	return k
}

// Register has the channel hand k its key.sign and key.cancel messages on one worker, in the order they came, so a cancel never overtakes the sign of its key.
func (k *KeySigner) Register() {
	k.channel.HandleInOrder(k.handle, obsproto.KindKeySign, obsproto.KindKeyCancel)
}

// handle passes a key.cancel message to Cancel and a key.sign message to Sign.
func (k *KeySigner) handle(ctx context.Context, msg obsproto.Message) error {
	if msg.Kind == obsproto.KindKeyCancel {
		return k.Cancel(ctx, msg)
	}
	return k.Sign(ctx, msg)
}

// Sign handles one key.sign message; a request it can't answer is skipped, since its call gives up and is made again.
func (k *KeySigner) Sign(ctx context.Context, msg obsproto.Message) error {
	var ask obsproto.KeySign
	if err := json.Unmarshal(msg.Body, &ask); err != nil {
		k.log.Warn("observability-controller: skipped a key request that is not readable", "request", msg.ID, "error", err)
		return nil
	}
	if msg.ID == "" {
		k.log.Warn("observability-controller: skipped a key request with no ID")
		return nil
	}
	log := k.log.With("request", msg.ID, "kind", ask.Kind, "org", ask.OrgID)
	if k.orgs != nil && !k.orgs.Serves(ask.OrgID) {
		log.Warn("observability-controller: refused a key request for an organization this plane doesn't serve")
		return nil
	}
	var key string
	var err error
	switch ask.Kind {
	case obsproto.KeyKindAgent:
		log = log.With("agent", ask.AgentID)
		key, err = k.signer.SignAgentKey(AgentKey{
			OrgID: ask.OrgID, ProjectID: ask.ProjectID, AgentID: ask.AgentID, EnvironmentID: ask.EnvironmentID,
			Organization: ask.Organization, Project: ask.Project, Agent: ask.Agent,
		}, time.Duration(ask.LifetimeSeconds)*time.Second)
	case obsproto.KeyKindGateway:
		log = log.With("gateway", ask.GatewayID)
		key, err = k.signer.SignGatewayKey(ctx, GatewayKey{ID: msg.ID, OrgID: ask.OrgID, GatewayID: ask.GatewayID})
	default:
		log.Warn("observability-controller: skipped a key request of an unknown kind")
		return nil
	}
	if err != nil {
		log.Warn("observability-controller: refused a key request", "error", err)
		return nil
	}
	sealed, err := obsproto.Seal(ask.SealKey, msg.ID, []byte(key))
	if err != nil {
		log.Warn("observability-controller: sealing a key failed", "error", err)
		return nil
	}
	if err := k.channel.Send(obsproto.KindKeySigned, obsproto.KeySigned{ID: msg.ID, SealedKey: sealed}); err != nil {
		log.Warn("observability-controller: returning a key failed", "error", err)
		return nil
	}
	log.Info("observability-controller: signed a key")
	return nil
}

// Cancel handles one key.cancel message: it removes the public halves of the gateway keys it names, so they no longer
// verify: a key, a gateway's, or all the organization's, as when it leaves the plane. It takes a cancel for any
// organization, served or not. A failure has it tried again.
func (k *KeySigner) Cancel(ctx context.Context, msg obsproto.Message) error {
	var c obsproto.KeyCancel
	if err := json.Unmarshal(msg.Body, &c); err != nil {
		k.log.Warn("observability-controller: skipped a gateway key cancel that is not readable", "message", msg.ID, "error", err)
		return nil
	}
	if c.OrgID == "" || (c.GatewayID == "" && c.KeyID != "") {
		k.log.Warn("observability-controller: skipped a gateway key cancel that names no organization, or a key and no gateway", "message", msg.ID)
		return nil
	}
	n, err := k.signer.CancelGatewayKeys(ctx, c.OrgID, c.GatewayID, c.KeyID)
	if err != nil {
		return fmt.Errorf("cancelling gateway keys: %w", err)
	}
	k.log.Info("observability-controller: cancelled gateway keys", "message", msg.ID, "org", c.OrgID, "gateway", c.GatewayID,
		"key", c.KeyID, "removed", n)
	return nil
}
