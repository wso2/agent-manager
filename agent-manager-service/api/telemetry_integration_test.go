//go:build integration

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

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/clients/moesifcollector"
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/controllers"
	"github.com/wso2/agent-manager/agent-manager-service/middleware"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
)

type telemetryProxy struct {
	controllers.ProjectMCPProxyController
}

func (telemetryProxy) RotateProjectMCPProxyEnvironmentAPIKey(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

func TestProjectMCPProxyTelemetry(t *testing.T) {
	const tenant = "62334e12-d47b-44e1-8ea9-57839eadcd16"
	events := make(chan moesifcollector.Event, 4)
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" ||
			r.URL.Path != "/v1/events" ||
			r.Header.Get("Authorization") != "" ||
			r.Header.Get("X-Moesif-Application-Id") != "test-app" {
			t.Error("incorrect collector request or credential mode")
		}
		var event moesifcollector.Event
		if err := json.NewDecoder(r.Body).Decode(&event); err != nil {
			t.Error(err)
			return
		}
		events <- event
		// A collector outage must not change the key rotation response.
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(collector.Close)
	cfg := config.GetConfig()
	old := cfg.GrowthAnalytics
	t.Cleanup(func() { cfg.GrowthAnalytics = old })
	cfg.GrowthAnalytics = config.GrowthAnalyticsConfig{Enabled: true, MoesifCollectorBaseURL: collector.URL, MoesifApplicationID: "test-app"}
	middleware.SetOrgOverrideResolver(middleware.ImpersonatedOrgHeader)
	t.Cleanup(func() { middleware.SetOrgOverrideResolver(nil) })
	mux := http.NewServeMux()
	override := middleware.ApplyOrgOverride(func(context.Context, string) (string, error) { return "customer", nil })
	RegisterProjectMCPProxyRoutes(middleware.NewRouteRegistrar(mux, nil, nil), telemetryProxy{}, override)
	for _, company := range []string{"root-id", tenant} {
		req := httptest.NewRequest(http.MethodPut, "https://api.example/orgs/customer/projects/private-project/mcp-proxies/private-proxy/environments/private-env/api-keys/private-key?private=query", nil)
		if company == tenant {
			req.Header.Set("X-Impersonate-Org", tenant)
		}
		ctx := jwtassertion.ContextWithTokenClaimsAndScope(req.Context(), &jwtassertion.TokenClaims{Sub: "actor", OuId: "root-id", OuHandle: "root", Scope: rbac.MCPServerAPIKeyManage.Scope()})
		ctx = jwtassertion.ContextWithJWT(ctx, "private-token")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req.WithContext(ctx))
		if w.Code != http.StatusNoContent {
			t.Fatalf("rotation returned %d: %s", w.Code, w.Body.String())
		}
		select {
		case event := <-events:
			const want = "https://api.example/orgs/{orgName}/projects/{projName}/mcp-proxies/{proxyId}/environments/{envName}/api-keys/{keyName}"
			if event.Request.URI != want ||
				event.Request.Verb != http.MethodPut ||
				event.UserID != "actor" ||
				event.CompanyID != company ||
				event.Response.Status != http.StatusNoContent ||
				event.Metadata["growth_action"] != "amp.connections.project-mcp-proxy" ||
				event.Metadata["action"] != "rotated-project-mcp-proxy-api-key" {
				t.Fatalf("unexpected event %+v", event)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("no rotation event")
		}
	}
}

func TestConsoleBatchDelivery(t *testing.T) {
	useFreshLimiter(t)
	batches := make(chan []moesifcollector.Action, 1)
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/actions/batch" || r.Header.Get("Authorization") != "Bearer caller-jwt" {
			t.Error("incorrect console collector request")
		}
		var batch []moesifcollector.Action
		if err := json.NewDecoder(r.Body).Decode(&batch); err != nil {
			t.Error(err)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		batches <- batch
	}))
	t.Cleanup(collector.Close)
	cfg := config.GetConfig()
	old := cfg.GrowthAnalytics
	t.Cleanup(func() { cfg.GrowthAnalytics = old })
	cfg.GrowthAnalytics = config.GrowthAnalyticsConfig{Enabled: true, ConsoleEnabled: true, MoesifCollectorBaseURL: collector.URL}
	req := consoleActionsRequest(t, `{"actions":[
 {"action":"amp.console.navigation.page-view","page":"/organizations/:orgId?private=query"},
 {"action":"amp.console.session.start"},
 {"action":"unknown"}]}`)
	req.Header.Set("Referer", "https://console.example/organizations/private-name?private=query")
	w := httptest.NewRecorder()
	handleConsoleActions(w, req)
	accepted, dropped := decodeBatchResponse(t, w.Body.Bytes())
	if w.Code != http.StatusAccepted || accepted != 2 || dropped != 1 {
		t.Fatalf("unexpected response %d %s", w.Code, w.Body.String())
	}
	select {
	case batch := <-batches:
		if len(batch) != 2 ||
			batch[0].Request.URI != "/organizations/:orgId" ||
			batch[0].Metadata["route_path"] != "/organizations/:orgId" ||
			batch[1].Request.URI != "https://console.example/" ||
			batch[1].UserID != "user-1" ||
			batch[1].CompanyID != "ou-1" {
			t.Fatalf("unexpected actions %+v", batch)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no console batch")
	}
}
