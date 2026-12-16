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
	"errors"
	"fmt"
	"log/slog"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// LLMProviderTemplateService handles LLM provider template business logic
type LLMProviderTemplateService struct {
	templateRepo  repositories.LLMProviderTemplateRepository
	templateStore *LLMTemplateStore
	gatewayRepo   repositories.GatewayRepository
	gatewayEvents *GatewayEventsService
}

// NewLLMProviderTemplateService creates a new LLM provider template service
func NewLLMProviderTemplateService(
	templateRepo repositories.LLMProviderTemplateRepository,
	templateStore *LLMTemplateStore,
	gatewayRepo repositories.GatewayRepository,
	gatewayEvents *GatewayEventsService,
) *LLMProviderTemplateService {
	return &LLMProviderTemplateService{
		templateRepo:  templateRepo,
		templateStore: templateStore,
		gatewayRepo:   gatewayRepo,
		gatewayEvents: gatewayEvents,
	}
}

// Create creates a new LLM provider template
func (s *LLMProviderTemplateService) Create(ouID, createdBy string, template *models.LLMProviderTemplate) (*models.LLMProviderTemplate, error) {
	if template == nil {
		return nil, utils.ErrInvalidInput
	}
	if template.Handle == "" || template.Name == "" {
		return nil, utils.ErrInvalidInput
	}

	// Validate template handle format
	if err := utils.ValidateTemplateHandle(template.Handle); err != nil {
		return nil, errors.Join(utils.ErrInvalidInput, err)
	}

	// Check if handle conflicts with built-in template
	if s.templateStore.Exists(template.Handle) {
		return nil, utils.ErrSystemTemplateOverride
	}

	// Check if template already exists
	exists, err := s.templateRepo.Exists(template.Handle, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to check template exists: %w", err)
	}
	if exists {
		return nil, utils.ErrLLMProviderTemplateExists
	}

	// Set metadata - user templates are never system templates
	template.OUID = ouID
	template.CreatedBy = createdBy
	template.IsSystem = false

	// Serialize configuration
	if err := s.serializeConfiguration(template); err != nil {
		return nil, fmt.Errorf("failed to serialize configuration: %w", err)
	}

	// Create template
	if err := s.templateRepo.Create(template); err != nil {
		return nil, fmt.Errorf("failed to create template: %w", err)
	}
	s.notifyGateways(ouID, LLMProviderTemplateCreatedEvent, template.Handle)

	// Fetch created template
	created, err := s.templateRepo.GetByHandle(template.Handle, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, utils.ErrLLMProviderTemplateNotFound
		}
		return nil, fmt.Errorf("failed to fetch created template: %w", err)
	}

	// Deserialize configuration
	if err := s.deserializeConfiguration(created); err != nil {
		return nil, fmt.Errorf("failed to deserialize configuration: %w", err)
	}

	return created, nil
}

// List lists all LLM provider templates for an organization (built-in + user-defined)
func (s *LLMProviderTemplateService) List(ouID string, limit, offset int) ([]*models.LLMProviderTemplate, int, error) {
	// Get built-in templates from in-memory store
	builtInTemplates := s.templateStore.List()

	// Get user templates from database
	userTemplates, err := s.templateRepo.List(ouID, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list user templates: %w", err)
	}

	// Deserialize configuration for each user template
	for _, t := range userTemplates {
		if err := s.deserializeConfiguration(t); err != nil {
			return nil, 0, fmt.Errorf("failed to deserialize configuration: %w", err)
		}
	}

	// Merge built-in and user templates
	// Built-in templates first, then user templates
	allTemplates := make([]*models.LLMProviderTemplate, 0, len(builtInTemplates)+len(userTemplates))
	allTemplates = append(allTemplates, builtInTemplates...)
	allTemplates = append(allTemplates, userTemplates...)

	// Total count is built-in + user templates
	userCount, err := s.templateRepo.Count(ouID)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to count user templates: %w", err)
	}
	totalCount := s.templateStore.Count() + userCount

	return allTemplates, totalCount, nil
}

