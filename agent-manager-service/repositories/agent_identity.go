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

package repositories

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dberr"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// Identity writes lock an (org, issuer) anchor before checking overlaps.
// Locking existing identities alone would not prevent concurrent inserts.

// withoutSQLParams protects identity writes and internal event payloads.
func withoutSQLParams(tx *gorm.DB) *gorm.DB { return dbx.WithoutSQLValues(tx) }

// lockIdentityIssuer locks the issuer's anchor row of the organization for the rest of tx.
func lockIdentityIssuer(tx *gorm.DB, orgID uuid.UUID, issuer string) error {
	tx = withoutSQLParams(tx)
	anchor := models.AgentIdentityIssuerRow{OrgID: orgID, Issuer: issuer, CreatedAt: dbx.Now()}
	if _, err := dbx.InsertIfAbsent(tx, &anchor); err != nil {
		return fmt.Errorf("failed to record the identity issuer: %w", err)
	}
	if err := dbx.LockRow(tx, anchor.TableName(), "created_at", "org_id = ? AND issuer = ?", orgID, issuer); err != nil {
		return fmt.Errorf("failed to lock the identity issuer: %w", err)
	}
	return nil
}

// loadIdentityRow is the agent's identity row, or nil when it has none.
func loadIdentityRow(tx *gorm.DB, orgID, agentID uuid.UUID) (*models.AgentIdentityRow, error) {
	var rows []models.AgentIdentityRow
	if err := tx.Where("org_id = ? AND agent_id = ?", orgID, agentID).Limit(1).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to read the agent identity: %w", err)
	}
	if len(rows) == 0 {
		return nil, nil //nolint:nilnil // no identity is a normal answer, not an error
	}
	return &rows[0], nil
}

// checkIdentityConflict refuses identity when another agent of the
// organization has an identity of the same issuer one token could also match.
// The caller holds the issuer's lock.
func checkIdentityConflict(tx *gorm.DB, orgID, agentID uuid.UUID, identity *models.AgentIdentity) error {
	tx = withoutSQLParams(tx)
	var rows []models.AgentIdentityRow
	if err := tx.Where("org_id = ? AND issuer = ? AND agent_id <> ?", orgID, identity.Issuer, agentID).
		Find(&rows).Error; err != nil {
		return fmt.Errorf("failed to read the issuer's agent identities: %w", err)
	}
	for i := range rows {
		other, err := rows[i].Identity()
		if err != nil {
			return fmt.Errorf("failed to decode a stored agent identity: %w", err)
		}
		if identity.ConflictsWith(other) {
			return utils.ErrAgentIdentityConflict
		}
	}
	return nil
}

// refuseAMPCredentials prevents trusted_idp identities coexisting with live Thunder bindings. Binding Upsert
// locks the same agent row and checks the source. Agents registered before external identity support may have
// a pending binding per environment, so a binding no provisioning attempt has reached (pending, never
// claimed, no error, no Thunder ids) is released here, in the same transaction. Any binding an attempt may have
// reached stays, even failed or without ids: Thunder may hold an agent created for it, and the binding is the
// only record that lets a retry adopt it or a delete remove it. Those bindings refuse.
func refuseAMPCredentials(tx *gorm.DB, orgID, agentID uuid.UUID) error {
	if err := dbx.LockRow(tx, models.Agent{}.TableName(), "id", "org_id = ? AND id = ?", orgID, agentID); err != nil {
		return fmt.Errorf("failed to lock the agent: %w", err)
	}
	untouched := "org_id = ? AND agent_id = ? AND status = ? AND attempt_count = 0 AND claimed_until IS NULL AND next_retry_at IS NULL " +
		"AND (last_error IS NULL OR last_error = '') " +
		"AND (thunder_agent_id IS NULL OR thunder_agent_id = '') AND (thunder_client_id IS NULL OR thunder_client_id = '')"
	if err := tx.Where(untouched, orgID, agentID, models.AgentThunderStatusPending).
		Delete(&models.AgentThunderClient{}).Error; err != nil {
		return fmt.Errorf("failed to release the agent's unprovisioned control plane identities: %w", err)
	}
	var n int64
	if err := tx.Model(&models.AgentThunderClient{}).Where("org_id = ? AND agent_id = ?", orgID, agentID).
		Count(&n).Error; err != nil {
		return fmt.Errorf("failed to count the agent's control plane identities: %w", err)
	}
	if n > 0 {
		return utils.ErrAgentHasAMPCredentials
	}
	return nil
}

