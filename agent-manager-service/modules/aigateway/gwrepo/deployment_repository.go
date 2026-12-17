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

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// DeploymentRepository defines the interface for deployment data operations
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg gwrepomocks -out gwrepomocks/deployment_repository_mock.go . DeploymentRepository:DeploymentRepositoryMock
type DeploymentRepository interface {
	// Deployment artifact methods (immutable deployments)
	CreateWithLimitEnforcement(deployment *gwmodels.Deployment, hardLimit int) error
	GetWithContent(deploymentID, artifactUUID, orgUUID string) (*gwmodels.Deployment, error)
	GetWithState(deploymentID, artifactUUID, orgUUID string) (*gwmodels.Deployment, error)
	// GetWithStateCtx is GetWithState with context propagation, for call paths
	// (e.g. UndeployLLMProxyDeployment) that need cancellation to reach the
	// query. GetWithState itself is left as-is to avoid forcing ctx onto its
	// other existing caller.
	GetWithStateCtx(ctx context.Context, deploymentID, artifactUUID, orgUUID string) (*gwmodels.Deployment, error)
	GetDeploymentsWithState(artifactUUID, orgUUID string, gatewayID *string, status *string, maxPerAPIGW int) ([]*gwmodels.Deployment, error)
	Delete(deploymentID, artifactUUID, orgUUID string) error

	// Transition starters: StartDeploy, StartRestore and BeginUndeploy are the only writers that reset the
	// render queue. tx is the caller's transaction; the gateway event goes last in it.
	StartDeploy(ctx context.Context, tx *gorm.DB, placement gwmodels.Placement, deployment *gwmodels.Deployment) error
	StartRestore(ctx context.Context, tx *gorm.DB, placement gwmodels.Placement, deploymentID uuid.UUID) error
	BeginUndeploy(ctx context.Context, tx *gorm.DB, placement gwmodels.Placement) (sendEvent bool, err error)
	// RecordImported records the config a gateway pushed as a gateway-import deployment plus the placement's status row,
	// with nothing queued. It writes through tx without a savepoint. It writes nothing and returns false for a
	// placement the control plane made, for an older revision, and for the same revision already in status; and
	// ErrImportRemoved for a revision older than the gateway's removal. It locks the status row first.
	RecordImported(ctx context.Context, tx *gorm.DB, p gwmodels.Placement, d *gwmodels.Deployment, status gwmodels.DeploymentStatus, revision int64) (recorded bool, err error)
	// RecordImportRemoved marks an import's row UNDEPLOYED at the given time, keeping its deployment. It leaves alone
	// an absent row, a control-plane one, a newer deployment, and a removal that is not newer. Call it in a
	// transaction: it locks the status row first, so a push of the same placement waits for it.
	RecordImportRemoved(ctx context.Context, tx *gorm.DB, p gwmodels.Placement, at time.Time) (recorded bool, err error)
	// ImportRemovedAfter reports whether the gateway removed the placement's import after revision, which makes a push
	// of that revision stale.
	ImportRemovedAfter(ctx context.Context, tx *gorm.DB, p gwmodels.Placement, revision int64) (bool, error)
	// NewestImportRevision is the newest revision any gateway pushed of the artifacts' imports, removed ones included,
	// or 0.
	NewestImportRevision(ctx context.Context, tx *gorm.DB, ouID string, artifactIDs ...uuid.UUID) (int64, error)
	// ImportPlacements are the gateway's imported placements by artifact, with their status and revision.
	ImportPlacements(ctx context.Context, ouID string, gatewayID uuid.UUID) (map[uuid.UUID]gwmodels.ImportPlacement, error)
	// DropImportPlacements deletes the status rows and gateway-import deployments of the artifacts, on every gateway;
	// control-plane placements stay.
	DropImportPlacements(ctx context.Context, tx *gorm.DB, ouID string, artifactIDs []uuid.UUID) error
	LockStatusRows(ctx context.Context, tx *gorm.DB, ouID string, artifactUUIDs []uuid.UUID) error
	// LockEnvironmentMapping holds the gateway's mapping to the environment FOR SHARE until tx commits, so a
	// placement on the gateway and the mapping's removal serialise; mapped is false when there is no mapping.
	LockEnvironmentMapping(ctx context.Context, tx *gorm.DB, gatewayUUID, environmentUUID uuid.UUID) (mapped bool, err error)

	// Render queue. InsertPending places an artifact; QueueRender marks a deploy owed; a claim's write-back
	// (CompleteRender, RecordRenderOutcome, AbandonRender) applies only while the row holds the claim's token, and
	// returns ErrRenderSuperseded otherwise.
	InsertPending(ctx context.Context, tx *gorm.DB, placement gwmodels.Placement, reason string) (inserted bool, err error)
	QueueRender(ctx context.Context, tx *gorm.DB, ouID string, artifactUUID uuid.UUID, gateways []uuid.UUID, reason string, scope QueueScope) (int64, error)
	ClaimDueRenders(ctx context.Context, now time.Time, lease time.Duration, limit int) ([]gwmodels.ClaimedRender, error)
	ClaimDueRendersOf(ctx context.Context, ouID string, artifactUUID uuid.UUID, gateways []uuid.UUID, now time.Time, lease time.Duration) ([]gwmodels.ClaimedRender, error)
	CompleteRender(ctx context.Context, tx *gorm.DB, claim gwmodels.ClaimedRender, deployment *gwmodels.Deployment) error
	RecordRenderOutcome(ctx context.Context, claim gwmodels.ClaimedRender, outcome RenderOutcome) error
	AbandonRender(ctx context.Context, tx *gorm.DB, claim gwmodels.ClaimedRender) (sendEvent bool, err error)
	ListDeployedForDrift(ctx context.Context, kind string, afterKey string, limit int) ([]gwmodels.Placement, error)

	// Settling a transition; these never touch the render queue.
	ApplyAck(ctx context.Context, gatewayID string, ack gwmodels.DeploymentAck, afterLive AfterLiveFunc) (applied bool, err error)
	FailStaleTransitional(ctx context.Context, olderThan time.Time) (int64, error)

	// Readers.
	GetPullable(ctx context.Context, ouID string, artifactUUID uuid.UUID, gatewayID string) (*gwmodels.Deployment, error)
	PlacedGateways(ctx context.Context, ouID string, artifactUUID uuid.UUID) ([]string, error)
	SentGateways(ctx context.Context, ouID string, artifactUUID uuid.UUID) ([]string, error)
	// DeleteEventGateways are the gateways an artifact's delete events go to, in gateway order: every gateway it was
	// ever sent, and every active gateway of its org, which also covers an artifact whose rows are gone. A gateway
	// holding an import of the artifact is left out.
	DeleteEventGateways(ctx context.Context, ouID string, artifactUUID uuid.UUID) ([]string, error)
	GetStatusRecord(ctx context.Context, placement gwmodels.Placement) (*gwmodels.DeploymentStatusRecord, error)
	// StatusRecords are the artifact's status rows on every gateway, in gateway order.
	StatusRecords(ctx context.Context, ouID string, artifactUUID uuid.UUID) ([]gwmodels.DeploymentStatusRecord, error)
	// StatusRecordsFor are the status rows of several artifacts, read in one query, in artifact then gateway order.
	StatusRecordsFor(ctx context.Context, ouID string, artifactUUIDs []uuid.UUID) ([]gwmodels.DeploymentStatusRecord, error)

	// Gateway startup sync.
	ListForGatewaySync(ctx context.Context, ouID, gatewayID string) ([]gwmodels.GatewaySyncRow, error)
	ListContentForGateway(ctx context.Context, ouID, gatewayID string, deploymentIDs []uuid.UUID) ([]gwmodels.GatewayDeploymentContent, error)

	// WithTx returns the repository bound to tx.
	WithTx(tx *gorm.DB) DeploymentRepository
}

