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

package gwmcp

import (
	"context"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

// AgentDeployments reports where an agent is served.
type AgentDeployments interface {
	GetAgentDeployments(ctx context.Context, ouID string, projectName string, agentName string) ([]*gwmodels.DeploymentResponse, error)
}

type DeploymentHandler struct {
	agentSvc AgentDeployments
}

func NewDeploymentHandler(agentSvc AgentDeployments) *DeploymentHandler {
	return &DeploymentHandler{agentSvc: agentSvc}
}

func (h *DeploymentHandler) GetAgentDeployments(ctx context.Context, ouID string, projectName string, agentName string) ([]*gwmodels.DeploymentResponse, error) {
	return h.agentSvc.GetAgentDeployments(ctx, ouID, projectName, agentName)
}
