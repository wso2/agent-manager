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

// GatewayImportRepository stores which artifacts and templates were created on a gateway.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg gwrepomocks -out gwrepomocks/gateway_import_repository_mock.go . GatewayImportRepository:GatewayImportRepositoryMock
type GatewayImportRepository interface {
	// GetByArtifact matches the id against target_id and deployed_artifact_id; it returns nil, nil when there is no row.
	GetByArtifact(ctx context.Context, ouID string, id uuid.UUID) (*gwmodels.GatewayImport, error)
	// ListByArtifacts keys each row by target_id.
	ListByArtifacts(ctx context.Context, ouID string, ids []uuid.UUID) (map[uuid.UUID]gwmodels.GatewayImport, error)
	// Save inserts the record, or updates the row with the same (org, target).
	Save(ctx context.Context, rec *gwmodels.GatewayImport) error
	// Delete removes the row for a target; no row is not an error.
	Delete(ctx context.Context, ouID string, targetID uuid.UUID) error
	// WithTx returns the repository bound to tx.
	WithTx(tx *gorm.DB) GatewayImportRepository
}

// GatewayImportRepo implements GatewayImportRepository using GORM.
type GatewayImportRepo struct {
	db *gorm.DB
}

// NewGatewayImportRepo creates a gateway import repository.
func NewGatewayImportRepo(db *gorm.DB) GatewayImportRepository {
	return &GatewayImportRepo{db: db}
}

// WithTx returns the repository bound to tx.
func (r *GatewayImportRepo) WithTx(tx *gorm.DB) GatewayImportRepository {
	return &GatewayImportRepo{db: tx}
}

// GetByArtifact implements GatewayImportRepository.
func (r *GatewayImportRepo) GetByArtifact(ctx context.Context, ouID string, id uuid.UUID) (*gwmodels.GatewayImport, error) {
	var rec gwmodels.GatewayImport
	err := r.db.WithContext(ctx).
		Where("org_id = ? AND (target_id = ? OR deployed_artifact_id = ?)", ouID, id, id).
		Take(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		//nolint:nilnil // a missing record means the artifact was not imported
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get gateway import: %w", err)
	}
	return &rec, nil
}

// ListByArtifacts implements GatewayImportRepository.
func (r *GatewayImportRepo) ListByArtifacts(ctx context.Context, ouID string, ids []uuid.UUID) (map[uuid.UUID]gwmodels.GatewayImport, error) {
	out := make(map[uuid.UUID]gwmodels.GatewayImport, len(ids))
	for _, chunk := range dbx.Chunks(ids) {
		var recs []gwmodels.GatewayImport
		if err := r.db.WithContext(ctx).Where("org_id = ? AND target_id IN ?", ouID, chunk).Find(&recs).Error; err != nil {
			return nil, fmt.Errorf("failed to list gateway imports: %w", err)
		}
		for _, rec := range recs {
			out[rec.TargetID] = rec
		}
	}
	return out, nil
}

// Save implements GatewayImportRepository.
func (r *GatewayImportRepo) Save(ctx context.Context, rec *gwmodels.GatewayImport) error {
	if rec.ID == uuid.Nil {
		rec.ID = uuid.Must(uuid.NewV7())
	}
	_, err := dbx.Upsert(r.db.WithContext(ctx), rec, func(db *gorm.DB) error {
		where := db.Model(&gwmodels.GatewayImport{}).Where("org_id = ? AND target_id = ?", rec.OrgID, rec.TargetID)
		if err := where.Updates(map[string]any{
			"deployed_artifact_id": rec.DeployedArtifactID,
			"gateway_id":           rec.GatewayID,
			"config_hash":          rec.ConfigHash,
		}).Error; err != nil {
			return err
		}
		// Return the stored id, not the one generated for the insert that lost.
		var stored gwmodels.GatewayImport
		if err := db.Where("org_id = ? AND target_id = ?", rec.OrgID, rec.TargetID).Take(&stored).Error; err != nil {
			return err
		}
		rec.ID = stored.ID
		return nil
	})
	if err != nil {
		return fmt.Errorf("failed to save gateway import: %w", err)
	}
	return nil
}

// Delete implements GatewayImportRepository.
func (r *GatewayImportRepo) Delete(ctx context.Context, ouID string, targetID uuid.UUID) error {
	if err := r.db.WithContext(ctx).Where("org_id = ? AND target_id = ?", ouID, targetID).
		Delete(&gwmodels.GatewayImport{}).Error; err != nil {
		return fmt.Errorf("failed to delete gateway import: %w", err)
	}
	return nil
}
