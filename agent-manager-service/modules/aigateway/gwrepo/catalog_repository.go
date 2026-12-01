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
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// CatalogRepository defines the interface for catalog data access
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg gwrepomocks -out gwrepomocks/catalog_repository_mock.go . CatalogRepository:CatalogRepositoryMock
type CatalogRepository interface {
	// ListByKind lists catalog entries filtered by kind with pagination
	ListByKind(orgUUID, kind string, limit, offset int) ([]gwmodels.CatalogEntry, int64, error)
	// ListAll lists all catalog entries with pagination
	ListAll(orgUUID string, limit, offset int) ([]gwmodels.CatalogEntry, int64, error)
	// ListLLMProviders lists comprehensive LLM provider catalog entries with dynamic filtering
	ListLLMProviders(filters *gwmodels.CatalogListFilters) ([]gwmodels.CatalogLLMProviderEntry, int64, error)
}

// CatalogRepo implements CatalogRepository using GORM
type CatalogRepo struct {
	db *gorm.DB
}

// NewCatalogRepo creates a new catalog repository
func NewCatalogRepo(db *gorm.DB) CatalogRepository {
	return &CatalogRepo{db: db}
}

// GetDB returns the underlying database connection
func (r *CatalogRepo) GetDB() *gorm.DB {
	return r.db
}

// ListByKind lists catalog entries filtered by kind with pagination
func (r *CatalogRepo) ListByKind(orgUUID, kind string, limit, offset int) ([]gwmodels.CatalogEntry, int64, error) {
	var entries []gwmodels.CatalogEntry
	var total int64

	// Execute count and fetch within a read-only transaction for consistency
	err := r.db.Transaction(func(tx *gorm.DB) error {
		// Count total matching records
		if err := tx.Model(&gwmodels.CatalogEntry{}).
			Where("org_id = ? AND kind = ? AND in_catalog = ?", orgUUID, kind, true).
			Count(&total).Error; err != nil {
			return err
		}

		// Retrieve paginated results
		if err := tx.
			Where("org_id = ? AND kind = ? AND in_catalog = ?", orgUUID, kind, true).
			Order("created_at DESC").
			Limit(limit).
			Offset(offset).
			Find(&entries).Error; err != nil {
			return err
		}

		return nil
	})
	if err != nil {
		return nil, 0, err
	}

	return entries, total, nil
}

// ListAll lists all catalog entries with pagination
func (r *CatalogRepo) ListAll(orgUUID string, limit, offset int) ([]gwmodels.CatalogEntry, int64, error) {
	var entries []gwmodels.CatalogEntry
	var total int64

	// Execute count and fetch within a read-only transaction for consistency
	err := r.db.Transaction(func(tx *gorm.DB) error {
		// Count total matching records
		if err := tx.Model(&gwmodels.CatalogEntry{}).
			Where("org_id = ? AND in_catalog = ?", orgUUID, true).
			Count(&total).Error; err != nil {
			return err
		}

		// Retrieve paginated results
		if err := tx.
			Where("org_id = ? AND in_catalog = ?", orgUUID, true).
			Order("created_at DESC").
			Limit(limit).
			Offset(offset).
			Find(&entries).Error; err != nil {
			return err
		}

		return nil
	})
	if err != nil {
		return nil, 0, err
	}

	return entries, total, nil
}

