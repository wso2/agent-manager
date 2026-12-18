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
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/coreext"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// llmProviderSecretOwner is the owner_kind of a provider's credentials.
const llmProviderSecretOwner = modkit.ResourceLLMProvider

// LLMProviderInput is what a create or update stores of a provider. An
// endpoint's auth Value is a new credential; a nil Value keeps the one the
// endpoint has, and an empty one removes it.
type LLMProviderInput struct {
	Handle         string
	DisplayName    string
	Description    string
	Template       string
	Upstream       models.LLMProviderUpstream
	ModelProviders json.RawMessage
	OpenAPI        string
	CreatedBy      string
	// ExpectedUpdatedAt, when set, is the revision the update was built from: Update refuses with
	// utils.ErrStaleUpdate when the stored provider has changed since. Zero applies the update as given.
	ExpectedUpdatedAt time.Time
}

// LLMProviderRepository stores an organization's LLM providers. Their
// credentials are secrets the provider owns; modules learn of every change
// through the provider events, raised in the change's transaction.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg repomocks -out repomocks/llm_provider_repository_mock.go . LLMProviderRepository:LLMProviderRepositoryMock
type LLMProviderRepository interface {
	// List lists the organization's providers, oldest first.
	List(ctx context.Context, ouID string) ([]*models.LLMProviderResponse, error)
	// Get is utils.ErrLLMProviderNotFound when the organization has no provider with the handle.
	Get(ctx context.Context, ouID, handle string) (*models.LLMProviderResponse, error)
	// Create is utils.ErrLLMProviderExists when the handle is taken.
	Create(ctx context.Context, ouID string, in LLMProviderInput) (*models.LLMProviderResponse, error)
	// Update replaces everything but the handle and the creator.
	Update(ctx context.Context, ouID string, in LLMProviderInput) (*models.LLMProviderResponse, error)
	// Delete runs the modules' delete hooks, which may refuse it, and deletes the provider with its credentials.
	Delete(ctx context.Context, ouID, handle string) error

	// The Tx functions run in tx and never open a connection, so a caller can make them part of its own
	// transaction. The organization must already exist. A Tx function that fails may leave part of its writes in
	// tx: the caller rolls tx back, or runs the call in a savepoint of its own, unless the error is a create's
	// handle-taken error, which writes nothing.

	// LockTx locks the provider's row until tx ends and returns it.
	LockTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, handle string) (*models.LLMProvider, error)
	// CreateTx is Create, in tx. A lost race on the handle writes nothing, credentials included.
	CreateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in LLMProviderInput) (*models.LLMProviderResponse, error)
	// UpdateTx is Update, in tx; it locks the row first.
	UpdateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in LLMProviderInput) (*models.LLMProviderResponse, error)
}

type llmProviderRepo struct {
	db      *gorm.DB
	secrets *SecretStore
}

// NewLLMProviderRepo returns the provider repository on db, keeping credentials in secrets.
func NewLLMProviderRepo(db *gorm.DB, secrets *SecretStore) LLMProviderRepository {
	return &llmProviderRepo{db: db, secrets: secrets}
}

