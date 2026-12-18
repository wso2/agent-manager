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

package handlers

import (
	"context"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/services"
)

type AgentHandler struct {
	agentSvc services.AgentManagerService
	// events, when set, drops a deleted agent's event subscriptions, as the REST route does.
	events services.EventsCleaner
}

// NewAgentHandler returns the agent handler; events may be nil.
func NewAgentHandler(agentSvc services.AgentManagerService, events services.EventsCleaner) *AgentHandler {
	return &AgentHandler{agentSvc: agentSvc, events: events}
}

func (h *AgentHandler) ListAgents(ctx context.Context, ouID string, projName string, limit int32, offset int32) ([]*models.AgentResponse, int32, error) {
	// MCP tools do not expose label filtering yet; list unfiltered.
	return h.agentSvc.ListAgents(ctx, ouID, projName, nil, limit, offset)
}

func (h *AgentHandler) GetAgent(ctx context.Context, ouID string, projectName string, agentName string) (*models.AgentResponse, error) {
	return h.agentSvc.GetAgent(ctx, ouID, projectName, agentName)
}

func (h *AgentHandler) CreateAgent(ctx context.Context, ouID string, projectName string, req *apiv1.CreateAgentRequest) error {
	return h.agentSvc.CreateAgent(ctx, ouID, projectName, req)
}

// UpdateAgentBasicInfo keeps the agent's identity: the zero AgentIdentityUpdate leaves it untouched.
func (h *AgentHandler) UpdateAgentBasicInfo(ctx context.Context, ouID string, projectName string, agentName string, req *apiv1.UpdateAgentBasicInfoRequest) (*models.AgentResponse, error) {
	return h.agentSvc.UpdateAgentBasicInfo(ctx, ouID, projectName, agentName, req, services.AgentIdentityUpdate{})
}

func (h *AgentHandler) DeleteAgent(ctx context.Context, ouID string, projectName string, agentName string) error {
	if err := h.agentSvc.DeleteAgent(ctx, ouID, projectName, agentName); err != nil {
		return err
	}
	if h.events != nil {
		h.events.RemoveForAgent(ctx, ouID, projectName, agentName)
	}
	return nil
}
