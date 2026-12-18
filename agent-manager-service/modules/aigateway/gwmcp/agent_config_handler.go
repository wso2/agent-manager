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
	"errors"
	"fmt"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
)

type AgentConfigHandler struct {
	configSvc gwsvc.AgentConfigurationService
}

func NewAgentConfigHandler(configSvc gwsvc.AgentConfigurationService) *AgentConfigHandler {
	return &AgentConfigHandler{configSvc: configSvc}
}

// CreateAgentConfig records the token subject as the creator, as the REST
// controller does, so configs made over MCP are attributed to the caller.
func (h *AgentConfigHandler) CreateAgentConfig(ctx context.Context, ouID string, projectName string, agentName string, req gwmodels.CreateAgentModelConfigRequest) (*gwmodels.AgentModelConfigResponse, error) {
	createdBy := modkit.PrincipalFrom(ctx).User
	if createdBy == "" {
		createdBy = "system"
	}
	return h.configSvc.Create(ctx, ouID, projectName, agentName, req, createdBy)
}

// RevokeConfigAPIKeys revokes every API key of an external agent's LLM or MCP
// configuration in envName, as the console's delete does, so a key nobody holds
// is not left valid. The console's Generate then issues one shown once.
func (h *AgentConfigHandler) RevokeConfigAPIKeys(ctx context.Context, ouID, projectName, agentName, configType, configID, envName string) error {
	id, err := uuid.Parse(configID)
	if err != nil {
		return fmt.Errorf("invalid configuration id %q: %w", configID, err)
	}
	list, revoke := h.configSvc.ListLLMConfigAPIKeys, h.configSvc.RevokeLLMConfigAPIKey
	if configType == gwmodels.AgentConfigTypeMCP {
		list, revoke = h.configSvc.ListMCPConfigAPIKeys, h.configSvc.RevokeMCPConfigAPIKey
	}
	keys, err := list(ctx, ouID, projectName, agentName, id, envName)
	if err != nil {
		return err
	}
	if keys == nil {
		return nil
	}
	for _, key := range keys.Keys {
		if err := revoke(ctx, ouID, projectName, agentName, id, envName, key.Name); err != nil {
			return err
		}
	}
	return nil
}

func (h *AgentConfigHandler) ProviderEnvironments(ctx context.Context, ouID string, projectName string, agentName string, providerHandle string) ([]string, error) {
	return h.configSvc.ProviderEnvironments(ctx, ouID, projectName, agentName, providerHandle)
}

// ListAgentConfigs reads each configuration of the page in full, as the REST list does, skipping one deleted
// in between.
func (h *AgentConfigHandler) ListAgentConfigs(
	ctx context.Context, ouID, projectName, agentName, configType string, limit, offset int,
) ([]*gwmodels.AgentModelConfigResponse, gwmodels.PaginationInfo, error) {
	typeID := gwmodels.AgentConfigTypeIDLLM
	if configType == gwmodels.AgentConfigTypeMCP {
		typeID = gwmodels.AgentConfigTypeIDMCP
	}
	page, err := h.configSvc.ListByType(ctx, ouID, projectName, agentName, typeID, limit, offset)
	if err != nil {
		return nil, gwmodels.PaginationInfo{}, err
	}
	items := make([]*gwmodels.AgentModelConfigResponse, 0, len(page.Configs))
	for _, item := range page.Configs {
		id, err := uuid.Parse(item.UUID)
		if err != nil {
			return nil, gwmodels.PaginationInfo{}, fmt.Errorf("config %q has an invalid UUID: %w", item.UUID, err)
		}
		full, err := h.configSvc.Get(ctx, id, ouID, projectName, agentName)
		if errors.Is(err, gwerr.ErrAgentConfigNotFound) {
			continue
		}
		if err != nil {
			return nil, gwmodels.PaginationInfo{}, err
		}
		items = append(items, full)
	}
	return items, page.Pagination, nil
}

// GetAgentConfig reads a configuration, treating one of the other type as missing, as the REST routes do.
func (h *AgentConfigHandler) GetAgentConfig(ctx context.Context, ouID, projectName, agentName, configType, configID string) (*gwmodels.AgentModelConfigResponse, error) {
	id, err := parseConfigID(configID)
	if err != nil {
		return nil, err
	}
	stored, err := h.configSvc.Get(ctx, id, ouID, projectName, agentName)
	if err != nil {
		return nil, err
	}
	if stored == nil || stored.Type != configType {
		return nil, gwerr.ErrAgentConfigNotFound
	}
	return stored, nil
}

func (h *AgentConfigHandler) UpdateAgentConfig(
	ctx context.Context, ouID, projectName, agentName, configID string, req gwmodels.UpdateAgentModelConfigRequest,
) (*gwmodels.AgentModelConfigResponse, error) {
	id, err := parseConfigID(configID)
	if err != nil {
		return nil, err
	}
	return h.configSvc.Update(ctx, id, ouID, projectName, agentName, req)
}

// DeleteAgentConfig deletes a configuration the way the REST delete does: the LLM one after checking its type, the
// MCP one through GetMCP and DeleteMCP. The service revokes the configuration's keys before it undeploys.
func (h *AgentConfigHandler) DeleteAgentConfig(ctx context.Context, ouID, projectName, agentName, configType, configID string) error {
	id, err := parseConfigID(configID)
	if err != nil {
		return err
	}
	if configType == gwmodels.AgentConfigTypeMCP {
		if _, err := h.configSvc.GetMCP(ctx, id, ouID, projectName, agentName); err != nil {
			return err
		}
		return h.configSvc.DeleteMCP(ctx, id, ouID, projectName, agentName)
	}
	if _, err := h.GetAgentConfig(ctx, ouID, projectName, agentName, gwmodels.AgentConfigTypeLLM, configID); err != nil {
		return err
	}
	return h.configSvc.Delete(ctx, id, ouID, projectName, agentName)
}

// errInvalidConfigID is a config_id that is not a UUID.
var errInvalidConfigID = errors.New("config_id must be the configuration's UUID")

func parseConfigID(configID string) (uuid.UUID, error) {
	id, err := uuid.Parse(configID)
	if err != nil {
		return uuid.Nil, errInvalidConfigID
	}
	return id, nil
}
