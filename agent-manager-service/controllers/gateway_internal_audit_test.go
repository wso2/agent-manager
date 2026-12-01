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
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/services"
)

func withFreshGatewayAuthLimiter(t *testing.T) {
	t.Helper()
	orig := gatewayAuthLimiter
	gatewayAuthLimiter = &coalescer{window: time.Minute, seen: map[string]*coalesced{}}
	t.Cleanup(func() { gatewayAuthLimiter = orig })
}

func authFailureRequest(rec audit.Recorder, peer, forwardedFor string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/ws/gateways/connect", nil)
	r.RemoteAddr = peer + ":4242"
	if forwardedFor != "" {
		r.Header.Set("X-Forwarded-For", forwardedFor)
	}
	return r.WithContext(audit.WithRecorder(r.Context(), rec))
}

// A caller rotating the X-Forwarded-For entries it sets itself, left of the one the ingress appends, still shares
// one bucket, and the record's source is the address the ingress reported.
func TestRecordGatewayAuthFailure_CallerSetForwardedEntriesShareOneBucket(t *testing.T) {
	withFreshGatewayAuthLimiter(t)
	rec := &capturingRecorder{}

	for i := range 50 {
		recordGatewayAuthFailure(authFailureRequest(rec, "10.0.0.1", fmt.Sprintf("203.0.113.%d, 198.51.100.7", i)), "invalid-api-key", "")
	}

	require.Len(t, rec.events, 1)
	assert.Equal(t, "198.51.100.7", rec.events[0].SourceIP)
}

// Gateways reach the service through one ingress, so they share its peer address. Each still gets its own record,
// with its own address as the source.
func TestRecordGatewayAuthFailure_GatewaysBehindOneIngressAreKeptApart(t *testing.T) {
	withFreshGatewayAuthLimiter(t)
	rec := &capturingRecorder{}

	for _, gateway := range []string{"198.51.100.1", "198.51.100.2", "198.51.100.1"} {
		recordGatewayAuthFailure(authFailureRequest(rec, "10.0.0.1", gateway), "invalid-api-key", "")
	}

	require.Len(t, rec.events, 2)
	assert.Equal(t, "198.51.100.1", rec.events[0].SourceIP)
	assert.Equal(t, "198.51.100.2", rec.events[1].SourceIP)
}

// Without an X-Forwarded-For entry from the ingress, the source is the connection's peer.
func TestRecordGatewayAuthFailure_FallsBackToPeer(t *testing.T) {
	withFreshGatewayAuthLimiter(t)
	rec := &capturingRecorder{}

	recordGatewayAuthFailure(authFailureRequest(rec, "10.0.0.1", ""), "invalid-api-key", "")

	require.Len(t, rec.events, 1)
	assert.Equal(t, "10.0.0.1", rec.events[0].SourceIP)
}

func TestCoalescer_ReportsSuppressedRepeats(t *testing.T) {
	c := &coalescer{window: time.Minute, seen: map[string]*coalesced{}}
	emit, _ := c.allow("k")
	require.True(t, emit)
	for range 3 {
		emit, _ = c.allow("k")
		require.False(t, emit)
	}
	c.seen["k"].at = time.Now().Add(-2 * time.Minute)

	emit, suppressed := c.allow("k")

	assert.True(t, emit)
	assert.Equal(t, 3, suppressed)
	emit, _ = c.allow("k")
	assert.False(t, emit, "a fresh window suppresses again")
}

// A window rolling over for one peer runs the sweep on that peer's own record; its count must survive it.
func TestCoalescer_ReportsSuppressedRepeatsWhenTheSweepRuns(t *testing.T) {
	c := &coalescer{window: time.Minute, seen: map[string]*coalesced{}}
	emit, _ := c.allow("k")
	require.True(t, emit)
	for range 3 {
		emit, _ = c.allow("k")
		require.False(t, emit)
	}
	c.seen["k"].at = time.Now().Add(-2 * time.Minute)
	c.lastSweep = time.Now().Add(-2 * time.Minute)

	emit, suppressed := c.allow("k")

	assert.True(t, emit)
	assert.Equal(t, 3, suppressed)
}

// Another peer's record running the sweep keeps a key with unreported repeats for one more window.
func TestCoalescer_SweepKeepsUnreportedRepeatsForAnotherWindow(t *testing.T) {
	c := &coalescer{window: time.Minute, seen: map[string]*coalesced{}}
	c.allow("busy")
	c.allow("busy")
	c.allow("stale")
	c.allow("stale")
	c.seen["busy"].at = time.Now().Add(-90 * time.Second)
	c.seen["stale"].at = time.Now().Add(-3 * time.Minute)
	c.lastSweep = time.Now().Add(-2 * time.Minute)

	c.allow("other")

	assert.Contains(t, c.seen, "busy")
	assert.NotContains(t, c.seen, "stale")
	emit, suppressed := c.allow("busy")
	assert.True(t, emit)
	assert.Equal(t, 1, suppressed)
}

