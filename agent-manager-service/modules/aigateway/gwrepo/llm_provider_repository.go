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
	"log/slog"
	"maps"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsecret"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dberr"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// LLMProviderRepository defines the interface for LLM provider persistence
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg gwrepomocks -out gwrepomocks/llm_provider_repository_mock.go . LLMProviderRepository:LLMProviderRepositoryMock
type LLMProviderRepository interface {
	Create(tx *gorm.DB, p *gwmodels.LLMProvider, handle, name, version string, orgUUID string) error
	GetByUUID(providerID, orgUUID string) (*gwmodels.LLMProvider, error)
	GetByHandle(handle, orgUUID string) (*gwmodels.LLMProvider, error)
	List(orgUUID string, limit, offset int) ([]*gwmodels.LLMProvider, error)
	Count(orgUUID string) (int, error)
	Update(ctx context.Context, p *gwmodels.LLMProvider, providerID string, orgUUID string) error
	// UpdateDetails writes only p's description, OpenAPI spec and model list, leaving the runtime, its credential and
	// the artifact's name and version as stored. It is gorm.ErrRecordNotFound when the provider is gone.
	UpdateDetails(ctx context.Context, p *gwmodels.LLMProvider, providerID, orgUUID string) error
	// UpdateRuntime is Update without the description, OpenAPI spec and model list, so a concurrent UpdateDetails stays.
	UpdateRuntime(ctx context.Context, p *gwmodels.LLMProvider, providerID, orgUUID string) error
	Delete(providerID, orgUUID string) error
	DeleteCtx(ctx context.Context, providerID, orgUUID string) error
	DeleteTx(ctx context.Context, tx *gorm.DB, providerID, orgUUID string) error
	Exists(providerID, orgUUID string) (bool, error)
	HasAssociatedProxies(ctx context.Context, providerUUID uuid.UUID) (bool, error)
	MarkDeleting(providerUUID uuid.UUID) (bool, error)
	ClearDeleting(providerUUID uuid.UUID) error
	// IsDeletingForUpdate reports whether the provider is mid-delete, locking its row
	// for the lifetime of tx. Must be called inside the same transaction that then
	// inserts the dependent row (e.g. a proxy), so the check and the insert are
	// atomic with MarkDeleting's row-locking UPDATE — see LLMProxyRepo.Create.
	IsDeletingForUpdate(ctx context.Context, tx *gorm.DB, providerUUID uuid.UUID) (bool, error)
	// WithTx returns the repository bound to tx.
	WithTx(tx *gorm.DB) LLMProviderRepository
}

// LLMProviderRepo implements LLMProviderRepository using GORM
type LLMProviderRepo struct {
	db           *gorm.DB
	artifactRepo ArtifactRepository
	secrets      modkit.Secrets
}

// NewLLMProviderRepo creates a new LLM provider repository. secrets keeps the
// providers' upstream credentials; a repository that only reads may pass nil.
func NewLLMProviderRepo(db *gorm.DB, secrets modkit.Secrets) LLMProviderRepository {
	return &LLMProviderRepo{
		db:           db,
		artifactRepo: NewArtifactRepo(db, nil),
		secrets:      secrets,
	}
}

// WithTx returns the repository bound to tx.
func (r *LLMProviderRepo) WithTx(tx *gorm.DB) LLMProviderRepository {
	return &LLMProviderRepo{db: tx, artifactRepo: r.artifactRepo.WithTx(tx), secrets: r.secrets}
}

// providerAuth is the provider's main upstream auth, the one credential it stores.
func providerAuth(p *gwmodels.LLMProvider) *gwmodels.UpstreamAuth {
	if p.Configuration.Upstream == nil || p.Configuration.Upstream.Main == nil {
		return nil
	}
	return p.Configuration.Upstream.Main.Auth
}

