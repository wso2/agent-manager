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
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// LLMProviderRepository defines the interface for LLM provider persistence
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg repomocks -out repomocks/llm_provider_repository_mock.go . LLMProviderRepository:LLMProviderRepositoryMock
type LLMProviderRepository interface {
	Create(tx *gorm.DB, p *models.LLMProvider, handle, name, version string, orgUUID string) error
	GetByUUID(providerID, orgUUID string) (*models.LLMProvider, error)
	// ListByUUIDs returns the organization's LLM providers with the given ids, with their
	// artifacts, in one query, without their OpenAPI spec and model list. A provider that does
	// not exist (deleted) is not returned.
	ListByUUIDs(ctx context.Context, providerIDs []string, orgUUID string) ([]*models.LLMProvider, error)
	GetByHandle(handle, orgUUID string) (*models.LLMProvider, error)
	List(orgUUID string, limit, offset int) ([]*models.LLMProvider, error)
	// ListTakingAPIKeys returns a page of the organization's LLM providers that take API keys (security
	// on and API-key authentication enabled), ordered by name, with their artifacts, and how many such
	// providers it has in all.
	ListTakingAPIKeys(ctx context.Context, orgUUID string, limit, offset int) ([]*models.LLMProvider, int64, error)
	Count(orgUUID string) (int, error)
	Update(ctx context.Context, p *models.LLMProvider, providerID string, orgUUID string) error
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
}

// LLMProviderRepo implements LLMProviderRepository using GORM
type LLMProviderRepo struct {
	db           *gorm.DB
	artifactRepo ArtifactRepository
}

// NewLLMProviderRepo creates a new LLM provider repository
func NewLLMProviderRepo(db *gorm.DB) LLMProviderRepository {
	return &LLMProviderRepo{
		db:           db,
		artifactRepo: NewArtifactRepo(db),
	}
}

// LLMProviderSyncLocker serializes dependent-proxy auth syncs for one provider
// across every replica of the service. LLMProviderRepo implements it; the
// service discovers it by type assertion so the generated repository mock need
// not.
type LLMProviderSyncLocker interface {
	// LockProviderSync blocks until the provider's sync lock is free or ctx is
	// done. On success the caller holds the lock until it calls release,
	// exactly once.
	LockProviderSync(ctx context.Context, providerUUID string) (release func(), err error)
}

var _ LLMProviderSyncLocker = (*LLMProviderRepo)(nil)

// LockProviderSync holds an advisory lock on providerUUID until release, on a
// connection from the dedicated lock pool (db.GetLockDB), so a held lock never
// takes a connection the sync's own repository calls need. See
// holdAdvisoryLock.
func (r *LLMProviderRepo) LockProviderSync(ctx context.Context, providerUUID string) (func(), error) {
	release, err := holdAdvisoryLock(ctx, db.GetLockDB(), llmProviderSyncLockNamespace, providerUUID)
	if err != nil {
		return nil, fmt.Errorf("lock LLM provider sync: %w", err)
	}
	return release, nil
}

// Create inserts a new LLM provider
func (r *LLMProviderRepo) Create(tx *gorm.DB, p *models.LLMProvider, handle, name, version string, orgUUID string) error {
	slog.Info("LLMProviderRepo.Create: starting", "handle", handle, "name", name, "version", version, "orgUUID", orgUUID)

	// Generate UUID if not set
	if p.UUID == uuid.Nil {
		p.UUID = uuid.New()
		slog.Info("LLMProviderRepo.Create: generated new UUID", "handle", handle, "uuid", p.UUID)
	}
	now := time.Now()

	// Insert into artifacts table first
	slog.Info("LLMProviderRepo.Create: creating artifact", "handle", handle, "uuid", p.UUID, "kind", models.KindLLMProvider)
	if err := r.artifactRepo.Create(tx, &models.Artifact{
		UUID:      p.UUID,
		Handle:    handle,
		Name:      name,
		Version:   version,
		Kind:      models.KindLLMProvider,
		OUID:      orgUUID,
		CreatedAt: now,
		UpdatedAt: now,
		InCatalog: true,
	}); err != nil {
		slog.Error("LLMProviderRepo.Create: failed to create artifact", "handle", handle, "uuid", p.UUID, "error", err)
		return fmt.Errorf("failed to create artifact: %w", err)
	}

	// Insert into llm_providers table
	slog.Info("LLMProviderRepo.Create: inserting into llm_providers table", "handle", handle, "uuid", p.UUID)
	if err := tx.Omit("status").Create(p).Error; err != nil {
		slog.Error("LLMProviderRepo.Create: failed to insert provider", "handle", handle, "uuid", p.UUID, "error", err)
		return err
	}

	slog.Info("LLMProviderRepo.Create: completed successfully", "handle", handle, "uuid", p.UUID)
	return nil
}

