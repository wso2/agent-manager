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
	"errors"
	"log/slog"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/observability/obsproto"
)

// keyLeaseInterval is how often the key signer asks for key requests.
const keyLeaseInterval = time.Second

// KeySigner signs the span keys and gateway keys callers wait for: it leases
// the key requests amp-api holds, signs each key, seals it to the request's
// seal key, which only the waiting call can open, and returns it. It also
// carries out the gateway key cancels amp-api holds. No key is logged.
type KeySigner struct {
	session *Session
	signer  *Signer
	log     *slog.Logger
	now     func() time.Time
}

// NewKeySigner signs with signer the key requests session leases.
func NewKeySigner(session *Session, signer *Signer, log *slog.Logger) *KeySigner {
	return &KeySigner{session: session, signer: signer, log: log, now: time.Now}
}

// Run leases and answers key requests about once a second until ctx ends.
func (k *KeySigner) Run(ctx context.Context) {
	t := time.NewTicker(keyLeaseInterval)
	defer t.Stop()
	for {
		if k.once(ctx) && ctx.Err() == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// once leases key requests and answers them; true when the lease was full,
// so more may be waiting.
func (k *KeySigner) once(ctx context.Context) bool {
	var lease obsproto.KeyLeaseResponse
	err := k.session.Call(ctx, obsproto.EndpointKeysLease, obsproto.LeaseRequest{Max: obsproto.MaxKeyLease}, &lease)
	if err != nil {
		if !errors.Is(err, errStandBy) && ctx.Err() == nil {
			k.log.Warn("observability-query: leasing key requests failed", "error", err)
		}
		return false
	}
	for _, task := range lease.Tasks {
		if ctx.Err() != nil {
			return false
		}
		k.answer(ctx, task)
	}
	return len(lease.Tasks) >= obsproto.MaxKeyLease
}

// answer signs, seals and returns one request's key, or cancels gateway
// keys and confirms it. A request whose lease has passed is skipped: another
// instance may hold it now. So is one of an organization this plane doesn't
// serve.
func (k *KeySigner) answer(ctx context.Context, task obsproto.KeyTask) {
	log := k.log.With("request", task.ID, "kind", task.Kind, "org", task.OrgID)
	if !task.LeaseExpires.After(k.now()) {
		log.Warn("observability-query: skipped a key request whose lease had passed")
		return
	}
	if !k.session.Serves(task.OrgID) {
		log.Warn("observability-query: refused a key request of an organization this plane doesn't serve")
		return
	}
	var key string
	var err error
	switch task.Kind {
	case obsproto.KeyKindAgent:
		log = log.With("agent", task.AgentID)
		key, err = k.signer.SignAgentKey(AgentKey{
			OrgID: task.OrgID, ProjectID: task.ProjectID, AgentID: task.AgentID, EnvironmentID: task.EnvironmentID,
			Organization: task.Organization, Project: task.Project, Agent: task.Agent,
		}, time.Duration(task.LifetimeSeconds)*time.Second)
	case obsproto.KeyKindGateway:
		log = log.With("gateway", task.GatewayID)
		key, err = k.signer.SignGatewayKey(GatewayKey{ID: task.ID, OrgID: task.OrgID, GatewayID: task.GatewayID})
	case obsproto.KeyKindGatewayCancel:
		k.cancel(ctx, log.With("gateway", task.GatewayID, "key", task.KeyID), task)
		return
	default:
		log.Warn("observability-query: skipped a key request of an unknown kind")
		return
	}
	if err != nil {
		log.Warn("observability-query: refused a key request", "error", err)
		return
	}
	sealed, err := obsproto.Seal(task.SealKey, task.ID, []byte(key))
	if err != nil {
		log.Warn("observability-query: sealing a key failed", "error", err)
		return
	}
	done := obsproto.KeyDoneRequest{ID: task.ID, LeaseID: task.LeaseID, SealedKey: sealed}
	if err := k.session.Call(ctx, obsproto.EndpointKeysDone, done, nil); err != nil {
		log.Warn("observability-query: returning a key failed", "error", err)
		return
	}
	log.Info("observability-query: signed a key")
}

// cancel removes the public halves a gateway key cancel names and confirms
// it, so amp-api stops holding it.
func (k *KeySigner) cancel(ctx context.Context, log *slog.Logger, task obsproto.KeyTask) {
	n, err := k.signer.CancelGatewayKeys(task.OrgID, task.GatewayID, task.KeyID)
	if err != nil {
		log.Warn("observability-query: cancelling gateway keys failed", "error", err)
		return
	}
	done := obsproto.KeyDoneRequest{ID: task.ID, LeaseID: task.LeaseID}
	if err := k.session.Call(ctx, obsproto.EndpointKeysDone, done, nil); err != nil {
		log.Warn("observability-query: confirming a gateway key cancel failed", "error", err)
		return
	}
	log.Info("observability-query: cancelled gateway keys", "removed", n)
}
