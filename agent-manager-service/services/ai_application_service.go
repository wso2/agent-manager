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

package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"sync"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/clients/openchoreosvc/client"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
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
	ocClient       client.OpenChoreoClient
	logger         *slog.Logger

	pushMu sync.Mutex
	pushes map[string]context.CancelFunc // scheduled pushes by gateway ID
}

// NewAIApplicationService creates a new AIApplicationService.
func NewAIApplicationService(
	appRepo repositories.AIApplicationRepository,
	apiKeyRepo repositories.APIKeyRepository,
	gatewayRepo repositories.GatewayRepository,
	gatewayService *GatewayEventsService,
	ocClient client.OpenChoreoClient,
	logger *slog.Logger,
) *AIApplicationService {
	return &AIApplicationService{
		appRepo:        appRepo,
		apiKeyRepo:     apiKeyRepo,
		gatewayRepo:    gatewayRepo,
		gatewayService: gatewayService,
		ocClient:       ocClient,
		logger:         logger,
		pushes:         map[string]context.CancelFunc{},
	}
}

// EnsureAndBind upserts the AIApplication for the given agent+environment and tells every
// gateway which API keys belong to it. Call it after saving the keys and the environment mapping. Returns the application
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
	envUUIDs, err := s.environmentUUIDs(ctx, ouID)
	if err != nil {
		return nil, created, err
	}
	envUUID, ok := envUUIDs[envName]
	if !ok {
		return nil, created, fmt.Errorf("%w: %s", utils.ErrEnvironmentNotFound, envName)
	}
	keys, err := s.apiKeyRepo.ListByAgentEnvironment(ctx, ouID, projectName, agentID, envUUID)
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

// DeleteIfUnused deletes the application unless the agent still has API keys in the environment. A concurrent save
// can commit keys after that check and reuse the application just before it is deleted, so the keys are checked again
// afterwards and the application is recreated if there are any.
func (s *AIApplicationService) DeleteIfUnused(ctx context.Context, ouID, projectName, agentID, envName string, envUUID uuid.UUID) error {
	keys, err := s.apiKeyRepo.ListByAgentEnvironment(ctx, ouID, projectName, agentID, envUUID)
	if err != nil {
		return fmt.Errorf("failed to list API keys of AI application: %w", err)
	}
	if len(keys) > 0 {
		return nil
	}
	app, err := s.appRepo.GetByAgentEnv(ctx, ouID, projectName, agentID, envName)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return fmt.Errorf("failed to fetch AI application before delete: %w", err)
	}
	if err := s.Delete(ctx, ouID, projectName, agentID, envName); err != nil {
		return err
	}
	keys, err = s.apiKeyRepo.ListByAgentEnvironment(ctx, ouID, projectName, agentID, envUUID)
	if err != nil {
		return fmt.Errorf("failed to list API keys after deleting the AI application: %w", err)
	}
	if len(keys) == 0 {
		return nil
	}
	if _, _, err := s.EnsureAndBind(ctx, ouID, projectName, agentID, envName, app.Handle, app.Name); err != nil {
		return fmt.Errorf("failed to recreate AI application that came into use: %w", err)
	}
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
		if err := s.gatewayService.BroadcastApplicationUpdatedEvent(context.WithoutCancel(ctx), gw.UUID.String(), event); err != nil {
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
		if err := s.gatewayService.BroadcastApplicationUpdatedEvent(context.WithoutCancel(ctx), gw.UUID.String(), event); err != nil {
			s.logger.Warn("Failed to broadcast application.updated to gateway; will sync on reconnect",
				"gatewayID", gw.UUID, "applicationUUID", app.UUID, "error", err)
		}
	}
}

// AIApplicationKeys is an AI application with the API keys that belong to it.
type AIApplicationKeys struct {
	Application models.AIApplication
	Keys        []models.StoredAPIKey
}

// ListWithKeys returns every AI application in the org with its API keys. An application whose
// environment no longer exists is returned without keys.
func (s *AIApplicationService) ListWithKeys(ctx context.Context, ouID string) ([]AIApplicationKeys, error) {
	apps, err := s.appRepo.ListByOrg(ctx, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to list AI applications: %w", err)
	}
	if len(apps) == 0 {
		return []AIApplicationKeys{}, nil
	}
	envUUIDs, err := s.environmentUUIDs(ctx, ouID)
	if err != nil {
		return nil, err
	}
	result := make([]AIApplicationKeys, 0, len(apps))
	for _, app := range apps {
		entry := AIApplicationKeys{Application: app, Keys: []models.StoredAPIKey{}}
		if envUUID, ok := envUUIDs[app.EnvironmentName]; ok {
			entry.Keys, err = s.apiKeyRepo.ListByAgentEnvironment(ctx, ouID, app.ProjectName, app.AgentID, envUUID)
			if err != nil {
				return nil, fmt.Errorf("failed to list API keys of AI application %s: %w", app.UUID, err)
			}
		}
		result = append(result, entry)
	}
	return result, nil
}

