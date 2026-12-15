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

package services

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// DeploymentAckHandler processes deployment acknowledgment messages from gateways
type DeploymentAckHandler struct {
	deploymentRepo repositories.DeploymentRepository
	afterLive      repositories.AfterLiveFunc
	// handlers take the other message types a gateway sends (budget.usage), by type.
	handlers map[string]GatewayMessageHandler
}

// NewDeploymentAckHandler creates a new deployment ack handler. afterLive runs in the ack's transaction when a row
// goes DEPLOYED (the reconcile core's kind hooks).
func NewDeploymentAckHandler(deploymentRepo repositories.DeploymentRepository, afterLive repositories.AfterLiveFunc) *DeploymentAckHandler {
	return &DeploymentAckHandler{
		deploymentRepo: deploymentRepo,
		afterLive:      afterLive,
	}
}

// RegisterMessageHandler hands a gateway's messages of msgType to handler, beside deployment.ack. It
// is called while the application is wired, before any gateway connects.
func (h *DeploymentAckHandler) RegisterMessageHandler(msgType string, handler GatewayMessageHandler) {
	if h.handlers == nil {
		h.handlers = map[string]GatewayMessageHandler{}
	}
	h.handlers[msgType] = handler
}

// HandleMessage parses a raw WebSocket message and processes it if it's a known event type.
// Returns true if the message was handled, false if it was unrecognized.
func (h *DeploymentAckHandler) HandleMessage(gatewayID string, data []byte) bool {
	var msg models.GatewayMessage
	if err := json.Unmarshal(data, &msg); err != nil {
		slog.Warn("DeploymentAckHandler: failed to parse gateway message", "gatewayID", utils.SanitizeForLog(gatewayID), "error", utils.SanitizeForLog(err.Error()))
		return false
	}

	switch msg.Type {
	case "deployment.ack":
		h.handleDeploymentAck(gatewayID, msg.Payload)
		return true
	default:
		if handler, ok := h.handlers[msg.Type]; ok {
			handler.HandleGatewayMessage(context.Background(), gatewayID, msg.Payload)
			return true
		}
		slog.Debug("DeploymentAckHandler: unhandled message type", "gatewayID", utils.SanitizeForLog(gatewayID), "type", utils.SanitizeForLog(msg.Type))
		return false
	}
}

func (h *DeploymentAckHandler) handleDeploymentAck(gatewayID string, payload json.RawMessage) {
	var ack models.DeploymentAck
	if err := json.Unmarshal(payload, &ack); err != nil {
		slog.Error("DeploymentAckHandler: failed to parse deployment ack payload", "gatewayID", utils.SanitizeForLog(gatewayID), "error", utils.SanitizeForLog(err.Error()))
		return
	}

	log := slog.With(
		"gatewayID", utils.SanitizeForLog(gatewayID),
		"deploymentID", utils.SanitizeForLog(ack.DeploymentID),
		"artifactID", utils.SanitizeForLog(ack.ArtifactID),
		"resourceType", utils.SanitizeForLog(ack.ResourceType),
		"action", utils.SanitizeForLog(ack.Action),
		"status", utils.SanitizeForLog(ack.Status),
	)

	if ack.Status == "failed" {
		log.Warn("Gateway reported deployment failure", "errorCode", utils.SanitizeForLog(ack.ErrorCode))
	} else {
		log.Info("Gateway deployment ack received")
	}

	// Only process acks for deployable gateway artifacts with current deployment state.
	// The gateway sends "agentproxy" for Agent acks up to v2026.09.24 and "Agent" after.
	switch ack.ResourceType {
	case "llmprovider", "llmproxy", "mcpproxy", "agentproxy", "Agent", "api":
		applied, err := h.deploymentRepo.ApplyAck(context.Background(), gatewayID, ack, h.afterLive)
		switch {
		case err != nil:
			log.Error("DeploymentAckHandler: failed to apply deployment ack", "error", utils.SanitizeForLog(err.Error()))
		case applied:
			log.Info("DeploymentAckHandler: deployment status updated")
		default:
			log.Info("DeploymentAckHandler: ack matched no transition, ignored")
		}
	default:
		log.Debug("DeploymentAckHandler: skipping ack for unsupported resource type")
	}
}