// llmProviderResponse reads a stored provider.
func llmProviderResponse(p *models.LLMProvider) (*models.LLMProviderResponse, error) {
	out := &models.LLMProviderResponse{
		UUID: p.ID.String(), OrgID: p.OrgID.String(), Handle: p.Handle, DisplayName: p.DisplayName,
		Description: deref(p.Description), Template: p.TemplateHandle, OpenAPI: deref(p.OpenAPI),
		CreatedBy: deref(p.CreatedBy), CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
	if err := json.Unmarshal(p.Upstream, &out.Upstream); err != nil {
		return nil, fmt.Errorf("LLM provider %q has an unreadable upstream: %w", p.Handle, err)
	}
	if len(p.ModelProviders) > 0 && string(p.ModelProviders) != "null" {
		out.ModelProviders = p.ModelProviders
	}
	return out, nil
}

// llmProviderObject is a provider as module hooks and events see it.
func llmProviderObject(p *models.LLMProviderResponse) (map[string]any, error) {
	raw, err := json.Marshal(LLMProviderForModules(p))
	if err != nil {
		return nil, err
	}
	var out map[string]any
	return out, json.Unmarshal(raw, &out)
}

// LLMProviderForModules is a provider as modkit describes it: its credentials
// by reference only.
func LLMProviderForModules(p *models.LLMProviderResponse) modkit.LLMProvider {
	endpoint := func(name string, e *models.LLMProviderEndpoint) *modkit.Upstream {
		if e == nil {
			return nil
		}
		u := &modkit.Upstream{URL: e.URL, Ref: e.Ref, APIVersion: e.APIVersion}
		if a := e.Auth; a != nil {
			u.AuthType, u.AuthHeader = a.Type, a.Header
			if a.SecretID != nil {
				u.Credential = modkit.CredentialRef{OrgID: p.OrgID, Kind: modkit.ResourceLLMProvider, ID: p.UUID, Endpoint: name}
			}
		}
		return u
	}
	return modkit.LLMProvider{
		ID: p.UUID, Handle: p.Handle, DisplayName: p.DisplayName, Description: p.Description, Template: p.Template,
		Main: endpoint(endpointMain, p.Upstream.Main), Sandbox: endpoint(endpointSandbox, p.Upstream.Sandbox),
		ModelProviders: p.ModelProviders, OpenAPI: p.OpenAPI, UpdatedAt: p.UpdatedAt,
	}
}

// A provider's endpoints, as CredentialRef.Endpoint names them.
const (
	endpointMain    = "main"
	endpointSandbox = "sandbox"
)

// endpointOf is the provider's endpoint name, or nil.
func endpointOf(u *models.LLMProviderUpstream, name string) *models.LLMProviderEndpoint {
	switch name {
	case endpointMain:
		return u.Main
	case endpointSandbox:
		return u.Sandbox
	}
	return nil
}

func secretIDOf(e *models.LLMProviderEndpoint) *uuid.UUID {
	if e == nil || e.Auth == nil {
		return nil
	}
	return e.Auth.SecretID
}

func (r *llmProviderRepo) row(ctx context.Context, db *gorm.DB, orgID uuid.UUID, handle string) (*models.LLMProvider, error) {
	var p models.LLMProvider
	err := db.WithContext(ctx).Where("org_id = ? AND handle = ?", orgID, handle).First(&p).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, utils.ErrLLMProviderNotFound
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *llmProviderRepo) List(ctx context.Context, ouID string) ([]*models.LLMProviderResponse, error) {
	orgID, err := EnsureOrg(ctx, r.db, ouID)
	if err != nil {
		return nil, err
	}
	var rows []models.LLMProvider
	if err := r.db.WithContext(ctx).Where("org_id = ?", orgID).Order("created_at, id").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]*models.LLMProviderResponse, 0, len(rows))
	for i := range rows {
		p, err := llmProviderResponse(&rows[i])
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

func (r *llmProviderRepo) Get(ctx context.Context, ouID, handle string) (*models.LLMProviderResponse, error) {
	orgID, err := EnsureOrg(ctx, r.db, ouID)
	if err != nil {
		return nil, err
	}
	p, err := r.row(ctx, r.db, orgID, handle)
	if err != nil {
		return nil, err
	}
	return llmProviderResponse(p)
}

// sealCredentials stores the new credentials of up, owned by the provider id, and releases those it drops. old is
// the upstream as stored before, or nil on a create.
func (r *llmProviderRepo) sealCredentials(tx *gorm.DB, orgID, id uuid.UUID, handle string, up *models.LLMProviderUpstream, old *models.LLMProviderUpstream) error {
	for _, name := range []string{endpointMain, endpointSandbox} {
		e := endpointOf(up, name)
		var current *uuid.UUID
		if old != nil {
			current = secretIDOf(endpointOf(old, name))
		}
		keep := (*uuid.UUID)(nil)
		if e != nil && e.Auth != nil && e.Auth.Type != authTypeNone {
			switch v := e.Auth.Value; {
			case v == nil:
				keep = current
			case *v != "":
				if r.secrets == nil {
					return ErrNoSecretStore
				}
				secretID, err := r.secrets.putCredential(tx, credentialSlot{org: orgID.String(), kind: llmProviderSecretOwner, handle: handle, field: name}, id, current, *v)
				if err != nil {
					return fmt.Errorf("failed to store the %s credential: %w", name, err)
				}
				keep = secretID
			}
			e.Auth.SecretID = keep
		}
		if current != nil && (keep == nil || *keep != *current) {
			if err := ReleaseSecret(tx, current); err != nil {
				return err
			}
		}
	}
	return nil
}

// authTypeNone is an endpoint that takes no credential.
const authTypeNone = "none"

func (r *llmProviderRepo) Create(ctx context.Context, ouID string, in LLMProviderInput) (*models.LLMProviderResponse, error) {
	orgID, err := EnsureOrg(ctx, r.db, ouID)
	if err != nil {
		return nil, err
	}
	var out *models.LLMProviderResponse
	err = WithCredentialStaging(ctx, r.db, func(ctx context.Context, tx *gorm.DB) error {
		var err error
		out, err = r.CreateTx(ctx, tx, orgID, in)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (r *llmProviderRepo) CreateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in LLMProviderInput) (*models.LLMProviderResponse, error) {
	tx = tx.WithContext(ctx)
	now := dbx.Now()
	p := models.LLMProvider{
		ID: NewID(), OrgID: orgID, Handle: in.Handle, DisplayName: in.DisplayName, Description: optional(in.Description),
		TemplateHandle: in.Template, ModelProviders: in.ModelProviders, OpenAPI: optional(in.OpenAPI),
		CreatedBy: optional(in.CreatedBy), CreatedAt: now, UpdatedAt: now, Upstream: json.RawMessage("{}"),
	}
	// The row goes in first and the credentials after it, so a create that loses to an existing handle stores no
	// secret: the caller may carry on and commit its transaction.
	inserted, err := dbx.InsertIfAbsent(tx, &p)
	if err != nil {
		return nil, err
	}
	if !inserted {
		return nil, utils.ErrLLMProviderExists
	}
	up := in.Upstream
	if err := r.sealCredentials(tx, orgID, p.ID, p.Handle, &up, nil); err != nil {
		return nil, err
	}
	if p.Upstream, err = json.Marshal(up); err != nil {
		return nil, err
	}
	if err := tx.Model(&models.LLMProvider{}).Where("id = ?", p.ID).UpdateColumn("upstream", p.Upstream).Error; err != nil {
		return nil, err
	}
	out, err := llmProviderResponse(&p)
	if err != nil {
		return nil, err
	}
	if err := r.emit(ctx, tx, modkit.EventLLMProviderCreated, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *llmProviderRepo) Update(ctx context.Context, ouID string, in LLMProviderInput) (*models.LLMProviderResponse, error) {
	orgID, err := EnsureOrg(ctx, r.db, ouID)
	if err != nil {
		return nil, err
	}
	var out *models.LLMProviderResponse
	err = WithCredentialStaging(ctx, r.db, func(ctx context.Context, tx *gorm.DB) error {
		var err error
		out, err = r.UpdateTx(ctx, tx, orgID, in)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (r *llmProviderRepo) LockTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, handle string) (*models.LLMProvider, error) {
	err := dbx.LockRow(tx.WithContext(ctx), models.LLMProvider{}.TableName(), "updated_at", "org_id = ? AND handle = ?", orgID, handle)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, utils.ErrLLMProviderNotFound
	}
	if err != nil {
		return nil, err
	}
	return r.row(ctx, tx, orgID, handle)
}

func (r *llmProviderRepo) UpdateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in LLMProviderInput) (*models.LLMProviderResponse, error) {
	tx = tx.WithContext(ctx)
	// Locked first, so concurrent updates replace the credentials one after the other.
	p, err := r.LockTx(ctx, tx, orgID, in.Handle)
	if err != nil {
		return nil, err
	}
	if !in.ExpectedUpdatedAt.IsZero() && !p.UpdatedAt.Equal(in.ExpectedUpdatedAt) {
		return nil, utils.ErrStaleUpdate
	}
	stored, err := llmProviderResponse(p)
	if err != nil {
		return nil, err
	}
	if err := guardManagedUpdate(ctx, tx, models.ManagedKindLLMProvider, p.ID, func() []string {
		return providerChanges(p, stored, in)
	}); err != nil {
		return nil, err
	}
	up := in.Upstream
	if err := r.sealCredentials(tx, orgID, p.ID, p.Handle, &up, &stored.Upstream); err != nil {
		return nil, err
	}
	if p.Upstream, err = json.Marshal(up); err != nil {
		return nil, err
	}
	p.DisplayName, p.Description, p.TemplateHandle = in.DisplayName, optional(in.Description), in.Template
	p.ModelProviders, p.OpenAPI, p.UpdatedAt = in.ModelProviders, optional(in.OpenAPI), dbx.Now()
	if err := tx.Model(&models.LLMProvider{}).Where("id = ?", p.ID).
		Select("display_name", "description", "template_handle", "upstream", "model_providers", "openapi", "updated_at").
		Updates(p).Error; err != nil {
		return nil, err
	}
	out, err := llmProviderResponse(p)
	if err != nil {
		return nil, err
	}
	if err := r.emit(ctx, tx, modkit.EventLLMProviderUpdated, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *llmProviderRepo) Delete(ctx context.Context, ouID, handle string) error {
	orgID, err := EnsureOrg(ctx, r.db, ouID)
	if err != nil {
		return err
	}
	p, err := r.row(ctx, r.db, orgID, handle)
	if err != nil {
		return err
	}
	stored, err := llmProviderResponse(p)
	if err != nil {
		return err
	}
	object, err := llmProviderObject(stored)
	if err != nil {
		return err
	}
	op := coreext.Begin(ctx, modkit.ResourceLLMProvider)
	req := modkit.HookRequest{Action: modkit.ActionDelete, OrgID: stored.OrgID, ID: stored.UUID, Object: object}
	// Modules may refuse the delete while they still use the provider.
	if err := op.Run(ctx, nil, modkit.Validate, req); err != nil {
		return err
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Locked before the modules' hooks run, as every write of the row locks it first, so the hooks' writes
		// of module rows never wait while holding what another write of this provider is waiting for.
		locked, err := r.LockTx(ctx, tx, orgID, handle)
		if err != nil {
			return err
		}
		// A provider deleted and recreated under the handle since the read above is another provider.
		if locked.ID != p.ID {
			return utils.ErrLLMProviderNotFound
		}
		if err := guardManagedDelete(ctx, tx, models.ManagedKindLLMProvider, p.ID); err != nil {
			return err
		}
		// A Model locks the providers it targets before it writes, so one written since the read above is seen.
		using, err := modelsTargeting(tx, orgID, p.ID)
		if err != nil {
			return err
		}
		if len(using) > 0 {
			return &LLMProviderUsedByModelsError{Provider: handle, Models: using}
		}
		// What the delete removes is the row as locked: an update since the read above may have changed it.
		if stored, err = llmProviderResponse(locked); err != nil {
			return err
		}
		if object, err = llmProviderObject(stored); err != nil {
			return err
		}
		req.Object = object
		// A module that cannot remove its rows of the provider rolls the delete back.
		if err := op.Run(ctx, tx, modkit.Finalize, req); err != nil {
			return err
		}
		res := tx.Delete(&models.LLMProvider{}, "id = ?", p.ID)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return utils.ErrLLMProviderNotFound
		}
		for _, e := range []*models.LLMProviderEndpoint{stored.Upstream.Main, stored.Upstream.Sandbox} {
			if err := ReleaseSecret(tx, secretIDOf(e)); err != nil {
				return err
			}
		}
		return emit(ctx, op, tx, modkit.EventLLMProviderDeleted, stored.OrgID, stored.Handle, object)
	})
}

// emit raises a provider event in tx.
func (r *llmProviderRepo) emit(ctx context.Context, tx *gorm.DB, eventType string, p *models.LLMProviderResponse) error {
	object, err := llmProviderObject(p)
	if err != nil {
		return err
	}
	if err := addManaged(ctx, tx, models.ManagedKindLLMProvider, p.UUID, object); err != nil {
		return err
	}
	return emit(ctx, coreext.Begin(ctx, modkit.ResourceLLMProvider), tx, eventType, p.OrgID, p.Handle, object)
}

// llmProviderCredential reads the credential of a provider's endpoint: utils.ErrLLMProviderNotFound when the
// organization has no such provider, modkit.ErrNotFound when the endpoint has no credential.
func llmProviderCredential(ctx context.Context, db *gorm.DB, secrets *SecretStore, orgID, id uuid.UUID, endpoint string) (*models.LLMProviderResponse, string, error) {
	var p models.LLMProvider
	err := db.WithContext(ctx).Where("org_id = ? AND id = ?", orgID, id).First(&p).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, "", utils.ErrLLMProviderNotFound
	}
	if err != nil {
		return nil, "", err
	}
	stored, err := llmProviderResponse(&p)
	if err != nil {
		return nil, "", err
	}
	secretID := secretIDOf(endpointOf(&stored.Upstream, endpoint))
	if secretID == nil {
		return stored, "", modkit.ErrNotFound
	}
	if secrets == nil {
		return stored, "", ErrNoSecretStore
	}
	value, err := secrets.Get(db.WithContext(ctx), secretID)
	return stored, value, err
}

// llmProviderSecretID is the id of the secret holding the provider's endpoint credential, nil when it has none. A
// provider the organization does not have is modkit.ErrNotFound.
func llmProviderSecretID(ctx context.Context, db *gorm.DB, orgID, id uuid.UUID, endpoint string) (*uuid.UUID, error) {
	var p models.LLMProvider
	err := db.WithContext(ctx).Where("org_id = ? AND id = ?", orgID, id).First(&p).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, modkit.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	stored, err := llmProviderResponse(&p)
	if err != nil {
		return nil, err
	}
	return secretIDOf(endpointOf(&stored.Upstream, endpoint)), nil
}

// providerChanges names the locked fields in changes against the stored provider.
func providerChanges(p *models.LLMProvider, stored *models.LLMProviderResponse, in LLMProviderInput) []string {
	var fields []string
	if in.DisplayName != p.DisplayName {
		fields = append(fields, "displayName")
	}
	if in.Template != p.TemplateHandle {
		fields = append(fields, "template")
	}
	if endpointChanged(stored.Upstream.Main, in.Upstream.Main) || endpointChanged(stored.Upstream.Sandbox, in.Upstream.Sandbox) {
		fields = append(fields, "upstream")
	}
	if !jsonEqual(in.ModelProviders, p.ModelProviders) {
		fields = append(fields, "modelProviders")
	}
	if in.OpenAPI != deref(p.OpenAPI) {
		fields = append(fields, "openapi")
	}
	return fields
}

// endpointChanged reports an endpoint whose address or auth differs, or that sends a credential: a value sent is
// a new credential.
func endpointChanged(stored, in *models.LLMProviderEndpoint) bool {
	if stored == nil || in == nil {
		return (stored == nil) != (in == nil)
	}
	if stored.URL != in.URL || stored.Ref != in.Ref || stored.APIVersion != in.APIVersion || (stored.Auth == nil) != (in.Auth == nil) {
		return true
	}
	if in.Auth == nil {
		return false
	}
	return stored.Auth.Type != in.Auth.Type || stored.Auth.Header != in.Auth.Header || in.Auth.Value != nil
}
