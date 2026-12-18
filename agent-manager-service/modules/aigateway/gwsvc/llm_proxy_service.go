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
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
)

// LLMProxyService handles LLM proxy business logic
type LLMProxyService struct {
	proxyRepo    gwrepo.LLMProxyRepository
	providerRepo gwrepo.LLMProviderRepository
	guard        *ImportGuard
}

// WithImportGuard makes the service keep a proxy that a gateway created to its description.
func (s *LLMProxyService) WithImportGuard(g *ImportGuard) *LLMProxyService {
	s.guard = g
	return s
}

// Imported reports whether a gateway still manages the proxy. It may clean up a detached import, so a caller runs it
// before it opens a transaction or reads the placement it acts on.
func (s *LLMProxyService) Imported(ctx context.Context, ouID string, proxyID uuid.UUID) (bool, error) {
	return s.imported(ctx, ouID, proxyID)
}

// imported reports whether a gateway still manages the proxy. It runs before any transaction, as it may clean up.
func (s *LLMProxyService) imported(ctx context.Context, ouID string, proxyID uuid.UUID) (bool, error) {
	if s.guard == nil {
		return false, nil
	}
	return s.guard.Imported(ctx, ouID, proxyID)
}

// ImportMarks are the marks of the proxies that a gateway created and still manages, by proxy, found with one lookup.
func (s *LLMProxyService) ImportMarks(ctx context.Context, ouID string, proxies ...*gwmodels.LLMProxy) (map[uuid.UUID]gwmodels.ImportedArtifact, error) {
	if s.guard == nil {
		return map[uuid.UUID]gwmodels.ImportedArtifact{}, nil
	}
	ids := make([]uuid.UUID, 0, len(proxies))
	for _, p := range proxies {
		ids = append(ids, p.UUID)
	}
	return s.guard.ImportedOf(ctx, ouID, ids)
}

// NewLLMProxyService creates a new LLM proxy service
func NewLLMProxyService(
	proxyRepo gwrepo.LLMProxyRepository,
	providerRepo gwrepo.LLMProviderRepository,
) *LLMProxyService {
	return &LLMProxyService{
		proxyRepo:    proxyRepo,
		providerRepo: providerRepo,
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
	providerModel, err := s.providerRepo.GetByUUID(ctx, provider, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrLLMProviderNotFound
		}
		return nil, fmt.Errorf("failed to validate provider: %w", err)
	}
	if providerModel == nil {
		return nil, gwerr.ErrLLMProviderNotFound
	}
	if err := refuseModelsOnly(providerModel); err != nil {
		return nil, err
	}
	if c := proxy.Configuration.Context; c != nil && IsReservedModelContext(*c) {
		return nil, fmt.Errorf("%w: %w", httpx.ErrInvalidInput, gwerr.ErrModelEndpointReserved)
	}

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

	return proxy, nil
}

// Update updates an existing LLM proxy
func (s *LLMProxyService) Update(ctx context.Context, proxyID, ouID string, updates *gwmodels.LLMProxy) (*gwmodels.LLMProxy, error) {
	return s.update(ctx, uuid.Nil, proxyID, ouID, updates)
}

// MarkDroppedAdditionalProviders marks each additional provider the proxy's configuration no longer names as being
// released, and returns every record being released, whose keys are then to be revoked.
func (s *LLMProxyService) MarkDroppedAdditionalProviders(
	ctx context.Context, ouID string, proxyUUID uuid.UUID,
) ([]gwmodels.LLMProxyProvider, error) {
	return s.proxyRepo.MarkDroppedProviders(ctx, ouID, proxyUUID)
}

// ForgetAdditionalProviders deletes the record and stored key of each released provider whose key is revoked.
func (s *LLMProxyService) ForgetAdditionalProviders(
	ctx context.Context, ouID string, proxyUUID uuid.UUID, released []gwmodels.LLMProxyProvider,
) error {
	return s.proxyRepo.ForgetProviders(ctx, ouID, proxyUUID, released)
}

// RecordKeyRevocations records the keys the proxy holds on its additional providers for revocation, before the
// proxy is deleted.
func (s *LLMProxyService) RecordKeyRevocations(ctx context.Context, ouID string, proxyUUID uuid.UUID, fallbackKeyName string) error {
	return s.proxyRepo.RecordKeyRevocations(ctx, ouID, proxyUUID, fallbackKeyName)
}

// PendingKeyRevocations lists the keys of deleted proxies still to be revoked in the organization.
func (s *LLMProxyService) PendingKeyRevocations(ctx context.Context, ouID string) ([]gwmodels.PendingKeyRevocation, error) {
	return s.proxyRepo.PendingKeyRevocations(ctx, ouID)
}

