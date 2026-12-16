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

package repositories

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// Page is a slice of a list: Limit items after skipping Offset. A Limit of 0 means every item.
type Page struct {
	Limit  int
	Offset int
}

func (p Page) apply(query *gorm.DB) *gorm.DB {
	if p.Offset > 0 {
		query = query.Offset(p.Offset)
	}
	if p.Limit > 0 {
		query = query.Limit(p.Limit)
	}
	return query
}

// dbNow is the time a row is written at, to PostgreSQL's microsecond precision, so a revision read back
// compares equal to the one written.
func dbNow() time.Time {
	return time.Now().UTC().Truncate(time.Microsecond)
}

// KeyManagerRepository persists an organization's key managers. Reads leave Credential empty
// except GetWithSecret, so a credential is only in memory where a driver is built from it.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg repomocks -out repomocks/key_manager_repository_mock.go . KeyManagerRepository:KeyManagerRepositoryMock
type KeyManagerRepository interface {
	// List returns a page of the organization's key managers ordered by display name, and how
	// many there are in all.
	List(ctx context.Context, ouID string, page Page) ([]models.KeyManager, int64, error)
	// GetByHandle returns the key manager with the given handle, or utils.ErrKeyManagerNotFound.
	GetByHandle(ctx context.Context, ouID, handle string) (*models.KeyManager, error)
	// GetWithSecret is GetByHandle with Credential loaded.
	GetWithSecret(ctx context.Context, ouID, handle string) (*models.KeyManager, error)
	// Create stores a new key manager and its Credential, if any. A taken handle is
	// utils.ErrKeyManagerHandleTaken.
	Create(ctx context.Context, km *models.KeyManager) error
	// Update writes km's mutable fields; the handle and type are fixed at creation. A non-empty
	// Credential replaces the stored one; an empty one keeps it. Refused with utils.ErrConflict
	// when the row changed since km was read (km.UpdatedAt is the revision read).
	Update(ctx context.Context, km *models.KeyManager) error
	// Delete removes the key manager and its credential, or returns utils.ErrKeyManagerNotFound.
	Delete(ctx context.Context, ouID string, id uuid.UUID) error
}

type keyManagerRepository struct {
	db            *gorm.DB
	encryptionKey []byte
}

// NewKeyManagerRepository creates a KeyManagerRepository. Credentials are stored AES-GCM encrypted
// with encryptionKey.
func NewKeyManagerRepository(db *gorm.DB, encryptionKey []byte) KeyManagerRepository {
	return &keyManagerRepository{db: db, encryptionKey: encryptionKey}
}

func (r *keyManagerRepository) List(ctx context.Context, ouID string, page Page) ([]models.KeyManager, int64, error) {
	query := r.db.WithContext(ctx).Model(&models.KeyManager{}).Where("ou_id = ?", ouID)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count key managers: %w", err)
	}
	kms := []models.KeyManager{}
	if err := page.apply(query.Order("display_name, handle")).Find(&kms).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to list key managers: %w", err)
	}
	return kms, total, nil
}

func (r *keyManagerRepository) GetByHandle(ctx context.Context, ouID, handle string) (*models.KeyManager, error) {
	var km models.KeyManager
	err := r.db.WithContext(ctx).Where("ou_id = ? AND handle = ?", ouID, handle).Take(&km).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, utils.ErrKeyManagerNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get key manager %q: %w", handle, err)
	}
	return &km, nil
}

// GetWithSecret reads a key manager and decrypts its credential. Both are on the one row, so they are
// always one revision's.
func (r *keyManagerRepository) GetWithSecret(ctx context.Context, ouID, handle string) (*models.KeyManager, error) {
	km, err := r.GetByHandle(ctx, ouID, handle)
	if err != nil {
		return nil, err
	}
	if km.HasCredential() {
		secret, err := utils.DecryptBytes(km.CredentialEncrypted, r.encryptionKey)
		if err != nil {
			return nil, fmt.Errorf("read key manager credential: %w", err)
		}
		km.Credential = string(secret)
	}
	return km, nil
}

