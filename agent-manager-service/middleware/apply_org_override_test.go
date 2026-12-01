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

package middleware

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

// These tests install the process-wide OrgOverrideResolver, so none of them
// runs in parallel.

const (
	overrideTokenOUID    = "a5000000-0000-0000-0000-000000000001"
	overrideTokenHandle  = "admin-root"
	overrideTargetOUID   = "01900000-0000-7000-8000-0000000000b2"
	overrideTargetHandle = "org-b"
	overrideClientID     = "IPAAS_SERVICE"
)

type overrideOutcome struct {
	status     int
	handlerRan bool
	resolved   ResolvedOrg
	events     []audit.Event
	logs       string
}

// serveOverride runs a request naming the target org in its path through the chain the project MCP routes use
// (audit → RequireOrgMatch → ApplyOrgOverride → handler).
func serveOverride(t *testing.T, header string, lookup OUHandleLookup) overrideOutcome {
	t.Helper()
	return serveOverrideAt(t, overrideTargetHandle, header, lookup)
}

// serveOverrideAt is serveOverride with pathOrg as the {orgName} path segment.
func serveOverrideAt(t *testing.T, pathOrg, header string, lookup OUHandleLookup) overrideOutcome {
	t.Helper()
	return serveOverrideOn(t, "PUT /orgs/{orgName}/projects/{projName}/mcp-proxies/{proxyId}",
		"/orgs/"+pathOrg+"/projects/p1/mcp-proxies/h1", header, lookup)
}

// serveOverrideOn runs a request to target through pattern.
func serveOverrideOn(t *testing.T, pattern, target, header string, lookup OUHandleLookup) overrideOutcome {
	t.Helper()

	var logBuf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logBuf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	var out overrideOutcome
	next := func(w http.ResponseWriter, r *http.Request) {
		out.handlerRan = true
		out.resolved, _ = GetResolvedOrg(r.Context())
		w.WriteHeader(http.StatusOK)
	}

	meta := audit.NewRouteMeta(pattern, audit.ExtractPathParams(pattern), []rbac.Permission{rbac.ProjectUpdate})
	rec := &captureRecorder{}
	handler := WithAudit(rec, meta)(RequireOrgMatch(stubResolver{})(ApplyOrgOverride(lookup)(next)))

	mux := http.NewServeMux()
	mux.HandleFunc(pattern, handler)
	req := httptest.NewRequest(http.MethodPut, target, nil)
	if header != "" {
		req.Header.Set(HeaderImpersonateOrg, header)
	}
	claims := &jwtassertion.TokenClaims{
		Sub: overrideClientID, ClientID: overrideClientID,
		OuId: overrideTokenOUID, OuHandle: overrideTokenHandle,
	}
	req = req.WithContext(jwtassertion.ContextWithTokenClaims(req.Context(), claims))

	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	out.status = w.Code
	out.events = rec.events
	out.logs = logBuf.String()
	return out
}

func staticLookup(handle string, err error) (OUHandleLookup, *int) {
	calls := 0
	return func(_ context.Context, ouID string) (string, error) {
		calls++
		if ouID != overrideTargetOUID {
			return "", fmt.Errorf("unexpected lookup of %q", ouID)
		}
		return handle, err
	}, &calls
}

func trustingResolver(r *http.Request) (string, bool) { return ImpersonatedOrgHeader(r) }

func findEvent(events []audit.Event, action audit.Action) *audit.Event {
	for i := range events {
		if events[i].Action == action {
			return &events[i]
		}
	}
	return nil
}

func assertDenied(t *testing.T, out overrideOutcome, wantReason string) {
	t.Helper()
	assert.Equal(t, http.StatusForbidden, out.status)
	assert.False(t, out.handlerRan, "a refused override must not reach the handler")
	deny := findEvent(out.events, audit.ActionAuthzDeny)
	require.NotNil(t, deny, "the refusal is recorded as an authz deny")
	assert.Equal(t, wantReason, deny.Details["reason"])
}

func TestApplyOrgOverride_NoResolver_Header403(t *testing.T) {
	installOrgOverrideResolver(t, nil)
	lookup, calls := staticLookup(overrideTargetHandle, nil)

	out := serveOverride(t, overrideTargetOUID, lookup)

	assertDenied(t, out, "org-override-not-permitted")
	assert.Zero(t, *calls)
}

// A malformed header is still an attempt to impersonate: it is refused rather
// than silently ignored, so a caller never acts on its own org by mistake.
func TestApplyOrgOverride_NoResolver_MalformedHeader403(t *testing.T) {
	installOrgOverrideResolver(t, nil)
	lookup, _ := staticLookup(overrideTargetHandle, nil)

	out := serveOverride(t, "not-a-uuid", lookup)

	assertDenied(t, out, "org-override-not-permitted")
}

