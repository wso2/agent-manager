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
	"fmt"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsecret"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// LLMProxyRepository defines the interface for LLM proxy persistence
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg gwrepomocks -out gwrepomocks/llm_proxy_repository_mock.go . LLMProxyRepository:LLMProxyRepositoryMock
type LLMProxyRepository interface {
	Create(ctx context.Context, p *gwmodels.LLMProxy, handle, name, version string, ouID string) error
	// CreateInTx is Create on tx itself. It writes only on tx and opens no savepoint, so it runs inside a managed
	// unit or any other open transaction.
	CreateInTx(ctx context.Context, tx *gorm.DB, p *gwmodels.LLMProxy, handle, name, version string, ouID string) error
	// UpdateInTx writes the proxy p.UUID names on tx, and its artifact's name and version, with the same rules as
	// CreateInTx.
	UpdateInTx(ctx context.Context, tx *gorm.DB, p *gwmodels.LLMProxy, ouID string) error
	// GetByIDInTx is GetByIDCtx read through tx; a proxy of the handle that tx wrote is seen.
	GetByIDInTx(ctx context.Context, tx *gorm.DB, proxyID, ouID string) (*gwmodels.LLMProxy, error)
	GetByID(proxyID, ouID string) (*gwmodels.LLMProxy, error)
	// GetByIDCtx is GetByID with context propagation, for call paths (e.g.
	// UndeployLLMProxyDeployment) that need cancellation to reach the query.
	// GetByID itself is left as-is to avoid forcing ctx onto its many other
	// existing callers.
	GetByIDCtx(ctx context.Context, proxyID, ouID string) (*gwmodels.LLMProxy, error)
	GetByIDAndProject(proxyID, ouID, projectUUID string) (*gwmodels.LLMProxy, error)
	List(ouID string, limit, offset int) ([]*gwmodels.LLMProxy, error)
	ListByProject(ouID, projectUUID string, limit, offset int) ([]*gwmodels.LLMProxy, error)
	ListByProvider(ouID, providerUUID string, limit, offset int) ([]*gwmodels.LLMProxy, error)
	Count(ouID string) (int, error)
	CountByProject(ouID, projectUUID string) (int, error)
	CountByProvider(ouID, providerUUID string) (int, error)
	Update(ctx context.Context, p *gwmodels.LLMProxy, handle string, ouID string) error
	// UpdateDescription writes only the description of the proxy with the id. It is gorm.ErrRecordNotFound when the
	// proxy is gone.
	UpdateDescription(ctx context.Context, id uuid.UUID, ouID, description string) error
	Delete(proxyID, ouID string) error
	DeleteInProject(ctx context.Context, proxyID, ouID, projectUUID string) error
	DeleteInProjectTx(ctx context.Context, tx *gorm.DB, proxyID, ouID, projectUUID string) error
	// MarkDroppedProviders marks each additional provider the proxy keeps a record of but no longer routes to as
	// being released, and returns every record so marked, this time or before. The caller revokes each record's key,
	// then calls ForgetProviders for those whose key is gone. It ends an update that KeepDroppedProviders marked.
	MarkDroppedProviders(ctx context.Context, ouID string, proxyUUID uuid.UUID) ([]gwmodels.LLMProxyProvider, error)
	// ForgetProviders deletes the record and stored key of each of released that is still being released under the
	// same key name.
	ForgetProviders(ctx context.Context, ouID string, proxyUUID uuid.UUID, released []gwmodels.LLMProxyProvider) error
	// RecordKeyRevocations records, for revocation, the key the proxy holds on each additional provider it keeps a
	// record of; fallbackKeyName names a key recorded without a name. Call it before deleting the proxy.
	RecordKeyRevocations(ctx context.Context, ouID string, proxyUUID uuid.UUID, fallbackKeyName string) error
	// PendingKeyRevocations lists the keys of deleted proxies still to be revoked in the organization.
	PendingKeyRevocations(ctx context.Context, ouID string) ([]gwmodels.PendingKeyRevocation, error)
	// ForgetKeyRevocation deletes a pending revocation once its key is revoked.
	ForgetKeyRevocation(ctx context.Context, providerUUID uuid.UUID, keyName string) error
	// RecordRetirement records, in tx, that the proxy is to be retired: tx is the transaction that detaches it.
	RecordRetirement(ctx context.Context, tx *gorm.DB, ouID string, proxyUUID uuid.UUID, proxyHandle string) error
	// Retirements lists the organization's proxies still to be retired that were recorded before recordedBefore.
	Retirements(ctx context.Context, ouID string, recordedBefore time.Time) ([]gwmodels.LLMProxyRetirement, error)
	// ForgetRetirement deletes a proxy's retirement once it is retired, or no longer to be.
	ForgetRetirement(ctx context.Context, proxyUUID uuid.UUID) error
	// IsMapped reports whether an agent configuration's environment uses the proxy.
	IsMapped(ctx context.Context, proxyUUID uuid.UUID) (bool, error)
	Exists(proxyID, ouID string) (bool, error)
	// IsAgentOrMonitorProxy reports whether AMS created the proxy for an agent's LLM configuration or a monitor.
	IsAgentOrMonitorProxy(ctx context.Context, proxyHandle, ouID string) (bool, error)
}

