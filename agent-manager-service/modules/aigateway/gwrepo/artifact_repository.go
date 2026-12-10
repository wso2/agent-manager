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
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// ArtifactRepository defines the interface for artifact data access
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg gwrepomocks -out gwrepomocks/artifact_repository_mock.go . ArtifactRepository:ArtifactRepositoryMock
type ArtifactRepository interface {
	Create(tx *gorm.DB, artifact *gwmodels.Artifact) error
	Delete(tx *gorm.DB, uuid string) error
	Update(tx *gorm.DB, artifact *gwmodels.Artifact) error
	UpdateCatalogStatus(tx *gorm.DB, uuid, organizationUUID string, inCatalog bool) error
	Exists(kind, handle, orgUUID string) (bool, error)
	ListExisting(ctx context.Context, ouID string, uuids []uuid.UUID, llmProxyHandles []string) ([]gwmodels.ArtifactRef, error)
	GetByHandle(handle, orgUUID string) (*gwmodels.Artifact, error)
	GetByUUID(artifactUUID, orgUUID string) (*gwmodels.Artifact, error)
	ListByHandlePrefix(ctx context.Context, kinds []string, handlePrefix, orgUUID string) ([]*gwmodels.Artifact, error)
	CountByKindAndOrg(kind, orgUUID string) (int, error)
	// MarkImported sets the origin of the artifacts of ouID among ids to gateway_api.
	MarkImported(tx *gorm.DB, ouID string, ids ...uuid.UUID) error
	// NameVersionTaken reports whether an artifact of any kind in the organization holds the name and version, other
	// than the one with the id except, when it is set.
	NameVersionTaken(ouID, name, version string, except *uuid.UUID) (bool, error)
	// WithTx returns the repository bound to tx.
	WithTx(tx *gorm.DB) ArtifactRepository
}

// ArtifactRepo implements ArtifactRepository using GORM
type ArtifactRepo struct {
	db      *gorm.DB
	secrets modkit.Secrets
}

// NewArtifactRepo creates a new artifact repository. secrets deletes the stored credentials of an agent artifact's
// A2A proxies; a repository that deletes no agent artifacts may pass nil.
func NewArtifactRepo(db *gorm.DB, secrets modkit.Secrets) ArtifactRepository {
	return &ArtifactRepo{db: db, secrets: secrets}
}

// WithTx returns the repository bound to tx.
func (r *ArtifactRepo) WithTx(tx *gorm.DB) ArtifactRepository {
	return &ArtifactRepo{db: tx, secrets: r.secrets}
}

// Create inserts a new artifact within a transaction
func (r *ArtifactRepo) Create(tx *gorm.DB, artifact *gwmodels.Artifact) error {
	if artifact.Handle == gwmodels.DefaultModelEndpointHandle && artifact.Kind != gwmodels.KindModelEndpoint {
		return gwerr.ErrHandleReserved
	}
	now := dbx.Now()
	artifact.CreatedAt = now
	artifact.UpdatedAt = now
	if artifact.Origin == "" {
		artifact.Origin = gwmodels.OriginControlPlane
	}
	return tx.Create(artifact).Error
}