// ListLLMProviders lists comprehensive LLM provider catalog entries with dynamic filtering
// Uses a single optimized query joining llm_providers, artifacts, and deployment_status tables
func (r *CatalogRepo) ListLLMProviders(filters *gwmodels.CatalogListFilters) ([]gwmodels.CatalogLLMProviderEntry, int64, error) {
	if filters == nil {
		return nil, 0, fmt.Errorf("filters cannot be nil")
	}

	if err := filters.Validate(); err != nil {
		return nil, 0, fmt.Errorf("invalid filters: %w", err)
	}

	var total int64

	// Build base query with common joins and conditions
	baseQuery := r.db.Model(&gwmodels.LLMProvider{}).
		Joins("JOIN mod_ai_gateway_artifacts a ON mod_ai_gateway_llm_providers.id = a.id").
		Where("a.org_id = ? AND a.kind = ? AND a.in_catalog = ?",
			filters.OrganizationName, gwmodels.KindLLMProvider, true)

	// Apply environment filter if provided: providers live (acked DEPLOYED) on a gateway of the environment
	if filters.HasEnvironmentFilter() {
		baseQuery = baseQuery.
			Joins("JOIN mod_ai_gateway_artifact_gateway_status ds ON mod_ai_gateway_llm_providers.id = ds.artifact_id AND ds.org_id = a.org_id").
			Joins("JOIN mod_ai_gateway_gateways g ON ds.gateway_id = g.id").
			Joins("JOIN mod_ai_gateway_gateway_environments gem ON ds.gateway_id = gem.gateway_id").
			Where("gem.environment_id = ? AND ds.status = ?",
				filters.EnvironmentUUID, gwmodels.DeploymentStatusDeployed).
			Distinct()
		if filters.GatewayHosting != "" {
			baseQuery = baseQuery.Where("g.hosting = ?", filters.GatewayHosting)
		}
	}

	if filters.HasNameFilter() {
		escapedName := escapeLikeWildcards(filters.Name)
		baseQuery = baseQuery.Where("LOWER(a.name) LIKE LOWER(?) ESCAPE '\\'", "%"+escapedName+"%")
	}

	countQuery := baseQuery.Session(&gorm.Session{})
	if err := countQuery.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count catalog entries: %w", err)
	}

	// Build query for retrieving ALL provider data (configuration only, not deployments yet)
	// We'll fetch deployments separately and aggregate them
	query := r.db.
		Select(`
			a.id AS uuid, a.handle, a.name, a.version, a.kind, a.in_catalog, a.created_at,
			mod_ai_gateway_llm_providers.description, mod_ai_gateway_llm_providers.created_by, mod_ai_gateway_llm_providers.status,
			mod_ai_gateway_llm_providers.configuration, mod_ai_gateway_llm_providers.model_list,
			a.org_id AS organization_name
		`).
		Table("mod_ai_gateway_llm_providers").
		Joins("JOIN mod_ai_gateway_artifacts a ON mod_ai_gateway_llm_providers.id = a.id").
		Where("a.org_id = ? AND a.kind = ? AND a.in_catalog = ?",
			filters.OrganizationName, gwmodels.KindLLMProvider, true)

	if filters.HasEnvironmentFilter() {
		query = query.
			Joins("JOIN mod_ai_gateway_artifact_gateway_status ds ON mod_ai_gateway_llm_providers.id = ds.artifact_id AND ds.org_id = a.org_id").
			Joins("JOIN mod_ai_gateway_gateways g ON ds.gateway_id = g.id").
			Joins("JOIN mod_ai_gateway_gateway_environments gem ON ds.gateway_id = gem.gateway_id").
			Where("gem.environment_id = ? AND ds.status = ?",
				filters.EnvironmentUUID, gwmodels.DeploymentStatusDeployed).
			Distinct()
		if filters.GatewayHosting != "" {
			query = query.Where("g.hosting = ?", filters.GatewayHosting)
		}
	}

	if filters.HasNameFilter() {
		// Escape LIKE wildcards to prevent SQL injection
		escapedName := escapeLikeWildcards(filters.Name)
		query = query.Where("LOWER(a.name) LIKE LOWER(?) ESCAPE '\\'", "%"+escapedName+"%")
	}

	// Apply ordering and pagination
	query = query.
		Order("a.created_at DESC").
		Limit(filters.Limit).
		Offset(filters.Offset)

	// Execute query - fetch complete provider data
	type ProviderRow struct {
		UUID             string
		Handle           string
		Name             string
		Version          string
		Kind             string
		InCatalog        bool
		CreatedAt        time.Time
		Description      string
		CreatedBy        string
		Status           string
		Configuration    string // Full JSON configuration
		ModelList        string // Full JSON model list
		OrganizationName string
	}

	var rows []ProviderRow
	if err := query.Scan(&rows).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to query catalog entries: %w", err)
	}

	// Convert to entries with FULL configuration data
	entries := make([]gwmodels.CatalogLLMProviderEntry, 0, len(rows))
	for _, row := range rows {
		providerUUID, err := uuid.Parse(row.UUID)
		if err != nil {
			// Database UUIDs should always be valid - this indicates data corruption
			r.db.Logger.Error(context.Background(),
				"Database integrity error: invalid UUID in artifacts table - possible data corruption (id=%s, handle=%s, orgUUID=%s): %v",
				row.UUID, row.Handle, row.OrganizationName, err)
			return nil, 0, fmt.Errorf("database integrity error: invalid UUID %q in artifacts table (handle=%s): %w",
				row.UUID, row.Handle, err)
		}

		entry := gwmodels.CatalogLLMProviderEntry{
			UUID:        providerUUID,
			Handle:      row.Handle,
			Name:        row.Name,
			Version:     row.Version,
			Kind:        row.Kind,
			InCatalog:   row.InCatalog,
			CreatedAt:   row.CreatedAt,
			Description: row.Description,
			CreatedBy:   row.CreatedBy,
			Status:      row.Status,
			Policies:    make([]string, 0),
		}

		// Parse FULL configuration JSON and populate ALL fields
		if row.Configuration != "" {
			var config gwmodels.LLMProviderConfig
			if err := json.Unmarshal([]byte(row.Configuration), &config); err == nil {
				// Basic configuration
				entry.Template = config.Template
				entry.Context = config.Context
				entry.VHost = config.VHost

				// Security summary
				if config.Security != nil {
					enabled := config.Security.Enabled != nil && *config.Security.Enabled
					apiKeyEnabled := config.Security.APIKey != nil && config.Security.APIKey.Enabled != nil && *config.Security.APIKey.Enabled
					entry.Security = &gwmodels.SecuritySummary{
						Enabled:       &enabled,
						APIKeyEnabled: &apiKeyEnabled,
					}
					if config.Security.APIKey != nil && config.Security.APIKey.In != "" {
						apiKeyIn := config.Security.APIKey.In
						entry.Security.APIKeyIn = &apiKeyIn
					}
				}

				// Rate limiting summary
				if config.RateLimiting != nil {
					entry.RateLimiting = &gwmodels.RateLimitingSummary{}

					if config.RateLimiting.ProviderLevel != nil {
						entry.RateLimiting.ProviderLevel = extractRateLimitingScopeFromConfig(config.RateLimiting.ProviderLevel)
					}

					if config.RateLimiting.ConsumerLevel != nil {
						entry.RateLimiting.ConsumerLevel = extractRateLimitingScopeFromConfig(config.RateLimiting.ConsumerLevel)
					}
				}

				// Policy names
				if len(config.Policies) > 0 {
					policyNames := make([]string, 0, len(config.Policies))
					for _, p := range config.Policies {
						policyNames = append(policyNames, p.Name)
					}
					entry.Policies = policyNames
				}
			}
		}

		// Parse model list JSON
		if row.ModelList != "" {
			var modelProviders []gwmodels.LLMModelProvider
			if err := json.Unmarshal([]byte(row.ModelList), &modelProviders); err == nil {
				entry.ModelProviders = modelProviders
			}
		}

		entries = append(entries, entry)
	}

	// If we have entries, fetch ALL deployment data in a single query
	if len(entries) > 0 {
		if err := r.populateDeploymentsInBatch(entries, filters.OrganizationName); err != nil {
			// Use GORM's logger to log the error with context
			// Deployments are optional enrichment, so we don't fail the entire operation
			r.db.Logger.Error(context.Background(),
				"Failed to populate deployments for catalog entries, returning entries without deployment info: %v (orgUUID=%s, entryCount=%d)",
				err, filters.OrganizationName, len(entries))
		}
	}

	return entries, total, nil
}

