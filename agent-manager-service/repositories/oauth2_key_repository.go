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

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// OAuth2KeyRepository persists an organization's OAuth2 keys. Reads fill the key's key manager handle
// and name, and leave RegistrationToken empty except GetWithSecret.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg repomocks -out repomocks/oauth2_key_repository_mock.go . OAuth2KeyRepository:OAuth2KeyRepositoryMock
type OAuth2KeyRepository interface {
	// List returns a page of the organization's OAuth2 keys, newest first, and how many there are in
	// all. A non-empty keyManager keeps only the keys on the key manager with that handle.
	List(ctx context.Context, ouID, keyManager string, page Page) ([]models.OAuth2Key, int64, error)
	// Count returns how many OAuth2 keys the organization has.
	Count(ctx context.Context, ouID string) (int64, error)
	// Get returns the OAuth2 key with the given handle, or utils.ErrOAuth2KeyNotFound.
	Get(ctx context.Context, ouID, handle string) (*models.OAuth2Key, error)
	// GetWithSecret is Get with RegistrationToken loaded.
	GetWithSecret(ctx context.Context, ouID, handle string) (*models.OAuth2Key, error)
	// Create stores a new OAuth2 key and its RegistrationToken, if any. A handle already in use is
	// utils.ErrOAuth2KeyHandleTaken; a client already recorded for the key manager is
	// utils.ErrOAuth2KeyClientTaken; a key past the organization's limit is utils.ErrOAuth2KeyLimitReached.
	Create(ctx context.Context, key *models.OAuth2Key) error
	// Update writes the key's name and who changed it, or returns utils.ErrOAuth2KeyNotFound. The
	// consumer key, key manager and registration are not changed here.
	Update(ctx context.Context, key *models.OAuth2Key) error
	// SetRegistration replaces the key's registration details and access token if the stored token
	// is still replaced, the one the caller's call to the key manager used; an empty RegistrationToken
	// removes the stored one. When another request has stored or removed a token since, it changes
	// nothing and reports false, so a token the key manager issued to an earlier call never replaces
	// a newer one.
	SetRegistration(ctx context.Context, key *models.OAuth2Key, replaced string) (stored bool, err error)
	// ClearRegistration removes the key's stored registration access token if it is still rejected,
	// the token a key manager just refused. When another request has stored a different one
	// since, it changes nothing and returns that one, so the caller can use it instead. cleared
	// reports whether this call removed the token.
	ClearRegistration(ctx context.Context, key *models.OAuth2Key, rejected string) (current string, cleared bool, err error)
	// Delete removes the OAuth2 key and its stored token, or returns utils.ErrOAuth2KeyNotFound.
	Delete(ctx context.Context, ouID string, id uuid.UUID) error
}

type oauth2KeyRepository struct {
	db            *gorm.DB
	encryptionKey []byte
	maxPerOrg     int64
}

// NewOAuth2KeyRepository creates an OAuth2KeyRepository. Registration access tokens are stored
// AES-GCM encrypted with encryptionKey, and Create refuses a key past cfg.OAuth2KeyMaxPerOrg.
func NewOAuth2KeyRepository(db *gorm.DB, encryptionKey []byte, cfg config.Config) OAuth2KeyRepository {
	return &oauth2KeyRepository{db: db, encryptionKey: encryptionKey, maxPerOrg: int64(cfg.OAuth2KeyMaxPerOrg)}
}

// withKeyManager selects the keys with their key manager's handle and name.
func (r *oauth2KeyRepository) withKeyManager(ctx context.Context, ouID string) *gorm.DB {
	return r.db.WithContext(ctx).Table("oauth2_keys").
		Select("oauth2_keys.*, key_managers.handle AS key_manager_handle, key_managers.display_name AS key_manager_name").
		Joins("JOIN key_managers ON key_managers.ou_id = oauth2_keys.ou_id AND key_managers.id = oauth2_keys.key_manager_id").
		Where("oauth2_keys.ou_id = ?", ouID)
}

func (r *oauth2KeyRepository) List(ctx context.Context, ouID, keyManager string, page Page) ([]models.OAuth2Key, int64, error) {
	filtered := func() *gorm.DB {
		query := r.withKeyManager(ctx, ouID)
		if keyManager != "" {
			query = query.Where("key_managers.handle = ?", keyManager)
		}
		return query
	}
	var total int64
	if err := filtered().Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count OAuth2 keys: %w", err)
	}
	keys := []models.OAuth2Key{}
	if err := page.apply(filtered().Order("oauth2_keys.created_at DESC")).Find(&keys).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to list OAuth2 keys: %w", err)
	}
	return keys, total, nil
}

