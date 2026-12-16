// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs licenses this file to you under the Apache License,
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

package audit

import (
	"context"

	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
)

// Causes of a change to a running agent made by work other than the agent's
// own request: a reconciler, or work a request started and then detached from.
// A record of such a change carries one of these, so a reader can tell why the
// agent restarted without finding the code that did it.
const (
	// CauseRequest is the default inside a request: the change is part of the
	// operation named by the record's requestMethod and requestPath.
	CauseRequest = "request"
	// CauseUnattributed is the default outside a request. A record carrying it
	// is work nobody annotated, which is itself worth finding.
	CauseUnattributed = "unattributed"

	CauseIdentityProvisioned    = "identity-provisioned"
	CauseIdentityReconciled     = "identity-reconciled"
	CauseIdentitySecretRotated  = "identity-secret-rotated"
	CauseMCPServerUpdated       = "mcp-server-updated"
	CauseGatewayAssigned        = "gateway-assigned"
	CauseRuntimeClassReconciled = "runtime-class-reconciled"
)

// SystemActorService is this service acting on its own account, for work no
// more specific component claimed.
const SystemActorService = "system:agent-manager-service"

type (
	causeKey  struct{}
	workerKey struct{}
)

type cause struct {
	cause string
	name  string
}

type worker struct {
	actorID    string
	onBehalfOf string
}

// WithCause returns ctx annotated with why the work it carries is being done,
// and the name of what caused it: the MCP server that was updated, the gateway
// that was assigned. name may be empty.
//
// An existing cause is kept. Work nests — an MCP server update reconciles each
// bound agent's identity, which writes its variables — and the record should
// name the change someone made, not the step that carried it out.
func WithCause(ctx context.Context, c, name string) context.Context {
	if c == "" {
		return ctx
	}
	if _, ok := ctx.Value(causeKey{}).(cause); ok {
		return ctx
	}
	return context.WithValue(ctx, causeKey{}, cause{cause: c, name: name})
}

// CauseFrom returns the cause annotated on ctx. With none, it is CauseRequest
// inside a request and CauseUnattributed outside one, and name is empty.
func CauseFrom(ctx context.Context) (c, name string) {
	if v, ok := ctx.Value(causeKey{}).(cause); ok {
		return v.cause, v.name
	}
	if _, ok := SourceFromContext(ctx); ok {
		return CauseRequest, ""
	}
	return CauseUnattributed, ""
}

// WithWorker returns ctx annotated with the background component doing the
// work on it, as a system actor id ("system:<component>"), and the user who
// asked for that work earlier, if known.
//
// It names the actor only for work no user request started: WorkerActor
// prefers the user's token when ctx carries one, because work a request
// started is that user's doing even after it detaches.
func WithWorker(ctx context.Context, actorID, onBehalfOf string) context.Context {
	if actorID == "" {
		return ctx
	}
	return context.WithValue(ctx, workerKey{}, worker{actorID: actorID, onBehalfOf: onBehalfOf})
}

// WorkerActor names the actor of a record written by work that may run with or
// without a request behind it. With a user token on ctx it changes nothing, so
// the record names the user. Otherwise it names the worker annotated with
// WithWorker, on the system surface, with the user it acts for. With no worker
// either, and no actor the surface already knows, it names this service, so
// the record never says "anonymous" for work the service chose to do.
func WorkerActor(ctx context.Context) Option {
	return func(e *Event) {
		if jwtassertion.GetTokenClaims(ctx) != nil {
			return
		}
		w, ok := ctx.Value(workerKey{}).(worker)
		if !ok {
			if e.ActorID != "" {
				return
			}
			w = worker{actorID: SystemActorService}
		}
		e.ActorType = ActorSystem
		e.ActorID = w.actorID
		e.Surface = SurfaceSystem
		if w.onBehalfOf != "" {
			e.OnBehalfOf = w.onBehalfOf
		}
	}
}
