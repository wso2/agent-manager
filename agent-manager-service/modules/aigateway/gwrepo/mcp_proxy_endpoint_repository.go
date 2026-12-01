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
	"errors"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// MCPProxyEndpointRepository persists MCP proxy endpoints and their
// endpoint→environment deployment bindings.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg gwrepomocks -out gwrepomocks/mcp_proxy_endpoint_repository_mock.go . MCPProxyEndpointRepository:MCPProxyEndpointRepositoryMock
type MCPProxyEndpointRepository interface {
	CreateEndpoint(ctx context.Context, tx *gorm.DB, endpoint *gwmodels.MCPProxyEndpoint) error
	UpdateEndpoint(ctx context.Context, tx *gorm.DB, endpoint *gwmodels.MCPProxyEndpoint) error
	DeleteEndpoint(ctx context.Context, tx *gorm.DB, endpointUUID uuid.UUID) error
	GetEndpoint(ctx context.Context, endpointUUID uuid.UUID) (*gwmodels.MCPProxyEndpoint, error)
	// ListEndpointsByProxy returns every endpoint of the proxy with its
	// environment bindings preloaded.
	ListEndpointsByProxy(ctx context.Context, proxyUUID uuid.UUID) ([]gwmodels.MCPProxyEndpoint, error)
	AddEndpointEnvironment(ctx context.Context, tx *gorm.DB, ee *gwmodels.MCPProxyEndpointEnvironment) error
	RemoveEndpointEnvironment(ctx context.Context, tx *gorm.DB, endpointUUID, envUUID uuid.UUID) error
	ListEndpointEnvironments(ctx context.Context, endpointUUID uuid.UUID) ([]gwmodels.MCPProxyEndpointEnvironment, error)
	// GetEndpointEnvByProxyAndEnv is the agent-binding resolver: it returns the
	// single (endpoint, environment) row for the proxy, guaranteed unique by
	// uq_proxy_env_single, or gorm.ErrRecordNotFound when the proxy has no
	// endpoint bound to that environment.
	GetEndpointEnvByProxyAndEnv(ctx context.Context, proxyUUID, envUUID uuid.UUID) (*gwmodels.MCPProxyEndpointEnvironment, error)
	// ListEndpointEnvironmentsByProxy returns every endpoint→environment binding
	// for the proxy. Used by the delete teardown to collect all artifact UUIDs.
	ListEndpointEnvironmentsByProxy(ctx context.Context, proxyUUID uuid.UUID) ([]gwmodels.MCPProxyEndpointEnvironment, error)
}

type mcpProxyEndpointRepository struct {
	db *gorm.DB
}

// NewMCPProxyEndpointRepository creates a new MCP proxy endpoint repository.
func NewMCPProxyEndpointRepository(db *gorm.DB) MCPProxyEndpointRepository {
	return &mcpProxyEndpointRepository{db: db}
}

func (r *mcpProxyEndpointRepository) CreateEndpoint(ctx context.Context, tx *gorm.DB, endpoint *gwmodels.MCPProxyEndpoint) error {
	if endpoint == nil {
		return fmt.Errorf("endpoint is required")
	}
	if endpoint.UUID == uuid.Nil {
		endpoint.UUID = uuid.New()
	}
	if err := tx.WithContext(ctx).Create(endpoint).Error; err != nil {
		return fmt.Errorf("failed to create MCP proxy endpoint: %w", err)
	}
	return nil
}

