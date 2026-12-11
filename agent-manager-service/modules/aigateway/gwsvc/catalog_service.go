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

package gwsvc

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
)

// Environment mapping cache with TTL to reduce external API calls
type envMappingCache struct {
	data    map[string]envCacheEntry
	mu      sync.RWMutex
	ttl     time.Duration
	maxSize int
}

type envCacheEntry struct {
	mapping   map[string]string
	expiresAt time.Time
}

// Global cache instance with 5-minute TTL
var globalEnvCache = &envMappingCache{
	data:    make(map[string]envCacheEntry),
	ttl:     5 * time.Minute,
	maxSize: 100, // Limit cache size to prevent memory issues
}

func (c *envMappingCache) get(ouID string) (map[string]string, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	entry, exists := c.data[ouID]
	if !exists {
		return nil, false
	}

	// Check if entry has expired
	if time.Now().After(entry.expiresAt) {
		return nil, false
	}

	return entry.mapping, true
}

func (c *envMappingCache) set(ouID string, mapping map[string]string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	// Simple cache eviction: if at max size, clear oldest entries
	if len(c.data) >= c.maxSize {
		// Clear all expired entries
		now := time.Now()
		for key, entry := range c.data {
			if now.After(entry.expiresAt) {
				delete(c.data, key)
			}
		}
		// If still at max, clear half the cache (simple LRU alternative)
		if len(c.data) >= c.maxSize {
			count := 0
			target := c.maxSize / 2
			for key := range c.data {
				delete(c.data, key)
				count++
				if count >= target {
					break
				}
			}
		}
	}

	c.data[ouID] = envCacheEntry{
		mapping:   mapping,
		expiresAt: time.Now().Add(c.ttl),
	}
}

// CatalogService defines the interface for catalog operations
type CatalogService interface {
	ListCatalog(ctx context.Context, ouID string, kind string, limit, offset int) ([]gwmodels.CatalogEntry, int64, error)
	ListLLMProviders(ctx context.Context, filters *gwmodels.CatalogListFilters) ([]gwmodels.CatalogLLMProviderEntry, int64, error)
}

type catalogService struct {
	logger       *slog.Logger
	catalogRepo  gwrepo.CatalogRepository
	platformRepo modkit.CoreAPI
}

// NewCatalogService creates a new catalog service
func NewCatalogService(
	logger *slog.Logger,
	catalogRepo gwrepo.CatalogRepository,
	platformRepo modkit.CoreAPI,
) CatalogService {
	return &catalogService{
		logger:       logger,
		catalogRepo:  catalogRepo,
		platformRepo: platformRepo,
	}
}

// ListCatalog retrieves catalog entries filtered by kind and organization
func (s *catalogService) ListCatalog(ctx context.Context, ouID string, kind string, limit, offset int) ([]gwmodels.CatalogEntry, int64, error) {
	if ouID == "" {
		return nil, 0, fmt.Errorf("ouID must not be empty")
	}
	s.logger.Info("Listing catalog entries",
		"ouID", ouID,
		"kind", kind,
		"limit", limit,
		"offset", offset)

	var entries []gwmodels.CatalogEntry
	var total int64
	var err error

	// Query based on kind filter
	if kind == "" {
		// No kind filter - return all catalog entries
		entries, total, err = s.catalogRepo.ListAll(ouID, limit, offset)
	} else {
		// Filter by specific kind
		entries, total, err = s.catalogRepo.ListByKind(ouID, kind, limit, offset)
	}

	if err != nil {
		s.logger.Error("Failed to list catalog entries",
			"ouID", ouID,
			"kind", kind,
			"error", err)
		return nil, 0, fmt.Errorf("failed to list catalog entries: %w", err)
	}

	if err := s.withProviderNames(ctx, ouID, entries); err != nil {
		return nil, 0, err
	}

	s.logger.Info("Successfully listed catalog entries",
		"count", len(entries),
		"total", total)

	return entries, total, nil
}

