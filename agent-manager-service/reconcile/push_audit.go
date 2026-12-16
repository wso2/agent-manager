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

package reconcile

import (
	"context"
	"sync"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
)

// systemActorGatewayReconciler is the actor of a push the reconcile worker made with no request behind it.
const systemActorGatewayReconciler = "system:gateway-reconciler"

// pushAuditWindow is how long repeats of one push record are folded into the next one. A render that keeps failing
// is retried with backoff for as long as its attempt budget lasts, and the drift check re-pushes a row a gateway keeps
// losing; without this each attempt would be a record.
const pushAuditWindow = 10 * time.Minute

// pushAuditForget is how long a folded count waits for the next record of its key before it is dropped, so a key that
// never records again does not hold memory forever. The recorded count is therefore a floor.
const pushAuditForget = 6 * pushAuditWindow

// What a push did, as recorded in gateway:push-config's operation detail.
const (
	pushOperationDeploy   = "deploy"
	pushOperationUndeploy = "undeploy"
)

// renderOutcomeNames are the renderOutcome values recorded for a render that wrote no deployment.
var renderOutcomeNames = map[repositories.RenderOutcomeKind]string{
	repositories.RenderWaiting: "waiting",
	repositories.RenderRetry:   "retry",
	repositories.RenderGiveUp:  "give-up",
}

// pushRecord is one push of an artifact to a gateway, or one failed attempt at it.
type pushRecord struct {
	claim     models.ClaimedRender
	operation string
	// outcome is set for a render that wrote no deployment and recorded what became of it.
	outcome *repositories.RenderOutcome
	err     error
}

// outcomeName is the render outcome a record reports: pushed, write-failed for a render whose write-back failed
// (nothing reached the gateway, and the row is retried when its lease runs out), or what the render queue recorded.
func (r pushRecord) outcomeName() string {
	switch {
	case r.outcome != nil:
		return renderOutcomeNames[r.outcome.Outcome]
	case r.err != nil:
		return "write-failed"
	default:
		return "pushed"
	}
}

// recordPush records that config for an artifact was pushed to a gateway, or that a render failed to produce it. The
// record's resource is the gateway; its details name the artifact, by kind, id and handle, and whether it was a
// deploy or an undeploy. The rendered config itself holds upstream credentials and never reaches the record.
//
// Repeats of the same gateway, artifact, operation and outcome within pushAuditWindow are folded: the first is
// recorded, the rest are counted, and the count rides on the next record of that key as repeatCount. A retry loop
// then costs one record per window, not one per attempt.
//
// The worker renders with no request behind it, so its records name it as a system actor. A render a request runs
// inline keeps the request's actor and route. Either way the record is ancillary, since inside a request the route's
// own record describes the operation, and fail-open: the push has already happened.
func (c *Core) recordPush(ctx context.Context, r pushRecord) {
	outcome := r.outcomeName()
	key := r.claim.GatewayUUID.String() + "|" + r.claim.ArtifactUUID.String() + "|" + r.operation + "|" + outcome
	allowed, repeats := c.pushes.allow(key, c.now())
	if !allowed {
		return
	}

	gatewayName := c.gatewayName(r.claim.GatewayUUID.String())
	opts := []audit.Option{
		audit.Org(r.claim.OUID),
		audit.ResourceNamed(audit.ResourceGateway, r.claim.GatewayUUID.String(), gatewayName),
		audit.Detail("artifactKind", r.claim.Kind),
		audit.Detail("artifactId", r.claim.ArtifactUUID.String()),
		audit.Detail("artifactName", r.claim.Handle),
		audit.Detail("operation", r.operation),
		audit.Result(r.err),
	}
	if outcome != "pushed" {
		opts = append(opts,
			audit.Detail("renderOutcome", outcome),
			audit.Detail("attempt", r.claim.AttemptCount+1),
		)
		if r.outcome != nil && r.outcome.Outcome == repositories.RenderGiveUp {
			// The owed deploy is dropped: the gateway keeps its old config until someone acts.
			opts = append(opts, audit.SeverityOpt(audit.SeverityWarning))
		}
	}
	if gatewayName != "" {
		opts = append(opts, audit.Detail("gatewayName", gatewayName))
	}
	if repeats > 0 {
		opts = append(opts, audit.Detail("repeatCount", repeats))
	}
	if _, inRequest := audit.SourceFromContext(ctx); !inRequest {
		opts = append(opts,
			audit.Actor(audit.ActorSystem, systemActorGatewayReconciler, ""),
			audit.SurfaceOpt(audit.SurfaceSystem),
		)
	}
	audit.RecordAncillary(ctx, audit.ActionGatewayPushConfig, opts...)
}

// gatewayName is the gateway's name for its record, or empty when the core has no gateway store or the read fails: a
// push is recorded by the gateway's id either way.
func (c *Core) gatewayName(gatewayID string) string {
	if c.gateways == nil {
		return ""
	}
	gateway, err := c.gateways.GetByUUID(gatewayID)
	if err != nil || gateway == nil {
		return ""
	}
	return gateway.Name
}

// pushCoalescer folds repeats of a key within a window.
type pushCoalescer struct {
	mu        sync.Mutex
	window    time.Duration
	seen      map[string]*pushWindow
	lastSweep time.Time
}

type pushWindow struct {
	started    time.Time
	suppressed int
}

func newPushCoalescer(window time.Duration) *pushCoalescer {
	return &pushCoalescer{window: window, seen: map[string]*pushWindow{}}
}

// allow reports whether the key is recorded now and, when it is, how many of its repeats were folded since its last
// record. A key last recorded a window or more ago starts a new window.
func (c *pushCoalescer) allow(key string, now time.Time) (bool, int) {
	c.mu.Lock()
	defer c.mu.Unlock()

	// Bound the map, at most once per window: drop windows that ended with nothing folded, and folded counts no
	// record of their key has carried for pushAuditForget. A window that folded repeats is kept until then, so its
	// count reaches the next record of that key.
	if now.Sub(c.lastSweep) >= c.window {
		c.lastSweep = now
		for k, w := range c.seen {
			age := now.Sub(w.started)
			if (age >= c.window && w.suppressed == 0) || age >= pushAuditForget {
				delete(c.seen, k)
			}
		}
	}

	w, ok := c.seen[key]
	if ok && now.Sub(w.started) < c.window {
		w.suppressed++
		return false, 0
	}
	repeats := 0
	if ok {
		repeats = w.suppressed
	}
	c.seen[key] = &pushWindow{started: now}
	return true, repeats
}
