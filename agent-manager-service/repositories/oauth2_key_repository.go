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

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dberr"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// oauth2KeySecretOwner is the secrets.owner_kind of an OAuth2 key's registration access token.
const oauth2KeySecretOwner = "oauth2_key"

// OAuth2KeyRepository persists an organization's OAuth2 keys. Reads fill the key's identity provider handle
// and name, and leave RegistrationToken empty except GetWithSecret.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg repomocks -out repomocks/oauth2_key_repository_mock.go . OAuth2KeyRepository:OAuth2KeyRepositoryMock
type OAuth2KeyRepository interface {
	// List returns a page of the organization's OAuth2 keys, newest first, and how many there are in
	// all. A non-empty identityProvider keeps only the keys on the identity provider with that handle.
	List(ctx context.Context, ouID, identityProvider string, page Page) ([]models.OAuth2Key, int64, error)
	// Get returns the OAuth2 key with the given handle, or utils.ErrOAuth2KeyNotFound.
	Get(ctx context.Context, ouID, handle string) (*models.OAuth2Key, error)
	// GetWithSecret is Get with RegistrationToken loaded.
	GetWithSecret(ctx context.Context, ouID, handle string) (*models.OAuth2Key, error)
	// Create stores a new OAuth2 key and its RegistrationToken, if any. A handle already in use is
	// utils.ErrOAuth2KeyHandleTaken; a client already recorded for the identity provider is
	// utils.ErrOAuth2KeyClientTaken.
	Create(ctx context.Context, key *models.OAuth2Key) error
	// Update writes the key's name and who changed it, or returns utils.ErrOAuth2KeyNotFound. The
	// consumer key, identity provider and registration are not changed here.
	Update(ctx context.Context, key *models.OAuth2Key) error
	// SetRegistration replaces the key's registration details and access token; an empty
	// RegistrationToken removes the stored one.
	SetRegistration(ctx context.Context, key *models.OAuth2Key) error
	// ClearRegistration removes the key's stored registration access token if it is still rejected,
	// the token an identity provider just refused. When another request has stored a different one
	// since, it changes nothing and returns that one, so the caller can use it instead. cleared
	// reports whether this call removed the token.
	ClearRegistration(ctx context.Context, key *models.OAuth2Key, rejected string) (current string, cleared bool, err error)
	// Delete removes the OAuth2 key and its stored token, or returns utils.ErrOAuth2KeyNotFound.
	Delete(ctx context.Context, ouID string, id uuid.UUID) error
}

type oauth2KeyRepository struct {
	db      *gorm.DB
	secrets *SecretStore
}

// NewOAuth2KeyRepository creates an OAuth2KeyRepository.
func NewOAuth2KeyRepository(db *gorm.DB, secrets *SecretStore) OAuth2KeyRepository {
	return &oauth2KeyRepository{db: db, secrets: secrets}
}

// withIdentityProvider selects the keys with their identity provider's handle and name.
func (r *oauth2KeyRepository) withIdentityProvider(ctx context.Context, ouID string) *gorm.DB {
	return r.db.WithContext(ctx).Table("oauth2_keys").
		Select("oauth2_keys.*, identity_providers.handle AS identity_provider_handle, identity_providers.display_name AS identity_provider_name").
		Joins("JOIN identity_providers ON identity_providers.org_id = oauth2_keys.org_id AND identity_providers.id = oauth2_keys.identity_provider_id").
		Where("oauth2_keys.org_id = ?", ouID)
}

func (r *oauth2KeyRepository) List(ctx context.Context, ouID, identityProvider string, page Page) ([]models.OAuth2Key, int64, error) {
	filtered := func() *gorm.DB {
		query := r.withIdentityProvider(ctx, ouID)
		if identityProvider != "" {
			query = query.Where("identity_providers.handle = ?", identityProvider)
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

func (r *oauth2KeyRepository) Update(ctx context.Context, key *models.OAuth2Key) error {
	key.UpdatedAt = dbx.Now()
	res := r.db.WithContext(ctx).Model(&models.OAuth2Key{}).Where("org_id = ? AND id = ?", key.OUID, key.ID).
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
	err := r.withIdentityProvider(ctx, ouID).Where("oauth2_keys.handle = ?", handle).Take(&key).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, utils.ErrOAuth2KeyNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get OAuth2 key %q: %w", handle, err)
	}
	return &key, nil
}

// GetWithSecret reads a key with its registration token. The client URI is on the key's row and the
// token in the secrets table; both are read under the key's row lock, which every write of the
// registration takes, so they are always one registration's.
func (r *oauth2KeyRepository) GetWithSecret(ctx context.Context, ouID, handle string) (*models.OAuth2Key, error) {
	key, err := r.Get(ctx, ouID, handle)
	if err != nil {
		return nil, err
	}
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		stored, err := lockOAuth2Key(tx, ouID, key.ID)
		if err != nil {
			return err
		}
		secret, err := r.secrets.Get(tx, stored.RegistrationTokenRef)
		if err != nil {
			return fmt.Errorf("read OAuth2 key registration token: %w", err)
		}
		key.Config, key.RegistrationTokenRef, key.RegistrationToken = stored.Config, stored.RegistrationTokenRef, secret
		return nil
	})
	if err != nil {
		return nil, err
	}
	return key, nil
}