// LLMProxyRepo implements LLMProxyRepository using GORM
type LLMProxyRepo struct {
	db           *gorm.DB
	artifactRepo ArtifactRepository
	secrets      modkit.Secrets
}

// NewLLMProxyRepo creates a new LLM proxy repository. secrets keeps the
// proxies' upstream credentials; a repository that only reads may pass nil.
func NewLLMProxyRepo(db *gorm.DB, secrets modkit.Secrets) LLMProxyRepository {
	return &LLMProxyRepo{
		db:           db,
		artifactRepo: NewArtifactRepo(db, nil),
		secrets:      secrets,
	}
}

// proxyWithArtifact is a helper struct for joining LLM proxies with artifact data
type proxyWithArtifact struct {
	gwmodels.LLMProxy
	ArtifactOrgName   string    `gorm:"column:artifact_org_name"`
	ArtifactHandle    string    `gorm:"column:artifact_handle"`
	ArtifactName      string    `gorm:"column:artifact_name"`
	ArtifactVersion   string    `gorm:"column:artifact_version"`
	ArtifactCreatedAt time.Time `gorm:"column:artifact_created_at"`
	ArtifactUpdatedAt time.Time `gorm:"column:artifact_updated_at"`
}

// populateProxyArtifactFields populates the artifact-derived fields in an LLMProxy
func populateProxyArtifactFields(proxy *gwmodels.LLMProxy, result proxyWithArtifact) {
	proxy.OrganizationName = result.ArtifactOrgName
	proxy.ID = result.ArtifactHandle
	proxy.Name = result.ArtifactName
	proxy.Version = result.ArtifactVersion
	proxy.CreatedAt = result.ArtifactCreatedAt
	proxy.UpdatedAt = result.ArtifactUpdatedAt
	proxy.Handle = result.ArtifactHandle
}

// convertProxyResults converts proxyWithArtifact results to LLMProxy slice
func convertProxyResults(results []proxyWithArtifact) []*gwmodels.LLMProxy {
	proxies := make([]*gwmodels.LLMProxy, len(results))
	for i, result := range results {
		proxy := result.LLMProxy
		populateProxyArtifactFields(&proxy, result)
		proxies[i] = &proxy
	}
	return proxies
}

// getProxyUUIDByHandle retrieves the proxy UUID from a handle
func (r *LLMProxyRepo) getProxyUUIDByHandle(tx *gorm.DB, handle string, ouID string) (uuid.UUID, error) {
	var artifact struct {
		UUID uuid.UUID `gorm:"column:id"`
	}
	result := tx.Table("mod_ai_gateway_artifacts").
		Select("id").
		Where("handle = ? AND org_id = ? AND kind = ?", handle, ouID, gwmodels.KindLLMProxy).
		Scan(&artifact)
	if result.Error != nil {
		return uuid.Nil, result.Error
	}
	if result.RowsAffected == 0 {
		return uuid.Nil, gorm.ErrRecordNotFound
	}
	return artifact.UUID, nil
}

// Create inserts a new LLM proxy. Its provider is the core's: the provider's delete hooks refuse while proxies use
// it.
func (r *LLMProxyRepo) Create(ctx context.Context, p *gwmodels.LLMProxy, handle, name, version string, ouID string) error {
	if p.UUID == uuid.Nil {
		p.UUID = uuid.Must(uuid.NewV7())
	}
	ctx, err := gwsecret.Prepare(ctx, r.secrets, ouID, gwsecret.LLMProxy(p.UUID), p.Configuration.UpstreamAuth)
	if err != nil {
		return err
	}
	if ctx, err = prepareAdditionalProviders(ctx, r.secrets, ouID, p.UUID, p.Configuration.AdditionalProviders); err != nil {
		return err
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return r.CreateInTx(ctx, tx, p, handle, name, version, ouID)
	})
}

// CreateInTx inserts the proxy and its artifact on tx.
func (r *LLMProxyRepo) CreateInTx(
	ctx context.Context, tx *gorm.DB, p *gwmodels.LLMProxy, handle, name, version string, ouID string,
) error {
	if p.UUID == uuid.Nil {
		p.UUID = uuid.Must(uuid.NewV7())
	}
	p.OrgID = ouID
	if p.Status == "" {
		p.Status = gwmodels.StatusCreated
	}
	now := dbx.Now()

	// Insert into artifacts table first
	if err := r.artifactRepo.Create(tx.WithContext(ctx), &gwmodels.Artifact{
		UUID:      p.UUID,
		Handle:    handle,
		Name:      name,
		Version:   version,
		Kind:      gwmodels.KindLLMProxy,
		OUID:      ouID,
		CreatedAt: now,
		UpdatedAt: now,
	}); err != nil {
		return fmt.Errorf("failed to create artifact: %w", err)
	}

	if err := gwsecret.Seal(ctx, r.secrets.In(tx), ouID, gwsecret.LLMProxy(p.UUID), p.Configuration.UpstreamAuth); err != nil {
		return err
	}
	if err := sealAdditionalProviders(ctx, r.secrets.In(tx), ouID, p.UUID, p.Configuration.AdditionalProviders); err != nil {
		return err
	}

	// Insert into llm_proxies table
	if err := tx.WithContext(ctx).Create(p).Error; err != nil {
		return err
	}
	return syncAdditionalProviders(ctx, tx.WithContext(ctx), r.secrets.In(tx), ouID, p.UUID, p.Configuration.AdditionalProviders)
}