// RecordRetirement records, in the transaction that detaches it, that the proxy is to be retired.
func (s *LLMProxyService) RecordRetirement(
	ctx context.Context, tx *gorm.DB, ouID string, proxyUUID uuid.UUID, proxyHandle string,
) error {
	return s.proxyRepo.RecordRetirement(ctx, tx, ouID, proxyUUID, proxyHandle)
}

// Retirements lists the organization's proxies still to be retired, recorded before recordedBefore.
func (s *LLMProxyService) Retirements(
	ctx context.Context, ouID string, recordedBefore time.Time,
) ([]gwmodels.LLMProxyRetirement, error) {
	return s.proxyRepo.Retirements(ctx, ouID, recordedBefore)
}

// ForgetRetirement deletes a proxy's retirement.
func (s *LLMProxyService) ForgetRetirement(ctx context.Context, proxyUUID uuid.UUID) error {
	return s.proxyRepo.ForgetRetirement(ctx, proxyUUID)
}

// IsMapped reports whether an agent configuration's environment uses the proxy.
func (s *LLMProxyService) IsMapped(ctx context.Context, proxyUUID uuid.UUID) (bool, error) {
	return s.proxyRepo.IsMapped(ctx, proxyUUID)
}

// ForgetKeyRevocation deletes a pending revocation once its key is revoked.
func (s *LLMProxyService) ForgetKeyRevocation(ctx context.Context, providerUUID uuid.UUID, keyName string) error {
	return s.proxyRepo.ForgetKeyRevocation(ctx, providerUUID, keyName)
}

// errProxyUpdateCommitted marks an update error that came after the update was saved, so the caller restores the
// prior configuration rather than treating the update as never made.
var errProxyUpdateCommitted = errors.New("the proxy update was saved")

// UpdateChecked is Update for the proxy with the id the caller checked; one that took the handle since is not found.
func (s *LLMProxyService) UpdateChecked(
	ctx context.Context, id uuid.UUID, proxyID, ouID string, updates *gwmodels.LLMProxy,
) (*gwmodels.LLMProxy, error) {
	return s.update(ctx, id, proxyID, ouID, updates)
}

func (s *LLMProxyService) update(
	ctx context.Context, want uuid.UUID, proxyID, ouID string, updates *gwmodels.LLMProxy,
) (*gwmodels.LLMProxy, error) {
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
	if existing == nil || (want != uuid.Nil && existing.UUID != want) {
		return nil, gwerr.ErrLLMProxyNotFound
	}
	imported, err := s.imported(ctx, ouID, existing.UUID)
	if err != nil {
		return nil, fmt.Errorf("failed to check the proxy's origin: %w", err)
	}
	if imported {
		// The gateway owns everything but the description, so nothing else is checked or written.
		return s.updateDescription(ctx, existing.UUID, proxyID, ouID, updates.Description)
	}

	// Validate provider if specified
	provider := updates.Configuration.Provider
	if provider != "" {
		providerModel, err := s.providerRepo.GetByUUID(ctx, provider, ouID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, gwerr.ErrLLMProviderNotFound
			}
			return nil, fmt.Errorf("failed to validate provider: %w", err)
		}
		if providerModel == nil {
			return nil, gwerr.ErrLLMProviderNotFound
		}
		if err := refuseModelsOnly(providerModel); err != nil {
			return nil, err
		}
		updates.ProviderUUID = providerModel.UUID
	}
	// The built-in model endpoint's context is reserved on every gateway, so a proxy can't move onto it either. A
	// proxy already there keeps its context: refusing every update would also refuse the provider's auth-header sync.
	if c := updates.Configuration.Context; c != nil && IsReservedModelContext(*c) && !sameContext(existing, *c) {
		return nil, fmt.Errorf("%w: %w", httpx.ErrInvalidInput, gwerr.ErrModelEndpointReserved)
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

	// Update proxy; the repository stores a new upstream auth value in the secret store.
	if err := s.proxyRepo.Update(ctx, updates, proxyID, ouID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrLLMProxyNotFound
		}
		return nil, fmt.Errorf("failed to update proxy: %w", err)
	}

	// Fetch updated proxy
	updated, err := s.proxyRepo.GetByID(proxyID, ouID)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to fetch updated proxy: %w", errProxyUpdateCommitted, err)
	}
	if updated == nil {
		return nil, gwerr.ErrLLMProxyNotFound
	}

	return updated, nil
}

