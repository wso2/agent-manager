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
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// ImportedDeploymentName names the deployment recorded for the config a gateway pushed. Nothing else uses it, so
// it is what marks a placement as an import.
const ImportedDeploymentName = "gateway-import"

// ErrImportRemoved is RecordImported's answer to a push made before the gateway removed the placement, so that the
// caller rolls back what it wrote for that push.
var ErrImportRemoved = errors.New("the gateway removed the import after this revision")

// ImportDeploymentSQL is the SQL condition for a status row, aliased statusAlias, that points at an import's
// deployment. It binds no arguments. Negate it to leave imports out of a query.
func ImportDeploymentSQL(statusAlias string) string {
	return "EXISTS (SELECT 1 FROM mod_ai_gateway_artifact_deployments d WHERE d.id = " + statusAlias +
		".deployment_id AND d.name = '" + ImportedDeploymentName + "')"
}

// importedRevisionKey is the deployment metadata key holding the revision the gateway reported.
const importedRevisionKey = "revision"

// metadataRevision reads the revision back from a deployment's metadata, which JSON decodes as a float64.
func metadataRevision(meta map[string]interface{}) int64 {
	switch v := meta[importedRevisionKey].(type) {
	case int64:
		return v
	case float64:
		return int64(v)
	case json.Number:
		n, _ := v.Int64()
		return n
	}
	return 0
}

// RecordImported implements DeploymentRepository. It writes only through tx, with no savepoint.
func (r *DeploymentRepo) RecordImported(
	ctx context.Context, tx *gorm.DB, p gwmodels.Placement, d *gwmodels.Deployment,
	status gwmodels.DeploymentStatus, revision int64,
) (bool, error) {
	db := r.on(ctx, tx)
	cur, err := r.lockedImportState(db, p)
	if err != nil {
		return false, err
	}
	if cur.removedAfter(revision) {
		return false, ErrImportRemoved
	}
	if cur.foreign || cur.skips(revision, status) {
		return false, nil
	}

	d.Name = ImportedDeploymentName
	d.ArtifactUUID, d.OUID, d.GatewayUUID = p.ArtifactUUID, p.OUID, p.GatewayUUID
	d.Metadata = map[string]interface{}{importedRevisionKey: revision}
	d.CreatedAt = time.UnixMicro(revision)
	if err := createWithLimit(db, d, deploymentHardLimit); err != nil {
		return false, fmt.Errorf("failed to create imported deployment: %w", err)
	}

	performed := gwmodels.NewPerformedAt(d.CreatedAt)
	now := dbx.Now()
	deploymentID := d.DeploymentID
	if !cur.exists {
		row := &gwmodels.DeploymentStatusRecord{
			ArtifactUUID: p.ArtifactUUID, OUID: p.OUID, GatewayUUID: p.GatewayUUID, DeploymentID: &deploymentID,
			Status: status, StatusDesired: gwmodels.DeploymentStatusDeployed, PerformedAt: performed, UpdatedAt: now,
		}
		if err := db.Create(row).Error; err != nil {
			return false, fmt.Errorf("failed to record imported deployment: %w", err)
		}
		return true, nil
	}
	err = db.Model(&gwmodels.DeploymentStatusRecord{}).Where(statusKey, p.ArtifactUUID, p.OUID, p.GatewayUUID).
		Updates(map[string]any{
			"deployment_id": deploymentID, "status": status, "status_desired": gwmodels.DeploymentStatusDeployed,
			"status_reason": "", "performed_at": performed, "next_attempt_at": nil, "attempt_count": 0,
			"render_reason": "", "claimed_by": nil, "claimed_until": nil, "updated_at": now,
		}).Error
	if err != nil {
		return false, fmt.Errorf("failed to record imported deployment: %w", err)
	}
	return true, nil
}