// DeploymentRepo implements DeploymentRepository using GORM
type DeploymentRepo struct {
	db *gorm.DB
}

// NewDeploymentRepo creates a new deployment repository
func NewDeploymentRepo(db *gorm.DB) DeploymentRepository {
	return &DeploymentRepo{
		db: db,
	}
}

// CreateWithLimitEnforcement records an immutable deployment, first pruning the oldest archived deployments of the
// artifact on the gateway once it has hardLimit of them. It writes no status: StartDeploy points the status row at
// the new deployment. A non-zero CreatedAt is kept (normalised to UTC microseconds); a zero one becomes now.
func (r *DeploymentRepo) CreateWithLimitEnforcement(deployment *gwmodels.Deployment, hardLimit int) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		return createWithLimit(tx, deployment, hardLimit)
	})
}

// createWithLimit is CreateWithLimitEnforcement on the caller's transaction. It opens no savepoint, so a managed
// unit's transaction can run it.
func createWithLimit(tx *gorm.DB, deployment *gwmodels.Deployment, hardLimit int) error {
	// Generate UUID for deployment if not already set
	if deployment.DeploymentID == uuid.Nil {
		deployment.DeploymentID = uuid.Must(uuid.NewV7())
	}
	if deployment.CreatedAt.IsZero() {
		deployment.CreatedAt = dbx.Now()
	} else {
		deployment.CreatedAt = deployment.CreatedAt.UTC().Truncate(time.Microsecond)
	}

	// Count total deployments for this artifact+Gateway
	var count int64
	if err := tx.Model(&gwmodels.Deployment{}).
		Where("artifact_id = ? AND gateway_id = ? AND org_id = ?",
			deployment.ArtifactUUID, deployment.GatewayUUID, deployment.OUID).
		Count(&count).Error; err != nil {
		return err
	}

	// If at/over hard limit, delete oldest 5 ARCHIVED deployments
	if count >= int64(hardLimit) {
		// Get oldest 5 ARCHIVED deployment IDs
		var idsToDelete []uuid.UUID
		if err := tx.Table("mod_ai_gateway_artifact_deployments d").
			Select("d.id").
			Joins("LEFT JOIN mod_ai_gateway_artifact_gateway_status s ON d.id = s.deployment_id "+
				"AND d.artifact_id = s.artifact_id "+
				"AND d.gateway_id = s.gateway_id").
			Where("d.artifact_id = ? AND d.gateway_id = ? AND d.org_id = ? AND s.deployment_id IS NULL",
				deployment.ArtifactUUID, deployment.GatewayUUID, deployment.OUID).
			Order("d.created_at ASC").
			Limit(5).
			Pluck("d.id", &idsToDelete).Error; err != nil {
			return err
		}

		// Delete one-by-one to use row-level locks; a deployment that is another's base loses that link first.
		for _, id := range idsToDelete {
			if err := tx.Model(&gwmodels.Deployment{}).Where("base_deployment_id = ?", id).
				Update("base_deployment_id", nil).Error; err != nil {
				return err
			}
			if err := tx.Where("id = ?", id).Delete(&gwmodels.Deployment{}).Error; err != nil {
				return err
			}
		}
	}

	return tx.Create(deployment).Error
}

