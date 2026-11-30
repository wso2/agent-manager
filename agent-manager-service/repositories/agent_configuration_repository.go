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
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// AgentConfigurationRepository defines data access for agent configurations
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg repomocks -out repomocks/agent_configuration_repository_mock.go . AgentConfigurationRepository:AgentConfigurationRepositoryMock
type AgentConfigurationRepository interface {
	// Create creates a new agent configuration (use within transaction)
	Create(ctx context.Context, tx *gorm.DB, config *models.AgentConfiguration) error

	// GetByUUID retrieves configuration by UUID
	GetByUUID(ctx context.Context, configUUID uuid.UUID, ouID string) (*models.AgentConfiguration, error)

	// GetByAgentID retrieves configuration by agent ID. An agent can have
	// several configuration rows of the same type (e.g. one per bound MCP
	// proxy — see ListMCPConfigsByAgent's doc comment), so this returns an
	// ARBITRARY single row when more than one exists; callers that need
	// every row of a given type must use ListMCPConfigsByAgent (MCP) or
	// ListByAgentAndType instead.
	GetByAgentID(ctx context.Context, agentID, ouID string) (*models.AgentConfiguration, error)

	// ListMCPConfigsByAgent returns every MCP-type AgentConfiguration row for
	// one agent, each fully preloaded with its EnvMCPMappings (and their
	// MCPProxy/Artifact) — one row per MCP proxy the agent is configured
	// with (see createMCPConfig: each configured MCP proxy gets its own
	// AgentConfiguration row, all sharing TypeID=AgentConfigTypeIDMCP).
	// Callers that need the full set of MCP proxies an agent is bound to
	// (e.g. resolving the union of every proxy's scopes) must use this
	// instead of GetByAgentID, which only ever returns one arbitrary row.
	ListMCPConfigsByAgent(ctx context.Context, ouID, projectName, agentID string) ([]models.AgentConfiguration, error)

	// ListLLMConfigsByAgent returns every LLM-type AgentConfiguration of one agent with its
	// environment mappings and their LLM proxies preloaded, in one query per relation. The
	// proxies' OpenAPI specs are not read (the agent registry, its only caller, does not use them).
	ListLLMConfigsByAgent(ctx context.Context, ouID, projectName, agentID string) ([]models.AgentConfiguration, error)

	// ListMCPServersByAgent returns every MCP-type AgentConfiguration of one agent with only
	// what the agent registry shows: each environment mapping's MCP proxy, the proxy's artifact
	// (its name) and its endpoints with their environments (the discovered tools).
	ListMCPServersByAgent(ctx context.Context, ouID, projectName, agentID string) ([]models.AgentConfiguration, error)

	// ListMCPConfigsByProxy returns every MCP-type AgentConfiguration row in the
	// organization whose agent_mcp_config_proxy reference names proxyUUID, preloaded with
	// the mapping and env var rows a binding reconcile reads.
	//
	// This is the proxy-side counterpart to ListMCPConfigsByAgent, and deliberately
	// keys off the configuration's proxy reference rather than its mapping rows: a
	// connection with no mapping in some (or any) environment is exactly the one a
	// reconcile needs to find, and a mapping-row join cannot see it.
	ListMCPConfigsByProxy(ctx context.Context, ouID string, proxyUUID uuid.UUID) ([]models.AgentConfiguration, error)

	// SetMCPProxyRef records the environment-agnostic MCP proxy a configuration
	// references, inserting or re-pointing its agent_mcp_config_proxy row.
	SetMCPProxyRef(ctx context.Context, tx *gorm.DB, configUUID, proxyUUID uuid.UUID) error

	// ClearMCPProxyRef removes a configuration's proxy reference, for when its
	// environments no longer agree on a single proxy.
	ClearMCPProxyRef(ctx context.Context, tx *gorm.DB, configUUID uuid.UUID) error

	// SetMCPEnvScope records which environments an MCP connection was deliberately
	// removed from (exclude) and which it was explicitly asked into (include), in one
	// transaction. Include wins for an environment listed in both.
	SetMCPEnvScope(ctx context.Context, tx *gorm.DB, configUUID uuid.UUID, exclude, include []uuid.UUID) error

	// List retrieves configurations with pagination
	List(ctx context.Context, ouID string, limit, offset int) ([]models.AgentConfiguration, error)

	// Count counts total configurations
	Count(ctx context.Context, ouID string) (int64, error)

	// ListByAgent retrieves configurations scoped to a specific agent with pagination
	ListByAgent(ctx context.Context, ouID, projectName, agentName string, limit, offset int) ([]models.AgentConfiguration, error)

	// CountByAgent counts total configurations for a specific agent
	CountByAgent(ctx context.Context, ouID, projectName, agentName string) (int64, error)

	// ListByAgentAndType retrieves configurations scoped to a specific agent and config type with pagination
	ListByAgentAndType(ctx context.Context, ouID, projectName, agentName string, typeID uint, limit, offset int) ([]models.AgentConfiguration, error)

	// CountByAgentAndType counts configurations scoped to a specific agent and config type
	CountByAgentAndType(ctx context.Context, ouID, projectName, agentName string, typeID uint) (int64, error)

	// Update updates an existing configuration (use within transaction)
	Update(ctx context.Context, tx *gorm.DB, config *models.AgentConfiguration) error

	// Delete deletes a configuration by UUID (use within transaction)
	Delete(ctx context.Context, tx *gorm.DB, configUUID uuid.UUID, ouID string) error

	// Exists checks if configuration exists
	Exists(ctx context.Context, configUUID uuid.UUID, ouID string) (bool, error)
}

