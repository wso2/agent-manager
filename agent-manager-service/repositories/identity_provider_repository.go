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
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dberr"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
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

// identityProviderSecretOwner is the secrets.owner_kind of an identity provider's provisioning credential.
const identityProviderSecretOwner = "identity_provider"

// IdentityProviderRepository persists an organization's identity providers. Reads leave Credential empty
// except GetWithSecret, so a credential is only in memory where a driver is built from it.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg repomocks -out repomocks/identity_provider_repository_mock.go . IdentityProviderRepository:IdentityProviderRepositoryMock
type IdentityProviderRepository interface {
	// List returns a page of the organization's identity providers ordered by display name, and how
	// many there are in all.
	List(ctx context.Context, ouID string, page Page) ([]models.IdentityProvider, int64, error)
	// GetByHandle returns the identity provider with the given handle, or utils.ErrIdentityProviderNotFound.
	GetByHandle(ctx context.Context, ouID, handle string) (*models.IdentityProvider, error)
	// GetWithSecret is GetByHandle with Credential loaded.
	GetWithSecret(ctx context.Context, ouID, handle string) (*models.IdentityProvider, error)
	// Create stores a new identity provider and its Credential, if any. A taken handle is
	// utils.ErrIdentityProviderHandleTaken.
	Create(ctx context.Context, idp *models.IdentityProvider) error
	// Update writes idp's mutable fields; the handle and type are fixed at creation. A non-empty
	// Credential replaces the stored one; an empty one keeps it. Refused with httpx.ErrConflict
	// when the row changed since idp was read (idp.UpdatedAt is the revision read).
	Update(ctx context.Context, idp *models.IdentityProvider) error
	// Delete removes the identity provider and its credential, or returns utils.ErrIdentityProviderNotFound.
	Delete(ctx context.Context, ouID string, id uuid.UUID) error
	// IssuerInUse reports whether any agent of the organization has an identity from the issuer.
	IssuerInUse(ctx context.Context, ouID, issuer string) (bool, error)
}

// TrustedIssuers lists the organization's identity providers that have an issuer, by display name: the
// issuers a gateway can be configured to trust.
func TrustedIssuers(ctx context.Context, repo IdentityProviderRepository, ouID string) ([]models.IdentityProvider, error) {
	idps, _, err := repo.List(ctx, ouID, Page{})
	if err != nil {
		return nil, err
	}
	trusted := idps[:0]
	for _, idp := range idps {
		if idp.Config.Issuer != "" {
			trusted = append(trusted, idp)
		}
	}
	return trusted, nil
}

type identityProviderRepository struct {
	db      *gorm.DB
	secrets *SecretStore
}

// NewIdentityProviderRepository creates an IdentityProviderRepository.
func NewIdentityProviderRepository(db *gorm.DB, secrets *SecretStore) IdentityProviderRepository {
	return &identityProviderRepository{db: db, secrets: secrets}
}

func (r *identityProviderRepository) List(ctx context.Context, ouID string, page Page) ([]models.IdentityProvider, int64, error) {
	query := r.db.WithContext(ctx).Model(&models.IdentityProvider{}).Where("org_id = ?", ouID)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count identity providers: %w", err)
	}
	idps := []models.IdentityProvider{}
	if err := page.apply(query.Order("display_name, handle")).Find(&idps).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to list identity providers: %w", err)
	}
	return idps, total, nil
}

func (r *identityProviderRepository) GetByHandle(ctx context.Context, ouID, handle string) (*models.IdentityProvider, error) {
	var idp models.IdentityProvider
	err := r.db.WithContext(ctx).Where("org_id = ? AND handle = ?", ouID, handle).Take(&idp).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, utils.ErrIdentityProviderNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get identity provider %q: %w", handle, err)
	}
	return &idp, nil
}

// getWithSecretAttempts bounds how often GetWithSecret rereads an identity provider that keeps
// changing under it.
const getWithSecretAttempts = 3

// GetWithSecret reads an identity provider and its credential as one revision. An update that
// commits between the two reads would pair one revision's endpoints with the other's credential,
// so the identity provider is read again after the credential, and the pair reread until they agree.
func (r *identityProviderRepository) GetWithSecret(ctx context.Context, ouID, handle string) (*models.IdentityProvider, error) {
	for range getWithSecretAttempts {
		idp, err := r.GetByHandle(ctx, ouID, handle)
		if err != nil {
			return nil, err
		}
		secret, err := r.secrets.Get(r.db.WithContext(ctx), idp.CredentialRef)
		if err != nil {
			return nil, fmt.Errorf("read identity provider credential: %w", err)
		}
		again, err := r.GetByHandle(ctx, ouID, handle)
		if err != nil {
			return nil, err
		}
		// The same row at the same revision: a row deleted and recreated with the handle is another one.
		if again.ID == idp.ID && again.UpdatedAt.Equal(idp.UpdatedAt) {
			idp.Credential = secret
			return idp, nil
		}
	}
	return nil, fmt.Errorf("read identity provider %q: it changed on every one of %d reads", handle, getWithSecretAttempts)
}

func (r *identityProviderRepository) Create(ctx context.Context, idp *models.IdentityProvider) error {
	now := dbx.Now()
	idp.CreatedAt, idp.UpdatedAt = now, now
	if idp.ID == uuid.Nil {
		idp.ID = NewID()
	}
	err := WithCredentialStaging(ctx, r.db, func(ctx context.Context, tx *gorm.DB) error {
		tx = tx.WithContext(ctx)
		if _, err := EnsureOrg(ctx, tx, idp.OUID); err != nil {
			return err
		}
		secretID, err := r.secrets.putCredential(tx, credentialSlot{org: idp.OUID, kind: identityProviderSecretOwner, handle: idp.ID.String()}, idp.ID, nil, idp.Credential)
		if err != nil {
			return err
		}
		idp.CredentialRef = secretID
		if err := guardSoleAgentIDProvider(tx, idp); err != nil {
			return err
		}
		return tx.Create(idp).Error
	})
	if dberr.IsDuplicateKey(err) {
		return utils.ErrIdentityProviderHandleTaken
	}
	var refusal *utils.RefusalError
	if errors.As(err, &refusal) {
		return refusal
	}
	if err != nil {
		return fmt.Errorf("failed to create identity provider %q: %w", idp.Handle, err)
	}
	return nil
}

