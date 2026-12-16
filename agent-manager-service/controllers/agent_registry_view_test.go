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

package controllers

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/jwtassertion"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// registryViewAgentService records which listing the handler asked for. Every other method
// is nil and panics if a handler reaches it.
type registryViewAgentService struct {
	services.AgentManagerService
	called *string
	// registryErr, when set, is what the registry views answer.
	registryErr error
}

func (s registryViewAgentService) ListOrgAgents(context.Context, string) ([]*models.AgentSummary, error) {
	*s.called = "ListOrgAgents"
	return []*models.AgentSummary{}, nil
}

func (s registryViewAgentService) ListOrgAgentRegistry(context.Context, string) ([]*models.AgentSummary, error) {
	*s.called = "ListOrgAgentRegistry"
	if s.registryErr != nil {
		return nil, s.registryErr
	}
	return []*models.AgentSummary{}, nil
}

func (s registryViewAgentService) GetAgent(context.Context, string, string, string) (*models.AgentResponse, error) {
	*s.called = "GetAgent"
	return &models.AgentResponse{Name: "notes"}, nil
}

func (s registryViewAgentService) GetAgentWithRegistry(context.Context, string, string, string) (*models.AgentResponse, error) {
	*s.called = "GetAgentWithRegistry"
	if s.registryErr != nil {
		return nil, s.registryErr
	}
	return &models.AgentResponse{Name: "notes"}, nil
}

// setShadowAgentsEnabled sets SHADOW_AGENTS_ENABLED, which also turns the Agent
// Registry on, for one test.
func setShadowAgentsEnabled(t *testing.T, on bool) {
	t.Helper()
	cfg := config.GetConfig()
	prev := cfg.ShadowAgentsEnabled
	cfg.ShadowAgentsEnabled = on
	t.Cleanup(func() { cfg.ShadowAgentsEnabled = prev })
}

// serveRegistryView sends one request to the list or the single-agent handler.
func serveRegistryView(target, scopes string, called *string) *httptest.ResponseRecorder {
	return serveRegistryViewWith(registryViewAgentService{called: called}, target, scopes)
}

func serveRegistryViewWith(svc registryViewAgentService, target, scopes string) *httptest.ResponseRecorder {
	ctrl := NewAgentController(svc, nil, nil)
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req = req.WithContext(jwtassertion.ContextWithScopes(req.Context(), scopes))
	w := httptest.NewRecorder()
	if req.URL.Path == "/orgs/o/agents" {
		ctrl.ListOrgAgents(w, req)
	} else {
		ctrl.GetAgent(w, req)
	}
	return w
}

// While the Agent Registry is off (SHADOW_AGENTS_ENABLED), the registry view answers
// 404 whatever the token holds and reads nothing; the plain views are unchanged.
func TestRegistryViewIsNotFoundWhileOff(t *testing.T) {
	setShadowAgentsEnabled(t, false)
	const registryRead = "amp:agent:read amp:agent-registry:read"
	cases := []struct {
		name     string
		target   string
		wantCode int
		wantCall string
	}{
		{"list registry view", "/orgs/o/agents?view=registry", http.StatusNotFound, ""},
		{"agent registry view", "/orgs/o/projects/p/agents/notes?view=registry", http.StatusNotFound, ""},
		{"list without view", "/orgs/o/agents", http.StatusOK, "ListOrgAgents"},
		{"agent without view", "/orgs/o/projects/p/agents/notes", http.StatusOK, "GetAgent"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var called string
			w := serveRegistryView(tc.target, registryRead, &called)
			if w.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d; body=%s", w.Code, tc.wantCode, w.Body.String())
			}
			if called != tc.wantCall {
				t.Errorf("service call = %q, want %q", called, tc.wantCall)
			}
		})
	}
}

// An unknown view names the registry view as the supported one only while the Agent
// Registry is on (SHADOW_AGENTS_ENABLED); off, the message names no view.
func TestInvalidViewMessageFollowsTheSwitch(t *testing.T) {
	targets := []string{"/orgs/o/agents?view=foo", "/orgs/o/projects/p/agents/notes?view=foo"}
	for _, on := range []bool{false, true} {
		setShadowAgentsEnabled(t, on)
		for _, target := range targets {
			var called string
			w := serveRegistryView(target, "amp:agent:read", &called)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("on=%v %s: status = %d, want 400; body=%s", on, target, w.Code, w.Body.String())
			}
			if called != "" {
				t.Errorf("on=%v %s: service call = %q, want none", on, target, called)
			}
			if got := strings.Contains(w.Body.String(), "registry"); got != on {
				t.Errorf("on=%v %s: body mentions registry = %v, want %v; body=%s",
					on, target, got, on, w.Body.String())
			}
		}
	}
}

// The routes need agent:read; the registry view also needs agent-registry:read.
func TestRegistryViewNeedsAgentRegistryRead(t *testing.T) {
	setShadowAgentsEnabled(t, true)
	const agentRead = "amp:agent:read"
	const registryRead = "amp:agent:read amp:agent-registry:read"
	cases := []struct {
		name     string
		target   string
		scopes   string
		wantCode int
		wantCall string
	}{
		{"list without view needs only agent:read", "/orgs/o/agents", agentRead, http.StatusOK, "ListOrgAgents"},
		{"list registry view without the scope is refused", "/orgs/o/agents?view=registry", agentRead, http.StatusForbidden, ""},
		{"list registry view with the scope", "/orgs/o/agents?view=registry", registryRead, http.StatusOK, "ListOrgAgentRegistry"},
		{"list with an unknown view", "/orgs/o/agents?view=other", registryRead, http.StatusBadRequest, ""},
		{"agent without view needs only agent:read", "/orgs/o/projects/p/agents/notes", agentRead, http.StatusOK, "GetAgent"},
		{"agent registry view without the scope is refused", "/orgs/o/projects/p/agents/notes?view=registry", agentRead, http.StatusForbidden, ""},
		{"agent registry view with the scope", "/orgs/o/projects/p/agents/notes?view=registry", registryRead, http.StatusOK, "GetAgentWithRegistry"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var called string
			w := serveRegistryView(tc.target, tc.scopes, &called)

			if w.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d; body=%s", w.Code, tc.wantCode, w.Body.String())
			}
			if called != tc.wantCall {
				t.Errorf("service call = %q, want %q", called, tc.wantCall)
			}
		})
	}
}

// Past the Agent Registry limit, both registry views answer 429 with its message.
func TestRegistryViewOverTheLimitIs429(t *testing.T) {
	setShadowAgentsEnabled(t, true)
	const registryRead = "amp:agent:read amp:agent-registry:read"
	for _, target := range []string{"/orgs/o/agents?view=registry", "/orgs/o/projects/p/agents/notes?view=registry"} {
		var called string
		svc := registryViewAgentService{
			called:      &called,
			registryErr: fmt.Errorf("%w: wait", utils.ErrAgentRegistryRequestLimit),
		}
		w := serveRegistryViewWith(svc, target, registryRead)
		if w.Code != http.StatusTooManyRequests {
			t.Fatalf("%s: status = %d, want 429; body=%s", target, w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "Too many Agent Registry requests in the last minute") {
			t.Errorf("%s: body = %s", target, w.Body.String())
		}
	}
}
