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

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// NotImported is the SQL condition that leaves out an artifact a gateway created, for a query whose artifact id
// column is artifactColumn: that gateway owns it, so AMP never renders, places or re-sends it. It binds no arguments,
// so it can be appended to a condition without reordering that condition's arguments.
func NotImported(artifactColumn string) string {
	return "NOT EXISTS (SELECT 1 FROM mod_ai_gateway_artifacts imp WHERE imp.id = " + artifactColumn +
		" AND imp.origin = '" + gwmodels.OriginGatewayAPI + "')"
}

// IsImported reports whether a gateway created the artifact. An artifact that is already gone is not imported, so
// AMP's own delete flows keep working.
func (r *DeploymentRepo) IsImported(ctx context.Context, tx *gorm.DB, ouID string, artifactUUID uuid.UUID) (bool, error) {
	var count int64
	err := r.on(ctx, tx).Table("mod_ai_gateway_artifacts").
		Where("id = ? AND org_id = ? AND origin = ?", artifactUUID, ouID, gwmodels.OriginGatewayAPI).
		Count(&count).Error
	if err != nil {
		return false, fmt.Errorf("failed to read the artifact's origin: %w", err)
	}
	return count > 0, nil
}

// importedDeploymentName names the deployment recorded for the config a gateway pushed.
const importedDeploymentName = "gateway-import"

// gatewayPushed reports whether a deployment is one a gateway pushed: an import's, or any recorded under the
// import's deployment name. The gateway holds it, and AMP never serves it.
func gatewayPushed(origin, deploymentName string) bool {
	return origin == gwmodels.OriginGatewayAPI || deploymentName == importedDeploymentName
}

// importedRevisionKey is the deployment metadata key holding the revision the gateway reported.
const importedRevisionKey = "deploymentRevision"

// RecordImported implements DeploymentRepository.
func (r *DeploymentRepo) RecordImported(
	ctx context.Context, tx *gorm.DB, p gwmodels.Placement, deployment *gwmodels.Deployment,
	status gwmodels.DeploymentStatus, revision string,
) (bool, error) {
	db := r.on(ctx, tx)
	cur, err := r.importState(db, p)
	if err != nil {
		return false, err
	}
	if cur.foreign || cur.skips(deployment.CreatedAt, status, revision) {
		return false, nil
	}

	deployment.Name = importedDeploymentName
	deployment.ArtifactUUID, deployment.OUID, deployment.GatewayUUID = p.ArtifactUUID, p.OUID, p.GatewayUUID
	deployment.Metadata = map[string]interface{}{importedRevisionKey: revision}
	if err := r.WithTx(db).CreateWithLimitEnforcement(deployment, deploymentHardLimit); err != nil {
		return false, fmt.Errorf("failed to create imported deployment: %w", err)
	}

	performed := gwmodels.NewPerformedAt(deployment.CreatedAt)
	now := dbx.Now()
	deploymentID := deployment.DeploymentID
	row := &gwmodels.DeploymentStatusRecord{
		ArtifactUUID: p.ArtifactUUID, OUID: p.OUID, GatewayUUID: p.GatewayUUID, DeploymentID: &deploymentID,
		Status: status, StatusDesired: gwmodels.DeploymentStatusDeployed, PerformedAt: performed, UpdatedAt: now,
	}
	_, err = dbx.Upsert(db, row, func(db *gorm.DB) error {
		return db.Model(&gwmodels.DeploymentStatusRecord{}).Where(statusKey, p.ArtifactUUID, p.OUID, p.GatewayUUID).
			Updates(map[string]any{
				"deployment_id": deploymentID, "status": status, "status_desired": gwmodels.DeploymentStatusDeployed,
				"status_reason": "", "performed_at": performed, "next_attempt_at": nil, "attempt_count": 0,
				"render_reason": "", "claimed_by": nil, "claimed_until": nil, "updated_at": now,
			}).Error
	})
	if err != nil {
		return false, fmt.Errorf("failed to record imported deployment: %w", err)
	}
	return true, nil
}