// ListLLMProviders retrieves comprehensive LLM provider catalog entries with deployment details
func (s *catalogService) ListLLMProviders(ctx context.Context, filters *gwmodels.CatalogListFilters) ([]gwmodels.CatalogLLMProviderEntry, int64, error) {
	// Handle nil filters
	if filters == nil {
		s.logger.Error("Filters cannot be nil")
		return nil, 0, fmt.Errorf("filters cannot be nil")
	}

	s.logger.Info("Listing LLM provider catalog entries",
		"ouID", filters.OrganizationName,
		"environmentUUID", filters.EnvironmentUUID,
		"name", filters.Name,
		"limit", filters.Limit,
		"offset", filters.Offset)

	// Validate filters
	if err := filters.Validate(); err != nil {
		s.logger.Error("Invalid filters", "error", err)
		return nil, 0, fmt.Errorf("invalid filters: %w", err)
	}

	ouID := filters.OrganizationName

	// Get LLM providers from repository using optimized single query
	entries, total, err := s.catalogRepo.ListLLMProviders(filters)
	if err != nil {
		s.logger.Error("Failed to list LLM providers from repository",
			"ouID", filters.OrganizationName,
			"error", err)
		return nil, 0, fmt.Errorf("failed to list LLM providers: %w", err)
	}

	if err := s.withCoreProviders(ctx, ouID, entries); err != nil {
		return nil, 0, err
	}

	// Only fetch environment mapping if we have entries with deployments
	// This avoids unnecessary external API calls when there are no deployments to enrich
	hasDeployments := false
	for i := range entries {
		if len(entries[i].Deployments) > 0 {
			hasDeployments = true
			break
		}
	}

	var envMap map[string]string
	if hasDeployments {
		// Try to get environment mapping from cache first
		cached, found := globalEnvCache.get(ouID)
		if found {
			s.logger.Debug("Using cached environment mapping", "ouID", ouID)
			envMap = cached
		} else {
			// Cache miss - fetch and cache the result
			s.logger.Debug("Cache miss - fetching environment mapping", "ouID", ouID)
			envMap, err = s.buildEnvironmentMapping(ctx, ouID)
			if err != nil {
				s.logger.Warn("Failed to build environment mapping, continuing without environment names", "error", err)
				envMap = make(map[string]string) // Continue with empty map
			} else {
				// Cache the successful result
				globalEnvCache.set(ouID, envMap)
				s.logger.Debug("Cached environment mapping", "ouID", ouID, "count", len(envMap))
			}
		}

		// Resolve environment UUIDs to human-readable names
		// Note: All data (configuration, deployments) is already fetched by repository!
		// We just need to replace environment UUIDs with names
		for i := range entries {
			entry := &entries[i]

			// Resolve environment UUIDs to names for each deployment
			for j := range entry.Deployments {
				if entry.Deployments[j].EnvironmentName != nil {
					envUUID := *entry.Deployments[j].EnvironmentName
					if envName, ok := envMap[envUUID]; ok {
						envNameCopy := envName
						entry.Deployments[j].EnvironmentName = &envNameCopy
					}
					// If not found in map, keep the UUID
				}
			}
		}
	}

	s.logger.Info("Successfully listed LLM provider catalog entries",
		"count", len(entries),
		"total", total)

	return entries, total, nil
}

// buildEnvironmentMapping fetches all environments and builds UUID to name mapping
func (s *catalogService) buildEnvironmentMapping(ctx context.Context, ouID string) (map[string]string, error) {
	// Fetch all environments
	environments, err := ListEnvironments(ctx, s.platformRepo, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to list environments: %w", err)
	}

	// Build environment UUID to name mapping
	envMap := make(map[string]string)
	if environments != nil {
		for _, env := range environments {
			envMap[env.ID] = env.Name
		}
		s.logger.Info("Built environment mapping", "count", len(envMap))
	}

	return envMap, nil
}

// withCoreProviders fills the entries with what the core keeps of each provider: its display name, description,
// template and models.
func (s *catalogService) withCoreProviders(ctx context.Context, ouID string, entries []gwmodels.CatalogLLMProviderEntry) error {
	if len(entries) == 0 {
		return nil
	}
	providers, err := s.platformRepo.ListLLMProviders(ctx, ouID)
	if err != nil {
		return fmt.Errorf("failed to list the LLM providers: %w", err)
	}
	byID := make(map[string]modkit.LLMProvider, len(providers))
	for _, p := range providers {
		byID[p.ID] = p
	}
	for i := range entries {
		p, ok := byID[entries[i].UUID.String()]
		if !ok {
			continue
		}
		entries[i].Name = p.DisplayName
		entries[i].Description = p.Description
		entries[i].Template = p.Template
		if len(p.ModelProviders) > 0 {
			var models []gwmodels.LLMModelProvider
			if err := json.Unmarshal(p.ModelProviders, &models); err == nil {
				entries[i].ModelProviders = models
			}
		}
	}
	return nil
}

// withProviderNames names the LLM providers among entries by their display name, which the core keeps: their
// artifacts carry their handle.
func (s *catalogService) withProviderNames(ctx context.Context, ouID string, entries []gwmodels.CatalogEntry) error {
	if !slices.ContainsFunc(entries, func(e gwmodels.CatalogEntry) bool { return e.Kind == gwmodels.KindLLMProvider }) {
		return nil
	}
	providers, err := s.platformRepo.ListLLMProviders(ctx, ouID)
	if err != nil {
		return fmt.Errorf("failed to list the LLM providers: %w", err)
	}
	names := make(map[string]string, len(providers))
	for _, p := range providers {
		names[p.ID] = p.DisplayName
	}
	for i := range entries {
		if name, ok := names[entries[i].UUID.String()]; ok && entries[i].Kind == gwmodels.KindLLMProvider {
			entries[i].Name = name
		}
	}
	return nil
}