func (r *oauth2KeyRepository) Count(ctx context.Context, ouID string) (int64, error) {
	var total int64
	if err := r.db.WithContext(ctx).Model(&models.OAuth2Key{}).Where("ou_id = ?", ouID).Count(&total).Error; err != nil {
		return 0, fmt.Errorf("failed to count OAuth2 keys: %w", err)
	}
	return total, nil
}

func (r *oauth2KeyRepository) Update(ctx context.Context, key *models.OAuth2Key) error {
	key.UpdatedAt = dbNow()
	res := r.db.WithContext(ctx).Model(&models.OAuth2Key{}).Where("ou_id = ? AND id = ?", key.OUID, key.ID).
		Select("display_name", "updated_by", "updated_at").UpdateColumns(key)
	if res.Error != nil {
		return fmt.Errorf("failed to update OAuth2 key %q: %w", key.Handle, res.Error)
	}
	if res.RowsAffected == 0 {
		return utils.ErrOAuth2KeyNotFound
	}
	return nil
}

func (r *oauth2KeyRepository) Get(ctx context.Context, ouID, handle string) (*models.OAuth2Key, error) {
	var key models.OAuth2Key
	err := r.withKeyManager(ctx, ouID).Where("oauth2_keys.handle = ?", handle).Take(&key).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, utils.ErrOAuth2KeyNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get OAuth2 key %q: %w", handle, err)
	}
	return &key, nil
}

// GetWithSecret reads a key with its registration token. The client URI and the encrypted token are
// on the key's row, so they are always one registration's.
func (r *oauth2KeyRepository) GetWithSecret(ctx context.Context, ouID, handle string) (*models.OAuth2Key, error) {
	key, err := r.Get(ctx, ouID, handle)
	if err != nil {
		return nil, err
	}
	if key.RegistrationToken, err = r.decrypt(key.RegistrationTokenEncrypted); err != nil {
		return nil, fmt.Errorf("read OAuth2 key registration token: %w", err)
	}
	return key, nil
}

func (r *oauth2KeyRepository) encrypt(token string) ([]byte, error) {
	if token == "" {
		return nil, nil
	}
	return utils.EncryptBytes([]byte(token), r.encryptionKey)
}

func (r *oauth2KeyRepository) decrypt(encrypted []byte) (string, error) {
	if len(encrypted) == 0 {
		return "", nil
	}
	token, err := utils.DecryptBytes(encrypted, r.encryptionKey)
	return string(token), err
}

func (r *oauth2KeyRepository) Create(ctx context.Context, key *models.OAuth2Key) error {
	now := dbNow()
	key.CreatedAt, key.UpdatedAt = now, now
	if key.ID == uuid.Nil {
		key.ID = uuid.New()
	}
	encrypted, err := r.encrypt(key.RegistrationToken)
	if err != nil {
		return fmt.Errorf("failed to create OAuth2 key %q: encrypt its registration token: %w", key.Handle, err)
	}
	key.RegistrationTokenEncrypted = encrypted
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// The key manager's row is locked as its update locks it, so its registration endpoint can't
		// move between the check and the insert. The client was registered at the endpoint the caller
		// read; if it has moved since, the key would address another server, so it is refused and the
		// caller deletes the client where it made it.
		var km models.KeyManager
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("ou_id = ? AND id = ?", key.OUID, key.KeyManagerID).Take(&km).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return utils.ErrKeyManagerNotFound
		}
		if err != nil {
			return err
		}
		if km.Config.RegistrationEndpoint != key.RegisteredAt {
			return fmt.Errorf("%w: the key manager's registration endpoint changed while the client was registered; try again", utils.ErrConflict)
		}
		// Likewise its token endpoint, where developers will send the client's consumer secret.
		if km.Config.TokenEndpoint != key.TokenEndpointAt {
			return fmt.Errorf("%w: the key manager's token endpoint changed while the key was created; try again", utils.ErrConflict)
		}
		// The organization's keys are counted under its lock, so creates on any of its key managers take
		// turns and none goes past the limit.
		if err := advisoryXactLock(tx, oauth2KeyLimitLockNamespace, key.OUID); err != nil {
			return err
		}
		var keys int64
		if err := tx.Model(&models.OAuth2Key{}).Where("ou_id = ?", key.OUID).Count(&keys).Error; err != nil {
			return err
		}
		if keys >= r.maxPerOrg {
			return fmt.Errorf("%w (%d)", utils.ErrOAuth2KeyLimitReached, r.maxPerOrg)
		}
		return tx.Create(key).Error
	})
	if pgErrorCode(err) == pgUniqueViolation {
		// Two unique constraints can refuse the row: the handle's and the client's. The handle is
		// looked up to tell them apart, and a lookup that fails tells nothing.
		_, getErr := r.Get(ctx, key.OUID, key.Handle)
		switch {
		case getErr == nil:
			return utils.ErrOAuth2KeyHandleTaken
		case errors.Is(getErr, utils.ErrOAuth2KeyNotFound):
			return utils.ErrOAuth2KeyClientTaken
		default:
			return fmt.Errorf("failed to create OAuth2 key %q: %w", key.Handle, getErr)
		}
	}
	if err != nil {
		return fmt.Errorf("failed to create OAuth2 key %q: %w", key.Handle, err)
	}
	return nil
}

