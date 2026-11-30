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
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
)

// LLMProxyService handles LLM proxy business logic
type LLMProxyService struct {
	proxyRepo    gwrepo.LLMProxyRepository
	providerRepo gwrepo.LLMProviderRepository
	imports      *GatewayImports
}

// NewLLMProxyService creates a new LLM proxy service
func NewLLMProxyService(
	proxyRepo gwrepo.LLMProxyRepository,
	providerRepo gwrepo.LLMProviderRepository,
	imports *GatewayImports,
) *LLMProxyService {
	return &LLMProxyService{
		proxyRepo:    proxyRepo,
		providerRepo: providerRepo,
		imports:      imports,
	}
}

// Create creates a new LLM proxy
func (s *LLMProxyService) Create(ctx context.Context, ouID, createdBy string, proxy *gwmodels.LLMProxy) (*gwmodels.LLMProxy, error) {
	if proxy == nil {
		return nil, httpx.ErrInvalidInput
	}

	// Extract handle, name, and version from configuration
	// Note: handle is not in Configuration, so we use name as handle
	name := proxy.Configuration.Name
	version := proxy.Configuration.Version
	provider := proxy.Configuration.Provider

	// Use name as handle (artifact identifier)
	handle := name

	if handle == "" || name == "" || version == "" || provider == "" {
		logger.GetLogger(ctx).Error("handle, name, version or provider is empty", "ouID", ouID,
			"nameMissing", name == "", "versionMissing", version == "", "providerMissing", provider == "")
		return nil, httpx.ErrInvalidInput
	}

	if proxy.ProjectUUID == uuid.Nil {
		slog.Error("project uuid is nil")
		return nil, httpx.ErrInvalidInput
	}
	// Validate provider exists
	providerModel, err := s.providerRepo.GetByUUID(provider, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrLLMProviderNotFound
		}
		return nil, fmt.Errorf("failed to validate provider: %w", err)
	}
	if providerModel == nil {
		return nil, gwerr.ErrLLMProviderNotFound
	}
	// Whether the provider is mid-delete is deliberately NOT checked here: reading
	// providerModel.Status now and inserting later would itself be a TOCTOU race
	// against LLMProviderService.Delete's MarkDeleting. Instead proxyRepo.Create
	// locks and rechecks the provider's status inside the same transaction as the
	// insert (see LLMProxyRepo.Create / IsDeletingForUpdate), returning
	// gwerr.ErrLLMProviderBeingDeleted atomically with the insert decision.

	// Check if proxy already exists
	exists, err := s.proxyRepo.Exists(handle, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to check proxy exists: %w", err)
	}
	if exists {
		return nil, gwerr.ErrLLMProxyExists
	}

	// Set default values
	proxy.CreatedBy = createdBy
	proxy.ProviderUUID = providerModel.UUID
	if proxy.Configuration.Context == nil {
		defaultContext := "/"
		proxy.Configuration.Context = &defaultContext
	}

	if err := proxy.Configuration.Resilience.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %w", httpx.ErrInvalidInput, err)
	}

	// Create proxy; the repository stores an upstream auth value in the secret store.
	if err := s.proxyRepo.Create(ctx, proxy, handle, name, version, ouID); err != nil {
		if errors.Is(err, gwerr.ErrLLMProviderBeingDeleted) {
			return nil, gwerr.ErrLLMProviderBeingDeleted
		}
		return nil, fmt.Errorf("failed to create proxy: %w", err)
	}

	// Fetch created proxy
	created, err := s.proxyRepo.GetByID(handle, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch created proxy: %w", err)
	}

	return created, nil
}

// List lists all LLM proxies for an organization
func (s *LLMProxyService) List(ouID string, projectID *string, limit, offset int) ([]*gwmodels.LLMProxy, int, error) {
	var proxies []*gwmodels.LLMProxy
	var totalCount int
	var err error

	if projectID != nil && *projectID != "" {
		proxies, err = s.proxyRepo.ListByProject(ouID, *projectID, limit, offset)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to list proxies by project: %w", err)
		}

		totalCount, err = s.proxyRepo.CountByProject(ouID, *projectID)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to count proxies by project: %w", err)
		}
	} else {
		proxies, err = s.proxyRepo.List(ouID, limit, offset)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to list proxies: %w", err)
		}

		totalCount, err = s.proxyRepo.Count(ouID)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to count proxies: %w", err)
		}
	}

	if err := s.fillOrigins(ouID, proxies); err != nil {
		return nil, 0, err
	}
	return proxies, totalCount, nil
}