type agentConfigurationRepository struct {
	db *gorm.DB
}

// NewAgentConfigurationRepository creates a new repository
func NewAgentConfigurationRepository(db *gorm.DB) AgentConfigurationRepository {
	return &agentConfigurationRepository{db: db}
}

func (r *agentConfigurationRepository) Create(ctx context.Context, tx *gorm.DB, config *models.AgentConfiguration) error {
	err := tx.WithContext(ctx).Create(config).Error
	if err != nil {
		// Use PostgreSQL error code 23505 (unique_violation) for reliable duplicate detection
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return utils.ErrAgentConfigAlreadyExists
		}
		return err
	}
	return nil
}

// GetByUUID loads one configuration with its LLM and MCP mappings. MCP mappings carry their
// proxy's endpoint → environment bindings, which per-environment gateway resolution reads.
func (r *agentConfigurationRepository) GetByUUID(ctx context.Context, configUUID uuid.UUID, ouID string) (*models.AgentConfiguration, error) {
	var config models.AgentConfiguration
	err := r.db.WithContext(ctx).
		Preload("EnvMappings").
		Preload("EnvMappings.LLMProxy").
		Preload("EnvMCPMappings").
		Preload("MCPProxyRef").
		Preload("MCPEnvExclusions").
		Preload("MCPScope").
		Preload("EnvMCPMappings.Artifact").
		Preload("EnvMCPMappings.MCPProxy").
		Preload("EnvMCPMappings.MCPProxy.Artifact").
		Preload("EnvMCPMappings.MCPProxy.Endpoints").
		Preload("EnvMCPMappings.MCPProxy.Endpoints.Environments").
		Preload("EnvVariables").
		Where("uuid = ? AND ou_id = ?", configUUID, ouID).
		First(&config).Error
	if err == nil {
		backfillLLMProxyHandles(&config)
	}
	return &config, err
}

