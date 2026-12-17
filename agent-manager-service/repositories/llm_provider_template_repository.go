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
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/coreext"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// LLMProviderTemplateInput is what a create or update stores of a template.
type LLMProviderTemplateInput struct {
	Handle      string
	DisplayName string
	Description string
	Metadata    *models.LLMProviderTemplateMetadata
	CreatedBy   string
}

// LLMProviderTemplateRepository stores an organization's own LLM provider
// templates. The built-in ones are not stored: callers merge them in.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg repomocks -out repomocks/llm_provider_template_repository_mock.go . LLMProviderTemplateRepository:LLMProviderTemplateRepositoryMock
type LLMProviderTemplateRepository interface {
	// List lists the organization's templates, oldest first.
	List(ctx context.Context, ouID string) ([]*models.LLMProviderTemplateResponse, error)
	// Get is utils.ErrLLMProviderTemplateNotFound when the organization has no template with the handle.
	Get(ctx context.Context, ouID, handle string) (*models.LLMProviderTemplateResponse, error)
	// Create is utils.ErrLLMProviderTemplateExists when the handle is taken.
	Create(ctx context.Context, ouID string, in LLMProviderTemplateInput) (*models.LLMProviderTemplateResponse, error)
	// Update replaces the template's display name, description and metadata.
	Update(ctx context.Context, ouID string, in LLMProviderTemplateInput) (*models.LLMProviderTemplateResponse, error)
	// Delete runs the modules' delete hooks, which may refuse it, and deletes the template.
	Delete(ctx context.Context, ouID, handle string) error

	// The Tx functions run in tx and never open a connection, so a caller can make them part of its own
	// transaction. The organization must already exist. A Tx function that fails may leave part of its writes in
	// tx: the caller rolls tx back, or runs the call in a savepoint of its own, unless the error is a create's
	// handle-taken error, which writes nothing.

	// GetTx is Get, read through tx.
	GetTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, handle string) (*models.LLMProviderTemplateResponse, error)
	// LockTx locks the template's row until tx ends and returns it.
	LockTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, handle string) (*models.LLMProviderTemplate, error)
	// CreateTx is Create, in tx.
	CreateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in LLMProviderTemplateInput) (*models.LLMProviderTemplateResponse, error)
	// UpdateTx is Update, in tx; it locks the row first.
	UpdateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in LLMProviderTemplateInput) (*models.LLMProviderTemplateResponse, error)
}

type llmProviderTemplateRepo struct{ db *gorm.DB }

// NewLLMProviderTemplateRepo returns the template repository on db.
func NewLLMProviderTemplateRepo(db *gorm.DB) LLMProviderTemplateRepository {
	return &llmProviderTemplateRepo{db: db}
}

// LLMProviderTemplateResponse is the stored template as the API reports it.
func LLMProviderTemplateResponse(t *models.LLMProviderTemplate) (*models.LLMProviderTemplateResponse, error) {
	return templateResponse(t)
}

func templateResponse(t *models.LLMProviderTemplate) (*models.LLMProviderTemplateResponse, error) {
	out := &models.LLMProviderTemplateResponse{
		UUID: t.ID.String(), Handle: t.Handle, DisplayName: t.DisplayName,
		Description: deref(t.Description), CreatedBy: deref(t.CreatedBy),
		CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
	}
	if len(t.Metadata) > 0 && string(t.Metadata) != "null" {
		out.Metadata = &models.LLMProviderTemplateMetadata{}
		if err := json.Unmarshal(t.Metadata, out.Metadata); err != nil {
			return nil, fmt.Errorf("template %q has unreadable metadata: %w", t.Handle, err)
		}
	}
	return out, nil
}

func templateMetadata(m *models.LLMProviderTemplateMetadata) (json.RawMessage, error) {
	if m == nil {
		return nil, nil
	}
	return json.Marshal(m)
}