// GetByID retrieves an LLM provider by ID (handle)
func (r *LLMProviderRepo) GetByUUID(providerID, orgUUID string) (*models.LLMProvider, error) {
	slog.Info("LLMProviderRepo.GetByID: starting", "providerID", providerID, "orgUUID", orgUUID)

	var provider models.LLMProvider
	err := r.db.
		Preload("Artifact").
		Joins("JOIN artifacts a ON llm_providers.uuid = a.uuid").
		Where("a.uuid = ? AND a.ou_id = ? AND a.kind = ?", providerID, orgUUID, models.KindLLMProvider).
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

func (r *LLMProviderRepo) ListByUUIDs(ctx context.Context, providerIDs []string, orgUUID string) ([]*models.LLMProvider, error) {
	if len(providerIDs) == 0 {
		return []*models.LLMProvider{}, nil
	}
	var providers []*models.LLMProvider
	// The registry shows the provider's name and guardrails; its OpenAPI spec and model list
	// are large text columns it never uses, so they are not read.
	err := r.db.WithContext(ctx).
		Omit("openapi_spec", "model_list").
		Preload("Artifact").
		Joins("JOIN artifacts a ON llm_providers.uuid = a.uuid").
		Where("a.uuid IN ? AND a.ou_id = ? AND a.kind = ?", providerIDs, orgUUID, models.KindLLMProvider).
		Find(&providers).Error
	if err != nil {
		return nil, fmt.Errorf("list LLM providers by id: %w", err)
	}
	// Populate InCatalog from the preloaded artifact, as GetByUUID does.
	for _, provider := range providers {
		if provider.Artifact != nil {
			provider.InCatalog = provider.Artifact.InCatalog
		}
	}
	return providers, nil
}

// GetByHandle retrieves an LLM provider by artifact handle
func (r *LLMProviderRepo) GetByHandle(handle, orgUUID string) (*models.LLMProvider, error) {
	slog.Info("LLMProviderRepo.GetByHandle: starting", "handle", handle, "orgUUID", orgUUID)

	var provider models.LLMProvider
	err := r.db.
		Preload("Artifact").
		Joins("JOIN artifacts a ON llm_providers.uuid = a.uuid").
		Where("a.handle = ? AND a.ou_id = ? AND a.kind = ?", handle, orgUUID, models.KindLLMProvider).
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
func (r *LLMProviderRepo) List(orgUUID string, limit, offset int) ([]*models.LLMProvider, error) {
	slog.Info("LLMProviderRepo.List: starting", "orgUUID", orgUUID, "limit", limit, "offset", offset)

	var providers []*models.LLMProvider
	err := r.db.
		Preload("Artifact").
		Joins("JOIN artifacts a ON llm_providers.uuid = a.uuid").
		Where("a.ou_id = ? AND a.kind = ?", orgUUID, models.KindLLMProvider).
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
func (r *LLMProviderRepo) ListTakingAPIKeys(ctx context.Context, orgUUID string, limit, offset int) ([]*models.LLMProvider, int64, error) {
	// The console's isApiKeyAuthEnabled is the same rule: security is on unless it says otherwise, and
	// API-key authentication only when it says so.
	query := func() *gorm.DB {
		return r.db.WithContext(ctx).Model(&models.LLMProvider{}).
			Joins("JOIN artifacts a ON llm_providers.uuid = a.uuid").
			Where("a.ou_id = ? AND a.kind = ?", orgUUID, models.KindLLMProvider).
			Where("COALESCE((llm_providers.configuration->'security'->>'enabled')::boolean, true)").
			Where("COALESCE((llm_providers.configuration->'security'->'apiKey'->>'enabled')::boolean, false)")
	}
	var total int64
	if err := query().Count(&total).Error; err != nil {
		return nil, 0, err
	}
	providers := []*models.LLMProvider{}
	err := query().Preload("Artifact").Order("LOWER(a.name), llm_providers.uuid").Limit(limit).Offset(offset).Find(&providers).Error
	return providers, total, err
}

func (r *LLMProviderRepo) Count(orgUUID string) (int, error) {
	return r.artifactRepo.CountByKindAndOrg(models.KindLLMProvider, orgUUID)
}

// Update modifies an existing LLM provider
func (r *LLMProviderRepo) Update(ctx context.Context, p *models.LLMProvider, providerID string, orgUUID string) error {
	slog.Info("LLMProviderRepo.Update: starting", "providerID", providerID, "orgUUID", orgUUID)

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		slog.Info("LLMProviderRepo.Update: resolved UUID", "providerID", providerID)

		parsedUUID, err := uuid.Parse(providerID)
		if err != nil {
			return fmt.Errorf("error parsing provider id: %s, error: %w", providerID, err)
		}

		// Update llm_providers table
		slog.Info("LLMProviderRepo.Update: updating provider fields", "handle", providerID)
		result := tx.Model(&models.LLMProvider{}).
			Where("uuid = ?", providerID).
			Updates(map[string]any{
				"description":     p.Description,
				"template_handle": p.TemplateHandle,
				"openapi_spec":    p.OpenAPISpec,
				"model_list":      p.ModelList,
				"configuration":   p.Configuration,
			})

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
			if err := r.artifactRepo.Update(tx.WithContext(ctx), &models.Artifact{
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
	if err := r.db.WithContext(ctx).Table("llm_proxies").Where("provider_uuid = ?", providerUUID).Count(&count).Error; err != nil {
		slog.Error("LLMProviderRepo.HasAssociatedProxies: failed to count associated proxies", "providerUUID", providerUUID, "error", err)
		return false, err
	}
	return count > 0, nil
}

// IsDeletingForUpdate reports whether the provider is mid-delete, taking a row lock
// on it for the lifetime of tx — see the interface doc comment for why this must run
// inside the same transaction as the dependent insert it guards.
func (r *LLMProviderRepo) IsDeletingForUpdate(ctx context.Context, tx *gorm.DB, providerUUID uuid.UUID) (bool, error) {
	var provider models.LLMProvider
	err := tx.WithContext(ctx).
		Clauses(clause.Locking{Strength: "UPDATE", Table: clause.Table{Name: "llm_providers"}}).
		Select("status").
		Where("uuid = ?", providerUUID).
		Take(&provider).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, utils.ErrLLMProviderNotFound
		}
		slog.Error("LLMProviderRepo.IsDeletingForUpdate: failed to lock provider row", "providerUUID", providerUUID, "error", err)
		return false, err
	}
	return provider.Status == models.LLMProviderStatusDeleting, nil
}

// MarkDeleting atomically flags the provider as having a delete in progress, so a
// concurrent proxy creation can observe it and be rejected before it races the
// undeploy/delete sequence. Returns false (no error) if the provider was already
// marked deleting, letting the caller reject the second concurrent Delete as a conflict
// instead of undeploying twice.
func (r *LLMProviderRepo) MarkDeleting(providerUUID uuid.UUID) (bool, error) {
	result := r.db.Model(&models.LLMProvider{}).
		Where("uuid = ? AND status != ?", providerUUID, models.LLMProviderStatusDeleting).
		Update("status", models.LLMProviderStatusDeleting)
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
	if err := r.db.Model(&models.LLMProvider{}).
		Where("uuid = ? AND status = ?", providerUUID, models.LLMProviderStatusDeleting).
		Update("status", models.StatusCreated).Error; err != nil {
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
	var artifact struct{ UUID uuid.UUID }
	result := tx.Table("artifacts").
		Select("uuid").
		Where("uuid = ? AND ou_id = ? AND kind = ?", providerUUID, orgUUID, models.KindLLMProvider).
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

	slog.Info("LLMProviderRepo.Delete: deleting from llm_providers table", "providerID", providerID, "uuid", providerUUID)
	if err := tx.Where("uuid = ?", providerUUID).Delete(&models.LLMProvider{}).Error; err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" {
			slog.Warn("LLMProviderRepo.Delete: provider has associated proxies", "providerID", providerID, "uuid", providerUUID, "constraint", pgErr.ConstraintName)
			return utils.ErrLLMProviderHasProxies
		}
		slog.Error("LLMProviderRepo.Delete: failed to delete provider", "providerID", providerID, "uuid", providerUUID, "error", err)
		return err
	}

	// Delete from artifacts
	slog.Info("LLMProviderRepo.Delete: deleting from artifacts table", "providerID", providerID, "uuid", providerUUID)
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

	exists, err := r.artifactRepo.Exists(models.KindLLMProvider, providerID, orgUUID)
	if err != nil {
		slog.Error("LLMProviderRepo.Exists: check failed", "providerID", providerID, "orgUUID", orgUUID, "error", err)
		return false, err
	}

	slog.Info("LLMProviderRepo.Exists: completed", "providerID", providerID, "orgUUID", orgUUID, "exists", exists)
	return exists, nil
}