// writeAgentIdentity makes identity the agent's, inserting, replacing or
// (identity nil) deleting its row inside tx, and reports whether it changed.
func writeAgentIdentity(tx *gorm.DB, orgID, agentID uuid.UUID, identity *models.AgentIdentity) (bool, error) {
	if identity != nil {
		if err := lockIdentityIssuer(tx, orgID, identity.Issuer); err != nil {
			return false, err
		}
	}
	stored, err := loadIdentityRow(tx, orgID, agentID)
	if err != nil {
		return false, err
	}
	if identity == nil {
		if stored == nil {
			return false, nil
		}
		return false, fmt.Errorf("%w: agent identity cannot be removed", utils.ErrImmutableFieldChange)
	}
	var current *models.AgentIdentity
	if stored != nil {
		decoded, err := stored.Identity()
		if err != nil {
			return false, fmt.Errorf("failed to decode the agent identity: %w", err)
		}
		if decoded.Equal(*identity) {
			return false, nil
		}
		current = &decoded
	}
	if current == nil {
		if identity.ExcludesThunder() {
			if err := refuseAMPCredentials(tx, orgID, agentID); err != nil {
				return false, err
			}
		}
	} else if current.Source != identity.Source {
		return false, fmt.Errorf("%w: identity.source cannot be changed", utils.ErrImmutableFieldChange)
	}
	if err := checkIdentityConflict(tx, orgID, agentID, identity); err != nil {
		return false, err
	}
	now := dbx.Now()
	if stored == nil {
		row := models.AgentIdentityRow{
			ID: NewID(), OrgID: orgID, AgentID: agentID, Source: identity.Source, Issuer: identity.Issuer,
			Claims: identity.ClaimsJSON(), ClaimsHash: identity.Hash(), CreatedAt: now, UpdatedAt: now,
		}
		inserted, err := dbx.InsertIfAbsent(withoutSQLParams(tx), &row)
		if err != nil {
			return false, fmt.Errorf("failed to store the agent identity: %w", err)
		}
		if !inserted {
			return false, utils.ErrAgentIdentityConflict
		}
		return true, nil
	}
	err = withoutSQLParams(tx).Model(&models.AgentIdentityRow{}).Where("org_id = ? AND id = ?", orgID, stored.ID).Updates(map[string]any{
		"issuer": identity.Issuer, "claims": identity.ClaimsJSON(), "claims_hash": identity.Hash(),
		"updated_at": now,
	}).Error
	if dberr.IsDuplicateKey(err) {
		return false, utils.ErrAgentIdentityConflict
	}
	if err != nil {
		return false, fmt.Errorf("failed to update the agent identity: %w", err)
	}
	return true, nil
}

// agentIdentities are the identities of the organization's agents with the
// given ids, by agent id; agents with none are left out.
func agentIdentities(ctx context.Context, db *gorm.DB, orgID uuid.UUID, agentIDs []uuid.UUID) (map[uuid.UUID]*models.AgentIdentity, error) {
	out := make(map[uuid.UUID]*models.AgentIdentity)
	for _, chunk := range dbx.Chunks(agentIDs) {
		var rows []models.AgentIdentityRow
		if err := db.WithContext(ctx).Where("org_id = ? AND agent_id IN ?", orgID, chunk).Find(&rows).Error; err != nil {
			return nil, fmt.Errorf("failed to read agent identities: %w", err)
		}
		for i := range rows {
			identity, err := rows[i].Identity()
			if err != nil {
				return nil, fmt.Errorf("failed to decode an agent identity: %w", err)
			}
			out[rows[i].AgentID] = &identity
		}
	}
	return out, nil
}

// agentIdentity is the identity of one agent, or nil when it has none.
func agentIdentity(ctx context.Context, db *gorm.DB, orgID, agentID uuid.UUID) (*models.AgentIdentity, error) {
	found, err := agentIdentities(ctx, db, orgID, []uuid.UUID{agentID})
	if err != nil {
		return nil, err
	}
	return found[agentID], nil
}

// toModkitIdentity is an identity as modules see it.
func toModkitIdentity(identity *models.AgentIdentity) *modkit.AgentIdentity {
	if identity == nil {
		return nil
	}
	claims := make([]modkit.AgentIdentityClaim, 0, len(identity.Claims))
	for _, c := range identity.Canonical().Claims {
		claims = append(claims, modkit.AgentIdentityClaim{Claim: c.Claim, Value: c.Value})
	}
	return &modkit.AgentIdentity{Source: string(identity.Source), Issuer: identity.Issuer, Claims: claims}
}