func (r *llmProviderTemplateRepo) row(ctx context.Context, db *gorm.DB, orgID uuid.UUID, handle string) (*models.LLMProviderTemplate, error) {
	var t models.LLMProviderTemplate
	err := db.WithContext(ctx).Where("org_id = ? AND handle = ?", orgID, handle).First(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, utils.ErrLLMProviderTemplateNotFound
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func (r *llmProviderTemplateRepo) List(ctx context.Context, ouID string) ([]*models.LLMProviderTemplateResponse, error) {
	orgID, err := EnsureOrg(ctx, r.db, ouID)
	if err != nil {
		return nil, err
	}
	var rows []models.LLMProviderTemplate
	if err := r.db.WithContext(ctx).Where("org_id = ?", orgID).Order("created_at, id").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]*models.LLMProviderTemplateResponse, 0, len(rows))
	for i := range rows {
		t, err := templateResponse(&rows[i])
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

func (r *llmProviderTemplateRepo) Get(ctx context.Context, ouID, handle string) (*models.LLMProviderTemplateResponse, error) {
	orgID, err := EnsureOrg(ctx, r.db, ouID)
	if err != nil {
		return nil, err
	}
	return r.GetTx(ctx, r.db, orgID, handle)
}

func (r *llmProviderTemplateRepo) GetTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, handle string) (*models.LLMProviderTemplateResponse, error) {
	t, err := r.row(ctx, tx, orgID, handle)
	if err != nil {
		return nil, err
	}
	return templateResponse(t)
}

func (r *llmProviderTemplateRepo) LockTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, handle string) (*models.LLMProviderTemplate, error) {
	err := dbx.LockRow(tx.WithContext(ctx), models.LLMProviderTemplate{}.TableName(), "updated_at", "org_id = ? AND handle = ?", orgID, handle)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, utils.ErrLLMProviderTemplateNotFound
	}
	if err != nil {
		return nil, err
	}
	return r.row(ctx, tx, orgID, handle)
}

