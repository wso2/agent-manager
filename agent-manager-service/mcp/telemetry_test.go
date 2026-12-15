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

package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/modelcontextprotocol/go-sdk/auth"
	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/clients/moesifcollector"
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/mcp/tools"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/rbac"
	"github.com/wso2/agent-manager/agent-manager-service/spec"
)

type telemetryProjects struct{ tools.ProjectToolsetHandler }

func (telemetryProjects) CreateProject(_ context.Context, _ string, req spec.CreateProjectRequest) (*models.ProjectResponse, error) {
	return &models.ProjectResponse{Name: req.Name}, nil
}

// Exercise the SDK, per-request auth adapter, tool registry and actual collector client together.
func TestMCPFeatureDelivery(t *testing.T) {
	events := make(chan moesifcollector.Event, 4)
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" ||
			r.URL.Path != "/v1/events" ||
			r.Header.Get("Authorization") != "Bearer test-raw-token" ||
			r.Header.Get("X-Moesif-Application-Id") != "" {
			t.Error("incorrect collector request or credential mode")
		}
		var event moesifcollector.Event
		if err := json.NewDecoder(r.Body).Decode(&event); err != nil {
			t.Error(err)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		events <- event
	}))
	t.Cleanup(collector.Close)
	cfg := config.GetConfig()
	old := cfg.GrowthAnalytics
	t.Cleanup(func() { cfg.GrowthAnalytics = old })
	cfg.GrowthAnalytics = config.GrowthAnalyticsConfig{Enabled: true, MoesifCollectorBaseURL: collector.URL}
	handler := auth.RequireBearerToken(claimsTokenVerifier, nil)(NewHTTPServer(&tools.Toolsets{ProjectToolset: telemetryProjects{}}))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := jwtassertion.ContextWithJWT(r.Context(), strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		ctx = jwtassertion.ContextWithTokenClaimsAndScope(ctx, &jwtassertion.TokenClaims{
			Sub: "actor", OuId: "tenant", Scope: rbac.ProjectCreate.Scope(),
			RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))},
		})
		handler.ServeHTTP(w, r.WithContext(audit.WithRecorder(ctx, audit.NewNoopRecorder())))
	}))
	t.Cleanup(server.Close)
	client := gomcp.NewClient(&gomcp.Implementation{Name: "telemetry-test", Version: "1"}, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	session, err := client.Connect(ctx, &gomcp.StreamableClientTransport{Endpoint: server.URL + "/mcp?private=value", HTTPClient: &http.Client{Transport: bearerInjectingTransport{}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	for _, name := range []string{"private-project", ""} {
		result, err := session.CallTool(ctx, &gomcp.CallToolParams{Name: "create_project", Arguments: map[string]any{"project_name": name, "display_name": "Private"}})
		if err != nil {
			t.Fatal(err)
		}
		want := http.StatusOK
		if name == "" {
			want = http.StatusInternalServerError
		}
		if result.IsError != (name == "") {
			t.Fatalf("unexpected tool error flag %v", result.IsError)
		}
		select {
		case event := <-events:
			if event.Request.URI != server.URL+"/mcp" ||
				event.UserID != "actor" ||
				event.CompanyID != "tenant" ||
				event.Response.Status != want ||
				event.Metadata["channel"] != "mcp" ||
				event.Metadata["growth_action"] != "amp.deployment-ops.create-project" ||
				event.Metadata["action"] != "created-project" {
				t.Fatalf("unexpected event %+v", event)
			}
		case <-ctx.Done():
			t.Fatal("missing MCP event")
		}
	}
}