// populateDeploymentsInBatch fetches deployment data for all providers in a single query: the live deployments
// (ds.status = DEPLOYED), with the status a user is shown (UserStatusOf).
func (r *CatalogRepo) populateDeploymentsInBatch(entries []gwmodels.CatalogLLMProviderEntry, orgUUID string) error {
	// Extract all provider UUIDs
	providerUUIDs := make([]string, len(entries))
	for i, entry := range entries {
		providerUUIDs[i] = entry.UUID.String()
	}

	// Single query to fetch ALL deployments with gateway and environment info
	type DeploymentRow struct {
		ArtifactUUID        string
		GatewayUUID         string
		GatewayName         string
		GatewayDisplayName  string
		GatewayVHost        string
		EnvironmentUUID     *string
		DeploymentUpdatedAt *time.Time
		Status              gwmodels.DeploymentStatus
		StatusDesired       gwmodels.DeploymentStatus
		StatusReason        string
		NextAttemptAt       *time.Time
		RenderReason        string
	}

	var deploymentRows []DeploymentRow

	// Fetch all deployments for these providers in ONE query
	query := r.db.
		Table("mod_ai_gateway_artifact_gateway_status ds").
		Select(`
			ds.artifact_id AS artifact_uuid,
			ds.gateway_id AS gateway_uuid,
			g.name AS gateway_name,
			g.display_name AS gateway_display_name,
			g.vhost AS gateway_vhost,
			gem.environment_id AS environment_uuid,
			ds.status, ds.status_desired, ds.status_reason, ds.next_attempt_at, ds.render_reason,
			ds.updated_at as deployment_updated_at
		`).
		Joins("JOIN mod_ai_gateway_gateways g ON ds.gateway_id = g.id").
		Joins("LEFT JOIN mod_ai_gateway_gateway_environments gem ON ds.gateway_id = gem.gateway_id").
		Where("ds.org_id = ? AND ds.status = ?", orgUUID, gwmodels.DeploymentStatusDeployed)

	for _, chunk := range dbx.Chunks(providerUUIDs) {
		var part []DeploymentRow
		if err := query.Session(&gorm.Session{}).Where("ds.artifact_id IN ?", chunk).Scan(&part).Error; err != nil {
			return fmt.Errorf("failed to fetch deployments: %w", err)
		}
		deploymentRows = append(deploymentRows, part...)
	}

	// Group deployments by provider UUID
	deploymentMap := make(map[string][]DeploymentRow)
	for _, row := range deploymentRows {
		deploymentMap[row.ArtifactUUID] = append(deploymentMap[row.ArtifactUUID], row)
	}

	// Track metrics for skipped deployments due to data integrity issues
	skippedCount := 0

	// Populate deployment summaries for each entry
	for i := range entries {
		providerUUIDStr := entries[i].UUID.String()
		deploymentRows, ok := deploymentMap[providerUUIDStr]

		if !ok || len(deploymentRows) == 0 {
			entries[i].Deployments = []gwmodels.DeploymentSummary{}
			continue
		}

		deployments := make([]gwmodels.DeploymentSummary, 0, len(deploymentRows))
		for _, row := range deploymentRows {
			gatewayUUID, err := uuid.Parse(row.GatewayUUID)
			if err != nil {
				// Log invalid gateway UUID but skip this deployment instead of failing entire operation
				// This indicates data corruption in deployment_status or gateways table
				r.db.Logger.Warn(context.Background(),
					"Invalid gateway UUID in artifact_gateway_status, skipping deployment (gatewayUUID=%s, artifactUUID=%s): %v",
					row.GatewayUUID, row.ArtifactUUID, err)
				skippedCount++
				continue
			}

			deployment := gwmodels.DeploymentSummary{
				GatewayID:   gatewayUUID,
				GatewayName: row.GatewayName,
				Status: gwmodels.UserStatusOf(gwmodels.DeploymentStatusRecord{
					Status: row.Status, StatusDesired: row.StatusDesired, StatusReason: row.StatusReason,
					NextAttemptAt: row.NextAttemptAt, RenderReason: row.RenderReason,
				}).Status,
				DeployedAt: row.DeploymentUpdatedAt,
				VHost:      row.GatewayVHost,
			}
			// Store environment UUID temporarily; service layer will resolve to name
			if row.EnvironmentUUID != nil && *row.EnvironmentUUID != "" {
				envUUID := *row.EnvironmentUUID
				deployment.EnvironmentName = &envUUID
			}
			deployments = append(deployments, deployment)
		}

		entries[i].Deployments = deployments
	}

	// Log summary if any deployments were skipped due to data integrity issues
	if skippedCount > 0 {
		r.db.Logger.Warn(context.Background(),
			"Skipped %d deployments due to invalid gateway UUIDs. This may indicate database corruption. (orgUUID=%s)",
			skippedCount, orgUUID)
	}

	return nil
}