func (r *keyManagerRepository) Create(ctx context.Context, km *models.KeyManager) error {
	now := dbNow()
	km.CreatedAt, km.UpdatedAt = now, now
	if km.ID == uuid.Nil {
		km.ID = uuid.New()
	}
	if km.Credential != "" {
		encrypted, err := utils.EncryptBytes([]byte(km.Credential), r.encryptionKey)
		if err != nil {
			return fmt.Errorf("failed to create key manager %q: encrypt its credential: %w", km.Handle, err)
		}
		km.CredentialEncrypted = encrypted
	}
	err := r.db.WithContext(ctx).Create(km).Error
	if pgErrorCode(err) == pgUniqueViolation {
		return utils.ErrKeyManagerHandleTaken
	}
	if err != nil {
		return fmt.Errorf("failed to create key manager %q: %w", km.Handle, err)
	}
	return nil
}

func (r *keyManagerRepository) Update(ctx context.Context, km *models.KeyManager) error {
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var locked models.KeyManager
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("ou_id = ? AND id = ?", km.OUID, km.ID).Take(&locked).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return utils.ErrKeyManagerNotFound
		}
		if err != nil {
			return err
		}
		// The caller read km before this transaction; without this check its stale fields or secret
		// could undo a write made in between.
		if !locked.UpdatedAt.Equal(km.UpdatedAt) {
			return fmt.Errorf("%w: key manager changed; reload it before saving", utils.ErrConflict)
		}
		// Most drivers address a key's client through the registration endpoint, so moving it would
		// send existing keys' reads, updates and deletes to another server; and developers send each
		// key's consumer secret to the token endpoint, so moving that would send their secrets to
		// another server. Neither moves while keys exist, whatever the key manager's type or
		// credential. Checked under the row lock, with the keys that exist now.
		movesRegistration := locked.Config.RegistrationEndpoint != km.Config.RegistrationEndpoint
		movesToken := locked.Config.TokenEndpoint != km.Config.TokenEndpoint
		if movesRegistration || movesToken {
			var keys int64
			if err := tx.Model(&models.OAuth2Key{}).Where("key_manager_id = ?", km.ID).Count(&keys).Error; err != nil {
				return err
			}
			switch {
			case keys > 0 && movesRegistration:
				return utils.ErrKeyManagerRegistrationInUse
			case keys > 0:
				return utils.ErrKeyManagerTokenEndpointInUse
			}
		}
		km.CredentialEncrypted = locked.CredentialEncrypted
		if km.Credential != "" {
			encrypted, err := utils.EncryptBytes([]byte(km.Credential), r.encryptionKey)
			if err != nil {
				return fmt.Errorf("encrypt key manager credential: %w", err)
			}
			km.CredentialEncrypted = encrypted
		}
		// Advance the revision even for two writes in one clock tick, so the check above stays sound.
		km.UpdatedAt = dbNow()
		if !km.UpdatedAt.After(locked.UpdatedAt) {
			km.UpdatedAt = locked.UpdatedAt.Add(time.Microsecond)
		}
		// handle and type are fixed at creation and deliberately not written.
		return tx.Model(&models.KeyManager{}).Where("ou_id = ? AND id = ?", km.OUID, km.ID).
			Select("display_name", "description", "config", "credential_encrypted", "updated_by", "updated_at").
			UpdateColumns(km).Error
	})
	if err != nil {
		return fmt.Errorf("failed to update key manager %q: %w", km.Handle, err)
	}
	return nil
}

func (r *keyManagerRepository) Delete(ctx context.Context, ouID string, id uuid.UUID) error {
	deleted := r.db.WithContext(ctx).Where("ou_id = ? AND id = ?", ouID, id).Delete(&models.KeyManager{})
	if err := deleted.Error; err != nil {
		if pgErrorCode(err) == pgForeignKeyViolation {
			return utils.ErrKeyManagerHasOAuth2Keys
		}
		return fmt.Errorf("failed to delete key manager %s: %w", id, err)
	}
	if deleted.RowsAffected == 0 {
		return utils.ErrKeyManagerNotFound
	}
	return nil
}