// Delete removes an artifact within a transaction
func (r *ArtifactRepo) Delete(tx *gorm.DB, uuid string) error {
	return tx.Transaction(func(tx *gorm.DB) error {
		if err := r.deleteArtifactDependents(tx, uuid); err != nil {
			return err
		}
		result := tx.Where("id = ?", uuid).Delete(&gwmodels.Artifact{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return nil
	})
}

// deleteArtifactDependents removes the rows that exist only for the artifact: an agent exposure, an A2A proxy (with its
// upstream secret) and an MCP endpoint's environment binding. Their tables already cascade from their parent, and
// schema rule 7 allows one cascading key per table, so they go here rather than by a second cascade.
func (r *ArtifactRepo) deleteArtifactDependents(tx *gorm.DB, artifactID string) error {
	if err := tx.Where("artifact_id = ?", artifactID).Delete(&gwmodels.MCPProxyEndpointEnvironment{}).Error; err != nil {
		return err
	}
	if err := tx.Where("artifact_id = ?", artifactID).Delete(&gwmodels.PlatformAgentExposure{}).Error; err != nil {
		return err
	}
	var proxies int64
	if err := tx.Model(&gwmodels.A2AProxy{}).Where("artifact_id = ?", artifactID).Count(&proxies).Error; err != nil {
		return err
	}
	if proxies == 0 {
		return nil
	}
	if r.secrets == nil {
		return fmt.Errorf("artifact %s has an A2A proxy, and this repository holds no secret store to delete its credential", artifactID)
	}
	if err := DeleteA2AProxySecrets(tx.Statement.Context, tx, r.secrets, "artifact_id = ?", artifactID); err != nil {
		return err
	}
	return tx.Where("artifact_id = ?", artifactID).Delete(&gwmodels.A2AProxy{}).Error
}

// Update modifies an artifact within a transaction
func (r *ArtifactRepo) Update(tx *gorm.DB, artifact *gwmodels.Artifact) error {
	artifact.UpdatedAt = dbx.Now()
	updates := map[string]interface{}{
		"updated_at": artifact.UpdatedAt,
	}
	if artifact.Name != "" {
		updates["name"] = artifact.Name
	}
	if artifact.Version != "" {
		updates["version"] = artifact.Version
	}
	if artifact.Kind != "" {
		updates["kind"] = artifact.Kind
	}

	result := tx.Model(&gwmodels.Artifact{}).
		Where("id = ? AND org_id = ?", artifact.UUID, artifact.OUID).
		Updates(updates)

	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// Exists checks if an artifact exists with the given kind, handle and organization
func (r *ArtifactRepo) Exists(kind, handle, orgUUID string) (bool, error) {
	var count int64
	err := r.db.Model(&gwmodels.Artifact{}).
		Where("kind = ? AND handle = ? AND org_id = ?", kind, handle, orgUUID).
		Count(&count).Error
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// MarkImported sets the origin of the artifacts of ouID among ids to gateway_api.
func (r *ArtifactRepo) MarkImported(tx *gorm.DB, ouID string, ids ...uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	return tx.Model(&gwmodels.Artifact{}).
		Where("org_id = ? AND id IN ?", ouID, ids).
		Update("origin", gwmodels.OriginGatewayAPI).Error
}

// NameVersionTaken reports whether an artifact of the organization holds the name and version, ignoring except.
func (r *ArtifactRepo) NameVersionTaken(ouID, name, version string, except *uuid.UUID) (bool, error) {
	q := r.db.Model(&gwmodels.Artifact{}).Where("org_id = ? AND name = ? AND version = ?", ouID, name, version)
	if except != nil {
		q = q.Where("id <> ?", *except)
	}
	var count int64
	if err := q.Count(&count).Error; err != nil {
		return false, fmt.Errorf("failed to check the artifact name: %w", err)
	}
	return count > 0, nil
}

// ListExisting returns the artifacts of ouID among uuids, and the LLM proxies among llmProxyHandles. Imports are
// left out: the gateway that created one never asks AMP whether to keep it.
func (r *ArtifactRepo) ListExisting(
	ctx context.Context, ouID string, uuids []uuid.UUID, llmProxyHandles []string,
) ([]gwmodels.ArtifactRef, error) {
	if len(uuids) == 0 && len(llmProxyHandles) == 0 {
		return nil, nil
	}
	if uuids == nil {
		uuids = []uuid.UUID{}
	}
	if llmProxyHandles == nil {
		llmProxyHandles = []string{}
	}
	var artifacts []gwmodels.Artifact
	err := r.db.WithContext(ctx).
		Select("id", "org_id", "kind", "handle").
		Where("org_id = ? AND (id IN ? OR (kind = ? AND handle IN ?))", ouID, uuids, gwmodels.KindLLMProxy, llmProxyHandles).
		Where("origin <> ?", gwmodels.OriginGatewayAPI).
		Find(&artifacts).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list existing artifacts: %w", err)
	}
	refs := make([]gwmodels.ArtifactRef, 0, len(artifacts))
	for _, a := range artifacts {
		refs = append(refs, gwmodels.ArtifactRef{OUID: a.OUID, ArtifactUUID: a.UUID, Kind: a.Kind, Handle: a.Handle})
	}
	return refs, nil
}

// GetByHandle retrieves an artifact by handle and organization
func (r *ArtifactRepo) GetByHandle(handle, orgUUID string) (*gwmodels.Artifact, error) {
	var artifact gwmodels.Artifact
	err := r.db.Where("handle = ? AND org_id = ?", handle, orgUUID).
		First(&artifact).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrArtifactNotFound
		}
		return nil, err
	}
	return &artifact, nil
}

// GetByUUID retrieves an artifact by its stable UUID and organization. Returns
// gwerr.ErrArtifactNotFound when no matching row exists.
func (r *ArtifactRepo) GetByUUID(artifactUUID, orgUUID string) (*gwmodels.Artifact, error) {
	var artifact gwmodels.Artifact
	err := r.db.Where("id = ? AND org_id = ?", artifactUUID, orgUUID).
		First(&artifact).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrArtifactNotFound
		}
		return nil, err
	}
	return &artifact, nil
}

// ListByHandlePrefix returns the org's artifacts of any of the kinds whose handle starts with handlePrefix.
func (r *ArtifactRepo) ListByHandlePrefix(ctx context.Context, kinds []string, handlePrefix, orgUUID string) ([]*gwmodels.Artifact, error) {
	var artifacts []*gwmodels.Artifact
	err := r.db.WithContext(ctx).
		Where(`kind IN ? AND org_id = ? AND handle LIKE ? ESCAPE '\'`, kinds, orgUUID, escapeLikeWildcards(handlePrefix)+"%").
		Find(&artifacts).Error
	return artifacts, err
}

// CountByKindAndOrg counts artifacts by kind and organization
func (r *ArtifactRepo) CountByKindAndOrg(kind, orgUUID string) (int, error) {
	var count int64
	err := r.db.Model(&gwmodels.Artifact{}).
		Where("kind = ? AND org_id = ?", kind, orgUUID).
		Count(&count).Error
	return int(count), err
}

// UpdateCatalogStatus updates the in_catalog field for an artifact
func (r *ArtifactRepo) UpdateCatalogStatus(tx *gorm.DB, uuid, organizationUUID string, inCatalog bool) error {
	result := tx.Model(&gwmodels.Artifact{}).
		Where("id = ? AND org_id = ?", uuid, organizationUUID).
		Updates(map[string]interface{}{
			"in_catalog": inCatalog,
			"updated_at": time.Now(),
		})

	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}