// WithTx returns the repository bound to tx.
func (r *DeploymentRepo) WithTx(tx *gorm.DB) DeploymentRepository {
	return &DeploymentRepo{db: tx}
}

// GetWithContent retrieves a deployment including its content
func (r *DeploymentRepo) GetWithContent(deploymentID, artifactUUID, orgUUID string) (*gwmodels.Deployment, error) {
	var deployment gwmodels.Deployment
	err := r.db.Where("id = ? AND artifact_id = ? AND org_id = ?",
		deploymentID, artifactUUID, orgUUID).
		First(&deployment).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrDeploymentNotFound
		}
		return nil, err
	}
	return &deployment, nil
}

// Delete deletes a deployment that isn't current (gwerr.ErrDeploymentIsDeployed otherwise). An UNDEPLOYED status
// row pointing at it is detached and kept: cascading it away would let the placement pass re-place an artifact the
// user undeployed.
func (r *DeploymentRepo) Delete(deploymentID, artifactUUID, orgUUID string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		where := "deployment_id = ? AND artifact_id = ? AND org_id = ?"
		if _, err := dbx.LockRows(tx, gwmodels.DeploymentStatusRecord{}.TableName(), "status", where, deploymentID, artifactUUID, orgUUID); err != nil {
			return err
		}
		var rows []gwmodels.DeploymentStatusRecord
		if err := tx.Where(where, deploymentID, artifactUUID, orgUUID).Find(&rows).Error; err != nil {
			return err
		}
		for i := range rows {
			var pointedAt gwmodels.Deployment
			pointedAt.SetStatusRow(&rows[i])
			if pointedAt.Current() {
				return gwerr.ErrDeploymentIsDeployed
			}
		}
		if err := tx.Model(&gwmodels.DeploymentStatusRecord{}).
			Where("deployment_id = ? AND artifact_id = ? AND org_id = ? AND status = ?",
				deploymentID, artifactUUID, orgUUID, gwmodels.DeploymentStatusUndeployed).
			UpdateColumn("deployment_id", nil).Error; err != nil {
			return err
		}

		if err := tx.Model(&gwmodels.Deployment{}).Where("base_deployment_id = ?", deploymentID).
			Update("base_deployment_id", nil).Error; err != nil {
			return err
		}
		result := tx.Where("id = ? AND artifact_id = ? AND org_id = ?", deploymentID, artifactUUID, orgUUID).
			Delete(&gwmodels.Deployment{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return errors.New("deployment not found")
		}
		return nil
	})
}