// Get retrieves an LLM provider template by ID (checks built-in first, then user templates)
func (s *LLMProviderTemplateService) Get(ouID, templateID string) (*models.LLMProviderTemplate, error) {
	if templateID == "" {
		return nil, utils.ErrInvalidInput
	}

	// Validate template handle format
	if err := utils.ValidateTemplateHandle(templateID); err != nil {
		return nil, errors.Join(utils.ErrInvalidInput, err)
	}

	// First check built-in templates
	if builtInTemplate := s.templateStore.Get(templateID); builtInTemplate != nil {
		return builtInTemplate, nil
	}

	// Then check user templates in database
	template, err := s.templateRepo.GetByHandle(templateID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, utils.ErrLLMProviderTemplateNotFound
		}
		return nil, fmt.Errorf("failed to get template: %w", err)
	}

	// Deserialize configuration
	if err := s.deserializeConfiguration(template); err != nil {
		return nil, fmt.Errorf("failed to deserialize configuration: %w", err)
	}

	return template, nil
}

// GetCustomTemplateManifest renders an organization's custom template as the gateway's LlmProviderTemplate
// manifest.
func (s *LLMProviderTemplateService) GetCustomTemplateManifest(ouID, templateID string) (string, error) {
	if templateID == "" {
		return "", utils.ErrInvalidInput
	}
	if err := utils.ValidateTemplateHandle(templateID); err != nil {
		return "", errors.Join(utils.ErrInvalidInput, err)
	}

	template, err := s.templateRepo.GetByHandle(templateID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", utils.ErrLLMProviderTemplateNotFound
		}
		return "", fmt.Errorf("failed to get template: %w", err)
	}
	if err := s.deserializeConfiguration(template); err != nil {
		return "", fmt.Errorf("failed to deserialize configuration: %w", err)
	}

	manifest, err := RenderLLMProviderTemplate(template)
	if err != nil {
		return "", fmt.Errorf("failed to render template manifest: %w", err)
	}
	return manifest, nil
}

// Update updates an existing LLM provider template
func (s *LLMProviderTemplateService) Update(ouID, templateID string, updates *models.LLMProviderTemplate) (*models.LLMProviderTemplate, error) {
	if templateID == "" || updates == nil {
		return nil, utils.ErrInvalidInput
	}
	if updates.Name == "" {
		return nil, utils.ErrInvalidInput
	}

	// Validate template handle format
	if err := utils.ValidateTemplateHandle(templateID); err != nil {
		return nil, errors.Join(utils.ErrInvalidInput, err)
	}

	// Check if this is a system template (cannot be modified)
	if s.templateStore.Exists(templateID) {
		return nil, utils.ErrSystemTemplateImmutable
	}

	// Set metadata for update
	updates.Handle = templateID
	updates.OUID = ouID
	updates.IsSystem = false // Ensure user templates remain non-system

	// Serialize configuration
	if err := s.serializeConfiguration(updates); err != nil {
		return nil, fmt.Errorf("failed to serialize configuration: %w", err)
	}

	// Update template
	if err := s.templateRepo.Update(updates); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, utils.ErrLLMProviderTemplateNotFound
		}
		return nil, fmt.Errorf("failed to update template: %w", err)
	}
	s.notifyGateways(ouID, LLMProviderTemplateUpdatedEvent, templateID)

	// Fetch updated template
	updated, err := s.templateRepo.GetByHandle(templateID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, utils.ErrLLMProviderTemplateNotFound
		}
		return nil, fmt.Errorf("failed to fetch updated template: %w", err)
	}

	// Deserialize configuration
	if err := s.deserializeConfiguration(updated); err != nil {
		return nil, fmt.Errorf("failed to deserialize configuration: %w", err)
	}

	return updated, nil
}

// Delete deletes an LLM provider template
func (s *LLMProviderTemplateService) Delete(ouID, templateID string) error {
	if templateID == "" {
		return utils.ErrInvalidInput
	}

	// Validate template handle format
	if err := utils.ValidateTemplateHandle(templateID); err != nil {
		return errors.Join(utils.ErrInvalidInput, err)
	}

	// Check if this is a system template (cannot be deleted)
	if s.templateStore.Exists(templateID) {
		return utils.ErrSystemTemplateImmutable
	}

	if err := s.templateRepo.Delete(templateID, ouID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return utils.ErrLLMProviderTemplateNotFound
		}
		return fmt.Errorf("failed to delete template: %w", err)
	}
	s.notifyGateways(ouID, LLMProviderTemplateDeletedEvent, templateID)

	return nil
}