// GetByID retrieves an LLM proxy by ID (handle)
func (r *LLMProxyRepo) GetByID(proxyID, ouID string) (*gwmodels.LLMProxy, error) {
	return r.GetByIDCtx(context.Background(), proxyID, ouID)
}

// GetByIDCtx is GetByID with context propagation — see the interface doc comment.
func (r *LLMProxyRepo) GetByIDCtx(ctx context.Context, proxyID, ouID string) (*gwmodels.LLMProxy, error) {
	return r.GetByIDInTx(ctx, r.db, proxyID, ouID)
}

// GetByIDInTx reads the proxy of the handle through tx.
func (r *LLMProxyRepo) GetByIDInTx(ctx context.Context, tx *gorm.DB, proxyID, ouID string) (*gwmodels.LLMProxy, error) {
	var result proxyWithArtifact

	err := tx.WithContext(ctx).
		Table("mod_ai_gateway_llm_proxies").
		Select("mod_ai_gateway_llm_proxies.*, a.org_id as artifact_org_uuid, a.handle as artifact_handle, a.name as artifact_name, a.version as artifact_version, a.created_at as artifact_created_at, a.updated_at as artifact_updated_at").
		Joins("JOIN mod_ai_gateway_artifacts a ON mod_ai_gateway_llm_proxies.id = a.id").
		Where("a.handle = ? AND a.org_id = ? AND a.kind = ?", proxyID, ouID, gwmodels.KindLLMProxy).
		Take(&result).Error
	if err != nil {
		return nil, err
	}

	// Scan does not return ErrRecordNotFound when no rows match, so check for zero UUID
	if result.UUID == uuid.Nil {
		return nil, gorm.ErrRecordNotFound
	}

	proxy := result.LLMProxy
	populateProxyArtifactFields(&proxy, result)
	return &proxy, nil
}

// GetByIDAndProject retrieves an LLM proxy by ID (handle) scoped to a specific
// project. The proxy is only returned when it belongs to the given org AND
// project, so a proxy owned by a different project is treated as not found.
func (r *LLMProxyRepo) GetByIDAndProject(proxyID, ouID, projectUUID string) (*gwmodels.LLMProxy, error) {
	var result proxyWithArtifact

	err := r.db.
		Table("mod_ai_gateway_llm_proxies").
		Select("mod_ai_gateway_llm_proxies.*, a.org_id as artifact_org_uuid, a.handle as artifact_handle, a.name as artifact_name, a.version as artifact_version, a.created_at as artifact_created_at, a.updated_at as artifact_updated_at").
		Joins("JOIN mod_ai_gateway_artifacts a ON mod_ai_gateway_llm_proxies.id = a.id").
		Where("a.handle = ? AND a.org_id = ? AND mod_ai_gateway_llm_proxies.project_id = ? AND a.kind = ?", proxyID, ouID, projectUUID, gwmodels.KindLLMProxy).
		Take(&result).Error
	if err != nil {
		return nil, err
	}

	// Scan does not return ErrRecordNotFound when no rows match, so check for zero UUID
	if result.UUID == uuid.Nil {
		return nil, gorm.ErrRecordNotFound
	}

	proxy := result.LLMProxy
	populateProxyArtifactFields(&proxy, result)
	return &proxy, nil
}

// List retrieves LLM proxies with pagination
func (r *LLMProxyRepo) List(ouID string, limit, offset int) ([]*gwmodels.LLMProxy, error) {
	var results []proxyWithArtifact
	err := r.db.
		Table("mod_ai_gateway_llm_proxies").
		Select("mod_ai_gateway_llm_proxies.*, a.org_id as artifact_org_uuid, a.handle as artifact_handle, a.name as artifact_name, a.version as artifact_version, a.created_at as artifact_created_at, a.updated_at as artifact_updated_at").
		Joins("JOIN mod_ai_gateway_artifacts a ON mod_ai_gateway_llm_proxies.id = a.id").
		Where("a.org_id = ? AND a.kind = ?", ouID, gwmodels.KindLLMProxy).
		Order("a.created_at DESC").
		Limit(limit).
		Offset(offset).
		Scan(&results).Error
	if err != nil {
		return nil, err
	}

	return convertProxyResults(results), nil
}