// extractRateLimitingScopeFromConfig extracts rate limiting scope summary from configuration
func extractRateLimitingScopeFromConfig(scopeConfig *gwmodels.RateLimitingScopeConfig) *gwmodels.RateLimitingScope {
	scope := &gwmodels.RateLimitingScope{
		GlobalEnabled:       scopeConfig.Global != nil,
		ResourceWiseEnabled: scopeConfig.ResourceWise != nil,
	}

	// Extract global limits if present, preserving each limit's own reset window
	if scopeConfig.Global != nil {
		if scopeConfig.Global.Request != nil && scopeConfig.Global.Request.Enabled {
			scope.Request = &gwmodels.RateLimitEntry{
				Limit:         int32(scopeConfig.Global.Request.Count),
				ResetDuration: int32(scopeConfig.Global.Request.Reset.Duration),
				ResetUnit:     scopeConfig.Global.Request.Reset.Unit,
			}
		}
		if scopeConfig.Global.Token != nil && scopeConfig.Global.Token.Enabled {
			scope.Token = &gwmodels.RateLimitEntry{
				Limit:         int32(scopeConfig.Global.Token.Count),
				ResetDuration: int32(scopeConfig.Global.Token.Reset.Duration),
				ResetUnit:     scopeConfig.Global.Token.Reset.Unit,
			}
		}
		if scopeConfig.Global.Cost != nil && scopeConfig.Global.Cost.Enabled {
			scope.Cost = &gwmodels.RateLimitEntry{
				Limit:         scopeConfig.Global.Cost.Amount,
				ResetDuration: int32(scopeConfig.Global.Cost.Reset.Duration),
				ResetUnit:     scopeConfig.Global.Cost.Reset.Unit,
			}
		}
	}

	return scope
}

// escapeLikeWildcards escapes LIKE pattern wildcards (% and _) to prevent SQL injection
// when using user input in LIKE queries
func escapeLikeWildcards(input string) string {
	// Escape backslash first to avoid double-escaping
	escaped := strings.ReplaceAll(input, "\\", "\\\\")
	// Then escape LIKE wildcards
	escaped = strings.ReplaceAll(escaped, "%", "\\%")
	escaped = strings.ReplaceAll(escaped, "_", "\\_")
	return escaped
}