// GetByAgentID loads an agent's configuration with the same relations as GetByUUID.
func (r *agentConfigurationRepository) GetByAgentID(ctx context.Context, agentID, ouID string) (*models.AgentConfiguration, error) {
	var config models.AgentConfiguration
	err := r.db.WithContext(ctx).
		Preload("EnvMappings").
		Preload("EnvMappings.LLMProxy").
		Preload("EnvMCPMappings").
		Preload("MCPProxyRef").
		Preload("MCPEnvExclusions").
		Preload("MCPScope").
		Preload("EnvMCPMappings.Artifact").
		Preload("EnvMCPMappings.MCPProxy").
		Preload("EnvMCPMappings.MCPProxy.Artifact").
		Preload("EnvMCPMappings.MCPProxy.Endpoints").
		Preload("EnvMCPMappings.MCPProxy.Endpoints.Environments").
		Preload("EnvVariables").
		Where("agent_id = ? AND ou_id = ?", agentID, ouID).
		First(&config).Error
	if err == nil {
		backfillLLMProxyHandles(&config)
	}
	return &config, err
}

// ListMCPConfigsByAgent lists an agent's MCP configurations with their mappings, proxies and
// the proxies' endpoint → environment bindings.
func (r *agentConfigurationRepository) ListMCPConfigsByAgent(ctx context.Context, ouID, projectName, agentID string) ([]models.AgentConfiguration, error) {
	var configs []models.AgentConfiguration
	err := r.db.WithContext(ctx).
		Preload("EnvMCPMappings").
		Preload("MCPProxyRef").
		Preload("MCPEnvExclusions").
		Preload("MCPScope").
		Preload("EnvMCPMappings.Artifact").
		Preload("EnvMCPMappings.MCPProxy").
		Preload("EnvMCPMappings.MCPProxy.Artifact").
		Preload("EnvMCPMappings.MCPProxy.Endpoints").
		Preload("EnvMCPMappings.MCPProxy.Endpoints.Environments").
		Where("ou_id = ? AND project_name = ? AND agent_id = ? AND type_id = ?", ouID, projectName, agentID, models.AgentConfigTypeIDMCP).
		Find(&configs).Error
	return configs, err
}

func (r *agentConfigurationRepository) ListMCPServersByAgent(ctx context.Context, ouID, projectName, agentID string) ([]models.AgentConfiguration, error) {
	var configs []models.AgentConfiguration
	err := r.db.WithContext(ctx).
		Preload("EnvMCPMappings").
		Preload("EnvMCPMappings.MCPProxy").
		Preload("EnvMCPMappings.MCPProxy.Artifact").
		Preload("EnvMCPMappings.MCPProxy.Endpoints").
		Preload("EnvMCPMappings.MCPProxy.Endpoints.Environments").
		Where("ou_id = ? AND project_name = ? AND agent_id = ? AND type_id = ?", ouID, projectName, agentID, models.AgentConfigTypeIDMCP).
		Find(&configs).Error
	if err != nil {
		return nil, fmt.Errorf("list MCP servers of agent: %w", err)
	}
	return configs, nil
}

func (r *agentConfigurationRepository) ListLLMConfigsByAgent(ctx context.Context, ouID, projectName, agentID string) ([]models.AgentConfiguration, error) {
	var configs []models.AgentConfiguration
	err := r.db.WithContext(ctx).
		Preload("EnvMappings").
		// Only the proxy's provider is used; its OpenAPI spec is a large text column, not read.
		Preload("EnvMappings.LLMProxy", func(db *gorm.DB) *gorm.DB { return db.Omit("openapi_spec") }).
		Where("ou_id = ? AND project_name = ? AND agent_id = ? AND type_id = ?", ouID, projectName, agentID, models.AgentConfigTypeIDLLM).
		Order("created_at").
		Find(&configs).Error
	if err != nil {
		return nil, fmt.Errorf("list LLM configurations of agent: %w", err)
	}
	return configs, nil
}