// Create inserts a new LLM provider
func (r *LLMProviderRepo) Create(tx *gorm.DB, p *gwmodels.LLMProvider, handle, name, version string, orgUUID string) error {
	slog.Info("LLMProviderRepo.Create: starting", "handle", handle, "name", name, "version", version, "orgUUID", orgUUID)

	// Generate UUID if not set
	if p.UUID == uuid.Nil {
		p.UUID = uuid.Must(uuid.NewV7())
		slog.Info("LLMProviderRepo.Create: generated new UUID", "handle", handle, "uuid", p.UUID)
	}
	p.OrgID = orgUUID
	if p.Status == "" {
		p.Status = gwmodels.StatusCreated
	}
	now := dbx.Now()

	// Insert into artifacts table first
	slog.Info("LLMProviderRepo.Create: creating artifact", "handle", handle, "uuid", p.UUID, "kind", gwmodels.KindLLMProvider)
	if err := r.artifactRepo.Create(tx, &gwmodels.Artifact{
		UUID:      p.UUID,
		Handle:    handle,
		Name:      name,
		Version:   version,
		Kind:      gwmodels.KindLLMProvider,
		OUID:      orgUUID,
		CreatedAt: now,
		UpdatedAt: now,
		InCatalog: true,
	}); err != nil {
		slog.Error("LLMProviderRepo.Create: failed to create artifact", "handle", handle, "uuid", p.UUID, "error", err)
		return fmt.Errorf("failed to create artifact: %w", err)
	}

	if err := gwsecret.Seal(tx.Statement.Context, r.secrets.In(tx), orgUUID, gwsecret.LLMProvider(p.UUID), providerAuth(p)); err != nil {
		return err
	}

	// Insert into llm_providers table
	slog.Info("LLMProviderRepo.Create: inserting into mod_ai_gateway_llm_providers table", "handle", handle, "uuid", p.UUID)
	if err := tx.Omit("Artifact").Create(p).Error; err != nil {
		slog.Error("LLMProviderRepo.Create: failed to insert provider", "handle", handle, "uuid", p.UUID, "error", err)
		return err
	}

	slog.Info("LLMProviderRepo.Create: completed successfully", "handle", handle, "uuid", p.UUID)
	return nil
}

// GetByID retrieves an LLM provider by ID (handle)
func (r *LLMProviderRepo) GetByUUID(providerID, orgUUID string) (*gwmodels.LLMProvider, error) {
	slog.Info("LLMProviderRepo.GetByID: starting", "providerID", providerID, "orgUUID", orgUUID)

	var provider gwmodels.LLMProvider
	err := r.db.
		Preload("Artifact").
		Joins("JOIN mod_ai_gateway_artifacts a ON mod_ai_gateway_llm_providers.id = a.id").
		Where("a.id = ? AND a.org_id = ? AND a.kind = ?", providerID, orgUUID, gwmodels.KindLLMProvider).
		First(&provider).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			slog.Warn("LLMProviderRepo.GetByID: provider not found", "providerID", providerID, "orgUUID", orgUUID)
			return nil, err
		}
		slog.Error("LLMProviderRepo.GetByID: query failed", "providerID", providerID, "orgUUID", orgUUID, "error", err)
		return nil, err
	}

	// Populate InCatalog from preloaded Artifact
	if provider.Artifact != nil {
		provider.InCatalog = provider.Artifact.InCatalog
	}

	slog.Info("LLMProviderRepo.GetByID: completed successfully", "providerID", providerID, "orgUUID", orgUUID, "uuid", provider.UUID)
	return &provider, nil
}

// GetByHandle retrieves an LLM provider by artifact handle
func (r *LLMProviderRepo) GetByHandle(handle, orgUUID string) (*gwmodels.LLMProvider, error) {
	slog.Info("LLMProviderRepo.GetByHandle: starting", "handle", handle, "orgUUID", orgUUID)

	var provider gwmodels.LLMProvider
	err := r.db.
		Preload("Artifact").
		Joins("JOIN mod_ai_gateway_artifacts a ON mod_ai_gateway_llm_providers.id = a.id").
		Where("a.handle = ? AND a.org_id = ? AND a.kind = ?", handle, orgUUID, gwmodels.KindLLMProvider).
		First(&provider).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			slog.Warn("LLMProviderRepo.GetByHandle: provider not found", "handle", handle, "orgUUID", orgUUID)
			return nil, err
		}
		slog.Error("LLMProviderRepo.GetByHandle: query failed", "handle", handle, "orgUUID", orgUUID, "error", err)
		return nil, err
	}

	if provider.Artifact != nil {
		provider.InCatalog = provider.Artifact.InCatalog
	}

	slog.Info("LLMProviderRepo.GetByHandle: completed successfully", "handle", handle, "orgUUID", orgUUID, "uuid", provider.UUID)
	return &provider, nil
}