func (r *identityProviderRepository) Update(ctx context.Context, original *models.IdentityProvider) error {
	// Each retry starts from the caller's revision. Publish changes only after commit.
	var updated models.IdentityProvider
	err := WithCredentialStaging(ctx, r.db, func(ctx context.Context, tx *gorm.DB) error {
		updated = *original
		idp := &updated
		tx = tx.WithContext(ctx)
		if err := dbx.LockRow(tx, "identity_providers", "handle", "org_id = ? AND id = ?", idp.OUID, idp.ID); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return utils.ErrIdentityProviderNotFound
			}
			return err
		}
		var locked models.IdentityProvider
		if err := tx.Where("org_id = ? AND id = ?", idp.OUID, idp.ID).Take(&locked).Error; err != nil {
			return err
		}
		// The caller read idp before this transaction; without this check its stale fields or secret
		// could undo a write made in between.
		if !locked.UpdatedAt.Equal(idp.UpdatedAt) {
			return fmt.Errorf("%w: identity provider changed; reload it before saving", httpx.ErrConflict)
		}
		// Most drivers address a key's client through the registration endpoint, so moving it would
		// send existing keys' reads, updates and deletes to another server. Checked under the row lock,
		// with the keys that exist now.
		if locked.Config.RegistrationEndpoint != idp.Config.RegistrationEndpoint {
			var keys int64
			if err := tx.Model(&models.OAuth2Key{}).Where("identity_provider_id = ?", idp.ID).Count(&keys).Error; err != nil {
				return err
			}
			if keys > 0 {
				return utils.ErrIdentityProviderRegistrationInUse
			}
		}
		// Under the row lock, against what is stored now: the service checked an earlier read.
		if err := guardAgentIDSettings(tx, idp.OUID, locked.Config, &idp.Config); err != nil {
			return err
		}
		if err := guardSoleAgentIDProvider(tx, idp); err != nil {
			return err
		}
		idp.CredentialRef = locked.CredentialRef
		if idp.Credential != "" {
			secretID, err := r.secrets.putCredential(tx, credentialSlot{org: idp.OUID, kind: identityProviderSecretOwner, handle: idp.ID.String()}, idp.ID, locked.CredentialRef, idp.Credential)
			if err != nil {
				return err
			}
			idp.CredentialRef = secretID
		}
		// Advance the revision even for two writes in one clock tick, so the check above stays sound.
		idp.UpdatedAt = dbx.Now()
		if !idp.UpdatedAt.After(locked.UpdatedAt) {
			idp.UpdatedAt = locked.UpdatedAt.Add(time.Microsecond)
		}
		// handle and type are fixed at creation and deliberately not written.
		return tx.Model(&models.IdentityProvider{}).Where("org_id = ? AND id = ?", idp.OUID, idp.ID).
			Select("display_name", "description", "config", "credential_ref", "updated_by", "updated_at").
			UpdateColumns(idp).Error
	})
	var refusal *utils.RefusalError
	if errors.As(err, &refusal) {
		return refusal
	}
	if err != nil {
		return fmt.Errorf("failed to update identity provider %q: %w", original.Handle, err)
	}
	original.UpdatedAt, original.CredentialRef = updated.UpdatedAt, updated.CredentialRef
	return nil
}

func (r *identityProviderRepository) Delete(ctx context.Context, ouID string, id uuid.UUID) error {
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Locked before it is read, as in Update, so the AgentID settings checked below are the current ones.
		if err := dbx.LockRow(tx, "identity_providers", "handle", "org_id = ? AND id = ?", ouID, id); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return utils.ErrIdentityProviderNotFound
			}
			return err
		}
		var idp models.IdentityProvider
		err := tx.Where("org_id = ? AND id = ?", ouID, id).Take(&idp).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return utils.ErrIdentityProviderNotFound
		}
		if err != nil {
			return err
		}
		if err := guardAgentIDSettings(tx, ouID, idp.Config, nil); err != nil {
			return err
		}
		deleted := tx.Where("org_id = ? AND id = ?", ouID, id).Delete(&models.IdentityProvider{})
		if err := deleted.Error; err != nil {
			if dberr.IsForeignKeyViolation(err) {
				return utils.ErrIdentityProviderHasOAuth2Keys
			}
			return err
		}
		// Another request deleted it after the read above.
		if deleted.RowsAffected == 0 {
			return utils.ErrIdentityProviderNotFound
		}
		// After the row: the identity provider's foreign key refers to the secret.
		return ReleaseSecret(tx, idp.CredentialRef)
	})
	var refusal *utils.RefusalError
	if errors.As(err, &refusal) {
		return refusal
	}
	if err != nil {
		return fmt.Errorf("failed to delete identity provider %s: %w", id, err)
	}
	return nil
}

func (r *identityProviderRepository) IssuerInUse(ctx context.Context, ouID, issuer string) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&models.AgentIdentityRow{}).
		Where("org_id = ? AND issuer = ?", ouID, issuer).Limit(1).Count(&count).Error
	if err != nil {
		return false, fmt.Errorf("failed to check whether agents use an identity issuer: %w", err)
	}
	return count > 0, nil
}
