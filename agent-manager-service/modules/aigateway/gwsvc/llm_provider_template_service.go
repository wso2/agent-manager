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

package gwsvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// LLMProviderTemplateService handles LLM provider template business logic
type LLMProviderTemplateService struct {
	templateRepo  gwrepo.LLMProviderTemplateRepository
	templateStore *LLMTemplateStore
	imports       *GatewayImports
}

// NewLLMProviderTemplateService creates a new LLM provider template service
func NewLLMProviderTemplateService(
	templateRepo gwrepo.LLMProviderTemplateRepository,
	templateStore *LLMTemplateStore,
	imports *GatewayImports,
) *LLMProviderTemplateService {
	return &LLMProviderTemplateService{
		templateRepo:  templateRepo,
		templateStore: templateStore,
		imports:       imports,
	}
}

// Create creates a new LLM provider template
func (s *LLMProviderTemplateService) Create(ouID, createdBy string, template *gwmodels.LLMProviderTemplate) (*gwmodels.LLMProviderTemplate, error) {
	if template == nil {
		return nil, httpx.ErrInvalidInput
	}
	if template.Handle == "" || template.Name == "" {
		return nil, httpx.ErrInvalidInput
	}

	// Validate template handle format
	if err := gwutil.ValidateTemplateHandle(template.Handle); err != nil {
		return nil, errors.Join(httpx.ErrInvalidInput, err)
	}

	// Check if handle conflicts with built-in template
	if s.templateStore.Exists(template.Handle) {
		return nil, gwerr.ErrSystemTemplateOverride
	}

	// Check if template already exists
	exists, err := s.templateRepo.Exists(template.Handle, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to check template exists: %w", err)
	}
	if exists {
		return nil, gwerr.ErrLLMProviderTemplateExists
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

	// Fetch created template
	created, err := s.templateRepo.GetByHandle(template.Handle, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrLLMProviderTemplateNotFound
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
func (s *LLMProviderTemplateService) List(ouID string, limit, offset int) ([]*gwmodels.LLMProviderTemplate, int, error) {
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

	if err := s.fillOrigins(ouID, userTemplates); err != nil {
		return nil, 0, err
	}

	// Merge built-in and user templates
	// Built-in templates first, then user templates
	allTemplates := make([]*gwmodels.LLMProviderTemplate, 0, len(builtInTemplates)+len(userTemplates))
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
func (s *LLMProviderTemplateService) Get(ouID, templateID string) (*gwmodels.LLMProviderTemplate, error) {
	if templateID == "" {
		return nil, httpx.ErrInvalidInput
	}

	// Validate template handle format
	if err := gwutil.ValidateTemplateHandle(templateID); err != nil {
		return nil, errors.Join(httpx.ErrInvalidInput, err)
	}

	// First check built-in templates
	if builtInTemplate := s.templateStore.Get(templateID); builtInTemplate != nil {
		return builtInTemplate, nil
	}

	// Then check user templates in database
	template, err := s.templateRepo.GetByHandle(templateID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrLLMProviderTemplateNotFound
		}
		return nil, fmt.Errorf("failed to get template: %w", err)
	}

	// Deserialize configuration
	if err := s.deserializeConfiguration(template); err != nil {
		return nil, fmt.Errorf("failed to deserialize configuration: %w", err)
	}

	if err := s.fillOrigins(ouID, []*gwmodels.LLMProviderTemplate{template}); err != nil {
		return nil, err
	}
	return template, nil
}

// FillOrigin sets where template was created, unless a read already did.
func (s *LLMProviderTemplateService) FillOrigin(ouID string, template *gwmodels.LLMProviderTemplate) error {
	if template.Origin != "" {
		return nil
	}
	return s.fillOrigins(ouID, []*gwmodels.LLMProviderTemplate{template})
}

// fillOrigins sets where each of templates was created, with one lookup for all of them. Built-in templates are
// never passed: they are AMP's own and report the control plane by default.
func (s *LLMProviderTemplateService) fillOrigins(ouID string, templates []*gwmodels.LLMProviderTemplate) error {
	ids := make([]uuid.UUID, len(templates))
	for i, t := range templates {
		ids[i] = t.UUID
	}
	origins, err := s.imports.Origins(context.Background(), ouID, ids)
	if err != nil {
		return fmt.Errorf("failed to read where templates were created: %w", err)
	}
	for _, t := range templates {
		o := origins[t.UUID]
		t.Origin, t.SourceGatewayID, t.SourceGatewayName = o.Origin, o.SourceGatewayID, o.SourceGatewayName
	}
	return nil
}

// Update updates an existing LLM provider template
func (s *LLMProviderTemplateService) Update(ouID, templateID string, updates *gwmodels.LLMProviderTemplate) (*gwmodels.LLMProviderTemplate, error) {
	if templateID == "" || updates == nil {
		return nil, httpx.ErrInvalidInput
	}
	if updates.Name == "" {
		return nil, httpx.ErrInvalidInput
	}

	// Validate template handle format
	if err := gwutil.ValidateTemplateHandle(templateID); err != nil {
		return nil, errors.Join(httpx.ErrInvalidInput, err)
	}

	// Check if this is a system template (cannot be modified)
	if s.templateStore.Exists(templateID) {
		return nil, gwerr.ErrSystemTemplateImmutable
	}
	if err := s.refuseImported(ouID, templateID); err != nil {
		return nil, err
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
			return nil, gwerr.ErrLLMProviderTemplateNotFound
		}
		return nil, fmt.Errorf("failed to update template: %w", err)
	}

	// Fetch updated template
	updated, err := s.templateRepo.GetByHandle(templateID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrLLMProviderTemplateNotFound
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
		return httpx.ErrInvalidInput
	}

	// Validate template handle format
	if err := gwutil.ValidateTemplateHandle(templateID); err != nil {
		return errors.Join(httpx.ErrInvalidInput, err)
	}

	// Check if this is a system template (cannot be deleted)
	if s.templateStore.Exists(templateID) {
		return gwerr.ErrSystemTemplateImmutable
	}
	imported, err := s.importedTemplate(ouID, templateID)
	if err != nil {
		return err
	}
	if imported != nil {
		// A gateway's template is forgotten with nothing sent; the gateway keeps its copy.
		err = s.imports.Forget(context.Background(), ouID, imported.UUID, nil, func(tx *gorm.DB) error {
			return s.templateRepo.WithTx(tx).Delete(templateID, ouID)
		})
	} else {
		err = s.templateRepo.Delete(templateID, ouID)
	}
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return gwerr.ErrLLMProviderTemplateNotFound
		}
		return fmt.Errorf("failed to delete template: %w", err)
	}

	return nil
}