// ListByProject retrieves LLM proxies for a specific project with pagination
func (r *LLMProxyRepo) ListByProject(ouID, projectUUID string, limit, offset int) ([]*gwmodels.LLMProxy, error) {
	var results []proxyWithArtifact
	err := r.db.
		Table("mod_ai_gateway_llm_proxies").
		Select("mod_ai_gateway_llm_proxies.*, a.org_id as artifact_org_uuid, a.handle as artifact_handle, a.name as artifact_name, a.version as artifact_version, a.created_at as artifact_created_at, a.updated_at as artifact_updated_at").
		Joins("JOIN mod_ai_gateway_artifacts a ON mod_ai_gateway_llm_proxies.id = a.id").
		Where("a.org_id = ? AND mod_ai_gateway_llm_proxies.project_id = ? AND a.kind = ?", ouID, projectUUID, gwmodels.KindLLMProxy).
		Order("a.created_at DESC").
		Limit(limit).
		Offset(offset).
		Scan(&results).Error
	if err != nil {
		return nil, err
	}

	return convertProxyResults(results), nil
}

// ListByProvider retrieves LLM proxies for a specific provider with pagination
func (r *LLMProxyRepo) ListByProvider(ouID, providerUUID string, limit, offset int) ([]*gwmodels.LLMProxy, error) {
	var results []proxyWithArtifact
	err := r.db.
		Table("mod_ai_gateway_llm_proxies").
		Select("mod_ai_gateway_llm_proxies.*, a.org_id as artifact_org_uuid, a.handle as artifact_handle, a.name as artifact_name, a.version as artifact_version, a.created_at as artifact_created_at, a.updated_at as artifact_updated_at").
		Joins("JOIN mod_ai_gateway_artifacts a ON mod_ai_gateway_llm_proxies.id = a.id").
		Where("a.org_id = ? AND mod_ai_gateway_llm_proxies.provider_id = ? AND a.kind = ?", ouID, providerUUID, gwmodels.KindLLMProxy).
		// uuid breaks ties on created_at: proxies provisioned together share a
		// timestamp, and without a unique second key offset paging can repeat one
		// row and skip another — a skipped proxy is one left permanently stale by
		// any caller that pages through to reconcile.
		Order("a.created_at DESC, mod_ai_gateway_llm_proxies.id").
		Limit(limit).
		Offset(offset).
		Scan(&results).Error
	if err != nil {
		return nil, err
	}

	return convertProxyResults(results), nil
}

// Count counts LLM proxies for an organization
func (r *LLMProxyRepo) Count(ouID string) (int, error) {
	return r.artifactRepo.CountByKindAndOrg(gwmodels.KindLLMProxy, ouID)
}

// CountByProject counts LLM proxies for a specific project
func (r *LLMProxyRepo) CountByProject(ouID, projectUUID string) (int, error) {
	var count int64
	err := r.db.Table("mod_ai_gateway_artifacts a").
		Joins("JOIN mod_ai_gateway_llm_proxies p ON a.id = p.id").
		Where("a.org_id = ? AND p.project_id = ? AND a.kind = ?", ouID, projectUUID, gwmodels.KindLLMProxy).
		Count(&count).Error
	return int(count), err
}

// CountByProvider counts LLM proxies for a specific provider
func (r *LLMProxyRepo) CountByProvider(ouID, providerUUID string) (int, error) {
	var count int64
	err := r.db.Table("mod_ai_gateway_artifacts a").
		Joins("JOIN mod_ai_gateway_llm_proxies p ON a.id = p.id").
		Where("a.org_id = ? AND p.provider_id = ? AND a.kind = ?", ouID, providerUUID, gwmodels.KindLLMProxy).
		Count(&count).Error
	return int(count), err
}

// Update modifies an existing LLM proxy
func (r *LLMProxyRepo) Update(ctx context.Context, p *gwmodels.LLMProxy, handle string, ouID string) error {
	proxyUUID, err := r.getProxyUUIDByHandle(r.db.WithContext(ctx), handle, ouID)
	if err != nil {
		return err
	}
	ctx, err = gwsecret.Prepare(ctx, r.secrets, ouID, gwsecret.LLMProxy(proxyUUID), p.Configuration.UpstreamAuth)
	if err != nil {
		return err
	}
	if ctx, err = prepareAdditionalProviders(ctx, r.secrets, ouID, proxyUUID, p.Configuration.AdditionalProviders); err != nil {
		return err
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, err := r.getProxyUUIDByHandle(tx, handle, ouID)
		if err != nil {
			return err
		}
		if current != proxyUUID {
			return gorm.ErrRecordNotFound
		}
		return r.update(tx.Statement.Context, tx, proxyUUID, p, ouID)
	})
}

// UpdateInTx rewrites the row of p.UUID on tx.
func (r *LLMProxyRepo) UpdateInTx(ctx context.Context, tx *gorm.DB, p *gwmodels.LLMProxy, ouID string) error {
	if err := r.update(ctx, tx, p.UUID, p, ouID); err != nil {
		return err
	}
	// The artifact row's name and version follow the configuration's.
	res := tx.WithContext(ctx).Model(&gwmodels.Artifact{}).Where("id = ? AND org_id = ?", p.UUID, ouID).
		Updates(map[string]any{"name": p.Configuration.Name, "version": p.Configuration.Version, "updated_at": dbx.Now()})
	if res.Error != nil {
		return fmt.Errorf("failed to update the artifact of proxy: %w", res.Error)
	}
	return nil
}