// importState is what a placement's status row holds, for deciding whether an import may write it.
type importState struct {
	// exists: the placement has a status row.
	exists bool
	// foreign: the row exists but the control plane wrote it (no deployment, or one not made by an import).
	foreign bool
	// found: the row points at a gateway-import deployment, described by the fields below.
	found    bool
	status   gwmodels.DeploymentStatus
	revision int64
	// removedAt: when the gateway removed the deployment, for an UNDEPLOYED row.
	removedAt time.Time
}

// skips reports whether recording a push of revision would be stale or redundant: older than the deployment the
// gateway already runs, or the same revision already in that status.
func (s importState) skips(revision int64, status gwmodels.DeploymentStatus) bool {
	if !s.found {
		return false
	}
	if revision < s.revision {
		return true
	}
	return revision == s.revision && s.status == status
}

// removedAfter reports whether the gateway removed the deployment after revision. A removal keeps the deployment it
// removed, so a push made before the removal is stale too.
func (s importState) removedAfter(revision int64) bool {
	return s.found && s.status == gwmodels.DeploymentStatusUndeployed && s.removedAt.After(time.UnixMicro(revision))
}

// ImportRemovedAfter implements DeploymentRepository.
func (r *DeploymentRepo) ImportRemovedAfter(ctx context.Context, tx *gorm.DB, p gwmodels.Placement, revision int64) (bool, error) {
	cur, err := r.importState(r.on(ctx, tx), p)
	if err != nil {
		return false, err
	}
	return cur.removedAfter(revision), nil
}

// lockedImportState locks the placement's status row for the rest of the transaction, then reads it, so a push and a
// removal of the same placement take turns.
func (r *DeploymentRepo) lockedImportState(db *gorm.DB, p gwmodels.Placement) (importState, error) {
	_, err := dbx.LockRows(db, gwmodels.DeploymentStatusRecord{}.TableName(), "status", statusKey,
		p.ArtifactUUID, p.OUID, p.GatewayUUID)
	if err != nil {
		return importState{}, fmt.Errorf("failed to lock the status row: %w", err)
	}
	return r.importState(db, p)
}

// importState reads the placement's status row and its current deployment.
func (r *DeploymentRepo) importState(db *gorm.DB, p gwmodels.Placement) (importState, error) {
	var row gwmodels.DeploymentStatusRecord
	err := db.Select("deployment_id", "status", "performed_at").
		Where(statusKey, p.ArtifactUUID, p.OUID, p.GatewayUUID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return importState{}, nil
	}
	if err != nil {
		return importState{}, fmt.Errorf("failed to read the status row: %w", err)
	}
	if row.DeploymentID == nil {
		return importState{exists: true, foreign: true}, nil
	}
	var current gwmodels.Deployment
	err = db.Select("name", "metadata", "created_at").
		Where("id = ? AND artifact_id = ? AND org_id = ?", *row.DeploymentID, p.ArtifactUUID, p.OUID).Take(&current).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && current.Name != ImportedDeploymentName) {
		return importState{exists: true, foreign: true}, nil
	}
	if err != nil {
		return importState{}, fmt.Errorf("failed to read the current deployment: %w", err)
	}
	state := importState{
		exists: true, found: true, status: row.Status,
		revision: metadataRevision(current.Metadata),
	}
	if row.Status == gwmodels.DeploymentStatusUndeployed {
		state.removedAt = row.PerformedAt.UTC()
	}
	return state, nil
}

