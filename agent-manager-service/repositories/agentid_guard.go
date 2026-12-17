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
	"fmt"
	"slices"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// The checks around AgentID run inside the transaction that writes, under locks, so a check cannot go stale
// before its write commits:
//   - an agent identity write holds the issuer's lock and re-reads the identity providers;
//   - a change to an enabled provider's AgentID settings (or its deletion) takes the same issuer lock and
//     looks for agents; and
//   - enabling AgentID on a provider holds the organization's default environment row (the row an
//     organization always has) while it looks for another enabled provider.

// IdentityGuard is run by an agent identity write after it locks the issuer, in the write's transaction.
type IdentityGuard func(tx *gorm.DB, orgID uuid.UUID, identity *models.AgentIdentity) error

// AgentIDProviderGuard is the IdentityGuard that requires an identity provider enabled for AgentID with this
// identity's issuer and exactly its claim names.
func AgentIDProviderGuard(tx *gorm.DB, orgID uuid.UUID, identity *models.AgentIdentity) error {
	var idps []models.IdentityProvider
	if err := tx.Where("org_id = ?", orgID).Find(&idps).Error; err != nil {
		return fmt.Errorf("failed to read the organization's identity providers: %w", err)
	}
	for i := range idps {
		claims, enabled := idps[i].Config.AgentIDClaims()
		if enabled && idps[i].Config.Issuer == identity.Issuer && slices.Equal(claims, identity.ClaimKeys()) {
			return nil
		}
	}
	return utils.ErrAgentIDProviderChanged
}

func parseOrgID(ouID string) (uuid.UUID, error) {
	id, err := uuid.Parse(ouID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("%w: OU id %q is not a UUID", utils.ErrOrganizationNotFound, ouID)
	}
	return id, nil
}

// guardAgentIDSettings refuses a change to, or the deletion of, an identity provider that agents are
// identified through. stored is what is in the database now; updated is nil for a deletion.
func guardAgentIDSettings(tx *gorm.DB, ouID string, stored models.IdentityProviderConfig, updated *models.IdentityProviderConfig) error {
	storedClaims, enabled := stored.AgentIDClaims()
	if !enabled {
		return nil
	}
	if updated != nil {
		if claims, still := updated.AgentIDClaims(); still && updated.Issuer == stored.Issuer && slices.Equal(claims, storedClaims) {
			return nil
		}
	}
	org, err := parseOrgID(ouID)
	if err != nil {
		return err
	}
	// The lock an agent identity write holds for this issuer: one of the two goes first, and the other sees it.
	if err := lockIdentityIssuer(tx, org, stored.Issuer); err != nil {
		return err
	}
	var n int64
	if err := tx.Model(&models.AgentIdentityRow{}).Where("org_id = ? AND issuer = ?", org, stored.Issuer).
		Limit(1).Count(&n).Error; err != nil {
		return fmt.Errorf("failed to check whether agents use an identity issuer: %w", err)
	}
	if n > 0 {
		return &utils.RefusalError{Sentinel: utils.ErrIdentityProviderImmutable, Message: utils.AgentIDInUseMessage}
	}
	return nil
}

// guardSoleAgentIDProvider refuses to enable AgentID on idp while another identity provider of the
// organization has it.
func guardSoleAgentIDProvider(tx *gorm.DB, idp *models.IdentityProvider) error {
	if _, enabled := idp.Config.AgentIDClaims(); !enabled {
		return nil
	}
	org, err := parseOrgID(idp.OUID)
	if err != nil {
		return err
	}
	// Two providers enabled at once would each see none: hold the organization's row while looking.
	if _, err := dbx.LockRows(tx, models.Environment{}.TableName(), "id", "org_id = ? AND name = ?",
		org, models.DefaultEnvironmentName); err != nil {
		return fmt.Errorf("failed to lock the organization: %w", err)
	}
	var idps []models.IdentityProvider
	if err := tx.Where("org_id = ? AND handle <> ?", idp.OUID, idp.Handle).Find(&idps).Error; err != nil {
		return fmt.Errorf("failed to read the organization's identity providers: %w", err)
	}
	for i := range idps {
		if _, other := idps[i].Config.AgentIDClaims(); other {
			return &utils.RefusalError{
				Sentinel: utils.ErrIdentityProviderImmutable, Message: utils.AgentIDProviderTakenMessage(idps[i].DisplayName),
			}
		}
	}
	return nil
}