func (r *oauth2KeyRepository) SetRegistration(ctx context.Context, key *models.OAuth2Key, replaced string) (bool, error) {
	stored := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		locked, err := lockOAuth2Key(tx, key.OUID, key.ID)
		if err != nil {
			return err
		}
		current, err := r.decrypt(locked.RegistrationTokenEncrypted)
		if err != nil {
			return err
		}
		if current != replaced {
			return nil
		}
		if err := r.setRegistration(tx, key); err != nil {
			return err
		}
		stored = true
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("failed to update the registration of OAuth2 key %q: %w", key.Handle, err)
	}
	return stored, nil
}

func (r *oauth2KeyRepository) ClearRegistration(ctx context.Context, key *models.OAuth2Key, rejected string) (string, bool, error) {
	current, cleared := "", false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		stored, err := lockOAuth2Key(tx, key.OUID, key.ID)
		if err != nil {
			return err
		}
		if current, err = r.decrypt(stored.RegistrationTokenEncrypted); err != nil {
			return err
		}
		if current != rejected {
			return nil
		}
		current, cleared = "", true
		key.RegistrationToken = ""
		return r.setRegistration(tx, key)
	})
	if err != nil {
		return "", false, fmt.Errorf("failed to clear the registration of OAuth2 key %q: %w", key.Handle, err)
	}
	return current, cleared, nil
}

// lockOAuth2Key locks the key's row for the rest of tx and reads it, so two requests replacing its
// registration token, or one replacing it while another deletes the key, take turns: neither acts
// on a token the other has just changed.
func lockOAuth2Key(tx *gorm.DB, ouID string, id uuid.UUID) (*models.OAuth2Key, error) {
	var stored models.OAuth2Key
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("ou_id = ? AND id = ?", ouID, id).Take(&stored).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, utils.ErrOAuth2KeyNotFound
	}
	if err != nil {
		return nil, err
	}
	return &stored, nil
}

// setRegistration writes key's registration onto its locked row.
func (r *oauth2KeyRepository) setRegistration(tx *gorm.DB, key *models.OAuth2Key) error {
	encrypted, err := r.encrypt(key.RegistrationToken)
	if err != nil {
		return fmt.Errorf("encrypt OAuth2 key registration token: %w", err)
	}
	key.RegistrationTokenEncrypted, key.UpdatedAt = encrypted, dbNow()
	return tx.Model(&models.OAuth2Key{}).Where("ou_id = ? AND id = ?", key.OUID, key.ID).
		Select("config", "registration_token_encrypted", "updated_at").UpdateColumns(key).Error
}

func (r *oauth2KeyRepository) Delete(ctx context.Context, ouID string, id uuid.UUID) error {
	deleted := r.db.WithContext(ctx).Where("ou_id = ? AND id = ?", ouID, id).Delete(&models.OAuth2Key{})
	if deleted.Error != nil {
		return fmt.Errorf("failed to delete OAuth2 key %s: %w", id, deleted.Error)
	}
	if deleted.RowsAffected == 0 {
		return utils.ErrOAuth2KeyNotFound
	}
	return nil
}
