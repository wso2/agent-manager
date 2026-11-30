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
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/services"
)

// noViewAgentService returns the same agent and agent list every time. Every other method is
// nil and panics if a handler reaches it.
type noViewAgentService struct {
	services.AgentManagerService
}

func (noViewAgentService) GetAgent(context.Context, string, string, string) (*models.AgentResponse, error) {
	return &models.AgentResponse{
		UUID:         "9b1d3c2e-0000-4000-8000-000000000001",
		Name:         "notes",
		DisplayName:  "Notes",
		Description:  "Summarizes meeting notes",
		ProjectName:  "proj1",
		CreatedAt:    time.Date(2026, 11, 1, 10, 30, 0, 0, time.UTC),
		Status:       "active",
		Provisioning: models.Provisioning{Type: "internal"},
		Type:         models.AgentType{Type: "agent-api", SubType: "a2a-agent", Language: "python"},
		KindName:     "notes-kind",
		KindVersion:  "v1",
		Labels:       map[string]string{"team": "support"},
		CreatedBy:    &models.AgentCreatedBy{ID: "user-1", Display: "alice"},
	}, nil
}

func (noViewAgentService) ListOrgAgents(context.Context, string) ([]*models.AgentSummary, error) {
	return []*models.AgentSummary{
		{Name: "notes", DisplayName: "Notes", ProjectName: "proj1", ProjectDisplayName: "Project 1"},
		{Name: "triage", DisplayName: "Triage", ProjectName: "proj2", ProjectDisplayName: "Project 2"},
	}, nil
}

// Without view, GET agent and GET org agents must return exactly what they returned before the
// agent registry view was added. The expected bodies were produced by these handlers on the
// branch's base commit (b8eba63b2), before any registry change.
func TestResponsesWithoutViewAreUnchanged(t *testing.T) {
	cases := []struct {
		name   string
		target string
		want   string
	}{
		{
			name:   "GET agent",
			target: "/orgs/o/projects/proj1/agents/notes",
			want:   wantAgentWithoutView,
		},
		{
			name:   "GET org agents",
			target: "/orgs/o/agents",
			want:   wantOrgAgentsWithoutView,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := NewAgentController(noViewAgentService{}, nil, nil)
			req := httptest.NewRequest(http.MethodGet, tc.target, nil)
			w := httptest.NewRecorder()

			if req.URL.Path == "/orgs/o/agents" {
				ctrl.ListOrgAgents(w, req)
			} else {
				ctrl.GetAgent(w, req)
			}

			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
			}
			if got := w.Body.String(); got != tc.want {
				t.Errorf("body changed\n got: %s\nwant: %s", got, tc.want)
			}
		})
	}
}

const (
	wantAgentWithoutView = `{"agentType":{"subType":"a2a-agent","type":"agent-api"},` +
		`"createdAt":"2026-11-01T10:30:00Z","createdBy":{"display":"alice","id":"user-1"},` +
		`"description":"Summarizes meeting notes","displayName":"Notes","kindName":"notes-kind",` +
		`"kindVersion":"v1","labels":{"team":"support"},"name":"notes","projectName":"proj1",` +
		`"provisioning":{"repository":{"appPath":"","branch":"","secretRef":null,"url":""},"type":"internal"},` +
		`"status":"active","uuid":"9b1d3c2e-0000-4000-8000-000000000001"}` + "\n"
	wantOrgAgentsWithoutView = `{"agents":[` +
		`{"displayName":"Notes","name":"notes","projectDisplayName":"Project 1","projectName":"proj1"},` +
		`{"displayName":"Triage","name":"triage","projectDisplayName":"Project 2","projectName":"proj2"}]}` + "\n"
)