func (r *LLMProxyRepo) update(ctx context.Context, tx *gorm.DB, proxyUUID uuid.UUID, p *gwmodels.LLMProxy, ouID string) error {
	// Concurrent updates of one proxy each reconcile its additional-provider rows; locking the proxy row first
	// keeps one from adding a provider the other's configuration does not have.
	if _, err := dbx.LockRows(tx.WithContext(ctx), "mod_ai_gateway_llm_proxies", "provider_id", "id = ?", proxyUUID); err != nil {
		return fmt.Errorf("lock proxy %s: %w", proxyUUID, err)
	}
	if err := checkRecordedProviders(tx.WithContext(ctx), proxyUUID, p.Configuration.AdditionalProviders); err != nil {
		return err
	}
	if err := gwsecret.Seal(ctx, r.secrets.In(tx), ouID, gwsecret.LLMProxy(proxyUUID), p.Configuration.UpstreamAuth); err != nil {
		return err
	}
	if err := sealAdditionalProviders(ctx, r.secrets.In(tx), ouID, proxyUUID, p.Configuration.AdditionalProviders); err != nil {
		return err
	}
	if err := syncAdditionalProviders(ctx, tx.WithContext(ctx), r.secrets.In(tx), ouID, proxyUUID, p.Configuration.AdditionalProviders); err != nil {
		return err
	}

	// Update llm_proxies table
	updateResult := tx.WithContext(ctx).Model(&gwmodels.LLMProxy{}).
		Where("id = ?", proxyUUID).
		Updates(map[string]any{
			"description":   p.Description,
			"provider_id":   p.ProviderUUID,
			"openapi_spec":  p.OpenAPISpec,
			"configuration": dbx.JSON(p.Configuration),
		})

	if updateResult.Error != nil {
		return fmt.Errorf("failed to update proxy: %w", updateResult.Error)
	}
	if updateResult.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// UpdateDescription implements LLMProxyRepository.
func (r *LLMProxyRepo) UpdateDescription(ctx context.Context, id uuid.UUID, ouID, description string) error {
	result := r.db.WithContext(ctx).Model(&gwmodels.LLMProxy{}).Where("id = ? AND org_id = ?", id, ouID).
		Update("description", description)
	if result.Error != nil {
		return fmt.Errorf("failed to update proxy description: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// Delete removes an LLM proxy
func (r *LLMProxyRepo) Delete(proxyID, ouID string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		proxyUUID, err := r.getProxyUUIDByHandle(tx, proxyID, ouID)
		if err != nil {
			return err
		}

		if err := syncAdditionalProviders(tx.Statement.Context, tx, r.secrets.In(tx), ouID, proxyUUID, nil); err != nil {
			return err
		}
		// Delete from llm_proxies first
		if err := tx.Where("id = ?", proxyUUID).Delete(&gwmodels.LLMProxy{}).Error; err != nil {
			return err
		}
		if err := r.secrets.In(tx).Delete(tx.Statement.Context, ouID, gwsecret.LLMProxy(proxyUUID)); err != nil {
			return err
		}

		// Delete from artifacts
		return r.artifactRepo.Delete(tx, proxyUUID.String())
	})
}

// Exists checks if an LLM proxy exists
func (r *LLMProxyRepo) Exists(proxyID, ouID string) (bool, error) {
	return r.artifactRepo.Exists(gwmodels.KindLLMProxy, proxyID, ouID)
}

// IsAgentOrMonitorProxy reports whether an agent LLM configuration references the proxy. Evaluation monitors are
// not part of AMP 2.x, so none can.
func (r *LLMProxyRepo) IsAgentOrMonitorProxy(ctx context.Context, proxyHandle, ouID string) (bool, error) {
	var n int64
	err := r.db.WithContext(ctx).Table("mod_ai_gateway_artifacts a").
		Joins("JOIN mod_ai_gateway_agent_model_config_llm m ON m.llm_proxy_id = a.id").
		Where("a.handle = ? AND a.org_id = ? AND a.kind = ?", proxyHandle, ouID, gwmodels.KindLLMProxy).
		Count(&n).Error
	if err != nil {
		return false, fmt.Errorf("check whether LLM proxy %q is an agent or monitor proxy: %w", proxyHandle, err)
	}
	return n > 0, nil
}

// DeleteInProject removes a proxy only within the resolved organization and project.
func (r *LLMProxyRepo) DeleteInProject(ctx context.Context, proxyID, ouID, projectUUID string) error {
	return r.DeleteInProjectTx(ctx, r.db, proxyID, ouID, projectUUID)
}

// DeleteInProjectTx is DeleteInProject in the caller's transaction.
func (r *LLMProxyRepo) DeleteInProjectTx(ctx context.Context, tx *gorm.DB, proxyID, ouID, projectUUID string) error {
	return tx.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var proxy gwmodels.LLMProxy
		err := tx.Table("mod_ai_gateway_llm_proxies").Select("mod_ai_gateway_llm_proxies.*").
			Joins("JOIN mod_ai_gateway_artifacts a ON mod_ai_gateway_llm_proxies.id = a.id").
			Where("a.handle = ? AND a.org_id = ? AND mod_ai_gateway_llm_proxies.project_id = ? AND a.kind = ?", proxyID, ouID, projectUUID, gwmodels.KindLLMProxy).
			Take(&proxy).Error
		if err != nil {
			return fmt.Errorf("resolve proxy for deletion: %w", err)
		}
		if err := syncAdditionalProviders(ctx, tx, r.secrets.In(tx), ouID, proxy.UUID, nil); err != nil {
			return err
		}
		// A configuration's mapping to the proxy goes with it.
		if err := tx.Where("llm_proxy_id = ?", proxy.UUID).Delete(&gwmodels.EnvAgentModelMapping{}).Error; err != nil {
			return fmt.Errorf("delete proxy mappings: %w", err)
		}
		result := tx.Where("id = ? AND project_id = ?", proxy.UUID, projectUUID).Delete(&gwmodels.LLMProxy{})
		if result.Error != nil {
			return fmt.Errorf("delete proxy: %w", result.Error)
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		if err := r.secrets.In(tx).Delete(ctx, ouID, gwsecret.LLMProxy(proxy.UUID)); err != nil {
			return err
		}
		return r.artifactRepo.Delete(tx, proxy.UUID.String())
	})
}

// MarkDroppedProviders marks the proxy's record of each additional provider its configuration no longer names as
// being released, and returns every record being released. A record keeps its key name, so a key whose revocation
// fails is found again by the next release; an update may neither keep nor re-add a provider being released.
func (r *LLMProxyRepo) MarkDroppedProviders(
	ctx context.Context, ouID string, proxyUUID uuid.UUID,
) ([]gwmodels.LLMProxyProvider, error) {
	var marked []gwmodels.LLMProxyProvider
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := dbx.LockRows(tx, "mod_ai_gateway_llm_proxies", "provider_id", "id = ?", proxyUUID); err != nil {
			return fmt.Errorf("lock proxy %s: %w", proxyUUID, err)
		}
		var proxy gwmodels.LLMProxy
		if err := tx.Where("id = ?", proxyUUID).Take(&proxy).Error; err != nil {
			return fmt.Errorf("read proxy %s: %w", proxyUUID, err)
		}
		routed := make([]string, 0, len(proxy.Configuration.AdditionalProviders))
		for _, ap := range proxy.Configuration.AdditionalProviders {
			routed = append(routed, ap.ProviderUUID)
		}
		mark := tx.Model(&gwmodels.LLMProxyProvider{}).Where("proxy_id = ? AND org_id = ?", proxyUUID, ouID)
		if len(routed) > 0 {
			mark = mark.Where("provider_id NOT IN ?", routed)
		}
		if err := mark.Update("releasing", true).Error; err != nil {
			return fmt.Errorf("mark the dropped providers of proxy %s: %w", proxyUUID, err)
		}
		return tx.Where("proxy_id = ? AND releasing = ?", proxyUUID, true).Find(&marked).Error
	})
	if err != nil {
		return nil, err
	}
	return marked, nil
}