// RecordImportRemoved implements DeploymentRepository.
func (r *DeploymentRepo) RecordImportRemoved(ctx context.Context, tx *gorm.DB, p gwmodels.Placement, at time.Time) (bool, error) {
	db := r.on(ctx, tx)
	cur, err := r.lockedImportState(db, p)
	if err != nil {
		return false, err
	}
	if !cur.found {
		return false, nil
	}
	// A removal made before the deployment the row points at is stale: the gateway runs that deployment.
	removed := at.UTC().Truncate(time.Microsecond)
	if cur.revision > removed.UnixMicro() {
		return false, nil
	}
	// The removal time dates later pushes as stale, so only a newer removal moves it.
	if cur.status == gwmodels.DeploymentStatusUndeployed && !removed.After(cur.removedAt) {
		return false, nil
	}
	res := db.Model(&gwmodels.DeploymentStatusRecord{}).
		Where(statusKey, p.ArtifactUUID, p.OUID, p.GatewayUUID).
		Updates(map[string]any{
			"status": gwmodels.DeploymentStatusUndeployed, "status_desired": gwmodels.DeploymentStatusUndeployed,
			"status_reason": "", "performed_at": gwmodels.NewPerformedAt(at), "next_attempt_at": nil,
			"attempt_count": 0, "render_reason": "", "claimed_by": nil, "claimed_until": nil, "updated_at": dbx.Now(),
		})
	if res.Error != nil {
		return false, fmt.Errorf("failed to record removed import: %w", res.Error)
	}
	return res.RowsAffected > 0, nil
}

// ImportPlacements implements DeploymentRepository.
func (r *DeploymentRepo) ImportPlacements(ctx context.Context, ouID string, gatewayID uuid.UUID) (map[uuid.UUID]gwmodels.ImportPlacement, error) {
	var rows []gwmodels.Deployment
	err := r.db.WithContext(ctx).Table("mod_ai_gateway_artifact_gateway_status s").
		Select("d.artifact_id, d.metadata, s.status").
		Joins("INNER JOIN mod_ai_gateway_artifact_deployments d ON d.id = s.deployment_id").
		Where("s.org_id = ? AND s.gateway_id = ? AND d.name = ?", ouID, gatewayID, ImportedDeploymentName).
		Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list the gateway's imported placements: %w", err)
	}
	out := make(map[uuid.UUID]gwmodels.ImportPlacement, len(rows))
	for _, row := range rows {
		if row.Status == nil {
			continue
		}
		out[row.ArtifactUUID] = gwmodels.ImportPlacement{Status: *row.Status, Revision: metadataRevision(row.Metadata)}
	}
	return out, nil
}

// NewestImportRevision implements DeploymentRepository.
func (r *DeploymentRepo) NewestImportRevision(
	ctx context.Context, tx *gorm.DB, ouID string, artifactIDs ...uuid.UUID,
) (int64, error) {
	var newest int64
	for _, chunk := range dbx.Chunks(artifactIDs) {
		var rows []gwmodels.Deployment
		err := r.on(ctx, tx).Table("mod_ai_gateway_artifact_gateway_status s").Select("d.metadata").
			Joins("INNER JOIN mod_ai_gateway_artifact_deployments d ON d.id = s.deployment_id").
			Where("s.org_id = ? AND s.artifact_id IN ? AND s.status <> ? AND d.name = ?",
				ouID, chunk, gwmodels.DeploymentStatusUndeployed, ImportedDeploymentName).
			Scan(&rows).Error
		if err != nil {
			return 0, fmt.Errorf("failed to read the imported revisions: %w", err)
		}
		for _, row := range rows {
			newest = max(newest, metadataRevision(row.Metadata))
		}
	}
	return newest, nil
}

// DropImportPlacements implements DeploymentRepository.
func (r *DeploymentRepo) DropImportPlacements(ctx context.Context, tx *gorm.DB, ouID string, artifactIDs []uuid.UUID) error {
	db := r.on(ctx, tx)
	for _, chunk := range dbx.Chunks(artifactIDs) {
		err := db.Where("org_id = ? AND artifact_id IN ? AND "+ImportDeploymentSQL("mod_ai_gateway_artifact_gateway_status"),
			ouID, chunk).Delete(&gwmodels.DeploymentStatusRecord{}).Error
		if err != nil {
			return fmt.Errorf("failed to drop the imported status rows: %w", err)
		}
		err = db.Where("org_id = ? AND artifact_id IN ? AND name = ?", ouID, chunk, ImportedDeploymentName).
			Delete(&gwmodels.Deployment{}).Error
		if err != nil {
			return fmt.Errorf("failed to drop the imported deployments: %w", err)
		}
	}
	return nil
}
