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
	"errors"
	"fmt"
	"log/slog"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
)

// AIApplicationService manages AI application records and broadcasts application-key binding
// events to the gateway so the policy engine can enforce per-consumer rate limits.
//
// One AIApplication is created per agent per environment. All LLM configs (proxies) for the
// same agent+env share the same application; each proxy API key is bound to it.
type AIApplicationService struct {
	appRepo        repositories.AIApplicationRepository
	apiKeyRepo     repositories.APIKeyRepository
	gatewayRepo    repositories.GatewayRepository
	gatewayService *GatewayEventsService
	logger         *slog.Logger
}

// NewAIApplicationService creates a new AIApplicationService.
func NewAIApplicationService(
	appRepo repositories.AIApplicationRepository,
	apiKeyRepo repositories.APIKeyRepository,
	gatewayRepo repositories.GatewayRepository,
	gatewayService *GatewayEventsService,
	logger *slog.Logger,
) *AIApplicationService {
	return &AIApplicationService{
		appRepo:        appRepo,
		apiKeyRepo:     apiKeyRepo,
		gatewayRepo:    gatewayRepo,
		gatewayService: gatewayService,
		logger:         logger,
	}
}

// EnsureAndBind upserts the AIApplication for the given agent+environment and tells every
// gateway which API keys belong to it. Call it after creating the keys. Returns the application
// and a boolean indicating whether it was newly created (true) or already existed (false). The
// boolean is valid even when an error is returned, so the caller can roll the application back.
func (s *AIApplicationService) EnsureAndBind(
	ctx context.Context,
	ouID, projectName, agentID, envName string,
	appHandle, appName string,
) (*models.AIApplication, bool, error) {
	app := &models.AIApplication{
		Handle:          appHandle,
		Name:            appName,
		AgentID:         agentID,
		ProjectName:     projectName,
		EnvironmentName: envName,
		OUID:            ouID,
	}

	created, err := s.appRepo.Create(ctx, nil, app)
	if err != nil {
		return nil, false, fmt.Errorf("failed to create AI application: %w", err)
	}

	// ON CONFLICT DO NOTHING fired — re-fetch the existing record.
	if !created {
		existing, err := s.appRepo.GetByAgentEnv(ctx, ouID, projectName, agentID, envName)
		if err != nil {
			return nil, false, fmt.Errorf("failed to fetch existing AI application: %w", err)
		}
		app = existing
	}

	// The gateway replaces its whole key list on each event, so send every key the application owns.
	keys, err := s.apiKeyRepo.ListByApplicationUUID(app.UUID.String())
	if err != nil {
		return nil, created, fmt.Errorf("failed to list API keys of AI application: %w", err)
	}
	s.broadcastToAllGateways(ctx, ouID, app, keys)

	s.logger.Info(
		"Ensured AI application and sent its API keys to gateways",
		"applicationUUID", app.UUID,
		"applicationHandle", appHandle,
		"agentID", agentID,
		"envName", envName,
		"ouID", ouID,
		"newlyCreated", created,
	)
	return app, created, nil
}

// Delete removes the AIApplication record for a given agent+environment.
// Called when the last LLM config for that agent+env is deleted.
// Broadcasts application.updated with empty mappings so the gateway stops enforcing
// per-consumer rate limits for this application immediately.
func (s *AIApplicationService) Delete(ctx context.Context, ouID, projectName, agentID, envName string) error {
	app, err := s.appRepo.GetByAgentEnv(ctx, ouID, projectName, agentID, envName)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return fmt.Errorf("failed to fetch AI application before delete: %w", err)
	}

	if err := s.appRepo.DeleteByAgentEnv(ctx, nil, ouID, projectName, agentID, envName); err != nil {
		return fmt.Errorf("failed to delete AI application: %w", err)
	}

	s.broadcastDeletionToAllGateways(ctx, ouID, app)

	s.logger.Info(
		"Deleted AI application",
		"applicationUUID", app.UUID,
		"applicationHandle", app.Handle,
		"agentID", agentID,
		"projectName", projectName,
		"envName", envName,
		"ouID", ouID,
	)
	return nil
}