// updateDescription saves only the description of a proxy a gateway created and returns the stored proxy.
// The save goes by the id that was checked, so a proxy that took the handle since is never written.
func (s *LLMProxyService) updateDescription(
	ctx context.Context, id uuid.UUID, proxyID, ouID, description string,
) (*gwmodels.LLMProxy, error) {
	if err := s.proxyRepo.UpdateDescription(ctx, id, ouID, description); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrLLMProxyNotFound
		}
		return nil, fmt.Errorf("failed to update proxy: %w", err)
	}
	updated, err := s.proxyRepo.GetByIDCtx(ctx, proxyID, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch updated proxy: %w", err)
	}
	if updated == nil || updated.UUID != id {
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

// GatewayDeletionTimeout is the bound a caller gives post-commit cleanup that must outlive its request.
const GatewayDeletionTimeout = gatewayDeletionTimeout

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
	imported, err := s.imported(ctx, ouID, proxy.UUID)
	if err != nil {
		return fmt.Errorf("check the proxy's origin: %w", err)
	}
	if imported {
		// A gateway still running the proxy keeps it; the check is repeated under the lock below.
		if deploymentService == nil {
			return errors.New("deleting an imported proxy needs the deployment service")
		}
		if err := requireImportUndeployed(ctx, deploymentService.deploymentRepo, ouID, proxy.UUID); err != nil {
			return err
		}
	}
	if deploymentService == nil {
		return proxyDeleteError(s.proxyRepo.DeleteInProject(ctx, proxyID, ouID, proxy.ProjectUUID.String()))
	}
	// The delete events are built before the proxy's status rows cascade away and written in the deleting
	// transaction.
	ref := proxyPlacement(proxy, proxyID, ouID, uuid.Nil).ArtifactRef
	return proxyDeleteError(deploymentService.tx(ctx, func(tx *gorm.DB) error {
		if imported {
			// A push can record the import as deployed after the check above, even from a gateway with no status row
			// yet; every import locks the proxy row first, so this waits for it.
			if err := lockLLMProxy(ctx, tx, proxy.UUID); err != nil {
				return err
			}
			if err := deploymentService.deploymentRepo.LockStatusRows(ctx, tx, ouID, []uuid.UUID{proxy.UUID}); err != nil {
				return err
			}
			if err := requireImportUndeployed(ctx, deploymentService.deploymentRepo.WithTx(tx), ouID, proxy.UUID); err != nil {
				return err
			}
		}
		// An import tells only the gateways it was sent to, which is none: its gateway owns the runtime copy.
		events, err := prepareDeleteEvents(ctx, tx, deploymentService.core, ref, imported)
		if err != nil {
			return err
		}
		if err := s.proxyRepo.DeleteInProjectTx(ctx, tx, proxyID, ouID, proxy.ProjectUUID.String()); err != nil {
			return err
		}
		return events.Publish(ctx, tx)
	}))
}

func proxyDeleteError(err error) error {
	if errors.Is(err, gwerr.ErrArtifactDeployed) {
		return err
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return gwerr.ErrLLMProxyNotFound
	}
	if err != nil {
		return fmt.Errorf("delete proxy: %w", err)
	}
	return nil
}

// ListByProvider lists all proxies for a specific provider
func (s *LLMProxyService) ListByProvider(ctx context.Context, ouID, providerID string, limit, offset int) ([]*gwmodels.LLMProxy, int, error) {
	if providerID == "" {
		return nil, 0, httpx.ErrInvalidInput
	}

	// Get provider to get its UUID
	provider, err := lookupLLMProvider(ctx, s.providerRepo, providerID, ouID)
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

	return proxies, totalCount, nil
}

// lockLLMProxy locks the proxy's row for the rest of tx; a proxy that is gone is gwerr.ErrLLMProxyNotFound.
func lockLLMProxy(ctx context.Context, tx *gorm.DB, id uuid.UUID) error {
	n, err := dbx.LockRows(tx.WithContext(ctx), gwmodels.LLMProxy{}.TableName(), "status", "id = ?", id)
	if err != nil {
		return fmt.Errorf("failed to lock LLM proxy %s: %w", id, err)
	}
	if n == 0 {
		return gwerr.ErrLLMProxyNotFound
	}
	return nil
}

// sameContext reports whether the proxy's stored context is c, compared as the gateway routes it.
func sameContext(proxy *gwmodels.LLMProxy, c string) bool {
	if proxy == nil || proxy.Configuration.Context == nil {
		return false
	}
	trim := func(v string) string { return "/" + strings.Trim(strings.TrimSpace(v), "/") }
	return trim(*proxy.Configuration.Context) == trim(c)
}