// ForgetProviders deletes the record and stored key of each of released the proxy is still releasing under the key
// name it was released with: a provider re-added and released again since holds a newer key, which another release
// is revoking. It changes nothing unless it can forget all of them.
func (r *LLMProxyRepo) ForgetProviders(
	ctx context.Context, ouID string, proxyUUID uuid.UUID, released []gwmodels.LLMProxyProvider,
) error {
	if len(released) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := dbx.LockRows(tx, "mod_ai_gateway_llm_proxies", "provider_id", "id = ?", proxyUUID); err != nil {
			return fmt.Errorf("lock proxy %s: %w", proxyUUID, err)
		}
		for _, row := range released {
			res := tx.Where("proxy_id = ? AND provider_id = ? AND releasing = ? AND COALESCE(key_name, '') = ?",
				proxyUUID, row.ProviderUUID, true, row.KeyName).
				Delete(&gwmodels.LLMProxyProvider{})
			if res.Error != nil {
				return fmt.Errorf("forget additional provider %s of proxy %s: %w", row.ProviderUUID, proxyUUID, res.Error)
			}
			if res.RowsAffected == 0 {
				continue
			}
			if err := r.secrets.In(tx).Delete(ctx, ouID, gwsecret.LLMProxyProvider(proxyUUID, row.ProviderUUID.String())); err != nil {
				return err
			}
		}
		return nil
	})
}

// RecordKeyRevocations records the key the proxy holds on each additional provider it keeps a record of, routed to or
// being released, as a pending revocation. A key already pending stays as it is.
func (r *LLMProxyRepo) RecordKeyRevocations(ctx context.Context, ouID string, proxyUUID uuid.UUID, fallbackKeyName string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var rows []gwmodels.LLMProxyProvider
		if err := tx.Where("proxy_id = ?", proxyUUID).Find(&rows).Error; err != nil {
			return fmt.Errorf("read the additional providers of proxy %s: %w", proxyUUID, err)
		}
		now := dbx.Now()
		for _, row := range rows {
			name := row.KeyName
			if name == "" {
				name = fallbackKeyName
			}
			pending := gwmodels.PendingKeyRevocation{OrgID: ouID, ProviderUUID: row.ProviderUUID, KeyName: name, CreatedAt: now}
			if _, err := dbx.InsertIfAbsent(tx, &pending); err != nil {
				return fmt.Errorf("record the key of additional provider %s of proxy %s for revocation: %w",
					row.ProviderUUID, proxyUUID, err)
			}
		}
		return nil
	})
}

