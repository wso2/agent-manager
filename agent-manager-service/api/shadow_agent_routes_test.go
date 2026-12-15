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

package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/middleware"
)

// setShadowAgentsEnabled sets SHADOW_AGENTS_ENABLED for one test.
func setShadowAgentsEnabled(t *testing.T, on bool) {
	t.Helper()
	cfg := config.GetConfig()
	prev := cfg.ShadowAgentsEnabled
	cfg.ShadowAgentsEnabled = on
	t.Cleanup(func() { cfg.ShadowAgentsEnabled = prev })
}

// registerAPIRoutesWithShadow registers every API route with
// SHADOW_AGENTS_ENABLED set to on, and returns the mux and its registrar.
func registerAPIRoutesWithShadow(t *testing.T, on bool) (*http.ServeMux, *middleware.RouteRegistrar) {
	t.Helper()
	setShadowAgentsEnabled(t, on)
	mux := http.NewServeMux()
	rr := middleware.NewRouteRegistrar(mux, nil, audit.NewNoopRecorder())
	registerAPIRoutes(rr, stubAppParams(t))
	return mux, rr
}

func shadowRoutes(rr *middleware.RouteRegistrar) []string {
	var out []string
	for _, meta := range rr.Routes() {
		if strings.Contains(meta.Path, "/shadow-agent") {
			out = append(out, meta.Pattern)
		}
	}
	return out
}

// While SHADOW_AGENTS_ENABLED is off, no Shadow Agent Discovery route is
// registered, so each answers 404 as if the feature did not exist.
func TestShadowAgentRoutes_NotRegisteredWhileOff(t *testing.T) {
	mux, rr := registerAPIRoutesWithShadow(t, false)
	if got := shadowRoutes(rr); len(got) != 0 {
		t.Fatalf("shadow routes registered while off: %v", got)
	}

	for _, target := range []struct{ method, path string }{
		{http.MethodGet, "/orgs/acme/shadow-agents/providers"},
		{http.MethodGet, "/orgs/acme/shadow-agents/findings"},
		{http.MethodPost, "/orgs/acme/shadow-agents/scans"},
		{http.MethodPost, "/shadow-agent-publisher/scans/7c1a2b3c-0000-4000-8000-000000000001/results"},
		{http.MethodPost, "/shadow-agent-publisher/scans/7c1a2b3c-0000-4000-8000-000000000001/result-parts"},
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(target.method, target.path, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s %s = %d, want 404", target.method, target.path, rec.Code)
		}
	}
}

func TestShadowAgentRoutes_RegisteredWhileOn(t *testing.T) {
	mux, rr := registerAPIRoutesWithShadow(t, true)
	// The same request the off test sends reaches a route: refused without a
	// token, not 404.
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/orgs/acme/shadow-agents/providers", nil))
	if rec.Code == http.StatusNotFound {
		t.Errorf("GET /orgs/acme/shadow-agents/providers = 404 while on")
	}
	got := shadowRoutes(rr)
	for _, want := range []string{
		"GET /orgs/{orgName}/shadow-agents/providers",
		"POST /shadow-agent-publisher/scans/{scanId}/results",
		"POST /shadow-agent-publisher/scans/{scanId}/result-parts",
	} {
		found := false
		for _, p := range got {
			found = found || p == want
		}
		if !found {
			t.Errorf("route %q is not registered while on; got %v", want, got)
		}
	}
}