func TestCoalescer_SweepsExpiredKeys(t *testing.T) {
	c := &coalescer{window: time.Minute, seen: map[string]*coalesced{}}
	c.allow("old")
	c.allow("recent")
	c.seen["old"].at = time.Now().Add(-2 * time.Minute)
	c.lastSweep = time.Now().Add(-2 * time.Minute)

	c.allow("new")

	assert.NotContains(t, c.seen, "old")
	assert.Contains(t, c.seen, "recent")
	assert.Contains(t, c.seen, "new")
}

// A gateway reconnecting from new source ports is still one peer.
func TestRecordGatewayAuthFailure_IgnoresSourcePort(t *testing.T) {
	withFreshGatewayAuthLimiter(t)
	rec := &capturingRecorder{}
	for _, port := range []string{"4242", "4243"} {
		r := authFailureRequest(rec, "10.0.0.1", "")
		r.RemoteAddr = "10.0.0.1:" + port
		recordGatewayAuthFailure(r, "invalid-api-key", "")
	}

	assert.Len(t, rec.events, 1)
}

func TestRecordGatewayAuthFailure_ReportsSuppressedCount(t *testing.T) {
	withFreshGatewayAuthLimiter(t)
	rec := &capturingRecorder{}
	for range 2 {
		recordGatewayAuthFailure(authFailureRequest(rec, "10.0.0.1", ""), "invalid-api-key", "")
	}
	gatewayAuthLimiter.seen["10.0.0.1|invalid-api-key"].at = time.Now().Add(-2 * time.Minute)

	recordGatewayAuthFailure(authFailureRequest(rec, "10.0.0.1", ""), "invalid-api-key", "")

	require.Len(t, rec.events, 2)
	assert.NotContains(t, rec.events[0].Details, "suppressedCount")
	assert.Equal(t, 1, rec.events[1].Details["suppressedCount"])
}

func TestAuthenticateGateway_RejectsMissingAndInvalidKeys(t *testing.T) {
	c := &gatewayInternalController{gatewayService: &services.PlatformGatewayService{}}
	for reason, key := range map[string]string{"missing-api-key": "", "invalid-api-key": "not-a-key"} {
		t.Run(reason, func(t *testing.T) {
			withFreshGatewayAuthLimiter(t)
			rec := &capturingRecorder{}
			r := authFailureRequest(rec, "10.0.0.1", "")
			if key != "" {
				r.Header.Set("api-key", key)
			}
			w := httptest.NewRecorder()

			_, ok := c.authenticateGateway(w, r, "internal-read")

			assert.False(t, ok)
			assert.Equal(t, http.StatusUnauthorized, w.Code)
			require.Len(t, rec.events, 1)
			assert.Equal(t, reason, rec.events[0].Details["reason"])
			assert.Equal(t, key != "", rec.events[0].Details["authHeader"])
		})
	}
}

func TestCoalescer_BoundsKeys(t *testing.T) {
	c := &coalescer{window: time.Minute, seen: map[string]*coalesced{}}
	for i := range maxCoalescedKeys {
		c.allow(strconv.Itoa(i))
	}

	emit, _ := c.allow("one-more")

	assert.False(t, emit)
	assert.Len(t, c.seen, maxCoalescedKeys)
}

func TestConnect_RecordsRejectedKeys(t *testing.T) {
	ctrl := &websocketController{gatewayService: &services.PlatformGatewayService{}}
	for reason, key := range map[string]string{"missing-api-key": "", "invalid-api-key": "not-a-key"} {
		t.Run(reason, func(t *testing.T) {
			withFreshGatewayAuthLimiter(t)
			rec := &capturingRecorder{}
			r := authFailureRequest(rec, "10.0.0.1", "")
			if key != "" {
				r.Header.Set("api-key", key)
			}
			w := httptest.NewRecorder()

			ctrl.Connect(w, r)

			assert.Equal(t, http.StatusUnauthorized, w.Code)
			require.Len(t, rec.events, 1)
			assert.Equal(t, audit.ActionAuthnFailure, rec.events[0].Action)
			assert.Equal(t, reason, rec.events[0].Details["reason"])
			assert.Equal(t, key != "", rec.events[0].Details["authHeader"])
		})
	}
}

// Header entries the caller sets, left of the one the ingress appends, and X-Real-IP never let one client record a
// failure twice in a window.
func FuzzRecordGatewayAuthFailure_ForwardedHeaders(f *testing.F) {
	f.Add("203.0.113.1", "198.51.100.1", "203.0.113.2, 10.0.0.1", "")
	f.Fuzz(func(t *testing.T, xff1, xri1, xff2, xri2 string) {
		withFreshGatewayAuthLimiter(t)
		rec := &capturingRecorder{}
		for _, h := range [][2]string{{xff1, xri1}, {xff2, xri2}} {
			r := authFailureRequest(rec, "10.0.0.1", "")
			r.Header.Set("X-Forwarded-For", h[0]+", 198.51.100.7")
			r.Header.Set("X-Real-IP", h[1])
			recordGatewayAuthFailure(r, "invalid-api-key", "")
		}
		if len(rec.events) != 1 {
			t.Fatalf("recorded %d failures from one client", len(rec.events))
		}
		if got := rec.events[0].SourceIP; got != "198.51.100.7" {
			t.Fatalf("source = %q, want the ingress-reported 198.51.100.7", got)
		}
	})
}
