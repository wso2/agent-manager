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
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// importedDeploymentName names the deployment recorded for an artifact the gateway already ran.
const importedDeploymentName = "gateway-import"

// NotImported keeps an imported artifact out of the render queue, the startup sync, placement and the checks for what
// a gateway serves: AMP never renders, places or re-sends what a gateway created itself, and that gateway owns it.
// artifactColumn is the query's artifact id column.
func NotImported(artifactColumn string) string {
	return "NOT EXISTS (SELECT 1 FROM mod_ai_gateway_gateway_imports gi WHERE gi.deployed_artifact_id = " + artifactColumn + ")"
}

// RecordImported records deployment, the content the gateway already runs, and points the placement's status row at
// it as DEPLOYED. No event is sent and nothing is queued.
func (r *DeploymentRepo) RecordImported(
	ctx context.Context, tx *gorm.DB, p gwmodels.Placement, deployment *gwmodels.Deployment, performedAt time.Time,
) error {
	db := r.on(ctx, tx)
	if deployment.DeploymentID == uuid.Nil {
		deployment.DeploymentID = uuid.Must(uuid.NewV7())
	}
	deployment.Name = importedDeploymentName
	deployment.ArtifactUUID, deployment.OUID, deployment.GatewayUUID = p.ArtifactUUID, p.OUID, p.GatewayUUID
	deployment.CreatedAt = dbx.Now()
	if err := db.Create(deployment).Error; err != nil {
		return fmt.Errorf("failed to create imported deployment: %w", err)
	}

	performed := gwmodels.NewPerformedAt(performedAt)
	now := dbx.Now()
	deploymentID := deployment.DeploymentID
	row := &gwmodels.DeploymentStatusRecord{
		ArtifactUUID: p.ArtifactUUID, OUID: p.OUID, GatewayUUID: p.GatewayUUID, DeploymentID: &deploymentID,
		Status: gwmodels.DeploymentStatusDeployed, StatusDesired: gwmodels.DeploymentStatusDeployed,
		PerformedAt: performed, UpdatedAt: now,
	}
	_, err := dbx.Upsert(db, row, func(db *gorm.DB) error {
		return db.Model(&gwmodels.DeploymentStatusRecord{}).Where(statusKey, p.ArtifactUUID, p.OUID, p.GatewayUUID).
			Updates(map[string]any{
				"deployment_id": deploymentID, "status": gwmodels.DeploymentStatusDeployed,
				"status_desired": gwmodels.DeploymentStatusDeployed, "status_reason": "", "performed_at": performed,
				"next_attempt_at": nil, "attempt_count": 0, "render_reason": "", "claimed_by": nil, "claimed_until": nil,
				"updated_at": now,
			}).Error
	})
	if err != nil {
		return fmt.Errorf("failed to record imported deployment: %w", err)
	}
	return nil
}

// RecordImportRemoved marks the placement's status row UNDEPLOYED, keeping its deployment, because the gateway
// reports the artifact removed. A placement with no row, or one already UNDEPLOYED, is left alone, so the removal
// the gateway pushes again on every connect writes nothing.
func (r *DeploymentRepo) RecordImportRemoved(ctx context.Context, tx *gorm.DB, p gwmodels.Placement, performedAt time.Time) error {
	err := r.on(ctx, tx).Model(&gwmodels.DeploymentStatusRecord{}).
		Where(statusKey, p.ArtifactUUID, p.OUID, p.GatewayUUID).
		Where("NOT (status = ? AND status_desired = ?)", gwmodels.DeploymentStatusUndeployed, gwmodels.DeploymentStatusUndeployed).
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