// statusRowColumns are the status row's columns a Deployment derives its UserStatus from, joined as s.
const statusRowColumns = "s.status_desired, s.status_reason, s.next_attempt_at, s.render_reason"

// GetWithState retrieves a deployment with its lifecycle state populated (without content)
func (r *DeploymentRepo) GetWithState(deploymentID, artifactUUID, orgUUID string) (*gwmodels.Deployment, error) {
	return r.GetWithStateCtx(context.Background(), deploymentID, artifactUUID, orgUUID)
}

// GetWithStateCtx is GetWithState with context propagation — see the interface doc comment.
func (r *DeploymentRepo) GetWithStateCtx(ctx context.Context, deploymentID, artifactUUID, orgUUID string) (*gwmodels.Deployment, error) {
	var deployment gwmodels.Deployment
	res := r.db.WithContext(ctx).Table("mod_ai_gateway_artifact_deployments d").
		Select("d.id, d.name, d.artifact_id, d.org_id, d.gateway_id, "+
			"d.base_deployment_id, d.metadata, d.created_at, "+
			"s.status, s.updated_at AS status_updated_at, "+statusRowColumns).
		Joins("LEFT JOIN mod_ai_gateway_artifact_gateway_status s ON d.id = s.deployment_id "+
			"AND d.artifact_id = s.artifact_id "+
			"AND d.gateway_id = s.gateway_id").
		Where("d.id = ? AND d.artifact_id = ? AND d.org_id = ?",
			deploymentID, artifactUUID, orgUUID).
		Scan(&deployment)
	if res.Error != nil {
		return nil, res.Error
	}
	// Scan leaves the struct empty rather than failing when no row matches.
	if res.RowsAffected == 0 {
		return nil, gwerr.ErrDeploymentNotFound
	}

	// If status is NULL, it's ARCHIVED
	if deployment.Status == nil {
		archived := gwmodels.DeploymentStatusArchived
		deployment.Status = &archived
	}

	return &deployment, nil
}

// GetDeploymentsWithState retrieves deployments with their lifecycle states
func (r *DeploymentRepo) GetDeploymentsWithState(artifactUUID, orgUUID string, gatewayID *string, status *string, maxPerAPIGW int) ([]*gwmodels.Deployment, error) {
	if status != nil && !gwmodels.IsDeploymentStatusFilter(*status) {
		return nil, fmt.Errorf("invalid deployment status: %s", *status)
	}

	// Build query with CTE for ranking
	query := `
        WITH AnnotatedDeployments AS (
            SELECT
				d.id, d.name, d.artifact_id, d.org_id, d.gateway_id,
                d.base_deployment_id, d.metadata, d.created_at,
                s.status as current_status,
                s.updated_at as status_updated_at,
                s.status_desired, s.status_reason, s.next_attempt_at, s.render_reason,
                ROW_NUMBER() OVER (
                    PARTITION BY d.gateway_id
                    ORDER BY
                        (CASE WHEN s.status IS NOT NULL THEN 0 ELSE 1 END) ASC,
                        d.created_at DESC
                ) as rank_idx
			FROM mod_ai_gateway_artifact_deployments d
			LEFT JOIN mod_ai_gateway_artifact_gateway_status s
                ON d.id = s.deployment_id
                AND d.gateway_id = s.gateway_id
				AND d.artifact_id = s.artifact_id
			WHERE d.artifact_id = ? AND d.org_id = ?`

	args := []interface{}{artifactUUID, orgUUID}

	if gatewayID != nil {
		query += " AND d.gateway_id = ?"
		args = append(args, *gatewayID)
	}

	query += `
        )
        SELECT
			id, name, artifact_id, org_id, gateway_id,
            base_deployment_id, metadata, created_at,
            current_status as status, status_updated_at,
            status_desired, status_reason, next_attempt_at, render_reason
        FROM AnnotatedDeployments
        WHERE rank_idx <= ?`

	args = append(args, maxPerAPIGW)

	if status != nil {
		if *status == string(gwmodels.DeploymentStatusArchived) {
			query += " AND current_status IS NULL"
		} else {
			query += " AND current_status = ?"
			args = append(args, *status)
		}
	}

	query += " ORDER BY gateway_id ASC, rank_idx ASC"

	var deployments []*gwmodels.Deployment
	err := r.db.Raw(query, args...).Scan(&deployments).Error

	// Map ARCHIVED status for records with NULL current_status
	for _, d := range deployments {
		if d.Status == nil {
			archived := gwmodels.DeploymentStatusArchived
			d.Status = &archived
		}
	}

	return deployments, err
}
