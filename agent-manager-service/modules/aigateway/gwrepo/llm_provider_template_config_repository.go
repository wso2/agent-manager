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
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// LLMProviderTemplateConfigRepository stores the gateway settings of an
// organization's own LLM provider templates, keyed by the template's handle.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg gwrepomocks -out gwrepomocks/llm_provider_template_config_repository_mock.go . LLMProviderTemplateConfigRepository:LLMProviderTemplateConfigRepositoryMock
type LLMProviderTemplateConfigRepository interface {
	// Get is the template's settings, or the zero settings when none are stored.
	Get(orgUUID, templateHandle string) (gwmodels.TokenExtraction, error)
	// Put stores the template's settings, replacing any it had.
	Put(orgUUID, templateHandle string, cfg gwmodels.TokenExtraction) error
	// PutTx is Put inside the transaction tx. It opens no savepoint, so a managed unit may run it.
	PutTx(ctx context.Context, tx *gorm.DB, orgUUID, templateHandle string, cfg gwmodels.TokenExtraction) error
}

// LLMProviderTemplateConfigRepo implements LLMProviderTemplateConfigRepository using GORM
type LLMProviderTemplateConfigRepo struct {
	db *gorm.DB
}

// NewLLMProviderTemplateConfigRepo creates a new LLM provider template config repository
func NewLLMProviderTemplateConfigRepo(db *gorm.DB) LLMProviderTemplateConfigRepository {
	return &LLMProviderTemplateConfigRepo{db: db}
}

func (r *LLMProviderTemplateConfigRepo) Get(orgUUID, templateHandle string) (gwmodels.TokenExtraction, error) {
	var row gwmodels.LLMProviderTemplateConfig
	err := r.db.Where("org_id = ? AND template_handle = ?", orgUUID, templateHandle).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return gwmodels.TokenExtraction{}, nil
	}
	if err != nil {
		return gwmodels.TokenExtraction{}, err
	}
	var cfg gwmodels.TokenExtraction
	if err := json.Unmarshal([]byte(row.Configuration), &cfg); err != nil {
		return gwmodels.TokenExtraction{}, err
	}
	return cfg, nil
}

func (r *LLMProviderTemplateConfigRepo) Put(orgUUID, templateHandle string, cfg gwmodels.TokenExtraction) error {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	now := dbx.Now()
	row := &gwmodels.LLMProviderTemplateConfig{
		OUID: orgUUID, TemplateHandle: templateHandle, Configuration: string(raw), CreatedAt: now, UpdatedAt: now,
	}
	_, err = dbx.Upsert(r.db, row, func(db *gorm.DB) error {
		return db.Model(&gwmodels.LLMProviderTemplateConfig{}).
			Where("org_id = ? AND template_handle = ?", orgUUID, templateHandle).
			Updates(map[string]any{"configuration": row.Configuration, "updated_at": now}).Error
	})
	return err
}

func (r *LLMProviderTemplateConfigRepo) PutTx(
	ctx context.Context, tx *gorm.DB, orgUUID, templateHandle string, cfg gwmodels.TokenExtraction,
) error {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("failed to encode the template's gateway settings: %w", err)
	}
	db := tx.WithContext(ctx)
	now := dbx.Now()
	where := "org_id = ? AND template_handle = ?"
	var found int64
	if err := db.Model(&gwmodels.LLMProviderTemplateConfig{}).Where(where, orgUUID, templateHandle).Count(&found).Error; err != nil {
		return fmt.Errorf("failed to read the template's gateway settings: %w", err)
	}
	if found > 0 {
		err = db.Model(&gwmodels.LLMProviderTemplateConfig{}).Where(where, orgUUID, templateHandle).
			Updates(map[string]any{"configuration": string(raw), "updated_at": now}).Error
		if err != nil {
			return fmt.Errorf("failed to update the template's gateway settings: %w", err)
		}
		return nil
	}
	err = db.Create(&gwmodels.LLMProviderTemplateConfig{
		OUID: orgUUID, TemplateHandle: templateHandle, Configuration: string(raw), CreatedAt: now, UpdatedAt: now,
	}).Error
	if err != nil {
		return fmt.Errorf("failed to create the template's gateway settings: %w", err)
	}
	return nil
}

// DeleteLLMProviderTemplateConfig removes the gateway settings of a deleted
// template, inside the core's delete transaction tx.
func DeleteLLMProviderTemplateConfig(tx *gorm.DB, orgUUID, templateHandle string) error {
	return tx.Where("org_id = ? AND template_handle = ?", orgUUID, templateHandle).
		Delete(&gwmodels.LLMProviderTemplateConfig{}).Error
}