// Get retrieves an LLM proxy by ID
func (s *LLMProxyService) Get(proxyID, ouID string) (*gwmodels.LLMProxy, error) {
	if proxyID == "" {
		return nil, httpx.ErrInvalidInput
	}

	proxy, err := s.proxyRepo.GetByID(proxyID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrLLMProxyNotFound
		}
		return nil, fmt.Errorf("failed to get proxy: %w", err)
	}
	if proxy == nil {
		return nil, gwerr.ErrLLMProxyNotFound
	}

	if err := s.fillOrigins(ouID, []*gwmodels.LLMProxy{proxy}); err != nil {
		return nil, err
	}
	return proxy, nil
}

// FillOrigin sets where proxy was created, unless a read already did.
func (s *LLMProxyService) FillOrigin(ouID string, proxy *gwmodels.LLMProxy) error {
	if proxy.Origin != "" {
		return nil
	}
	return s.fillOrigins(ouID, []*gwmodels.LLMProxy{proxy})
}

// fillOrigins sets where each of proxies was created, with one lookup for all of them.
func (s *LLMProxyService) fillOrigins(ouID string, proxies []*gwmodels.LLMProxy) error {
	ids := make([]uuid.UUID, len(proxies))
	for i, p := range proxies {
		ids[i] = p.UUID
	}
	origins, err := s.imports.Origins(context.Background(), ouID, ids)
	if err != nil {
		return fmt.Errorf("failed to read where proxies were created: %w", err)
	}
	for _, p := range proxies {
		o := origins[p.UUID]
		p.Origin, p.SourceGatewayID, p.SourceGatewayName = o.Origin, o.SourceGatewayID, o.SourceGatewayName
	}
	return nil
}

// Update updates an existing LLM proxy
func (s *LLMProxyService) Update(proxyID, ouID string, updates *gwmodels.LLMProxy) (*gwmodels.LLMProxy, error) {
	if proxyID == "" || updates == nil {
		return nil, httpx.ErrInvalidInput
	}

	// Fetch existing proxy to preserve sensitive fields
	existing, err := s.proxyRepo.GetByID(proxyID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrLLMProxyNotFound
		}
		return nil, fmt.Errorf("failed to get existing proxy: %w", err)
	}
	if existing == nil {
		return nil, gwerr.ErrLLMProxyNotFound
	}

	// Validate provider if specified
	provider := updates.Configuration.Provider
	if provider != "" {
		providerModel, err := s.providerRepo.GetByUUID(provider, ouID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, gwerr.ErrLLMProviderNotFound
			}
			return nil, fmt.Errorf("failed to validate provider: %w", err)
		}
		if providerModel == nil {
			return nil, gwerr.ErrLLMProviderNotFound
		}
		updates.ProviderUUID = providerModel.UUID
	}

	if err := updates.Configuration.Resilience.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %w", httpx.ErrInvalidInput, err)
	}

	// Preserve stored upstream auth credential when not supplied in update payload
	updates.Configuration.UpstreamAuth = preserveUpstreamAuthCredential(
		existing.Configuration.UpstreamAuth,
		updates.Configuration.UpstreamAuth,
	)

	// Rollout bookkeeping, not caller-supplied config. The repository replaces the whole
	// configuration document, so without this any unrelated proxy edit would clear a
	// partial rollout and make it read as converged again. nil means "not specified";
	// the auth sync passes a non-nil (possibly empty) slice to set or clear it.
	if updates.Configuration.AuthRolloutPendingGateways == nil {
		updates.Configuration.AuthRolloutPendingGateways = existing.Configuration.AuthRolloutPendingGateways
	}
	// A gateway owns an imported proxy's runtime, so an update may change only what AMP owns.
	if !reflect.DeepEqual(updates.Configuration, existing.Configuration) {
		if err := s.imports.RefuseIfImported(context.Background(), ouID, existing.UUID); err != nil {
			return nil, err
		}
	}

	// Update proxy; the repository stores a new upstream auth value in the secret store.
	if err := s.proxyRepo.Update(updates, proxyID, ouID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrLLMProxyNotFound
		}
		return nil, fmt.Errorf("failed to update proxy: %w", err)
	}

	// Fetch updated proxy
	updated, err := s.proxyRepo.GetByID(proxyID, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch updated proxy: %w", err)
	}
	if updated == nil {
		return nil, gwerr.ErrLLMProxyNotFound
	}

	return updated, nil
}

// preserveUpstreamAuthCredential preserves existing upstream auth credentials when not provided in update
func preserveUpstreamAuthCredential(existing, updated *gwmodels.UpstreamAuth) *gwmodels.UpstreamAuth {
	if updated == nil {
		return existing
	}
	if existing == nil {
		return updated
	}
	if updated.Type == nil {
		updated.Type = existing.Type
	}
	if updated.Header == nil {
		updated.Header = existing.Header
	}
	if updated.Value == nil {
		updated.Value = existing.Value
	}
	if updated.SecretRef == nil {
		updated.SecretRef = existing.SecretRef
	}
	return updated
}