func TestApplyOrgOverride_Allowed_RewritesOUIDAndHandle(t *testing.T) {
	installOrgOverrideResolver(t, trustingResolver)
	lookup, calls := staticLookup(overrideTargetHandle, nil)

	out := serveOverride(t, overrideTargetOUID, lookup)

	require.Equal(t, http.StatusOK, out.status)
	require.True(t, out.handlerRan)
	assert.Equal(t, ResolvedOrg{OUID: overrideTargetOUID, OuHandle: overrideTargetHandle}, out.resolved)
	assert.Equal(t, 1, *calls)

	assert.Contains(t, out.logs, `"msg":"org override applied"`)
	assert.Contains(t, out.logs, `"clientId":"`+overrideClientID+`"`)
	assert.Contains(t, out.logs, `"tokenOuID":"`+overrideTokenOUID+`"`)
	assert.Contains(t, out.logs, `"targetOuID":"`+overrideTargetOUID+`"`)

	ev := findEvent(out.events, audit.ActionAuthzOrgOverride)
	require.NotNil(t, ev, "an applied override is a first-class audit event")
	assert.Equal(t, overrideTargetOUID, ev.OUID, "the event is filed under the target org")
	assert.Equal(t, overrideTokenOUID, ev.ActorOUID)
	assert.Equal(t, overrideClientID, ev.Details["clientId"])
	assert.Equal(t, overrideTokenOUID, ev.Details["tokenOuID"])
	assert.Equal(t, overrideTargetOUID, ev.Details["targetOuID"])
}

func TestApplyOrgOverride_Refused_403(t *testing.T) {
	installOrgOverrideResolver(t, func(*http.Request) (string, bool) { return "", false })
	lookup, calls := staticLookup(overrideTargetHandle, nil)

	out := serveOverride(t, overrideTargetOUID, lookup)

	assertDenied(t, out, "org-override-not-permitted")
	assert.Zero(t, *calls)
}

// A resolver that says ok but names no organization is a bug; it must fail
// closed rather than leave the request on an empty org.
func TestApplyOrgOverride_ResolverReturnsEmpty_403(t *testing.T) {
	installOrgOverrideResolver(t, func(*http.Request) (string, bool) { return "", true })
	lookup, _ := staticLookup(overrideTargetHandle, nil)

	out := serveOverride(t, overrideTargetOUID, lookup)

	assertDenied(t, out, "org-override-not-permitted")
}

func TestApplyOrgOverride_NoHeader_Passthrough(t *testing.T) {
	// The resolver would allow an override; without the header it is not asked.
	installOrgOverrideResolver(t, func(*http.Request) (string, bool) { return overrideTargetOUID, true })
	lookup, calls := staticLookup(overrideTargetHandle, nil)

	out := serveOverride(t, "", lookup)

	require.Equal(t, http.StatusOK, out.status)
	assert.Equal(t, ResolvedOrg{OUID: overrideTokenOUID, OuHandle: overrideTokenHandle}, out.resolved)
	assert.Zero(t, *calls)
	assert.Nil(t, findEvent(out.events, audit.ActionAuthzOrgOverride))
	assert.NotContains(t, out.logs, "org override applied")
}

func TestApplyOrgOverride_LookupFails_502(t *testing.T) {
	installOrgOverrideResolver(t, trustingResolver)
	lookup, _ := staticLookup("", errors.New("thunder unavailable"))

	out := serveOverride(t, overrideTargetOUID, lookup)

	assert.Equal(t, http.StatusBadGateway, out.status)
	assert.False(t, out.handlerRan)
	assert.Nil(t, findEvent(out.events, audit.ActionAuthzOrgOverride))
}

func TestApplyOrgOverride_LookupNotFound_403(t *testing.T) {
	installOrgOverrideResolver(t, trustingResolver)
	lookup, _ := staticLookup("", fmt.Errorf("wrapped: %w", ErrOverrideOrgNotFound))

	out := serveOverride(t, overrideTargetOUID, lookup)

	assertDenied(t, out, "org-override-target-not-found")
}

func TestApplyOrgOverride_LookupReturnsEmptyHandle_502(t *testing.T) {
	installOrgOverrideResolver(t, trustingResolver)
	lookup, _ := staticLookup("", nil)

	out := serveOverride(t, overrideTargetOUID, lookup)

	assert.Equal(t, http.StatusBadGateway, out.status)
	assert.False(t, out.handlerRan)
}

func TestApplyOrgOverride_NilLookupPanics(t *testing.T) {
	assert.Panics(t, func() { ApplyOrgOverride(nil) })
}

