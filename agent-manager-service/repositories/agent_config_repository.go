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

package repositories

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wso2/agent-manager/agent-manager-service/models"
)

// ErrAgentConfigNotFound is returned when no agent config exists for the given agent and environment.
var ErrAgentConfigNotFound = errors.New("agent config not found")

// AgentConfigRepository defines the interface for agent configuration operations
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg repomocks -out repomocks/agent_config_repository_mock.go . AgentConfigRepository:AgentConfigRepositoryMock
type AgentConfigRepository interface {
	// Upsert creates or updates an agent config for a specific environment
	Upsert(ctx context.Context, config *models.AgentConfig) error

	// CreateIfAbsent inserts the config unless the environment already has one, which it leaves untouched.
	CreateIfAbsent(ctx context.Context, config *models.AgentConfig) error

	// WithTx returns the repository bound to tx.
	WithTx(tx *gorm.DB) AgentConfigRepository

	// Get retrieves agent config for a specific agent and environment
	Get(ctx context.Context, ouID, projectName, agentName, environmentName string) (*models.AgentConfig, error)

	// ListByAgent returns the agent's config in every environment that has one.
	ListByAgent(ctx context.Context, ouID, projectName, agentName string) ([]models.AgentConfig, error)

	// DeleteAllByAgent removes all configs for an agent (used when agent is deleted)
	DeleteAllByAgent(ctx context.Context, ouID, projectName, agentName string) error
	// DeleteForEnvironment removes every agent's config for a deleted environment.
	DeleteForEnvironment(ctx context.Context, ouID, environmentName string) error
}

// AgentConfigRepo implements AgentConfigRepository using GORM
type AgentConfigRepo struct {
	db *gorm.DB
}

// NewAgentConfigRepo creates a new agent config repository
func NewAgentConfigRepo(db *gorm.DB) AgentConfigRepository {
	return &AgentConfigRepo{db: db}
}

// Upsert creates or updates an agent config for a specific environment
func (r *AgentConfigRepo) Upsert(ctx context.Context, config *models.AgentConfig) error {
	// clause.Assignments bypasses GORM's serializer:json tag, so []string fields
	// must be pre-serialized to JSON strings and cast to jsonb explicitly.
	originsJSON, _ := json.Marshal(config.CORSAllowOrigins)
	methodsJSON, _ := json.Marshal(config.CORSAllowMethods)
	headersJSON, _ := json.Marshal(config.CORSAllowHeaders)
	oauthIssuersJSON, _ := json.Marshal(config.OAuthIssuers)
	oauthAudiencesJSON, _ := json.Marshal(config.OAuthAudiences)

	// Use Select("*") to force GORM to include all fields including boolean false values
	// Without this, GORM skips "zero value" fields like false booleans during Create
	return r.db.WithContext(ctx).Select("*").Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "ou_id"}, {Name: "project_name"}, {Name: "agent_name"}, {Name: "environment_name"}},
		DoUpdates: clause.Assignments(map[string]interface{}{
			"enable_auto_instrumentation": config.EnableAutoInstrumentation,
			"instrumentation_version":     config.InstrumentationVersion,
			"enable_api_key_security":     config.EnableApiKeySecurity,
			"cors_enabled":                config.CORSEnabled,
			"cors_allow_origins":          clause.Expr{SQL: "?::jsonb", Vars: []interface{}{string(originsJSON)}},
			"cors_allow_methods":          clause.Expr{SQL: "?::jsonb", Vars: []interface{}{string(methodsJSON)}},
			"cors_allow_headers":          clause.Expr{SQL: "?::jsonb", Vars: []interface{}{string(headersJSON)}},
			"cors_allow_credentials":      config.CORSAllowCredentials,
			"enable_oauth_security":       config.EnableOAuthSecurity,
			"oauth_issuers":               clause.Expr{SQL: "?::jsonb", Vars: []interface{}{string(oauthIssuersJSON)}},
			"oauth_audiences":             clause.Expr{SQL: "?::jsonb", Vars: []interface{}{string(oauthAudiencesJSON)}},
			"oauth_header_name":           config.OAuthHeaderName,
			"oauth_auth_header_prefix":    config.OAuthAuthHeaderPrefix,
			"oauth_forward_token":         config.OAuthForwardToken,
			"resilience_timeout_seconds":  config.ResilienceTimeoutSeconds,
			"card_cors_enabled":           config.CardCORSEnabled,
			"card_cors_allow_origins":     nullableJSONB(config.CardCORSAllowOrigins),
			"card_cors_allow_headers":     nullableJSONB(config.CardCORSAllowHeaders),
			"card_cors_allow_credentials": config.CardCORSAllowCredentials,
			"updated_at":                  clause.Expr{SQL: "NOW()"},
		}),
	}).Create(config).Error
}

// CreateIfAbsent inserts the config unless the environment already has one.
func (r *AgentConfigRepo) CreateIfAbsent(ctx context.Context, config *models.AgentConfig) error {
	return r.db.WithContext(ctx).Select("*").Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "ou_id"}, {Name: "project_name"}, {Name: "agent_name"}, {Name: "environment_name"}},
		DoNothing: true,
	}).Create(config).Error
}

// WithTx returns the repository bound to tx.
func (r *AgentConfigRepo) WithTx(tx *gorm.DB) AgentConfigRepository {
	return &AgentConfigRepo{db: tx}
}

// nullableJSONB writes a nil slice as SQL NULL rather than the JSON literal
// null, so an inheriting card leaves its columns genuinely empty.
func nullableJSONB(values []string) interface{} {
	if values == nil {
		return nil
	}
	encoded, _ := json.Marshal(values)
	return clause.Expr{SQL: "?::jsonb", Vars: []interface{}{string(encoded)}}
}

// Get retrieves agent config for a specific agent and environment
func (r *AgentConfigRepo) Get(ctx context.Context, ouID, projectName, agentName, environmentName string) (*models.AgentConfig, error) {
	var config models.AgentConfig
	err := r.db.WithContext(ctx).Where("ou_id = ? AND project_name = ? AND agent_name = ? AND environment_name = ?",
		ouID, projectName, agentName, environmentName).First(&config).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAgentConfigNotFound
		}
		return nil, err
	}
	return &config, nil
}

// ListByAgent returns the agent's config in every environment that has one.
func (r *AgentConfigRepo) ListByAgent(ctx context.Context, ouID, projectName, agentName string) ([]models.AgentConfig, error) {
	var configs []models.AgentConfig
	if err := r.db.WithContext(ctx).Where("ou_id = ? AND project_name = ? AND agent_name = ?",
		ouID, projectName, agentName).Find(&configs).Error; err != nil {
		return nil, fmt.Errorf("list agent configs: %w", err)
	}
	return configs, nil
}

// DeleteAllByAgent removes all configs for an agent (used when agent is deleted)
func (r *AgentConfigRepo) DeleteAllByAgent(ctx context.Context, ouID, projectName, agentName string) error {
	return r.db.WithContext(ctx).Where("ou_id = ? AND project_name = ? AND agent_name = ?",
		ouID, projectName, agentName).Delete(&models.AgentConfig{}).Error
}

// DeleteForEnvironment removes every agent's config for a deleted environment.
func (r *AgentConfigRepo) DeleteForEnvironment(ctx context.Context, ouID, environmentName string) error {
	return r.db.WithContext(ctx).Where("ou_id = ? AND environment_name = ?", ouID, environmentName).
		Delete(&models.AgentConfig{}).Error
}
