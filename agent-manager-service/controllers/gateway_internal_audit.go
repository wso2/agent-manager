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

package controllers

import (
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/logger"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// recordGatewayAuthFailure records a rejected gateway api-key.
//
// The internal server has no JWT middleware, so its authentication happens
// inside each handler and previously produced no event at all. That left a
// gateway-credential brute force with no signal anywhere: these keys grant
// access to every API key the gateway is entitled to sync.
//
// The presented key is never recorded, only whether one was supplied and why it
// was refused. Failures are rate-limited per client so a misconfigured gateway
// retrying in a loop cannot flood the trail. The client is the address the
// trusted proxies in front of the service report (gatewayClientAddr), which the
// caller cannot choose, and the record carries it as its source.
func recordGatewayAuthFailure(r *http.Request, reason, gatewayID string) {
	client := gatewayClientAddr(r)
	emit, suppressed := gatewayAuthLimiter.allow(client + "|" + reason)
	if !emit {
		return
	}

	opts := []audit.Option{
		audit.SourceIPOpt(client),
		audit.SurfaceOpt(audit.SurfaceInternal),
		audit.Actor(audit.ActorGateway, gatewayID, ""),
		audit.AuthMethod("api-key"),
		audit.OutcomeOpt(audit.OutcomeDeny),
		audit.Status(http.StatusUnauthorized),
		audit.Detail("reason", reason),
		audit.Detail("authHeader", r.Header.Get("api-key") != ""),
	}
	if suppressed > 0 {
		opts = append(opts, audit.Detail("suppressedCount", suppressed))
	}
	audit.RecordAncillary(r.Context(), audit.ActionAuthnFailure, opts...)
}

// gatewayClientAddr is the gateway's address behind the trusted proxies in front
// of the service. Gateways reach it through the OpenChoreo ingress, so the
// connection's peer is the ingress for every gateway.
func gatewayClientAddr(r *http.Request) string {
	hops := 1
	if cfg := config.GetConfig(); cfg != nil {
		hops = cfg.TrustedProxyHops
	}
	return utils.TrustedClientIP(r, hops)
}

// peerAddr is the host of the connection's remote address.
func peerAddr(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// gatewayAuthLimiter bounds how often an identical gateway auth failure is
// recorded. Gateways poll continuously, so one with a stale key would otherwise
// emit an event every few seconds indefinitely.
var gatewayAuthLimiter = &coalescer{window: time.Minute, seen: map[string]*coalesced{}}

// maxCoalescedKeys bounds the coalescer's memory. New keys past it are suppressed.
const maxCoalescedKeys = 10000

// coalescer suppresses repeats of the same key within a window.
//
// Used for the internal surface, where gateways poll on a timer: without it the
// bulk-sync reads and their failures would produce millions of near-identical
// records and bury everything else.
type coalescer struct {
	mu     sync.Mutex
	window time.Duration
	seen   map[string]*coalesced
	// lastSweep bounds map growth; a scan runs at most once per window.
	lastSweep time.Time
}

type coalesced struct {
	at         time.Time
	suppressed int
}

// allow reports whether this key should be recorded now, and how many repeats
// were suppressed since it last was.
func (c *coalescer) allow(key string) (bool, int) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := time.Now()
	if now.Sub(c.lastSweep) >= c.window {
		c.lastSweep = now
		for k, e := range c.seen {
			// The key being recorded is kept, so the repeats it suppressed are read below. Any other
			// key with unreported repeats is kept for one more window, so they ride on its next record.
			expiry := c.window
			if e.suppressed > 0 {
				expiry = 2 * c.window
			}
			if k != key && now.Sub(e.at) >= expiry {
				delete(c.seen, k)
			}
		}
	}

	e, ok := c.seen[key]
	switch {
	case ok && now.Sub(e.at) < c.window:
		e.suppressed++
		return false, 0
	case ok:
		suppressed := e.suppressed
		*e = coalesced{at: now}
		return true, suppressed
	case len(c.seen) >= maxCoalescedKeys:
		return false, 0
	}
	c.seen[key] = &coalesced{at: now}
	return true, 0
}

// authenticateGateway resolves the gateway behind an internal-API request.
//
// Every internal handler repeated this block; centralising it is what gives the
// rejection path a single place to be recorded. It writes the HTTP error itself
// and reports whether the caller may continue.
func (c *gatewayInternalController) authenticateGateway(
	w http.ResponseWriter,
	r *http.Request,
	operation string,
) (gatewayIdentity, bool) {
	log := logger.GetLogger(r.Context())
	clientIP := utils.ClientIP(r)

	apiKey := r.Header.Get("api-key")
	if apiKey == "" {
		log.Warn("Unauthorized access attempt - Missing API key", "ip", clientIP, "operation", operation)
		recordGatewayAuthFailure(r, "missing-api-key", "")
		http.Error(w, "API key is required. Provide 'api-key' header.", http.StatusUnauthorized)
		return gatewayIdentity{}, false
	}

	gateway, err := c.gatewayService.VerifyToken(r.Context(), apiKey)
	if err != nil {
		log.Warn("Authentication failed", "ip", clientIP, "operation", operation, "error", err)
		recordGatewayAuthFailure(r, "invalid-api-key", "")
		http.Error(w, "Invalid or expired API key", http.StatusUnauthorized)
		return gatewayIdentity{}, false
	}

	gatewayID := gateway.UUID.String()
	// Name the caller now that it is known. The coverage envelope is emitted
	// after the handler returns and coalesces per caller; until this point the
	// request carries only an address, which cannot tell two gateways apart.
	audit.IdentifyActor(r.Context(), audit.ActorGateway, gatewayID, "api-key")
	// And its organization: this surface has no org middleware, so without it the
	// envelope of every internal call (key sync, artifact reads, the traffic-log
	// relay) carries no org and the org-scoped audit API never returns it.
	audit.IdentifyOrg(r.Context(), gateway.OUID)

	return gatewayIdentity{ID: gatewayID, OUID: gateway.OUID, Hosting: gateway.Hosting}, true
}

// gatewayIdentity is the subset of an authenticated gateway the internal
// handlers and their audit records need.
type gatewayIdentity struct {
	ID   string
	OUID string
	// Hosting is models.GatewayHostingManaged or models.GatewayHostingSelfHosted.
	Hosting string
}