func (r *llmProviderTemplateRepo) Create(ctx context.Context, ouID string, in LLMProviderTemplateInput) (*models.LLMProviderTemplateResponse, error) {
	orgID, err := EnsureOrg(ctx, r.db, ouID)
	if err != nil {
		return nil, err
	}
	var out *models.LLMProviderTemplateResponse
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		out, err = r.CreateTx(ctx, tx, orgID, in)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (r *llmProviderTemplateRepo) CreateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in LLMProviderTemplateInput) (*models.LLMProviderTemplateResponse, error) {
	metadata, err := templateMetadata(in.Metadata)
	if err != nil {
		return nil, err
	}
	now := dbx.Now()
	t := models.LLMProviderTemplate{
		ID: NewID(), OrgID: orgID, Handle: in.Handle, DisplayName: in.DisplayName,
		Description: optional(in.Description), Metadata: metadata, CreatedBy: optional(in.CreatedBy),
		CreatedAt: now, UpdatedAt: now,
	}
	inserted, err := dbx.InsertIfAbsent(tx.WithContext(ctx), &t)
	if err != nil {
		return nil, err
	}
	if !inserted {
		return nil, utils.ErrLLMProviderTemplateExists
	}
	out, err := templateResponse(&t)
	if err != nil {
		return nil, err
	}
	if err := r.emit(ctx, tx, modkit.EventLLMProviderTemplateCreated, orgID, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *llmProviderTemplateRepo) Update(ctx context.Context, ouID string, in LLMProviderTemplateInput) (*models.LLMProviderTemplateResponse, error) {
	orgID, err := EnsureOrg(ctx, r.db, ouID)
	if err != nil {
		return nil, err
	}
	var out *models.LLMProviderTemplateResponse
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		out, err = r.UpdateTx(ctx, tx, orgID, in)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (r *llmProviderTemplateRepo) UpdateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in LLMProviderTemplateInput) (*models.LLMProviderTemplateResponse, error) {
	// Locked first, so concurrent updates apply one after the other.
	t, err := r.LockTx(ctx, tx, orgID, in.Handle)
	if err != nil {
		return nil, err
	}
	if err := guardManagedUpdate(ctx, tx, models.ManagedKindLLMProviderTemplate, t.ID, func() []string {
		return templateChanges(t, in)
	}); err != nil {
		return nil, err
	}
	metadata, err := templateMetadata(in.Metadata)
	if err != nil {
		return nil, err
	}
	t.DisplayName, t.Description, t.Metadata, t.UpdatedAt = in.DisplayName, optional(in.Description), metadata, dbx.Now()
	err = tx.WithContext(ctx).Model(&models.LLMProviderTemplate{}).Where("id = ?", t.ID).
		Select("display_name", "description", "metadata", "updated_at").Updates(t).Error
	if err != nil {
		return nil, err
	}
	out, err := templateResponse(t)
	if err != nil {
		return nil, err
	}
	if err := r.emit(ctx, tx, modkit.EventLLMProviderTemplateUpdated, orgID, out); err != nil {
		return nil, err
	}
	return out, nil
}

// emit raises a template's created or updated event in tx: the template as CoreAPI returns it.
func (r *llmProviderTemplateRepo) emit(
	ctx context.Context, tx *gorm.DB, eventType string, orgID uuid.UUID, t *models.LLMProviderTemplateResponse,
) error {
	raw, err := json.Marshal(toLLMProviderTemplate(t))
	if err != nil {
		return err
	}
	var object map[string]any
	if err := json.Unmarshal(raw, &object); err != nil {
		return err
	}
	if err := addManaged(ctx, tx, models.ManagedKindLLMProviderTemplate, t.UUID, object); err != nil {
		return err
	}
	return emit(ctx, coreext.Begin(ctx, modkit.ResourceLLMProviderTemplate), tx, eventType, orgID.String(), t.Handle, object)
}

func (r *llmProviderTemplateRepo) Delete(ctx context.Context, ouID, handle string) error {
	orgID, err := EnsureOrg(ctx, r.db, ouID)
	if err != nil {
		return err
	}
	t, err := r.row(ctx, r.db, orgID, handle)
	if err != nil {
		return err
	}
	op := coreext.Begin(ctx, modkit.ResourceLLMProviderTemplate)
	req := modkit.HookRequest{
		Action: modkit.ActionDelete, OrgID: t.OrgID.String(), ID: t.ID.String(),
		Object: templateObject(t),
	}
	// Modules may refuse the delete while they still use the template.
	if err := op.Run(ctx, nil, modkit.Validate, req); err != nil {
		return err
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Locked before the modules' hooks run, as every write of the row locks it first, so the hooks' writes
		// of module rows never wait while holding what another write of this template is waiting for.
		locked, err := r.LockTx(ctx, tx, t.OrgID, t.Handle)
		if err != nil {
			return err
		}
		// A template deleted and recreated under the handle since the read above is another template; for this
		// one, the hooks get the row as locked.
		if locked.ID != t.ID {
			return utils.ErrLLMProviderTemplateNotFound
		}
		if err := guardManagedDelete(ctx, tx, models.ManagedKindLLMProviderTemplate, t.ID); err != nil {
			return err
		}
		req.Object = templateObject(locked)
		// Providers name their template by handle; one that is in use stays.
		var users []string
		if err := tx.Model(&models.LLMProvider{}).Where("org_id = ? AND template_handle = ?", t.OrgID, t.Handle).
			Order("handle").Limit(maxNamedUsers+1).Pluck("handle", &users).Error; err != nil {
			return err
		}
		if len(users) > 0 {
			return fmt.Errorf("%w: LLM providers use it (%s)", utils.ErrLLMProviderTemplateInUse, namedUsers(users))
		}
		// A module that cannot remove its rows of the template rolls the delete back.
		if err := op.Run(ctx, tx, modkit.Finalize, req); err != nil {
			return err
		}
		if err := tx.Delete(&models.LLMProviderTemplate{}, "id = ?", t.ID).Error; err != nil {
			return err
		}
		return emit(ctx, op, tx, modkit.EventLLMProviderTemplateDeleted, t.OrgID.String(), t.Handle, req.Object)
	})
}

// templateObject is the template as its delete hooks see it.
func templateObject(t *models.LLMProviderTemplate) map[string]any {
	return map[string]any{"id": t.ID.String(), "orgId": t.OrgID.String(), "handle": t.Handle, "displayName": t.DisplayName}
}

// maxNamedUsers is how many users of a resource a refused delete names.
const maxNamedUsers = 10

// namedUsers lists the users a refused delete names, saying when there are more.
func namedUsers(users []string) string {
	if len(users) > maxNamedUsers {
		return strings.Join(users[:maxNamedUsers], ", ") + " and more"
	}
	return strings.Join(users, ", ")
}

// templateChanges names the locked fields in changes against the stored template.
func templateChanges(t *models.LLMProviderTemplate, in LLMProviderTemplateInput) []string {
	var fields []string
	if in.DisplayName != t.DisplayName {
		fields = append(fields, "displayName")
	}
	if metadata, err := templateMetadata(in.Metadata); err != nil || !jsonEqual(metadata, t.Metadata) {
		fields = append(fields, "metadata")
	}
	return fields
}