// gatewayDeletionTimeout bounds post-commit cleanup independently of request cancellation.
const gatewayDeletionTimeout = 10 * time.Second

// Delete is used by internal cleanup paths that already own the proxy handle.
func (s *LLMProxyService) Delete(ctx context.Context, proxyID, ouID string, deploymentService *LLMProxyDeploymentService) error {
	return s.deleteProxy(ctx, proxyID, ouID, "", deploymentService)
}

// DeleteInProject enforces the project named by the public API before cleanup starts.
func (s *LLMProxyService) DeleteInProject(ctx context.Context, proxyID, ouID, projectUUID string, deploymentService *LLMProxyDeploymentService) error {
	if projectUUID == "" {
		return httpx.ErrInvalidInput
	}
	return s.deleteProxy(ctx, proxyID, ouID, projectUUID, deploymentService)
}

func (s *LLMProxyService) deleteProxy(ctx context.Context, proxyID, ouID, projectUUID string, deploymentService *LLMProxyDeploymentService) error {
	if proxyID == "" {
		return httpx.ErrInvalidInput
	}
	proxy, err := s.proxyRepo.GetByIDCtx(ctx, proxyID, ouID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return gwerr.ErrLLMProxyNotFound
	}
	if err != nil {
		return fmt.Errorf("resolve proxy for deletion: %w", err)
	}
	if proxy == nil {
		return gwerr.ErrLLMProxyNotFound
	}
	if projectUUID != "" && proxy.ProjectUUID.String() != projectUUID {
		return gwerr.ErrLLMProxyNotFound
	}
	imported, err := s.imports.Imported(ctx, ouID, proxy.UUID)
	if err != nil {
		return err
	}
	if imported {
		return s.forget(ctx, proxy, proxyID, ouID)
	}
	if deploymentService == nil {
		return proxyDeleteError(s.proxyRepo.DeleteInProject(ctx, proxyID, ouID, proxy.ProjectUUID.String()))
	}
	// The delete events are built before the proxy's status rows cascade away and written in the deleting
	// transaction.
	ref := proxyPlacement(proxy, proxyID, ouID, uuid.Nil).ArtifactRef
	return proxyDeleteError(deploymentService.tx(ctx, func(tx *gorm.DB) error {
		events, err := deploymentService.core.PrepareDelete(ctx, tx, ref)
		if err != nil {
			return err
		}
		if err := s.proxyRepo.DeleteInProjectTx(ctx, tx, proxyID, ouID, proxy.ProjectUUID.String()); err != nil {
			return err
		}
		return events.Publish(ctx, tx)
	}))
}

// forget deletes a proxy a gateway created once the gateway no longer runs it, sending nothing: the gateway owns its
// runtime.
func (s *LLMProxyService) forget(ctx context.Context, proxy *gwmodels.LLMProxy, proxyID, ouID string) error {
	err := s.imports.Forget(ctx, ouID, proxy.UUID, nil, func(tx *gorm.DB) error {
		return s.proxyRepo.DeleteInProjectTx(ctx, tx, proxyID, ouID, proxy.ProjectUUID.String())
	})
	if errors.Is(err, gwerr.ErrManagedByGateway) {
		return err
	}
	return proxyDeleteError(err)
}

func proxyDeleteError(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return gwerr.ErrLLMProxyNotFound
	}
	if err != nil {
		return fmt.Errorf("delete proxy: %w", err)
	}
	return nil
}

// ListByProvider lists all proxies for a specific provider
func (s *LLMProxyService) ListByProvider(ouID, providerID string, limit, offset int) ([]*gwmodels.LLMProxy, int, error) {
	if providerID == "" {
		return nil, 0, httpx.ErrInvalidInput
	}

	// Get provider to get its UUID
	provider, err := lookupLLMProvider(s.providerRepo, providerID, ouID)
	if err != nil {
		if errors.Is(err, gwerr.ErrLLMProviderNotFound) {
			return nil, 0, err
		}
		return nil, 0, fmt.Errorf("failed to get provider: %w", err)
	}

	// List proxies by provider UUID
	proxies, err := s.proxyRepo.ListByProvider(ouID, provider.UUID.String(), limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list proxies by provider: %w", err)
	}

	totalCount, err := s.proxyRepo.CountByProvider(ouID, provider.UUID.String())
	if err != nil {
		return nil, 0, fmt.Errorf("failed to count proxies by provider: %w", err)
	}

	if err := s.fillOrigins(ouID, proxies); err != nil {
		return nil, 0, err
	}

	return proxies, totalCount, nil
}