// importState is what a placement's status row holds, for deciding whether an import may write it.
type importState struct {
	// foreign: the row exists but AMP wrote it (no deployment, or one not made by an import); it is never touched.
	foreign bool
	// found: the row points at a gateway-import deployment, described by the fields below.
	found     bool
	status    gwmodels.DeploymentStatus
	createdAt time.Time
	revision  string
	// removedAt: when the gateway removed the deployment, for an UNDEPLOYED row.
	removedAt time.Time
}

// skips reports whether recording a push made at createdAt would be redundant or stale: the same non-empty revision
// already in that status, or a push older than the deployment the gateway already runs or than its removal.
func (s importState) skips(createdAt time.Time, status gwmodels.DeploymentStatus, revision string) bool {
	if !s.found {
		return false
	}
	pushed := createdAt.UTC().Truncate(time.Microsecond)
	if !createdAt.IsZero() && s.createdAt.After(pushed) {
		return true
	}
	// A removal keeps the deployment it removed, so a push made before the removal is stale too.
	if !createdAt.IsZero() && s.status == gwmodels.DeploymentStatusUndeployed && s.removedAt.After(pushed) {
		return true
	}
	return revision != "" && s.status == status && s.revision == revision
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
		return importState{foreign: true}, nil
	}
	var current gwmodels.Deployment
	err = db.Select("name", "metadata", "created_at").
		Where("id = ? AND artifact_id = ? AND org_id = ?", *row.DeploymentID, p.ArtifactUUID, p.OUID).Take(&current).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && current.Name != importedDeploymentName) {
		return importState{foreign: true}, nil
	}
	if err != nil {
		return importState{}, fmt.Errorf("failed to read the current deployment: %w", err)
	}
	rev, _ := current.Metadata[importedRevisionKey].(string)
	state := importState{found: true, status: row.Status, createdAt: current.CreatedAt.UTC(), revision: rev}
	if row.Status == gwmodels.DeploymentStatusUndeployed {
		state.removedAt = row.PerformedAt.UTC()
	}
	return state, nil
}

// RecordImportRemoved implements DeploymentRepository.
func (r *DeploymentRepo) RecordImportRemoved(ctx context.Context, tx *gorm.DB, p gwmodels.Placement, performedAt time.Time) error {
	db := r.on(ctx, tx)
	cur, err := r.importState(db, p)
	if err != nil {
		return err
	}
	if !cur.found {
		return nil
	}
	// A removal made before the deployment the row points at is stale: the gateway runs that deployment.
	removed := performedAt.UTC().Truncate(time.Microsecond)
	if cur.createdAt.After(removed) {
		return nil
	}
	// The removal time dates later pushes as stale, so only a newer removal moves it.
	if cur.status == gwmodels.DeploymentStatusUndeployed && !removed.After(cur.removedAt) {
		return nil
	}
	err = db.Model(&gwmodels.DeploymentStatusRecord{}).
		Where(statusKey, p.ArtifactUUID, p.OUID, p.GatewayUUID).
		Updates(map[string]any{
			"status": gwmodels.DeploymentStatusUndeployed, "status_desired": gwmodels.DeploymentStatusUndeployed,
			"status_reason": "", "performed_at": gwmodels.NewPerformedAt(performedAt), "next_attempt_at": nil,
			"attempt_count": 0, "render_reason": "", "claimed_by": nil, "claimed_until": nil, "updated_at": dbx.Now(),
		}).Error
	if err != nil {
		return fmt.Errorf("failed to record removed import: %w", err)
	}
	return nil
}

// LatestDeploymentTime implements DeploymentRepository.
func (r *DeploymentRepo) LatestDeploymentTime(ctx context.Context, tx *gorm.DB, ouID string, artifactUUID uuid.UUID) (*time.Time, error) {
	var latest []time.Time
	err := r.on(ctx, tx).Model(&gwmodels.Deployment{}).
		Where("org_id = ? AND artifact_id = ?", ouID, artifactUUID).
		Order("created_at DESC").Limit(1).Pluck("created_at", &latest).Error
	if err != nil {
		return nil, fmt.Errorf("failed to read the latest deployment time: %w", err)
	}
	if len(latest) == 0 {
		return nil, nil //nolint:nilnil // no deployment is not an error; the caller has nothing to compare
	}
	return &latest[0], nil
}