// refuseImported refuses any change to the organization's template when a gateway created it. A missing template is
// left for the write to report.
func (s *LLMProviderTemplateService) refuseImported(ouID, handle string) error {
	tpl, err := s.templateRepo.GetByHandle(handle, ouID)
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && tpl == nil) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to get template: %w", err)
	}
	return s.imports.RefuseIfImported(context.Background(), ouID, tpl.UUID)
}

// importedTemplate is the organization's template when a gateway created it, else nil. A missing template is left
// for the write to report.
func (s *LLMProviderTemplateService) importedTemplate(ouID, handle string) (*gwmodels.LLMProviderTemplate, error) {
	tpl, err := s.templateRepo.GetByHandle(handle, ouID)
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && tpl == nil) {
		return nil, nil //nolint:nilnil // no template means nothing was imported
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get template: %w", err)
	}
	imported, err := s.imports.Imported(context.Background(), ouID, tpl.UUID)
	if err != nil || !imported {
		return nil, err
	}
	return tpl, nil
}

// serializeConfiguration serializes the template configuration fields into the Configuration JSON field
func (s *LLMProviderTemplateService) serializeConfiguration(template *gwmodels.LLMProviderTemplate) error {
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

	configJSON, err := json.Marshal(config)
	if err != nil {
		return err
	}

	template.Configuration = string(configJSON)
	return nil
}

// deserializeConfiguration deserializes the Configuration JSON field into the template configuration fields
func (s *LLMProviderTemplateService) deserializeConfiguration(template *gwmodels.LLMProviderTemplate) error {
	if template.Configuration == "" {
		return nil
	}

	var config struct {
		Metadata         *gwmodels.LLMProviderTemplateMetadata `json:"metadata,omitempty"`
		PromptTokens     *gwmodels.ExtractionIdentifier        `json:"promptTokens,omitempty"`
		CompletionTokens *gwmodels.ExtractionIdentifier        `json:"completionTokens,omitempty"`
		TotalTokens      *gwmodels.ExtractionIdentifier        `json:"totalTokens,omitempty"`
		RemainingTokens  *gwmodels.ExtractionIdentifier        `json:"remainingTokens,omitempty"`
		RequestModel     *gwmodels.ExtractionIdentifier        `json:"requestModel,omitempty"`
		ResponseModel    *gwmodels.ExtractionIdentifier        `json:"responseModel,omitempty"`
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

	return nil
}