func (r *oauth2KeyRepository) Create(ctx context.Context, key *models.OAuth2Key) error {
	now := dbx.Now()
	key.CreatedAt, key.UpdatedAt = now, now
	if key.ID == uuid.Nil {
		key.ID = NewID()
	}
	err := WithCredentialStaging(ctx, r.db, func(ctx context.Context, tx *gorm.DB) error {
		tx = tx.WithContext(ctx)
		// The identity provider's row is locked as its update locks it, so its registration endpoint can't
		// move between the check and the insert. The client was registered at the endpoint the caller
		// read; if it has moved since, the key would address another server, so it is refused and the
		// caller deletes the client where it made it.
		if err := dbx.LockRow(tx, "identity_providers", "handle", "org_id = ? AND id = ?", key.OUID, key.IdentityProviderID); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return utils.ErrIdentityProviderNotFound
			}
			return err
		}
		var idp models.IdentityProvider
		if err := tx.Where("org_id = ? AND id = ?", key.OUID, key.IdentityProviderID).Take(&idp).Error; err != nil {
			return err
		}
		if idp.Config.RegistrationEndpoint != key.RegisteredAt {
			return fmt.Errorf("%w: the identity provider's registration endpoint changed while the client was registered; try again", httpx.ErrConflict)
		}
		secretID, err := r.secrets.putCredential(tx, credentialSlot{org: key.OUID, kind: oauth2KeySecretOwner, handle: key.ID.String()}, key.ID, nil, key.RegistrationToken)
		if err != nil {
			return err
		}
		key.RegistrationTokenRef = secretID
		return tx.Create(key).Error
	})
	if dberr.IsDuplicateKey(err) {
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

func (r *oauth2KeyRepository) SetRegistration(ctx context.Context, key *models.OAuth2Key) error {
	err := WithCredentialStaging(ctx, r.db, func(ctx context.Context, tx *gorm.DB) error {
		tx = tx.WithContext(ctx)
		stored, err := lockOAuth2Key(tx, key.OUID, key.ID)
		if err != nil {
			return err
		}
		return r.setRegistration(tx, key, stored)
	})
	if err != nil {
		return fmt.Errorf("failed to update the registration of OAuth2 key %q: %w", key.Handle, err)
	}
	return nil
}

func (r *oauth2KeyRepository) ClearRegistration(ctx context.Context, key *models.OAuth2Key, rejected string) (string, bool, error) {
	current, cleared := "", false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		stored, err := lockOAuth2Key(tx, key.OUID, key.ID)
		if err != nil {
			return err
		}
		if current, err = r.secrets.Get(tx, stored.RegistrationTokenRef); err != nil {
			return err
		}
		if current != rejected {
			return nil
		}
		current, cleared = "", true
		key.RegistrationToken = ""
		return r.setRegistration(tx, key, stored)
	})
	if err != nil {
		return "", false, fmt.Errorf("failed to clear the registration of OAuth2 key %q: %w", key.Handle, err)
	}
	return current, cleared, nil
}

// lockOAuth2Key locks the key's row for the rest of tx and reads it, so two requests replacing its
// registration token, or one replacing it while another deletes the key, take turns: neither acts
// on a token reference the other has just changed.
func lockOAuth2Key(tx *gorm.DB, ouID string, id uuid.UUID) (*models.OAuth2Key, error) {
	err := dbx.LockRow(tx, "oauth2_keys", "id", "org_id = ? AND id = ?", ouID, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, utils.ErrOAuth2KeyNotFound
	}
	if err != nil {
		return nil, err
	}
	var stored models.OAuth2Key
	if err := tx.Where("org_id = ? AND id = ?", ouID, id).Take(&stored).Error; err != nil {
		return nil, err
	}
	return &stored, nil
}

// setRegistration writes key's registration onto stored, the key's locked row.
func (r *oauth2KeyRepository) setRegistration(tx *gorm.DB, key, stored *models.OAuth2Key) error {
	secretID, err := r.secrets.putCredential(tx, credentialSlot{org: key.OUID, kind: oauth2KeySecretOwner, handle: key.ID.String()}, key.ID, stored.RegistrationTokenRef, key.RegistrationToken)
	if err != nil {
		return err
	}
	key.RegistrationTokenRef, key.UpdatedAt = secretID, dbx.Now()
	if err := tx.Model(&models.OAuth2Key{}).Where("org_id = ? AND id = ?", key.OUID, key.ID).
		Select("config", "registration_token_ref", "updated_at").UpdateColumns(key).Error; err != nil {
		return err
	}
	if secretID == nil {
		// After the row: its foreign key referred to the secret.
		return ReleaseSecret(tx, stored.RegistrationTokenRef)
	}
	return nil
}

func (r *oauth2KeyRepository) Delete(ctx context.Context, ouID string, id uuid.UUID) error {
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		key, err := lockOAuth2Key(tx, ouID, id)
		if err != nil {
			return err
		}
		if err := tx.Where("org_id = ? AND id = ?", ouID, id).Delete(&models.OAuth2Key{}).Error; err != nil {
			return err
		}
		// After the row: the key's foreign key refers to the secret.
		return ReleaseSecret(tx, key.RegistrationTokenRef)
	})
	if err != nil {
		return fmt.Errorf("failed to delete OAuth2 key %s: %w", id, err)
	}
	return nil
}