// ListMCPConfigsByProxy lists the MCP configurations bound to the given proxy, with the same
// relations as ListMCPConfigsByAgent plus their env var rows.
func (r *agentConfigurationRepository) ListMCPConfigsByProxy(ctx context.Context, ouID string, proxyUUID uuid.UUID) ([]models.AgentConfiguration, error) {
	var configs []models.AgentConfiguration
	err := r.db.WithContext(ctx).
		Preload("EnvMCPMappings").
		Preload("MCPProxyRef").
		Preload("MCPEnvExclusions").
		Preload("MCPScope").
		Preload("EnvMCPMappings.Artifact").
		Preload("EnvMCPMappings.MCPProxy").
		Preload("EnvMCPMappings.MCPProxy.Artifact").
		Preload("EnvMCPMappings.MCPProxy.Endpoints").
		Preload("EnvMCPMappings.MCPProxy.Endpoints.Environments").
		Preload("EnvVariables").
		Joins("JOIN agent_mcp_config_proxy p ON p.config_uuid = agent_configurations.uuid").
		Where("agent_configurations.ou_id = ? AND agent_configurations.type_id = ? AND p.mcp_proxy_uuid = ?",
			ouID, models.AgentConfigTypeIDMCP, proxyUUID).
		Find(&configs).Error
	return configs, err
}

// SetMCPProxyRef points a configuration at proxyUUID, inserting the reference row or
// re-pointing the existing one. Idempotent, so a reconcile converging a stale reference
// and a write path recording a new one take the same path.
func (r *agentConfigurationRepository) SetMCPProxyRef(ctx context.Context, tx *gorm.DB, configUUID, proxyUUID uuid.UUID) error {
	ref := models.AgentMCPConfigProxy{
		ConfigUUID:   configUUID,
		TypeID:       models.AgentConfigTypeIDMCP,
		MCPProxyUUID: proxyUUID,
	}
	return tx.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "config_uuid"}},
			DoUpdates: clause.Assignments(map[string]any{"mcp_proxy_uuid": proxyUUID, "updated_at": gorm.Expr("CURRENT_TIMESTAMP")}),
		}).
		Create(&ref).Error
}

// SetMCPEnvScope adds exclude as exclusions and removes include from them, and marks the
// connection's scope as recorded so the reconcile trusts those exclusions from now on.
// Idempotent: excluding an already-excluded environment, including a never-excluded one and
// re-marking a marked connection are all no-ops.
func (r *agentConfigurationRepository) SetMCPEnvScope(ctx context.Context, tx *gorm.DB, configUUID uuid.UUID, exclude, include []uuid.UUID) error {
	db := tx.WithContext(ctx)
	if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.AgentMCPConfigScope{
		ConfigUUID: configUUID, TypeID: models.AgentConfigTypeIDMCP,
	}).Error; err != nil {
		return err
	}
	if len(include) > 0 {
		if err := db.Where("config_uuid = ? AND environment_uuid IN ?", configUUID, include).
			Delete(&models.AgentMCPConfigEnvExclusion{}).Error; err != nil {
			return err
		}
	}
	keep := make(map[uuid.UUID]struct{}, len(include))
	for _, envUUID := range include {
		keep[envUUID] = struct{}{}
	}
	rows := make([]models.AgentMCPConfigEnvExclusion, 0, len(exclude))
	for _, envUUID := range exclude {
		if _, included := keep[envUUID]; included {
			continue
		}
		rows = append(rows, models.AgentMCPConfigEnvExclusion{
			ConfigUUID: configUUID, EnvironmentUUID: envUUID, TypeID: models.AgentConfigTypeIDMCP,
		})
	}
	if len(rows) == 0 {
		return nil
	}
	return db.Clauses(clause.OnConflict{DoNothing: true}).Create(&rows).Error
}

// ClearMCPProxyRef drops a configuration's proxy reference. Used when its environments stop
// agreeing on a single proxy, which leaves no environment-agnostic answer to record.
func (r *agentConfigurationRepository) ClearMCPProxyRef(ctx context.Context, tx *gorm.DB, configUUID uuid.UUID) error {
	return tx.WithContext(ctx).
		Where("config_uuid = ?", configUUID).
		Delete(&models.AgentMCPConfigProxy{}).Error
}