// List retrieves LLM providers with pagination
func (r *LLMProviderRepo) List(orgUUID string, limit, offset int) ([]*gwmodels.LLMProvider, error) {
	slog.Info("LLMProviderRepo.List: starting", "orgUUID", orgUUID, "limit", limit, "offset", offset)

	var providers []*gwmodels.LLMProvider
	err := r.db.
		Preload("Artifact").
		Joins("JOIN mod_ai_gateway_artifacts a ON mod_ai_gateway_llm_providers.id = a.id").
		Where("a.org_id = ? AND a.kind = ?", orgUUID, gwmodels.KindLLMProvider).
		Order("a.created_at DESC").
		Limit(limit).
		Offset(offset).
		Find(&providers).Error
	if err != nil {
		slog.Error("LLMProviderRepo.List: query failed", "orgUUID", orgUUID, "error", err)
		return providers, err
	}

	// Populate InCatalog from preloaded Artifact for each provider
	for _, provider := range providers {
		if provider.Artifact != nil {
			provider.InCatalog = provider.Artifact.InCatalog
		}
	}

	slog.Info("LLMProviderRepo.List: completed successfully", "orgUUID", orgUUID, "count", len(providers))
	return providers, nil
}

// Count counts LLM providers for an organization
func (r *LLMProviderRepo) Count(orgUUID string) (int, error) {
	return r.artifactRepo.CountByKindAndOrg(gwmodels.KindLLMProvider, orgUUID)
}

// Update modifies an existing LLM provider
func (r *LLMProviderRepo) Update(ctx context.Context, p *gwmodels.LLMProvider, providerID string, orgUUID string) error {
	return r.update(ctx, p, providerID, orgUUID, providerDetails(p))
}

// UpdateRuntime implements LLMProviderRepository.
func (r *LLMProviderRepo) UpdateRuntime(ctx context.Context, p *gwmodels.LLMProvider, providerID, orgUUID string) error {
	return r.update(ctx, p, providerID, orgUUID, nil)
}

// UpdateDetails implements LLMProviderRepository.
func (r *LLMProviderRepo) UpdateDetails(ctx context.Context, p *gwmodels.LLMProvider, providerID, orgUUID string) error {
	parsedUUID, err := uuid.Parse(providerID)
	if err != nil {
		return fmt.Errorf("error parsing provider id: %s, error: %w", providerID, err)
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&gwmodels.LLMProvider{}).
			Where("id = ? AND org_id = ?", providerID, orgUUID).
			Updates(providerDetails(p))
		if result.Error != nil {
			return fmt.Errorf("failed to update provider details: %w", result.Error)
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		// The artifact carries the provider's last update; with no name or version given, it keeps both.
		if err := r.artifactRepo.Update(tx, &gwmodels.Artifact{UUID: parsedUUID, OUID: orgUUID}); err != nil {
			return fmt.Errorf("failed to update provider artifact: %w", err)
		}
		return nil
	})
}

// providerDetails are the columns UpdateDetails writes, which AMP owns even on an imported provider.
func providerDetails(p *gwmodels.LLMProvider) map[string]any {
	return map[string]any{"description": p.Description, "openapi_spec": p.OpenAPISpec, "model_list": p.ModelList}
}

// update seals p's credential and writes its template and configuration, and the columns in details, then the
// artifact's name and version.
func (r *LLMProviderRepo) update(
	ctx context.Context, p *gwmodels.LLMProvider, providerID, orgUUID string, details map[string]any,
) error {
	slog.Info("LLMProviderRepo.Update: starting", "providerID", providerID, "orgUUID", orgUUID)

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		slog.Info("LLMProviderRepo.Update: resolved UUID", "providerID", providerID)

		parsedUUID, err := uuid.Parse(providerID)
		if err != nil {
			return fmt.Errorf("error parsing provider id: %s, error: %w", providerID, err)
		}

		if err := gwsecret.Seal(ctx, r.secrets.In(tx), orgUUID, gwsecret.LLMProvider(parsedUUID), providerAuth(p)); err != nil {
			return err
		}

		// Update llm_providers table
		slog.Info("LLMProviderRepo.Update: updating provider fields", "handle", providerID)
		columns := map[string]any{"template_handle": p.TemplateHandle, "configuration": dbx.JSON(p.Configuration)}
		maps.Copy(columns, details)
		result := tx.Model(&gwmodels.LLMProvider{}).
			Where("id = ?", providerID).
			Updates(columns)

		if result.Error != nil {
			slog.Error("LLMProviderRepo.Update: failed to update provider", "handle", providerID, "error", result.Error)
			return fmt.Errorf("failed to update provider: %w", result.Error)
		}
		if result.RowsAffected == 0 {
			slog.Warn("LLMProviderRepo.Update: no rows affected", "handle", providerID)
			return gorm.ErrRecordNotFound
		}

		// Reads and the uniqueness constraint use the artifact's name and version.
		// Update both together so the constraint checks the requested pair.
		if p.Configuration.Name != "" || p.Configuration.Version != "" {
			slog.Info("LLMProviderRepo.Update: updating artifact name and version", "handle", providerID)
			if err := r.artifactRepo.Update(tx.WithContext(ctx), &gwmodels.Artifact{
				UUID:    parsedUUID,
				OUID:    orgUUID,
				Name:    p.Configuration.Name,
				Version: p.Configuration.Version,
			}); err != nil {
				slog.Error("LLMProviderRepo.Update: failed to update artifact name and version", "handle", providerID, "error", err)
				return fmt.Errorf("failed to update artifact name and version: %w", err)
			}
		}

		slog.Info("LLMProviderRepo.Update: completed successfully", "handle", providerID, "rowsAffected", result.RowsAffected)
		return nil
	})
}