// DeleteAllByAgent removes all AIApplication records for the given org+project+agent and
// broadcasts deletion to all gateways so they revoke the applications immediately without
// waiting for a reconnect-triggered bulk-sync.
func (s *AIApplicationService) DeleteAllByAgent(ctx context.Context, ouID, projectName, agentID string) error {
	apps, err := s.appRepo.ListByAgent(ctx, ouID, projectName, agentID)
	if err != nil {
		return fmt.Errorf("failed to list AI applications for agent %q in org %q: %w", agentID, ouID, err)
	}

	if err := s.appRepo.DeleteByAgent(ctx, ouID, projectName, agentID); err != nil {
		return fmt.Errorf("failed to delete AI applications for agent %q in org %q: %w", agentID, ouID, err)
	}

	for i := range apps {
		s.broadcastDeletionToAllGateways(ctx, ouID, &apps[i])
	}

	s.logger.Info("Deleted all AI applications for agent", "agentID", agentID, "projectName", projectName, "ouID", ouID, "count", len(apps))
	return nil
}

// broadcastDeletionToAllGateways sends an application.updated event with empty mappings to every
// gateway in the org. The gateway interprets empty mappings as a full revocation of the application,
// stopping per-consumer rate limit enforcement immediately without requiring a reconnect.
func (s *AIApplicationService) broadcastDeletionToAllGateways(ctx context.Context, ouID string, app *models.AIApplication) {
	gateways, err := s.gatewayRepo.GetByOrganizationID(ctx, ouID)
	if err != nil {
		s.logger.Warn("Failed to list gateways for application deletion broadcast; gateway will sync on reconnect",
			"ouID", ouID, "applicationUUID", app.UUID, "error", err)
		return
	}

	event := &models.ApplicationUpdatedEvent{
		ApplicationID:   app.Handle,
		ApplicationUUID: app.UUID.String(),
		ApplicationName: app.Name,
		ApplicationType: "ai-agent",
		Mappings:        []models.ApplicationAPIKeyMapping{},
	}

	for _, gw := range gateways {
		if err := s.gatewayService.BroadcastApplicationUpdatedEvent(gw.UUID.String(), event); err != nil {
			s.logger.Warn("Failed to broadcast application deletion to gateway; will sync on reconnect",
				"gatewayID", gw.UUID, "applicationUUID", app.UUID, "error", err)
		}
	}
}

// broadcastToAllGateways sends an application.updated event to every gateway in the org.
// Errors are logged but not returned so a broadcast failure never blocks the main flow.
func (s *AIApplicationService) broadcastToAllGateways(ctx context.Context, ouID string, app *models.AIApplication, keys []models.StoredAPIKey) {
	gateways, err := s.gatewayRepo.GetByOrganizationID(ctx, ouID)
	if err != nil {
		s.logger.Warn("Failed to list gateways for application broadcast; gateway will sync on reconnect",
			"ouID", ouID, "applicationUUID", app.UUID, "error", err)
		return
	}

	event := applicationUpdatedEvent(app, keys)

	for _, gw := range gateways {
		if err := s.gatewayService.BroadcastApplicationUpdatedEvent(gw.UUID.String(), event); err != nil {
			s.logger.Warn("Failed to broadcast application.updated to gateway; will sync on reconnect",
				"gatewayID", gw.UUID, "applicationUUID", app.UUID, "error", err)
		}
	}
}

// PushToGateway sends one gateway the key links of every AI application in the org. Gateways do not
// fetch these when they reconnect, so without a push they miss links made while they were away.
func (s *AIApplicationService) PushToGateway(ctx context.Context, ouID, gatewayID string) error {
	apps, err := s.appRepo.ListByOrg(ctx, ouID)
	if err != nil {
		return fmt.Errorf("failed to list AI applications: %w", err)
	}
	for i := range apps {
		keys, err := s.apiKeyRepo.ListByApplicationUUID(apps[i].UUID.String())
		if err != nil {
			return fmt.Errorf("failed to list API keys of AI application %s: %w", apps[i].UUID, err)
		}
		if len(keys) == 0 {
			continue
		}
		if err := s.gatewayService.BroadcastApplicationUpdatedEvent(gatewayID, applicationUpdatedEvent(&apps[i], keys)); err != nil {
			return fmt.Errorf("failed to push AI application %s: %w", apps[i].UUID, err)
		}
	}
	return nil
}

// applicationUpdatedEvent builds the event that makes a gateway link exactly these keys to the application.
func applicationUpdatedEvent(app *models.AIApplication, keys []models.StoredAPIKey) *models.ApplicationUpdatedEvent {
	mappings := make([]models.ApplicationAPIKeyMapping, 0, len(keys))
	for _, k := range keys {
		mappings = append(mappings, models.ApplicationAPIKeyMapping{APIKeyUUID: k.UUID.String()})
	}
	return &models.ApplicationUpdatedEvent{
		ApplicationID:   app.Handle,
		ApplicationUUID: app.UUID.String(),
		ApplicationName: app.Name,
		ApplicationType: "ai-agent",
		Mappings:        mappings,
	}
}