// notifyGateways tells every gateway in the organization that a custom template changed, so a gateway that holds
// the template fetches the new copy (or drops it) and re-applies the providers built from it. A gateway that misses
// the event gets the template before its next deploy of a provider that uses it (LLMProviderKind's prerequisite
// event), or from its full sync on startup. Failures are logged: the template change itself is already saved.
func (s *LLMProviderTemplateService) notifyGateways(ouID, eventType, handle string) {
	gateways, err := s.gatewayRepo.GetByOrganizationID(context.Background(), ouID)
	if err != nil {
		slog.Warn("Failed to list gateways for an LLM provider template event",
			"ouID", ouID, "templateHandle", handle, "type", eventType, "error", err)
		return
	}
	for _, gw := range gateways {
		if err := s.gatewayEvents.BroadcastLLMProviderTemplateEvent(gw.UUID.String(), eventType, handle); err != nil {
			slog.Warn("Failed to send an LLM provider template event to a gateway",
				"gatewayID", gw.UUID, "templateHandle", handle, "type", eventType, "error", err)
		}
	}
}

// serializeConfiguration serializes the template configuration fields into the Configuration JSON field
func (s *LLMProviderTemplateService) serializeConfiguration(template *models.LLMProviderTemplate) error {
	config := map[string]interface{}{}

	if template.Metadata != nil {
		config["metadata"] = template.Metadata
	}
	if template.PromptTokens != nil {
		config["promptTokens"] = template.PromptTokens
	}
	if template.CompletionTokens != nil {
		config["completionTokens"] = template.CompletionTokens
	}
	if template.TotalTokens != nil {
		config["totalTokens"] = template.TotalTokens
	}
	if template.RemainingTokens != nil {
		config["remainingTokens"] = template.RemainingTokens
	}
	if template.RequestModel != nil {
		config["requestModel"] = template.RequestModel
	}
	if template.ResponseModel != nil {
		config["responseModel"] = template.ResponseModel
	}
	if template.OpenAPISpec != "" {
		config["openapi"] = template.OpenAPISpec
	}

	configJSON, err := json.Marshal(config)
	if err != nil {
		return err
	}

	template.Configuration = string(configJSON)
	return nil
}

// deserializeConfiguration deserializes the Configuration JSON field into the template configuration fields
func (s *LLMProviderTemplateService) deserializeConfiguration(template *models.LLMProviderTemplate) error {
	if template.Configuration == "" {
		return nil
	}

	var config struct {
		Metadata         *models.LLMProviderTemplateMetadata `json:"metadata,omitempty"`
		PromptTokens     *models.ExtractionIdentifier        `json:"promptTokens,omitempty"`
		CompletionTokens *models.ExtractionIdentifier        `json:"completionTokens,omitempty"`
		TotalTokens      *models.ExtractionIdentifier        `json:"totalTokens,omitempty"`
		RemainingTokens  *models.ExtractionIdentifier        `json:"remainingTokens,omitempty"`
		RequestModel     *models.ExtractionIdentifier        `json:"requestModel,omitempty"`
		ResponseModel    *models.ExtractionIdentifier        `json:"responseModel,omitempty"`
		OpenAPISpec      string                              `json:"openapi,omitempty"`
	}

	if err := json.Unmarshal([]byte(template.Configuration), &config); err != nil {
		return err
	}

	template.Metadata = config.Metadata
	template.PromptTokens = config.PromptTokens
	template.CompletionTokens = config.CompletionTokens
	template.TotalTokens = config.TotalTokens
	template.RemainingTokens = config.RemainingTokens
	template.RequestModel = config.RequestModel
	template.ResponseModel = config.ResponseModel
	template.OpenAPISpec = config.OpenAPISpec

	return nil
}
