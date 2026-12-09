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

package gwrepo

import (
	"encoding/json"
	"errors"
	"maps"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

type llmProviderTemplateConfig struct {
	Metadata         *gwmodels.LLMProviderTemplateMetadata `json:"metadata,omitempty"`
	PromptTokens     *gwmodels.ExtractionIdentifier        `json:"promptTokens,omitempty"`
	CompletionTokens *gwmodels.ExtractionIdentifier        `json:"completionTokens,omitempty"`
	TotalTokens      *gwmodels.ExtractionIdentifier        `json:"totalTokens,omitempty"`
	RemainingTokens  *gwmodels.ExtractionIdentifier        `json:"remainingTokens,omitempty"`
	RequestModel     *gwmodels.ExtractionIdentifier        `json:"requestModel,omitempty"`
	ResponseModel    *gwmodels.ExtractionIdentifier        `json:"responseModel,omitempty"`
}

// LLMProviderTemplateRepository defines the interface for LLM provider template persistence
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg gwrepomocks -out gwrepomocks/llm_provider_template_repository_mock.go . LLMProviderTemplateRepository:LLMProviderTemplateRepositoryMock
type LLMProviderTemplateRepository interface {
	Create(t *gwmodels.LLMProviderTemplate) error
	GetByHandle(templateHandle, orgUUID string) (*gwmodels.LLMProviderTemplate, error)
	GetByUUID(uuid, orgUUID string) (*gwmodels.LLMProviderTemplate, error)
	List(orgUUID string, limit, offset int) ([]*gwmodels.LLMProviderTemplate, error)
	Count(orgUUID string) (int, error)
	Update(t *gwmodels.LLMProviderTemplate) error
	// UpdateIfNewer is Update dated at, made only while the stored updated_at is before at, and leaving the description
	// as stored. It reports whether it wrote; false (and no error) when the template is gone or holds a change as new
	// or newer.
	UpdateIfNewer(t *gwmodels.LLMProviderTemplate, at time.Time) (bool, error)
	// UpdateDescription writes only the description and leaves updated_at as it is, so the importer's watermark
	// against gateway pushes does not move. It is gorm.ErrRecordNotFound when the template is gone.
	UpdateDescription(templateHandle, orgUUID, description string) error
	Delete(templateID, orgUUID string) error
	Exists(templateID, orgUUID string) (bool, error)
	// WithTx returns the repository bound to tx.
	WithTx(tx *gorm.DB) LLMProviderTemplateRepository
}

// LLMProviderTemplateRepo implements LLMProviderTemplateRepository using GORM
type LLMProviderTemplateRepo struct {
	db *gorm.DB
}

// NewLLMProviderTemplateRepo creates a new LLM provider template repository
func NewLLMProviderTemplateRepo(db *gorm.DB) LLMProviderTemplateRepository {
	return &LLMProviderTemplateRepo{db: db}
}

// WithTx returns the repository bound to tx.
func (r *LLMProviderTemplateRepo) WithTx(tx *gorm.DB) LLMProviderTemplateRepository {
	return &LLMProviderTemplateRepo{db: tx}
}

// unmarshalConfig unmarshals the Configuration JSON into the template's parsed fields
func unmarshalConfig(template *gwmodels.LLMProviderTemplate) error {
	if template.Configuration == "" {
		return nil
	}

	var cfg llmProviderTemplateConfig
	if err := json.Unmarshal([]byte(template.Configuration), &cfg); err != nil {
		return err
	}

	template.Metadata = cfg.Metadata
	template.PromptTokens = cfg.PromptTokens
	template.CompletionTokens = cfg.CompletionTokens
	template.TotalTokens = cfg.TotalTokens
	template.RemainingTokens = cfg.RemainingTokens
	template.RequestModel = cfg.RequestModel
	template.ResponseModel = cfg.ResponseModel

	return nil
}

// Create inserts a new LLM provider template. A non-zero CreatedAt is kept (normalised to UTC microseconds) and
// dates the template; a zero one becomes now.
func (r *LLMProviderTemplateRepo) Create(t *gwmodels.LLMProviderTemplate) error {
	if t.UUID == uuid.Nil {
		t.UUID = uuid.Must(uuid.NewV7())
	}
	if t.CreatedAt.IsZero() {
		t.CreatedAt = dbx.Now()
	} else {
		t.CreatedAt = t.CreatedAt.UTC().Truncate(time.Microsecond)
	}
	t.UpdatedAt = t.CreatedAt
	// Stored templates are the org's own; built-in templates ship in code.
	t.IsSystem = false
	if t.Origin == "" {
		t.Origin = gwmodels.OriginControlPlane
	}

	configJSON, err := json.Marshal(&llmProviderTemplateConfig{
		Metadata:         t.Metadata,
		PromptTokens:     t.PromptTokens,
		CompletionTokens: t.CompletionTokens,
		TotalTokens:      t.TotalTokens,
		RemainingTokens:  t.RemainingTokens,
		RequestModel:     t.RequestModel,
		ResponseModel:    t.ResponseModel,
	})
	if err != nil {
		return err
	}

	t.Configuration = string(configJSON)

	return r.db.Create(t).Error
}

// GetByID retrieves an LLM provider template by ID (handle)
func (r *LLMProviderTemplateRepo) GetByHandle(templateHandle, orgUUID string) (*gwmodels.LLMProviderTemplate, error) {
	var template gwmodels.LLMProviderTemplate
	err := r.db.Where("handle = ? AND org_id = ?", templateHandle, orgUUID).
		First(&template).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		return nil, err
	}

	if err := unmarshalConfig(&template); err != nil {
		return nil, err
	}

	return &template, nil
}