// PendingKeyRevocations lists the organization's keys still to be revoked, oldest first.
func (r *LLMProxyRepo) PendingKeyRevocations(ctx context.Context, ouID string) ([]gwmodels.PendingKeyRevocation, error) {
	pending := []gwmodels.PendingKeyRevocation{}
	if err := r.db.WithContext(ctx).Where("org_id = ?", ouID).Order("created_at").Find(&pending).Error; err != nil {
		return nil, fmt.Errorf("list pending key revocations: %w", err)
	}
	return pending, nil
}

// ForgetKeyRevocation deletes a pending revocation.
func (r *LLMProxyRepo) ForgetKeyRevocation(ctx context.Context, providerUUID uuid.UUID, keyName string) error {
	if err := r.db.WithContext(ctx).Where("provider_id = ? AND key_name = ?", providerUUID, keyName).
		Delete(&gwmodels.PendingKeyRevocation{}).Error; err != nil {
		return fmt.Errorf("forget the pending revocation of key %s: %w", keyName, err)
	}
	return nil
}

// RecordRetirement records the proxy's retirement in tx. A retirement already recorded stays as it is.
func (r *LLMProxyRepo) RecordRetirement(
	ctx context.Context, tx *gorm.DB, ouID string, proxyUUID uuid.UUID, proxyHandle string,
) error {
	row := gwmodels.LLMProxyRetirement{ProxyUUID: proxyUUID, OrgID: ouID, ProxyHandle: proxyHandle, CreatedAt: dbx.Now()}
	if _, err := dbx.InsertIfAbsent(tx.WithContext(ctx), &row); err != nil {
		return fmt.Errorf("record the retirement of proxy %s: %w", proxyHandle, err)
	}
	return nil
}

// Retirements lists the organization's retirements recorded before recordedBefore, oldest first.
func (r *LLMProxyRepo) Retirements(
	ctx context.Context, ouID string, recordedBefore time.Time,
) ([]gwmodels.LLMProxyRetirement, error) {
	rows := []gwmodels.LLMProxyRetirement{}
	if err := r.db.WithContext(ctx).Where("org_id = ? AND created_at < ?", ouID, recordedBefore).
		Order("created_at").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list proxy retirements: %w", err)
	}
	return rows, nil
}

// ForgetRetirement deletes a proxy's retirement.
func (r *LLMProxyRepo) ForgetRetirement(ctx context.Context, proxyUUID uuid.UUID) error {
	if err := r.db.WithContext(ctx).Where("proxy_id = ?", proxyUUID).Delete(&gwmodels.LLMProxyRetirement{}).Error; err != nil {
		return fmt.Errorf("forget the retirement of proxy %s: %w", proxyUUID, err)
	}
	return nil
}

// IsMapped reports whether an environment of an agent configuration uses the proxy.
func (r *LLMProxyRepo) IsMapped(ctx context.Context, proxyUUID uuid.UUID) (bool, error) {
	var n int64
	if err := r.db.WithContext(ctx).Table("mod_ai_gateway_agent_model_config_llm").Where("llm_proxy_id = ?", proxyUUID).
		Count(&n).Error; err != nil {
		return false, fmt.Errorf("check whether proxy %s is in use: %w", proxyUUID, err)
	}
	return n > 0, nil
}

// prepareAdditionalProviders stages each additional provider's key before the owning transaction.
func prepareAdditionalProviders(
	ctx context.Context, store modkit.Secrets, ouID string, proxyUUID uuid.UUID, providers []gwmodels.LLMProxyAdditionalProvider,
) (context.Context, error) {
	for _, ap := range providers {
		var err error
		if ctx, err = gwsecret.Prepare(ctx, store, ouID, gwsecret.LLMProxyProvider(proxyUUID, ap.ProviderUUID), ap.Auth); err != nil {
			return ctx, err
		}
	}
	return ctx, nil
}

// sealAdditionalProviders stores each additional provider's key and leaves its secretRef in the configuration.
func sealAdditionalProviders(
	ctx context.Context, store modkit.Secrets, ouID string, proxyUUID uuid.UUID, providers []gwmodels.LLMProxyAdditionalProvider,
) error {
	for i := range providers {
		if providers[i].Auth == nil {
			continue
		}
		if err := gwsecret.Seal(ctx, store, ouID, gwsecret.LLMProxyProvider(proxyUUID, providers[i].ProviderUUID), providers[i].Auth); err != nil {
			return fmt.Errorf("additional provider %s: %w", providers[i].Handle, err)
		}
	}
	return nil
}

type keepDroppedProvidersKey struct{}

// KeepDroppedProviders marks ctx so that an update keeps its record of each additional provider it drops, and the
// stored key. A caller that can still restore the prior configuration uses it, then calls ReleaseDroppedProviders
// once it no longer can. Until then the record is what says the key is still to be deleted, so deleting the proxy
// deletes it too.
func KeepDroppedProviders(ctx context.Context) context.Context {
	return context.WithValue(ctx, keepDroppedProvidersKey{}, true)
}