// backfillLLMProxyHandles populates the Handle field of each preloaded LLM proxy
// from its Configuration.Name. LLMProxy.Handle is gorm:"-" (derived from the
// artifact table, not a column on llm_proxies), so GORM Preload leaves it empty.
// For agent-scoped proxies the handle and Configuration.Name are the same value by
// construction (LLMProxyService.Create sets handle := Configuration.Name), so this
// lets every consumer read mapping.LLMProxy.Handle directly instead of treating
// Configuration.Name as a stand-in for the handle.
func backfillLLMProxyHandles(config *models.AgentConfiguration) {
	if config == nil {
		return
	}

	backfillLLMProxyHandlesInMappings(config.EnvMappings)
}

// backfillLLMProxyHandlesInMappings is the shared implementation used by any
// repository that preloads EnvAgentModelMapping.LLMProxy directly (see
// backfillLLMProxyHandles for why this backfill is needed).
func backfillLLMProxyHandlesInMappings(mappings []models.EnvAgentModelMapping) {
	for i := range mappings {
		proxy := mappings[i].LLMProxy
		if proxy != nil && proxy.Handle == "" {
			proxy.Handle = proxy.Configuration.Name
		}
	}
}

func (r *agentConfigurationRepository) List(ctx context.Context, ouID string, limit, offset int) ([]models.AgentConfiguration, error) {
	var configs []models.AgentConfiguration
	err := r.db.WithContext(ctx).
		Where("ou_id = ?", ouID).
		Order("created_at DESC").
		Limit(limit).
		Offset(offset).
		Find(&configs).Error
	return configs, err
}

func (r *agentConfigurationRepository) Count(ctx context.Context, ouID string) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).
		Model(&models.AgentConfiguration{}).
		Where("ou_id = ?", ouID).
		Count(&count).Error
	return count, err
}

func (r *agentConfigurationRepository) ListByAgent(ctx context.Context, ouID, projectName, agentName string, limit, offset int) ([]models.AgentConfiguration, error) {
	var configs []models.AgentConfiguration
	err := r.db.WithContext(ctx).
		Where("ou_id = ? AND project_name = ? AND agent_id = ?", ouID, projectName, agentName).
		Order("created_at DESC").
		Limit(limit).
		Offset(offset).
		Find(&configs).Error
	return configs, err
}

func (r *agentConfigurationRepository) CountByAgent(ctx context.Context, ouID, projectName, agentName string) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).
		Model(&models.AgentConfiguration{}).
		Where("ou_id = ? AND project_name = ? AND agent_id = ?", ouID, projectName, agentName).
		Count(&count).Error
	return count, err
}

func (r *agentConfigurationRepository) ListByAgentAndType(
	ctx context.Context, ouID, projectName, agentName string, typeID uint, limit, offset int,
) ([]models.AgentConfiguration, error) {
	var configs []models.AgentConfiguration
	err := r.db.WithContext(ctx).
		Where("ou_id = ? AND project_name = ? AND agent_id = ? AND type_id = ?", ouID, projectName, agentName, typeID).
		Order("created_at DESC").
		Limit(limit).
		Offset(offset).
		Find(&configs).Error
	return configs, err
}

func (r *agentConfigurationRepository) CountByAgentAndType(
	ctx context.Context, ouID, projectName, agentName string, typeID uint,
) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).
		Model(&models.AgentConfiguration{}).
		Where("ou_id = ? AND project_name = ? AND agent_id = ? AND type_id = ?", ouID, projectName, agentName, typeID).
		Count(&count).Error
	return count, err
}

func (r *agentConfigurationRepository) Update(ctx context.Context, tx *gorm.DB, config *models.AgentConfiguration) error {
	return tx.WithContext(ctx).Save(config).Error
}

func (r *agentConfigurationRepository) Delete(ctx context.Context, tx *gorm.DB, configUUID uuid.UUID, ouID string) error {
	return tx.WithContext(ctx).
		Where("uuid = ? AND ou_id = ?", configUUID, ouID).
		Delete(&models.AgentConfiguration{}).Error
}

func (r *agentConfigurationRepository) Exists(ctx context.Context, configUUID uuid.UUID, ouID string) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).
		Model(&models.AgentConfiguration{}).
		Where("uuid = ? AND ou_id = ?", configUUID, ouID).
		Count(&count).Error
	return count > 0, err
}
