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
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
)

func TestCauseFrom(t *testing.T) {
	t.Run("outside a request with no cause it is unattributed", func(t *testing.T) {
		c, name := CauseFrom(context.Background())
		if c != CauseUnattributed || name != "" {
			t.Errorf("CauseFrom = (%q, %q), want (%q, \"\")", c, name, CauseUnattributed)
		}
	})

	t.Run("inside a request with no cause it is the request", func(t *testing.T) {
		ctx := WithSource(context.Background(), Source{Surface: SurfaceAPI, Method: "PUT", Pattern: "/x"})
		if c, _ := CauseFrom(ctx); c != CauseRequest {
			t.Errorf("CauseFrom = %q, want %q", c, CauseRequest)
		}
	})

	t.Run("an annotated cause and name are returned", func(t *testing.T) {
		ctx := WithCause(context.Background(), CauseGatewayAssigned, "egress-1")
		if c, name := CauseFrom(ctx); c != CauseGatewayAssigned || name != "egress-1" {
			t.Errorf("CauseFrom = (%q, %q), want (%q, %q)", c, name, CauseGatewayAssigned, "egress-1")
		}
	})

	t.Run("the outer cause wins over a nested one", func(t *testing.T) {
		ctx := WithCause(context.Background(), CauseMCPServerUpdated, "weather")
		ctx = WithCause(ctx, CauseIdentityProvisioned, "")
		if c, name := CauseFrom(ctx); c != CauseMCPServerUpdated || name != "weather" {
			t.Errorf("CauseFrom = (%q, %q), want the MCP server update", c, name)
		}
	})

	t.Run("an empty cause is ignored", func(t *testing.T) {
		ctx := WithCause(context.Background(), "", "x")
		ctx = WithCause(ctx, CauseIdentityReconciled, "")
		if c, _ := CauseFrom(ctx); c != CauseIdentityReconciled {
			t.Errorf("CauseFrom = %q, want %q", c, CauseIdentityReconciled)
		}
	})
}

func TestWorkerActor(t *testing.T) {
	t.Run("work a user's request started names the user", func(t *testing.T) {
		ctx := jwtassertion.ContextWithTokenClaims(context.Background(), &jwtassertion.TokenClaims{Sub: "user-1"})
		ctx = WithWorker(ctx, "system:agent-thunder-reconciler", "user-0")
		e := BuildEvent(ctx, ActionAgentRestart, WorkerActor(ctx))
		if e.ActorType != ActorUser || e.ActorID != "user-1" || e.OnBehalfOf != "" {
			t.Errorf("actor = %s %q onBehalfOf %q, want the user and no delegation", e.ActorType, e.ActorID, e.OnBehalfOf)
		}
	})

	t.Run("work with no request names the worker and the user it acts for", func(t *testing.T) {
		ctx := WithWorker(context.Background(), "system:agent-thunder-reconciler", "user-0")
		e := BuildEvent(ctx, ActionAgentRestart, WorkerActor(ctx))
		if e.ActorType != ActorSystem || e.ActorID != "system:agent-thunder-reconciler" {
			t.Errorf("actor = %s %q, want the reconciler", e.ActorType, e.ActorID)
		}
		if e.OnBehalfOf != "user-0" {
			t.Errorf("onBehalfOf = %q, want user-0", e.OnBehalfOf)
		}
		if e.Surface != SurfaceSystem {
			t.Errorf("surface = %q, want system", e.Surface)
		}
	})

	t.Run("unclaimed work with no request names this service", func(t *testing.T) {
		ctx := context.Background()
		e := BuildEvent(ctx, ActionAgentRestart, WorkerActor(ctx))
		if e.ActorType != ActorSystem || e.ActorID != SystemActorService {
			t.Errorf("actor = %s %q, want %q", e.ActorType, e.ActorID, SystemActorService)
		}
	})

	t.Run("an actor the surface already knows is kept", func(t *testing.T) {
		ctx := WithSource(context.Background(), Source{Surface: SurfaceInternal, ActorType: ActorGateway, ActorID: "gw-1"})
		e := BuildEvent(ctx, ActionAgentRestart, WorkerActor(ctx))
		if e.ActorType != ActorGateway || e.ActorID != "gw-1" || e.Surface != SurfaceInternal {
			t.Errorf("actor = %s %q on %s, want the gateway on the internal surface", e.ActorType, e.ActorID, e.Surface)
		}
	})
}