// An impersonating request names the tenant in its path; a path naming any other org, the caller's own included,
// is refused, so the path never says one org while the request acts on another.
func TestApplyOrgOverride_PathNotTargetOrg_403(t *testing.T) {
	installOrgOverrideResolver(t, trustingResolver)
	for _, pathOrg := range []string{"x", overrideTokenHandle} {
		t.Run(pathOrg, func(t *testing.T) {
			lookup, _ := staticLookup(overrideTargetHandle, nil)
			out := serveOverrideAt(t, pathOrg, overrideTargetOUID, lookup)
			assertDenied(t, out, "org-override-path-mismatch")
			assert.Nil(t, findEvent(out.events, audit.ActionAuthzOrgOverride), "a refused override is not audited as applied")
		})
	}
}

// Impersonating the caller's own org is a no-op, but its path must still name that org.
func TestApplyOrgOverride_OwnOrg_PathChecked(t *testing.T) {
	installOrgOverrideResolver(t, func(*http.Request) (string, bool) { return overrideTokenOUID, true })
	lookup, calls := staticLookup(overrideTargetHandle, nil)

	out := serveOverrideAt(t, overrideTokenHandle, overrideTokenOUID, lookup)
	require.Equal(t, http.StatusOK, out.status)
	assert.Zero(t, *calls)

	out = serveOverrideAt(t, overrideTargetHandle, overrideTokenOUID, lookup)
	assertDenied(t, out, "org-override-path-mismatch")
}

// A route without {orgName} takes the org from the header alone; the override is applied and audited.
func TestApplyOrgOverride_PathWithoutOrg_Applied(t *testing.T) {
	installOrgOverrideResolver(t, trustingResolver)
	lookup, _ := staticLookup(overrideTargetHandle, nil)

	out := serveOverrideOn(t, "PUT /mcp-proxies/{proxyId}", "/mcp-proxies/h1", overrideTargetOUID, lookup)
	require.Equal(t, http.StatusOK, out.status)
	assert.Equal(t, overrideTargetOUID, out.resolved.OUID)
	assert.Equal(t, overrideTargetHandle, out.resolved.OuHandle)
	assert.NotNil(t, findEvent(out.events, audit.ActionAuthzOrgOverride), "the switch is audited")
}

// A request without the header keeps today's behavior: the token decides the org, whatever the path says.
func TestApplyOrgOverride_NoHeader_PathNotChecked(t *testing.T) {
	installOrgOverrideResolver(t, trustingResolver)
	lookup, _ := staticLookup(overrideTargetHandle, nil)

	out := serveOverrideAt(t, "x", "", lookup)
	require.Equal(t, http.StatusOK, out.status)
	assert.Equal(t, overrideTokenOUID, out.resolved.OUID)
}

// A module route that allows an org override gets the same chain as a core
// one; one that does not leaves the header unread.
func TestHandleModuleRouteOrgOverride(t *testing.T) {
	installOrgOverrideResolver(t, func(r *http.Request) (string, bool) { return ImpersonatedOrgHeader(r) })
	lookup, _ := staticLookup(overrideTargetHandle, nil)
	serve := func(override bool, pattern, target string) ResolvedOrg {
		var got ResolvedOrg
		policy := ModuleRoutePolicy{}
		if override {
			policy.OrgOverride = ApplyOrgOverride(lookup)
		}
		mux := http.NewServeMux()
		rr := NewRouteRegistrar(mux, stubResolver{}, &captureRecorder{})
		rr.HandleModuleRoute(pattern, "", policy, func(w http.ResponseWriter, r *http.Request) {
			got, _ = GetResolvedOrg(r.Context())
			w.WriteHeader(http.StatusOK)
		})
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set(HeaderImpersonateOrg, overrideTargetOUID)
		claims := &jwtassertion.TokenClaims{
			Sub: overrideClientID, ClientID: overrideClientID,
			OuId: overrideTokenOUID, OuHandle: overrideTokenHandle,
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req.WithContext(jwtassertion.ContextWithTokenClaims(req.Context(), claims)))
		require.Equal(t, http.StatusOK, w.Code)
		return got
	}
	named, namedTarget := "GET /m/t/orgs/{orgName}/x", "/m/t/orgs/"+overrideTargetHandle+"/x"
	assert.Equal(t, overrideTargetOUID, serve(true, named, namedTarget).OUID, "the override switches the route's org")
	assert.Equal(t, overrideTokenOUID, serve(false, named, namedTarget).OUID, "without the option the token's org stands")
	assert.Equal(t, overrideTargetOUID, serve(true, "GET /m/t/x", "/m/t/x").OUID, "a route without {orgName} can allow it too")
}
