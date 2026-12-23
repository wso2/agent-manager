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
	"errors"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/acp/models"
	"github.com/wso2/agent-manager/acp/pkg/dbx"
	"github.com/wso2/agent-manager/acp/vault"
)

// ReencryptResult reports the local secret rows rewritten with the current key.
type ReencryptResult struct {
	Reencrypted int
	Skipped     int
}

// ReencryptLocal rewrites every local-vault row with the current local key.
// Each row is committed independently so a large database can resume after a
// failure without holding one transaction for the whole operation. External
// vault rows are left untouched because their values are not encrypted by the
// platform key. A row deleted or promoted meanwhile is skipped. A value that
// cannot be opened or resealed does not stop the others: the returned error
// names every such row. A database error stops the run.
func (s *SecretStore) ReencryptLocal(ctx context.Context, tx *gorm.DB) (ReencryptResult, error) {
	local, err := s.vaults.For(vault.ProviderLocal)
	if err != nil {
		return ReencryptResult{}, err
	}
	var ids []uuid.UUID
	if err := tx.WithContext(ctx).Model(&models.Secret{}).Where("provider = ?", vault.ProviderLocal).Pluck("id", &ids).Error; err != nil {
		return ReencryptResult{}, fmt.Errorf("list local secrets: %w", err)
	}
	result := ReencryptResult{}
	var failed []error
	for _, id := range ids {
		var changed bool
		var valueErr error
		err := tx.WithContext(ctx).Transaction(func(db *gorm.DB) error {
			if err := dbx.LockRow(db, models.Secret{}.TableName(), "version", "id = ?", id); errors.Is(err, gorm.ErrRecordNotFound) {
				return nil // deleted since the ids were listed
			} else if err != nil {
				return fmt.Errorf("lock secret %s: %w", id, err)
			}
			var row models.Secret
			if err := db.Where("id = ?", id).Take(&row).Error; err != nil {
				return fmt.Errorf("read secret %s: %w", id, err)
			}
			if row.Provider != vault.ProviderLocal {
				return nil
			}
			value, err := s.open(ctx, &row)
			if err != nil {
				valueErr = err
				return valueErr
			}
			ref := vault.Ref{OrgID: row.OrgID, SecretID: row.ID, OwnerKind: row.OwnerKind}
			var sealed vault.Sealed
			if row.KeyID != nil {
				bound, ok := local.(*vault.Local)
				if !ok {
					return fmt.Errorf("local vault %T cannot preserve row binding", local)
				}
				sealed, err = bound.SealBound(ctx, ref, value)
			} else {
				legacy, ok := local.(*vault.Local)
				if !ok {
					return fmt.Errorf("local vault %T cannot preserve legacy row format", local)
				}
				sealed, err = legacy.SealUnbound(ctx, ref, value)
			}
			if err != nil {
				valueErr = fmt.Errorf("reseal secret %s: %w", id, err)
				return valueErr
			}
			// Re-encryption changes only ciphertext metadata. Keep the logical
			// version stable so queued promotions remain valid.
			if err := db.Model(&models.Secret{}).Where("id = ?", id).Updates(map[string]any{"ciphertext": sealed.Ciphertext, "key_id": nilIfEmpty(sealed.KeyID), "updated_at": dbx.Now()}).Error; err != nil {
				return fmt.Errorf("save secret %s: %w", id, err)
			}
			changed = true
			return nil
		})
		switch {
		case valueErr != nil:
			failed = append(failed, valueErr)
		case err != nil:
			return result, errors.Join(append(failed, err)...)
		case changed:
			result.Reencrypted++
		default:
			result.Skipped++
		}
	}
	return result, errors.Join(failed...)
}