func (r *mcpProxyEndpointRepository) UpdateEndpoint(ctx context.Context, tx *gorm.DB, endpoint *gwmodels.MCPProxyEndpoint) error {
	if endpoint == nil || endpoint.UUID == uuid.Nil {
		return gorm.ErrRecordNotFound
	}
	result := tx.WithContext(ctx).Model(&gwmodels.MCPProxyEndpoint{}).
		Where("id = ?", endpoint.UUID).
		Updates(map[string]interface{}{
			"handle":        endpoint.Handle,
			"name":          endpoint.Name,
			"status":        endpoint.Status,
			"configuration": dbx.JSON(endpoint.Configuration),
		})
	if result.Error != nil {
		return fmt.Errorf("failed to update MCP proxy endpoint: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (r *mcpProxyEndpointRepository) DeleteEndpoint(ctx context.Context, tx *gorm.DB, endpointUUID uuid.UUID) error {
	result := tx.WithContext(ctx).Where("id = ?", endpointUUID).Delete(&gwmodels.MCPProxyEndpoint{})
	if result.Error != nil {
		return fmt.Errorf("failed to delete MCP proxy endpoint: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (r *mcpProxyEndpointRepository) GetEndpoint(ctx context.Context, endpointUUID uuid.UUID) (*gwmodels.MCPProxyEndpoint, error) {
	var endpoint gwmodels.MCPProxyEndpoint
	err := r.db.WithContext(ctx).
		Preload("Environments").
		Where("id = ?", endpointUUID).
		First(&endpoint).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		return nil, fmt.Errorf("failed to get MCP proxy endpoint: %w", err)
	}
	return &endpoint, nil
}

func (r *mcpProxyEndpointRepository) ListEndpointsByProxy(ctx context.Context, proxyUUID uuid.UUID) ([]gwmodels.MCPProxyEndpoint, error) {
	var endpoints []gwmodels.MCPProxyEndpoint
	err := r.db.WithContext(ctx).
		Preload("Environments").
		Where("mcp_proxy_id = ?", proxyUUID).
		Order("created_at ASC").
		Find(&endpoints).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list MCP proxy endpoints: %w", err)
	}
	return endpoints, nil
}

func (r *mcpProxyEndpointRepository) AddEndpointEnvironment(ctx context.Context, tx *gorm.DB, ee *gwmodels.MCPProxyEndpointEnvironment) error {
	if ee == nil {
		return fmt.Errorf("endpoint environment is required")
	}
	if err := tx.WithContext(ctx).Create(ee).Error; err != nil {
		return fmt.Errorf("failed to create MCP proxy endpoint environment: %w", err)
	}
	return nil
}

func (r *mcpProxyEndpointRepository) RemoveEndpointEnvironment(ctx context.Context, tx *gorm.DB, endpointUUID, envUUID uuid.UUID) error {
	result := tx.WithContext(ctx).
		Where("endpoint_id = ? AND environment_id = ?", endpointUUID, envUUID).
		Delete(&gwmodels.MCPProxyEndpointEnvironment{})
	if result.Error != nil {
		return fmt.Errorf("failed to delete MCP proxy endpoint environment: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (r *mcpProxyEndpointRepository) ListEndpointEnvironments(ctx context.Context, endpointUUID uuid.UUID) ([]gwmodels.MCPProxyEndpointEnvironment, error) {
	var envs []gwmodels.MCPProxyEndpointEnvironment
	err := r.db.WithContext(ctx).
		Where("endpoint_id = ?", endpointUUID).
		Find(&envs).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list MCP proxy endpoint environments: %w", err)
	}
	return envs, nil
}

func (r *mcpProxyEndpointRepository) GetEndpointEnvByProxyAndEnv(ctx context.Context, proxyUUID, envUUID uuid.UUID) (*gwmodels.MCPProxyEndpointEnvironment, error) {
	var ee gwmodels.MCPProxyEndpointEnvironment
	err := r.db.WithContext(ctx).
		Where("mcp_proxy_id = ? AND environment_id = ?", proxyUUID, envUUID).
		First(&ee).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		return nil, fmt.Errorf("failed to resolve MCP proxy endpoint environment: %w", err)
	}
	return &ee, nil
}

func (r *mcpProxyEndpointRepository) ListEndpointEnvironmentsByProxy(ctx context.Context, proxyUUID uuid.UUID) ([]gwmodels.MCPProxyEndpointEnvironment, error) {
	var envs []gwmodels.MCPProxyEndpointEnvironment
	err := r.db.WithContext(ctx).
		Where("mcp_proxy_id = ?", proxyUUID).
		Find(&envs).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list MCP proxy endpoint environments by proxy: %w", err)
	}
	return envs, nil
}
