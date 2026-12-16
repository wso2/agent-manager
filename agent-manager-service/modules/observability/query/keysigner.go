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

package query

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// KeySigner answers the channel's key.sign messages: it signs each key and sends it back sealed to the request's seal key. The key is never logged.
type KeySigner struct {
	channel *Channel
	signer  *Signer
	log     *slog.Logger
}

// NewKeySigner signs with signer and answers on channel.
func NewKeySigner(channel *Channel, signer *Signer, log *slog.Logger) *KeySigner {
	return &KeySigner{channel: channel, signer: signer, log: log}
}

// Sign handles one key.sign message; a request it can't answer is skipped, since its call gives up and is made again.
func (k *KeySigner) Sign(_ context.Context, msg obsproto.Message) error {
	var ask obsproto.KeySign
	if err := json.Unmarshal(msg.Body, &ask); err != nil {
		k.log.Warn("observability-query: skipped a key request that is not readable", "request", msg.ID, "error", err)
		return nil
	}
	if msg.ID == "" {
		k.log.Warn("observability-query: skipped a key request with no ID")
		return nil
	}
	log := k.log.With("request", msg.ID, "org", ask.OrgID, "agent", ask.AgentID)
	if ask.Kind != obsproto.KeyKindAgent {
		log.Warn("observability-query: skipped a key request of an unknown kind", "kind", ask.Kind)
		return nil
	}
	key, err := k.signer.SignAgentKey(AgentKey{
		OrgID: ask.OrgID, ProjectID: ask.ProjectID, AgentID: ask.AgentID, EnvironmentID: ask.EnvironmentID,
		Organization: ask.Organization, Project: ask.Project, Agent: ask.Agent,
	}, time.Duration(ask.LifetimeSeconds)*time.Second)
	if err != nil {
		log.Warn("observability-query: refused a key request", "error", err)
		return nil
	}
	sealed, err := obsproto.Seal(ask.SealKey, msg.ID, []byte(key))
	if err != nil {
		log.Warn("observability-query: sealing a span key failed", "error", err)
		return nil
	}
	if err := k.channel.Send(obsproto.KindKeySigned, obsproto.KeySigned{ID: msg.ID, SealedKey: sealed}); err != nil {
		log.Warn("observability-query: returning a span key failed", "error", err)
		return nil
	}
	log.Info("observability-query: signed a span key")
	return nil
}