// HasAssociatedProxies reports whether any LLM proxy still references the given provider.
func (r *LLMProviderRepo) HasAssociatedProxies(ctx context.Context, providerUUID uuid.UUID) (bool, error) {
	var count int64
	if err := r.db.WithContext(ctx).Table("mod_ai_gateway_llm_proxies").Where("provider_id = ?", providerUUID).Count(&count).Error; err != nil {
		slog.Error("LLMProviderRepo.HasAssociatedProxies: failed to count associated proxies", "providerUUID", providerUUID, "error", err)
		return false, err
	}
	return count > 0, nil
}

// IsDeletingForUpdate reports whether the provider is mid-delete, taking a row lock
// on it for the lifetime of tx — see the interface doc comment for why this must run
// inside the same transaction as the dependent insert it guards.
func (r *LLMProviderRepo) IsDeletingForUpdate(ctx context.Context, tx *gorm.DB, providerUUID uuid.UUID) (bool, error) {
	if err := dbx.LockRow(tx.WithContext(ctx), "mod_ai_gateway_llm_providers", "status", "id = ?", providerUUID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, gwerr.ErrLLMProviderNotFound
		}
		return false, err
	}
	var provider gwmodels.LLMProvider
	err := tx.WithContext(ctx).
		Select("status").
		Where("id = ?", providerUUID).
		Take(&provider).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, gwerr.ErrLLMProviderNotFound
		}
		slog.Error("LLMProviderRepo.IsDeletingForUpdate: failed to lock provider row", "providerUUID", providerUUID, "error", err)
		return false, err
	}
	return provider.Status == gwmodels.LLMProviderStatusDeleting, nil
}

// MarkDeleting atomically flags the provider as having a delete in progress, so a
// concurrent proxy creation can observe it and be rejected before it races the
// undeploy/delete sequence. Returns false (no error) if the provider was already
// marked deleting, letting the caller reject the second concurrent Delete as a conflict
// instead of undeploying twice.
func (r *LLMProviderRepo) MarkDeleting(providerUUID uuid.UUID) (bool, error) {
	result := r.db.Model(&gwmodels.LLMProvider{}).
		Where("id = ? AND status != ?", providerUUID, gwmodels.LLMProviderStatusDeleting).
		Update("status", gwmodels.LLMProviderStatusDeleting)
	if result.Error != nil {
		slog.Error("LLMProviderRepo.MarkDeleting: failed to mark provider deleting", "providerUUID", providerUUID, "error", result.Error)
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

// ClearDeleting reverts the deleting flag set by MarkDeleting. Called when a Delete
// attempt bails out before removing the provider row, so the provider becomes
// available again for new proxies.
func (r *LLMProviderRepo) ClearDeleting(providerUUID uuid.UUID) error {
	if err := r.db.Model(&gwmodels.LLMProvider{}).
		Where("id = ? AND status = ?", providerUUID, gwmodels.LLMProviderStatusDeleting).
		Update("status", gwmodels.StatusCreated).Error; err != nil {
		slog.Error("LLMProviderRepo.ClearDeleting: failed to clear deleting flag", "providerUUID", providerUUID, "error", err)
		return err
	}
	return nil
}

// Delete removes an LLM provider
func (r *LLMProviderRepo) Delete(providerID, orgUUID string) error {
	return r.DeleteCtx(context.Background(), providerID, orgUUID)
}

func (r *LLMProviderRepo) DeleteCtx(ctx context.Context, providerID, orgUUID string) error {
	slog.Info("LLMProviderRepo.Delete: starting", "providerID", providerID, "orgUUID", orgUUID)

	// Parse providerID as UUID
	providerUUID, err := uuid.Parse(providerID)
	if err != nil {
		slog.Error("LLMProviderRepo.Delete: invalid provider UUID", "providerID", providerID, "error", err)
		return fmt.Errorf("invalid provider UUID: %w", err)
	}

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return r.deleteIn(tx, providerUUID, providerID, orgUUID)
	})
}