// GetByUUID retrieves an LLM provider template by UUID
func (r *LLMProviderTemplateRepo) GetByUUID(uuid, orgUUID string) (*gwmodels.LLMProviderTemplate, error) {
	var template gwmodels.LLMProviderTemplate
	err := r.db.Where("id = ? AND org_id = ?", uuid, orgUUID).
		First(&template).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		return nil, err
	}

	if err := unmarshalConfig(&template); err != nil {
		return nil, err
	}

	return &template, nil
}

// List retrieves LLM provider templates with pagination
func (r *LLMProviderTemplateRepo) List(orgUUID string, limit, offset int) ([]*gwmodels.LLMProviderTemplate, error) {
	var templates []*gwmodels.LLMProviderTemplate
	err := r.db.Where("org_id = ?", orgUUID).
		Order("created_at DESC").
		Limit(limit).
		Offset(offset).
		Find(&templates).Error
	if err != nil {
		return nil, err
	}

	// Unmarshal configuration for each template
	for _, template := range templates {
		if err := unmarshalConfig(template); err != nil {
			return nil, err
		}
	}

	return templates, nil
}

// Count counts LLM provider templates for an organization
func (r *LLMProviderTemplateRepo) Count(orgUUID string) (int, error) {
	var count int64
	err := r.db.Model(&gwmodels.LLMProviderTemplate{}).
		Where("org_id = ?", orgUUID).
		Count(&count).Error
	return int(count), err
}

// Update modifies an existing LLM provider template
func (r *LLMProviderTemplateRepo) Update(t *gwmodels.LLMProviderTemplate) error {
	wrote, err := r.update(t, time.Now().UTC().Truncate(time.Microsecond), nil, map[string]any{"description": t.Description})
	if err != nil {
		return err
	}
	if !wrote {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// UpdateDescription implements LLMProviderTemplateRepository.
func (r *LLMProviderTemplateRepo) UpdateDescription(templateHandle, orgUUID, description string) error {
	result := r.db.Model(&gwmodels.LLMProviderTemplate{}).
		Where("handle = ? AND org_id = ?", templateHandle, orgUUID).
		UpdateColumn("description", description)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// UpdateIfNewer implements LLMProviderTemplateRepository. The condition is part of the UPDATE, so a newer write that
// commits first leaves this one nothing to update, rather than being overwritten.
func (r *LLMProviderTemplateRepo) UpdateIfNewer(t *gwmodels.LLMProviderTemplate, at time.Time) (bool, error) {
	at = at.UTC().Truncate(time.Microsecond)
	return r.update(t, at, func(q *gorm.DB) *gorm.DB { return q.Where("updated_at < ?", at) }, nil)
}

// update writes the template's name and configuration, and the columns in also, dated at, to the row its handle
// names where cond (when set) also holds, and reports whether it wrote.
func (r *LLMProviderTemplateRepo) update(
	t *gwmodels.LLMProviderTemplate, at time.Time, cond func(*gorm.DB) *gorm.DB, also map[string]any,
) (bool, error) {
	// Marshal configuration from parsed fields
	configJSON, err := json.Marshal(&llmProviderTemplateConfig{
		Metadata:         t.Metadata,
		PromptTokens:     t.PromptTokens,
		CompletionTokens: t.CompletionTokens,
		TotalTokens:      t.TotalTokens,
		RemainingTokens:  t.RemainingTokens,
		RequestModel:     t.RequestModel,
		ResponseModel:    t.ResponseModel,
	})
	if err != nil {
		return false, err
	}
	t.Configuration = string(configJSON)

	q := r.db.Model(&gwmodels.LLMProviderTemplate{}).Where("handle = ? AND org_id = ?", t.Handle, t.OUID)
	if cond != nil {
		q = cond(q)
	}
	columns := map[string]any{
		"name": t.Name,
		// Already encoded above: wrapping it again would store a JSON string.
		"configuration": t.Configuration,
		"updated_at":    at,
	}
	maps.Copy(columns, also)
	result := q.Updates(columns)
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected == 0 {
		return false, nil
	}
	t.UpdatedAt = at
	return true, nil
}

// Delete removes an LLM provider template that no LLM provider of the org uses. A template still in use is
// ErrLLMProviderTemplateInUse; the check and the delete are one statement.
func (r *LLMProviderTemplateRepo) Delete(templateID, orgUUID string) error {
	inUse := r.db.Model(&gwmodels.LLMProvider{}).Select("1").
		Where("org_id = ? AND template_handle = ?", orgUUID, templateID)
	result := r.db.Where("handle = ? AND org_id = ?", templateID, orgUUID).
		Where("NOT EXISTS (?)", inUse).
		Delete(&gwmodels.LLMProviderTemplate{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected > 0 {
		return nil
	}
	exists, err := r.Exists(templateID, orgUUID)
	if err != nil {
		return err
	}
	if exists {
		return gwerr.ErrLLMProviderTemplateInUse
	}
	return gorm.ErrRecordNotFound
}

// Exists checks if an LLM provider template exists
func (r *LLMProviderTemplateRepo) Exists(templateID, orgUUID string) (bool, error) {
	var count int64
	err := r.db.Model(&gwmodels.LLMProviderTemplate{}).
		Where("handle = ? AND org_id = ?", templateID, orgUUID).
		Count(&count).Error
	if err != nil {
		return false, err
	}
	return count > 0, nil
}