// syncAdditionalProviders makes the proxy's additional-provider rows match providers. A provider the proxy no longer
// routes to loses its row and stored key, unless ctx keeps them. Nil providers clears them all, as on delete.
func syncAdditionalProviders(
	ctx context.Context, tx *gorm.DB, store modkit.Secrets, ouID string, proxyUUID uuid.UUID,
	providers []gwmodels.LLMProxyAdditionalProvider,
) error {
	var current []gwmodels.LLMProxyProvider
	if err := tx.Where("proxy_id = ?", proxyUUID).Find(&current).Error; err != nil {
		return fmt.Errorf("read the additional providers of proxy %s: %w", proxyUUID, err)
	}
	have := make(map[uuid.UUID]bool, len(current))
	for _, row := range current {
		have[row.ProviderUUID] = true
	}
	for _, ap := range providers {
		id, err := uuid.Parse(ap.ProviderUUID)
		if err != nil {
			return fmt.Errorf("invalid additional provider id %q: %w", ap.ProviderUUID, err)
		}
		if have[id] {
			// checkRecordedProviders refused any provider whose recorded key this would lose.
			if err := tx.Model(&gwmodels.LLMProxyProvider{}).Where("proxy_id = ? AND provider_id = ?", proxyUUID, id).
				Updates(map[string]any{"key_name": ap.KeyName, "releasing": false}).Error; err != nil {
				return fmt.Errorf("record the key of additional provider %s of proxy %s: %w", id, proxyUUID, err)
			}
			continue
		}
		row := gwmodels.LLMProxyProvider{OrgID: ouID, ProxyUUID: proxyUUID, ProviderUUID: id, KeyName: ap.KeyName}
		if err := tx.Create(&row).Error; err != nil {
			return fmt.Errorf("record additional provider %s of proxy %s: %w", id, proxyUUID, err)
		}
		have[id] = true
	}
	if ctx.Value(keepDroppedProvidersKey{}) != nil {
		return nil
	}
	return removeUnroutedProviders(ctx, tx, store, ouID, proxyUUID, providers)
}

// checkRecordedProviders refuses an update that would lose track of a key the proxy holds on an additional provider:
//   - a provider carried with its key as a reference that the proxy no longer records, or is releasing: another
//     update released it, and revoked or is revoking that key, after this one read the configuration;
//   - a provider given a new key while the proxy still records another one for it, which an earlier release has not
//     revoked yet.
//
// Call it before sealing, which turns a new key into a reference as well.
func checkRecordedProviders(tx *gorm.DB, proxyUUID uuid.UUID, providers []gwmodels.LLMProxyAdditionalProvider) error {
	for _, ap := range providers {
		if ap.Auth == nil || (ap.Auth.Value == nil && ap.Auth.SecretRef == nil) {
			continue
		}
		var rows []gwmodels.LLMProxyProvider
		if err := tx.Where("proxy_id = ? AND provider_id = ?", proxyUUID, ap.ProviderUUID).Find(&rows).Error; err != nil {
			return fmt.Errorf("check additional provider %s of proxy %s: %w", ap.ProviderUUID, proxyUUID, err)
		}
		if ap.Auth.Value == nil {
			if len(rows) == 0 || rows[0].Releasing {
				return fmt.Errorf("%w: routing provider %s was removed by another update; reload and save again",
					httpx.ErrConflict, ap.Handle)
			}
			continue
		}
		if len(rows) > 0 && rows[0].KeyName != "" && rows[0].KeyName != ap.KeyName {
			return fmt.Errorf("%w: routing provider %s is still being removed from this proxy; try again shortly",
				httpx.ErrConflict, ap.Handle)
		}
	}
	return nil
}

// removeUnroutedProviders deletes the row and stored key of each additional provider of the proxy that providers
// does not name.
func removeUnroutedProviders(
	ctx context.Context, tx *gorm.DB, store modkit.Secrets, ouID string, proxyUUID uuid.UUID,
	providers []gwmodels.LLMProxyAdditionalProvider,
) error {
	var current []gwmodels.LLMProxyProvider
	if err := tx.Where("proxy_id = ?", proxyUUID).Find(&current).Error; err != nil {
		return fmt.Errorf("read the additional providers of proxy %s: %w", proxyUUID, err)
	}
	routed := make(map[string]bool, len(providers))
	for _, ap := range providers {
		routed[ap.ProviderUUID] = true
	}
	for _, row := range current {
		id := row.ProviderUUID.String()
		if routed[id] {
			continue
		}
		if err := tx.Where("proxy_id = ? AND provider_id = ?", proxyUUID, row.ProviderUUID).
			Delete(&gwmodels.LLMProxyProvider{}).Error; err != nil {
			return fmt.Errorf("remove additional provider %s of proxy %s: %w", id, proxyUUID, err)
		}
		if err := store.Delete(ctx, ouID, gwsecret.LLMProxyProvider(proxyUUID, id)); err != nil {
			return err
		}
	}
	return nil
}