// DeleteTx deletes the provider in the caller's transaction.
func (r *LLMProviderRepo) DeleteTx(ctx context.Context, tx *gorm.DB, providerID, orgUUID string) error {
	providerUUID, err := uuid.Parse(providerID)
	if err != nil {
		return fmt.Errorf("invalid provider UUID: %w", err)
	}
	return r.deleteIn(tx.WithContext(ctx), providerUUID, providerID, orgUUID)
}

func (r *LLMProviderRepo) deleteIn(tx *gorm.DB, providerUUID uuid.UUID, providerID, orgUUID string) error {
	// Verify the provider exists and belongs to the organization
	slog.Info("LLMProviderRepo.Delete: verifying provider exists", "providerID", providerID, "uuid", providerUUID, "orgUUID", orgUUID)
	var artifact struct {
		UUID uuid.UUID `gorm:"column:id"`
	}
	result := tx.Table("mod_ai_gateway_artifacts").
		Select("id").
		Where("id = ? AND org_id = ? AND kind = ?", providerUUID, orgUUID, gwmodels.KindLLMProvider).
		Take(&artifact)
	if result.Error != nil {
		if errors.Is(result.Error, gorm.ErrRecordNotFound) {
			slog.Warn("LLMProviderRepo.Delete: provider not found", "providerID", providerID, "uuid", providerUUID, "orgUUID", orgUUID)
			return gorm.ErrRecordNotFound
		}
		slog.Error("LLMProviderRepo.Delete: failed to verify provider", "providerID", providerID, "uuid", providerUUID, "orgUUID", orgUUID, "error", result.Error)
		return result.Error
	}

	slog.Info("LLMProviderRepo.Delete: provider verified", "providerID", providerID, "uuid", providerUUID)

	slog.Info("LLMProviderRepo.Delete: deleting from mod_ai_gateway_llm_providers table", "providerID", providerID, "uuid", providerUUID)
	if err := tx.Where("id = ?", providerUUID).Delete(&gwmodels.LLMProvider{}).Error; err != nil {
		if dberr.IsForeignKeyViolation(err) {
			slog.Warn("LLMProviderRepo.Delete: provider has associated proxies", "providerID", providerID, "uuid", providerUUID, "error", err)
			return gwerr.ErrLLMProviderHasProxies
		}
		slog.Error("LLMProviderRepo.Delete: failed to delete provider", "providerID", providerID, "uuid", providerUUID, "error", err)
		return err
	}

	if err := r.secrets.In(tx).Delete(tx.Statement.Context, orgUUID, gwsecret.LLMProvider(providerUUID)); err != nil {
		return err
	}

	// Delete from artifacts
	slog.Info("LLMProviderRepo.Delete: deleting from mod_ai_gateway_artifacts table", "providerID", providerID, "uuid", providerUUID)
	if err := r.artifactRepo.Delete(tx, providerUUID.String()); err != nil {
		slog.Error("LLMProviderRepo.Delete: failed to delete artifact", "providerID", providerID, "uuid", providerUUID, "error", err)
		return err
	}

	slog.Info("LLMProviderRepo.Delete: completed successfully", "providerID", providerID, "uuid", providerUUID)
	return nil
}

// Exists checks if an LLM provider exists
func (r *LLMProviderRepo) Exists(providerID, orgUUID string) (bool, error) {
	slog.Info("LLMProviderRepo.Exists: checking", "providerID", providerID, "orgUUID", orgUUID)

	exists, err := r.artifactRepo.Exists(gwmodels.KindLLMProvider, providerID, orgUUID)
	if err != nil {
		slog.Error("LLMProviderRepo.Exists: check failed", "providerID", providerID, "orgUUID", orgUUID, "error", err)
		return false, err
	}

	slog.Info("LLMProviderRepo.Exists: completed", "providerID", providerID, "orgUUID", orgUUID, "exists", exists)
	return exists, nil
}
