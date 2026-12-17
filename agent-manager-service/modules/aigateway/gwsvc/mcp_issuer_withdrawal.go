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
	"bytes"
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"gorm.io/gorm"
)

// WithdrawOnRenderFailure removes a stale external-issuer grant from both live traffic and reconnect pulls.
// A newer save/restore owns a different token and cannot be withdrawn by this attempt.
func (k *MCPProxyKind) WithdrawOnRenderFailure(ctx context.Context, tx *gorm.DB, claim gwmodels.ClaimedRender) (bool, error) {
	key := "org_id=? AND artifact_id=? AND gateway_id=? AND next_attempt_at=?"
	args := []any{claim.OUID, claim.ArtifactUUID, claim.GatewayUUID, claim.Token.UTC()}
	held, err := dbx.LockRows(tx.WithContext(ctx), gwmodels.DeploymentStatusRecord{}.TableName(), "status", key, args...)
	if err != nil {
		return false, fmt.Errorf("lock the MCP render status to withdraw: %w", err)
	}
	if held == 0 {
		return false, gwrepo.ErrRenderSuperseded
	}
	var status gwmodels.DeploymentStatusRecord
	if err := tx.WithContext(ctx).Where(key, args...).Take(&status).Error; err != nil {
		return false, fmt.Errorf("read the MCP render status to withdraw: %w", err)
	}
	if status.DeploymentID == nil {
		return false, nil
	}
	var deployment gwmodels.Deployment
	if err := tx.WithContext(ctx).Where("org_id=? AND artifact_id=? AND id=?", claim.OUID, claim.ArtifactUUID, *status.DeploymentID).Take(&deployment).Error; err != nil {
		return false, fmt.Errorf("read the MCP deployment to withdraw: %w", err)
	}
	if !bytes.Contains(deployment.Content, []byte(mcpSystemIssuerAuthz)) {
		a, err := loadMCPArtifact(ctx, tx, claim.ArtifactRef)
		if err != nil {
			return false, fmt.Errorf("load the MCP artifact to withdraw: %w", err)
		}
		if !a.externalAuth && len(a.issuers) == 0 {
			return false, nil
		}
	}
	now := gwmodels.NewPerformedAt(time.Now())
	if !now.After(status.PerformedAt) {
		now = status.PerformedAt.Add(time.Millisecond)
	}
	if err := tx.WithContext(ctx).Model(&status).Where(key, args...).Updates(map[string]any{
		"deployment_id": nil, "status_reason": gwmodels.RenderWithdrawalReason, "status": gwmodels.DeploymentStatusPending, "status_desired": gwmodels.DeploymentStatusDeployed, "performed_at": now,
	}).Error; err != nil {
		return false, fmt.Errorf("withdraw stale MCP authorization: %w", err)
	}
	return true, nil
}

// ValidateRestore refuses any historical external authorization that differs from the current desired render.
func (k *MCPProxyKind) ValidateRestore(ctx context.Context, ref gwmodels.ArtifactRef, gateway uuid.UUID, content []byte) error {
	a, err := k.load(ctx, ref)
	if err != nil {
		return fmt.Errorf("load the MCP artifact to restore: %w", err)
	}
	if !a.externalAuth && len(a.issuers) == 0 && !bytes.Contains(content, []byte(mcpSystemIssuerAuthz)) {
		return nil
	}
	current, err := k.RenderOn(ctx, ref, gateway)
	if err != nil {
		return err
	}
	if !bytes.Equal(current.Content, content) {
		return fmt.Errorf("cannot restore stale MCP issuer authorization; redeploy the current proxy instead")
	}
	return nil
}