// environmentUUIDs maps environment names to UUIDs. AI applications store the name, while the
// mappings that lead to their keys store the UUID.
func (s *AIApplicationService) environmentUUIDs(ctx context.Context, ouID string) (map[string]uuid.UUID, error) {
	envs, err := s.ocClient.ListEnvironments(ctx, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to list environments: %w", err)
	}
	result := make(map[string]uuid.UUID, len(envs))
	for _, env := range envs {
		id, err := uuid.Parse(env.UUID)
		if err != nil {
			return nil, fmt.Errorf("invalid UUID of environment %q: %w", env.Name, err)
		}
		result[env.Name] = id
	}
	return result, nil
}

// keyLinkPushTimes are how long after a gateway asked for its API keys it is sent their links. It drops links to keys it
// hasn't stored yet and doesn't report when it is done storing them, so a second push covers a slow or large sync.
var keyLinkPushTimes = []time.Duration{5 * time.Second, 30 * time.Second}

// keyLinkPushTimeout bounds one push.
const keyLinkPushTimeout = time.Minute

// SchedulePush sends a gateway the key links of the org's AI applications once it has had time to store the API keys it
// just fetched. It doesn't block, outlives ctx, and replaces a push already scheduled for the gateway.
func (s *AIApplicationService) SchedulePush(ctx context.Context, ouID, gatewayID string) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	s.pushMu.Lock()
	if cancelPrevious, ok := s.pushes[gatewayID]; ok {
		cancelPrevious()
	}
	s.pushes[gatewayID] = cancel
	s.pushMu.Unlock()

	go func() {
		defer func() {
			if r := recover(); r != nil {
				s.logger.Error("Panic while pushing AI application key links", "gatewayID", gatewayID, "ouID", ouID, "panic", r)
			}
			s.pushMu.Lock()
			if ctx.Err() == nil { // not replaced, so the entry is still this push's
				delete(s.pushes, gatewayID)
			}
			s.pushMu.Unlock()
			cancel()
		}()
		start := time.Now()
		for _, at := range keyLinkPushTimes {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Until(start.Add(at))):
			}
			pushCtx, cancelPush := context.WithTimeout(ctx, keyLinkPushTimeout)
			err := s.PushToGateway(pushCtx, ouID, gatewayID)
			cancelPush()
			if err != nil && ctx.Err() == nil {
				s.logger.Error("Failed to push AI application key links; agents may share consumer rate limits until the next push",
					"gatewayID", gatewayID, "ouID", ouID, "error", err)
			}
		}
	}()
}

// maxKeyPushes bounds how often PushToGateway resends an application whose keys keep changing.
const maxKeyPushes = 3

// PushToGateway sends one gateway the key links of every AI application in the org. Gateways do not
// fetch these when they reconnect, so without a push they miss links made while they were away.
func (s *AIApplicationService) PushToGateway(ctx context.Context, ouID, gatewayID string) error {
	apps, err := s.appRepo.ListByOrg(ctx, ouID)
	if err != nil {
		return fmt.Errorf("failed to list AI applications: %w", err)
	}
	if len(apps) == 0 {
		return nil
	}
	envUUIDs, err := s.environmentUUIDs(ctx, ouID)
	if err != nil {
		return err
	}
	for i := range apps {
		envUUID, ok := envUUIDs[apps[i].EnvironmentName]
		if !ok {
			continue
		}
		if err := s.pushApplication(ctx, gatewayID, &apps[i], envUUID); err != nil {
			return fmt.Errorf("failed to push AI application %s: %w", apps[i].UUID, err)
		}
	}
	return nil
}

// pushApplication sends one gateway the application's keys, and sends them again if they changed
// meanwhile. The gateway keeps the list that arrives last, so a list read before a concurrent save but
// published after it would otherwise unlink the keys that save added.
func (s *AIApplicationService) pushApplication(ctx context.Context, gatewayID string, app *models.AIApplication, envUUID uuid.UUID) error {
	sent := map[uuid.UUID]bool{}
	for range maxKeyPushes {
		keys, err := s.apiKeyRepo.ListByAgentEnvironment(ctx, app.OUID, app.ProjectName, app.AgentID, envUUID)
		if err != nil {
			return fmt.Errorf("failed to list API keys: %w", err)
		}
		current := make(map[uuid.UUID]bool, len(keys))
		for _, k := range keys {
			current[k.UUID] = true
		}
		if maps.Equal(sent, current) {
			return nil
		}
		if err := s.gatewayService.BroadcastApplicationUpdatedEvent(ctx, gatewayID, applicationUpdatedEvent(app, keys)); err != nil {
			return err
		}
		sent = current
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
