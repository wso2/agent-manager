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
	"slices"
	"sort"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/coreext"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dberr"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// ModelTargetInput is one target as a write names it: the provider by handle.
type ModelTargetInput struct {
	Provider string
	Name     string
	Alias    string
}

// ModelInput is what a create or update stores of a Model.
type ModelInput struct {
	Handle      string
	DisplayName string
	Description string
	Version     string
	ModelName   string
	// Endpoints are endpoint handles; an empty list is the built-in endpoint.
	Endpoints []string
	Targets   []ModelTargetInput
	Routing   *models.ModelRouting
	CreatedBy string
}

// ModelFilter narrows a Model listing.
type ModelFilter struct {
	// Provider keeps the Models with a target on the provider with this handle.
	Provider string
	// Endpoint keeps the Models that name the endpoint with this handle.
	Endpoint string
}

// ModelRepository stores an organization's Models. A Model's targets name core LLM providers and its endpoints
// core model endpoints, so neither can be deleted while a Model names it; modules learn of every change through
// the Model events, raised in the change's transaction.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg repomocks -out repomocks/model_repository_mock.go . ModelRepository:ModelRepositoryMock
type ModelRepository interface {
	// List lists the organization's Models, oldest first.
	List(ctx context.Context, ouID string, filter ModelFilter) ([]*models.ModelResponse, error)
	// Get is utils.ErrModelNotFound when the organization has no Model with the handle.
	Get(ctx context.Context, ouID, handle string) (*models.ModelResponse, error)
	// Resolve is the Model in as it would be stored: its providers and endpoints checked against the
	// organization's (a 400 for one that does not exist). It writes nothing.
	Resolve(ctx context.Context, ouID string, in ModelInput) (*models.ModelResponse, error)
	// Create is utils.ErrModelExists when the handle is taken, utils.ErrModelNameInUse when the modelName is.
	Create(ctx context.Context, ouID string, in ModelInput) (*models.ModelResponse, error)
	// Update replaces everything but the handle and the creator.
	Update(ctx context.Context, ouID string, in ModelInput) (*models.ModelResponse, error)
	// Delete runs the modules' delete hooks, which may refuse it, and deletes the Model.
	Delete(ctx context.Context, ouID, handle string) error
	// LockTx locks the Model's row in tx; utils.ErrModelNotFound when there is none.
	LockTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, handle string) (*models.Model, error)
	// CreateTx and UpdateTx are Create and Update in tx, for the managed path.
	CreateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in ModelInput) (*models.ModelResponse, error)
	UpdateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in ModelInput) (*models.ModelResponse, error)
}

// ModelEndpointInput is what a create or update stores of a model endpoint.
type ModelEndpointInput struct {
	Handle        string
	DisplayName   string
	Description   string
	Version       string
	Context       string
	InboundFormat string
	CreatedBy     string
}

// ModelEndpointRepository stores an organization's model endpoints. The built-in `openai` is listed first. It has
// a row only once a gateway's push imported it (CreateTx, as the managed path writes); users never write it.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg repomocks -out repomocks/model_endpoint_repository_mock.go . ModelEndpointRepository:ModelEndpointRepositoryMock
type ModelEndpointRepository interface {
	// List lists the built-in endpoint and then the organization's, oldest first, each with its Model count.
	List(ctx context.Context, ouID string) ([]*models.ModelEndpointResponse, error)
	// Get is utils.ErrModelEndpointNotFound when the organization has no endpoint with the handle.
	Get(ctx context.Context, ouID, handle string) (*models.ModelEndpointResponse, error)
	// Create is utils.ErrModelEndpointExists when the handle is taken.
	Create(ctx context.Context, ouID string, in ModelEndpointInput) (*models.ModelEndpointResponse, error)
	// Update replaces everything but the handle and the creator.
	Update(ctx context.Context, ouID string, in ModelEndpointInput) (*models.ModelEndpointResponse, error)
	// Delete is a *ModelEndpointInUseError while Models name the endpoint; otherwise it runs the modules' delete
	// hooks, which may refuse it, and deletes the endpoint.
	Delete(ctx context.Context, ouID, handle string) error
	// LockTx locks the endpoint's row in tx; utils.ErrModelEndpointNotFound when there is none.
	LockTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, handle string) (*models.ModelEndpoint, error)
	// CreateTx and UpdateTx are Create and Update in tx, for the managed path; they accept the built-in handle.
	CreateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in ModelEndpointInput) (*models.ModelEndpointResponse, error)
	UpdateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in ModelEndpointInput) (*models.ModelEndpointResponse, error)
}

// ModelEndpointInUseError refuses to delete an endpoint that Models name.
type ModelEndpointInUseError struct {
	Endpoint string
	Models   []string
}

func (e *ModelEndpointInUseError) Error() string {
	return fmt.Sprintf("model endpoint %q is used by Model(s) %s; remove it from them first", e.Endpoint, strings.Join(e.Models, ", "))
}

func (e *ModelEndpointInUseError) Unwrap() error { return utils.ErrModelEndpointInUse }

// LLMProviderUsedByModelsError refuses to delete a provider that Models target.
type LLMProviderUsedByModelsError struct {
	Provider string
	Models   []string
}

func (e *LLMProviderUsedByModelsError) Error() string {
	return fmt.Sprintf("LLM provider %q is a target of Model(s) %s; remove it from them first", e.Provider, strings.Join(e.Models, ", "))
}

func (e *LLMProviderUsedByModelsError) Unwrap() error { return utils.ErrLLMProviderUsedByModels }

type modelRepo struct {
	db *gorm.DB
}

// NewModelRepo returns the Model repository on db.
func NewModelRepo(db *gorm.DB) ModelRepository { return &modelRepo{db: db} }

// NewModelEndpointRepo returns the model endpoint repository on db.
func NewModelEndpointRepo(db *gorm.DB) ModelEndpointRepository { return &modelEndpointRepo{db: db} }

// --- Reading -------------------------------------------------------------------------------------------------------

// modelResponses reads stored Models with their targets, in the order given.
func modelResponses(ctx context.Context, db *gorm.DB, rows []models.Model) ([]*models.ModelResponse, error) {
	if len(rows) == 0 {
		return []*models.ModelResponse{}, nil
	}
	ids := make([]uuid.UUID, 0, len(rows))
	for i := range rows {
		ids = append(ids, rows[i].ID)
	}
	// Both lookups go in chunks, as a list can name more rows than SQL Server takes parameters.
	var targets []models.ModelTarget
	for _, chunk := range dbx.Chunks(ids) {
		var part []models.ModelTarget
		if err := db.WithContext(ctx).Where("model_id IN ?", chunk).Order("model_id, position").Find(&part).Error; err != nil {
			return nil, err
		}
		targets = append(targets, part...)
	}
	endpoints := map[uuid.UUID][]string{}
	for _, chunk := range dbx.Chunks(ids) {
		var refs []models.ModelEndpointRef
		if err := db.WithContext(ctx).Where("model_id IN ?", chunk).Order("model_id, position").Find(&refs).Error; err != nil {
			return nil, err
		}
		for _, ref := range refs {
			endpoints[ref.ModelID] = append(endpoints[ref.ModelID], ref.EndpointHandle)
		}
	}
	handles := map[uuid.UUID]string{}
	providerIDs := make([]uuid.UUID, 0, len(targets))
	for _, t := range targets {
		if _, seen := handles[t.ProviderID]; !seen {
			handles[t.ProviderID] = ""
			providerIDs = append(providerIDs, t.ProviderID)
		}
	}
	for _, chunk := range dbx.Chunks(providerIDs) {
		var providers []models.LLMProvider
		if err := db.WithContext(ctx).Select("id", "handle").Where("id IN ?", chunk).Find(&providers).Error; err != nil {
			return nil, err
		}
		for _, p := range providers {
			handles[p.ID] = p.Handle
		}
	}
	byModel := map[uuid.UUID][]models.ModelTargetResponse{}
	for _, t := range targets {
		byModel[t.ModelID] = append(byModel[t.ModelID], models.ModelTargetResponse{
			ProviderID: t.ProviderID.String(), Provider: handles[t.ProviderID], Name: t.UpstreamName, Alias: deref(t.Alias),
		})
	}
	out := make([]*models.ModelResponse, 0, len(rows))
	for i := range rows {
		m := &rows[i]
		served := endpoints[m.ID]
		if len(served) == 0 {
			served = []string{models.BuiltInModelEndpointHandle}
		}
		r := &models.ModelResponse{
			UUID: m.ID.String(), OrgID: m.OrgID.String(), Handle: m.Handle, DisplayName: m.DisplayName,
			Description: deref(m.Description), Version: m.Version, ModelName: m.ModelName, Endpoints: served,
			Targets: byModel[m.ID], CreatedBy: deref(m.CreatedBy), CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
		}
		if len(m.Routing) > 0 && string(m.Routing) != "null" {
			var routing models.ModelRouting
			if err := json.Unmarshal(m.Routing, &routing); err != nil {
				return nil, fmt.Errorf("model %q has unreadable routing: %w", m.Handle, err)
			}
			r.Routing = &routing
		}
		out = append(out, r)
	}
	return out, nil
}

// ModelForModules is a Model as modkit describes it.
func ModelForModules(m *models.ModelResponse) modkit.Model {
	targets := make([]modkit.ModelTarget, 0, len(m.Targets))
	for _, t := range m.Targets {
		targets = append(targets, modkit.ModelTarget{ProviderID: t.ProviderID, Provider: t.Provider, Name: t.Name, Alias: t.Alias})
	}
	out := modkit.Model{
		ID: m.UUID, Handle: m.Handle, DisplayName: m.DisplayName, Description: m.Description, Version: m.Version,
		ModelName: m.ModelName, Endpoints: slices.Clone(m.Endpoints), Targets: targets, UpdatedAt: m.UpdatedAt,
	}
	if m.Routing != nil {
		out.Routing = &modkit.ModelRouting{Policy: m.Routing.Policy.Name, Version: m.Routing.Policy.Version, Params: m.Routing.Params}
	}
	return out
}

// ModelEndpointForModules is a model endpoint as modkit describes it.
func ModelEndpointForModules(e *models.ModelEndpointResponse) modkit.ModelEndpoint {
	return modkit.ModelEndpoint{
		ID: e.UUID, Handle: e.Handle, DisplayName: e.DisplayName, Description: e.Description, Version: e.Version,
		Context: e.Context, InboundFormat: e.InboundFormat, BuiltIn: e.BuiltIn, UpdatedAt: e.UpdatedAt,
	}
}

// objectOf is v as hooks and events carry it.
func objectOf(v any) (map[string]any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	return out, json.Unmarshal(raw, &out)
}

func (r *modelRepo) rows(ctx context.Context, db *gorm.DB, orgID uuid.UUID, filter ModelFilter, where string, args ...any) ([]*models.ModelResponse, error) {
	q := db.WithContext(ctx).Where("org_id = ?", orgID)
	if where != "" {
		q = q.Where(where, args...)
	}
	if filter.Provider != "" {
		q = q.Where("id IN (?)", db.Table("model_targets t").Select("t.model_id").
			Joins("JOIN llm_providers p ON p.id = t.provider_id").
			Where("t.org_id = ? AND p.org_id = ? AND p.handle = ?", orgID, orgID, filter.Provider))
	}
	if filter.Endpoint != "" {
		q = q.Where("id IN (?)", db.Table("model_endpoint_refs").Select("model_id").
			Where("org_id = ? AND endpoint_handle = ?", orgID, filter.Endpoint))
	}
	var rows []models.Model
	if err := q.Order("created_at, id").Find(&rows).Error; err != nil {
		return nil, err
	}
	return modelResponses(ctx, db, rows)
}

func (r *modelRepo) List(ctx context.Context, ouID string, filter ModelFilter) ([]*models.ModelResponse, error) {
	orgID, err := EnsureOrg(ctx, r.db, ouID)
	if err != nil {
		return nil, err
	}
	var out []*models.ModelResponse
	err = dbx.ReadSnapshot(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		out, err = r.rows(ctx, tx, orgID, filter, "")
		return err
	})
	return out, err
}

func (r *modelRepo) one(ctx context.Context, db *gorm.DB, orgID uuid.UUID, handle string) (*models.ModelResponse, error) {
	out, err := r.rows(ctx, db, orgID, ModelFilter{}, "handle = ?", handle)
	if err != nil {
		return nil, err
	}
	// SQL Server pads the strings it compares: only the exact handle names the Model.
	if len(out) == 0 || out[0].Handle != handle {
		return nil, utils.ErrModelNotFound
	}
	return out[0], nil
}

func (r *modelRepo) Get(ctx context.Context, ouID, handle string) (*models.ModelResponse, error) {
	orgID, err := EnsureOrg(ctx, r.db, ouID)
	if err != nil {
		return nil, err
	}
	// The Model's row and its targets are read from one snapshot, so a concurrent update shows whole or not at all.
	var out *models.ModelResponse
	err = dbx.ReadSnapshot(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		out, err = r.one(ctx, tx, orgID, handle)
		return err
	})
	return out, err
}

// --- Writing -------------------------------------------------------------------------------------------------------

// resolved is a Model input checked against the organization: each target's provider, and each endpoint.
type resolved struct {
	targets   []models.ModelTargetResponse
	endpoints []string
}

// resolve checks the providers and endpoints in names exist; with lock, it locks their rows in tx until it ends,
// so a delete of one waits for the Model and then sees it in use. The rows are locked after the lookups, providers
// and then endpoints, each by id, so two writers naming the same rows in another order cannot each hold what the
// other waits for; the targets and endpoints keep the submitted order.
func resolve(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in ModelInput, lock bool) (*resolved, error) {
	tx = tx.WithContext(ctx)
	out := &resolved{endpoints: in.Endpoints}
	if len(out.endpoints) == 0 {
		out.endpoints = []string{models.BuiltInModelEndpointHandle}
	}
	unknownProvider := func(i int, handle string) error {
		return httpx.NewInvalidInputError("Unknown LLM provider", fmt.Sprintf("spec.targets[%d].provider: no LLM provider %q", i, handle))
	}
	unknownEndpoint := func(handle string) error {
		return httpx.NewInvalidInputError("Unknown model endpoint", fmt.Sprintf("spec.endpoints: no model endpoint %q", handle))
	}
	providers := map[string]uuid.UUID{}
	firstTarget := map[string]int{}
	for i, t := range in.Targets {
		id, ok := providers[t.Provider]
		if !ok {
			var p models.LLMProvider
			err := tx.Select("id", "handle").Where("org_id = ? AND handle = ?", orgID, t.Provider).First(&p).Error
			if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && p.Handle != t.Provider) {
				return nil, unknownProvider(i, t.Provider) // SQL Server pads strings it compares: only an exact handle is one
			}
			if err != nil {
				return nil, err
			}
			id = p.ID
			providers[t.Provider], firstTarget[t.Provider] = id, i
		}
		out.targets = append(out.targets, models.ModelTargetResponse{ProviderID: id.String(), Provider: t.Provider, Name: t.Name, Alias: t.Alias})
	}
	endpoints := map[string]uuid.UUID{}
	for _, handle := range out.endpoints {
		if _, seen := endpoints[handle]; seen || handle == models.BuiltInModelEndpointHandle {
			continue
		}
		var e models.ModelEndpoint
		err := tx.Select("id", "handle").Where("org_id = ? AND handle = ?", orgID, handle).First(&e).Error
		if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && e.Handle != handle) {
			return nil, unknownEndpoint(handle)
		}
		if err != nil {
			return nil, err
		}
		endpoints[handle] = e.ID
	}
	if !lock {
		return out, nil
	}
	for _, handle := range byID(providers) {
		err := dbx.LockRow(tx, models.LLMProvider{}.TableName(), "updated_at", "id = ?", providers[handle])
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, unknownProvider(firstTarget[handle], handle) // deleted since the lookup
		}
		if err != nil {
			return nil, err
		}
	}
	for _, handle := range byID(endpoints) {
		err := dbx.LockRow(tx, models.ModelEndpoint{}.TableName(), "updated_at", "id = ?", endpoints[handle])
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, unknownEndpoint(handle) // deleted since the lookup
		}
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// byID lists the handles of ids in the order of their ids.
func byID(ids map[string]uuid.UUID) []string {
	handles := make([]string, 0, len(ids))
	for h := range ids {
		handles = append(handles, h)
	}
	sort.Slice(handles, func(i, j int) bool { return ids[handles[i]].String() < ids[handles[j]].String() })
	return handles
}

// LockModelParents locks the providers and endpoints in names, in the order a write of the Model locks them, for a
// writer that must lock them before the Model's row. One that is unknown is the 400 the write would answer, returned
// before the Model is locked.
func LockModelParents(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in ModelInput) error {
	_, err := resolve(ctx, tx, orgID, in, true)
	return err
}

// Resolve writes nothing, so it reads the organization without creating it; one with no rows has no providers.
func (r *modelRepo) Resolve(ctx context.Context, ouID string, in ModelInput) (*models.ModelResponse, error) {
	orgID, err := uuid.Parse(ouID)
	if err != nil {
		return nil, utils.ErrModelNotFound
	}
	res, err := resolve(ctx, r.db, orgID, in, false)
	if err != nil {
		return nil, err
	}
	return &models.ModelResponse{
		OrgID: orgID.String(), Handle: in.Handle, DisplayName: in.DisplayName, Description: in.Description,
		Version: in.Version, ModelName: in.ModelName, Endpoints: res.endpoints, Targets: res.targets, Routing: in.Routing,
	}, nil
}

// modelNameTaken reports whether another Model of the organization has the modelName.
func modelNameTaken(tx *gorm.DB, orgID uuid.UUID, modelName string, self uuid.UUID) (bool, error) {
	var n int64
	err := tx.Model(&models.Model{}).Where("org_id = ? AND model_name = ? AND id <> ?", orgID, modelName, self).Count(&n).Error
	return n > 0, err
}

// createConflict is what a create of in clashes with: ErrModelExists when a Model has its handle, else
// ErrModelNameInUse when another Model has its modelName, else nil. A failed lookup is returned as it is.
func createConflict(tx *gorm.DB, orgID uuid.UUID, in ModelInput) error {
	var owners []string
	err := tx.Model(&models.Model{}).Where("org_id = ? AND (handle = ? OR model_name = ?)", orgID, in.Handle, in.ModelName).
		Pluck("handle", &owners).Error
	switch {
	case err != nil:
		return err
	case slices.Contains(owners, in.Handle):
		return utils.ErrModelExists
	case len(owners) > 0:
		return utils.ErrModelNameInUse
	}
	return nil
}

// writeEndpointRefs replaces the rows of the endpoints that serve a Model.
func writeEndpointRefs(tx *gorm.DB, orgID, modelID uuid.UUID, endpoints []string) error {
	if err := tx.Where("model_id = ?", modelID).Delete(&models.ModelEndpointRef{}).Error; err != nil {
		return err
	}
	for i, handle := range endpoints {
		row := models.ModelEndpointRef{ModelID: modelID, Position: i, OrgID: orgID, EndpointHandle: handle}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
	}
	return nil
}

// writeTargets replaces a Model's target rows.
func writeTargets(tx *gorm.DB, orgID, modelID uuid.UUID, targets []models.ModelTargetResponse) error {
	if err := tx.Where("model_id = ?", modelID).Delete(&models.ModelTarget{}).Error; err != nil {
		return err
	}
	for i, t := range targets {
		providerID, err := uuid.Parse(t.ProviderID)
		if err != nil {
			return err
		}
		row := models.ModelTarget{ModelID: modelID, Position: i, OrgID: orgID, ProviderID: providerID, UpstreamName: t.Name, Alias: optional(t.Alias)}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
	}
	return nil
}

func marshalRouting(r *models.ModelRouting) (json.RawMessage, error) {
	if r == nil {
		return nil, nil
	}
	return json.Marshal(r)
}

func (r *modelRepo) Create(ctx context.Context, ouID string, in ModelInput) (*models.ModelResponse, error) {
	orgID, err := EnsureOrg(ctx, r.db, ouID)
	if err != nil {
		return nil, err
	}
	var out *models.ModelResponse
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		out, err = r.CreateTx(ctx, tx, orgID, in)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (r *modelRepo) CreateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in ModelInput) (*models.ModelResponse, error) {
	tx = tx.WithContext(ctx)
	res, err := resolve(ctx, tx, orgID, in, true)
	if err != nil {
		return nil, err
	}
	if err := createConflict(tx, orgID, in); err != nil && !errors.Is(err, utils.ErrModelExists) {
		return nil, err // the Model's own handle is left to the insert, which reports it
	}
	routing, err := marshalRouting(in.Routing)
	if err != nil {
		return nil, err
	}
	now := dbx.Now()
	m := models.Model{
		ID: NewID(), OrgID: orgID, Handle: in.Handle, DisplayName: in.DisplayName, Description: optional(in.Description),
		Version: in.Version, ModelName: in.ModelName, Routing: routing,
		CreatedBy: optional(in.CreatedBy), CreatedAt: now, UpdatedAt: now,
	}
	inserted, err := dbx.InsertIfAbsent(tx, &m)
	if err != nil {
		return nil, err
	}
	if !inserted {
		if err := createConflict(tx, orgID, in); err != nil {
			return nil, err
		}
		return nil, utils.ErrModelExists
	}
	if err := writeTargets(tx, orgID, m.ID, res.targets); err != nil {
		return nil, err
	}
	if err := writeEndpointRefs(tx, orgID, m.ID, res.endpoints); err != nil {
		return nil, err
	}
	out, err := r.one(ctx, tx, orgID, in.Handle)
	if err != nil {
		return nil, err
	}
	if err := emitModel(ctx, tx, modkit.EventModelCreated, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *modelRepo) LockTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, handle string) (*models.Model, error) {
	return lockModel(ctx, tx, orgID, handle)
}

// lockModel locks the Model's row in tx until it ends and returns it.
func lockModel(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, handle string) (*models.Model, error) {
	err := dbx.LockRow(tx.WithContext(ctx), models.Model{}.TableName(), "updated_at", "org_id = ? AND handle = ?", orgID, handle)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, utils.ErrModelNotFound
	}
	if err != nil {
		return nil, err
	}
	var m models.Model
	if err := tx.WithContext(ctx).Where("org_id = ? AND handle = ?", orgID, handle).First(&m).Error; err != nil {
		return nil, err
	}
	if m.Handle != handle {
		return nil, utils.ErrModelNotFound // a padded match (SQL Server) is not this Model
	}
	return &m, nil
}

func (r *modelRepo) Update(ctx context.Context, ouID string, in ModelInput) (*models.ModelResponse, error) {
	orgID, err := EnsureOrg(ctx, r.db, ouID)
	if err != nil {
		return nil, err
	}
	var out *models.ModelResponse
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		out, err = r.UpdateTx(ctx, tx, orgID, in)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (r *modelRepo) UpdateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in ModelInput) (*models.ModelResponse, error) {
	tx = tx.WithContext(ctx)
	res, err := resolve(ctx, tx, orgID, in, true)
	if err != nil {
		return nil, err
	}
	m, err := lockModel(ctx, tx, orgID, in.Handle)
	if err != nil {
		return nil, err
	}
	var readErr error
	guardErr := guardManagedUpdate(ctx, tx, models.ManagedKindModel, m.ID, func() []string {
		stored, err := r.one(ctx, tx, orgID, in.Handle)
		if err != nil {
			readErr = err
			return nil
		}
		return modelChanges(stored, in, res)
	})
	if readErr != nil {
		return nil, readErr
	}
	if guardErr != nil {
		return nil, guardErr
	}
	if taken, err := modelNameTaken(tx, orgID, in.ModelName, m.ID); err != nil {
		return nil, err
	} else if taken {
		return nil, utils.ErrModelNameInUse
	}
	routing, err := marshalRouting(in.Routing)
	if err != nil {
		return nil, err
	}
	m.DisplayName, m.Description, m.Version, m.ModelName = in.DisplayName, optional(in.Description), in.Version, in.ModelName
	m.Routing, m.UpdatedAt = routing, dbx.Now()
	// A struct update, so routing goes through its JSON serializer and is stored as text (SQL Server binds raw bytes
	// as binary); selected, so a nil routing clears it.
	err = tx.Model(m).Select("display_name", "description", "version", "model_name", "routing", "updated_at").
		Updates(m).Error
	if dberr.IsDuplicateKey(err) {
		return nil, utils.ErrModelNameInUse
	}
	if err != nil {
		return nil, err
	}
	if err := writeTargets(tx, orgID, m.ID, res.targets); err != nil {
		return nil, err
	}
	if err := writeEndpointRefs(tx, orgID, m.ID, res.endpoints); err != nil {
		return nil, err
	}
	out, err := r.one(ctx, tx, orgID, in.Handle)
	if err != nil {
		return nil, err
	}
	if err := emitModel(ctx, tx, modkit.EventModelUpdated, out); err != nil {
		return nil, err
	}
	return out, nil
}

// modelChanges names the fields an update changes, but the description, which users may edit on a managed Model.
func modelChanges(stored *models.ModelResponse, in ModelInput, res *resolved) []string {
	var fields []string
	for _, f := range []struct {
		name          string
		stored, input string
	}{
		{"displayName", stored.DisplayName, in.DisplayName},
		{"version", stored.Version, in.Version},
		{"modelName", stored.ModelName, in.ModelName},
	} {
		if f.stored != f.input {
			fields = append(fields, f.name)
		}
	}
	if !slices.Equal(stored.Endpoints, res.endpoints) {
		fields = append(fields, "endpoints")
	}
	if !slices.Equal(stored.Targets, res.targets) {
		fields = append(fields, "targets")
	}
	a, _ := json.Marshal(stored.Routing)
	b, _ := json.Marshal(in.Routing)
	if !jsonEqual(a, b) {
		fields = append(fields, "routing")
	}
	return fields
}

func (r *modelRepo) Delete(ctx context.Context, ouID, handle string) error {
	orgID, err := EnsureOrg(ctx, r.db, ouID)
	if err != nil {
		return err
	}
	// Validate gets the Model read from one snapshot, as a GET reads it.
	var stored *models.ModelResponse
	err = dbx.ReadSnapshot(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		stored, err = r.one(ctx, tx, orgID, handle)
		return err
	})
	if err != nil {
		return err
	}
	object, err := objectOf(ModelForModules(stored))
	if err != nil {
		return err
	}
	op := coreext.Begin(ctx, modkit.ResourceModel)
	req := modkit.HookRequest{Action: modkit.ActionDelete, OrgID: stored.OrgID, ID: stored.UUID, Object: object}
	// Modules may refuse the delete while they still use the Model.
	if err := op.Run(ctx, nil, modkit.Validate, req); err != nil {
		return err
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		locked, err := lockModel(ctx, tx, orgID, handle)
		if err != nil {
			return err
		}
		// A Model deleted and recreated under the handle since the read above is another Model.
		if locked.ID.String() != stored.UUID {
			return utils.ErrModelNotFound
		}
		if err := guardManagedDelete(ctx, tx, models.ManagedKindModel, locked.ID); err != nil {
			return err
		}
		if stored, err = r.one(ctx, tx, orgID, handle); err != nil {
			return err
		}
		if req.Object, err = objectOf(ModelForModules(stored)); err != nil {
			return err
		}
		// A module that cannot remove its rows of the Model rolls the delete back.
		if err := op.Run(ctx, tx, modkit.Finalize, req); err != nil {
			return err
		}
		if err := tx.Delete(&models.Model{}, "id = ?", locked.ID).Error; err != nil {
			return err
		}
		return emit(ctx, op, tx, modkit.EventModelDeleted, stored.OrgID, stored.Handle, req.Object)
	})
}

// emitModel raises a Model event in tx.
func emitModel(ctx context.Context, tx *gorm.DB, eventType string, m *models.ModelResponse) error {
	object, err := objectOf(ModelForModules(m))
	if err != nil {
		return err
	}
	if err := addManaged(ctx, tx, models.ManagedKindModel, m.UUID, object); err != nil {
		return err
	}
	return emit(ctx, coreext.Begin(ctx, modkit.ResourceModel), tx, eventType, m.OrgID, m.Handle, object)
}

// modelsTargeting names the Models of the organization with a target on the provider, by handle.
func modelsTargeting(tx *gorm.DB, orgID, providerID uuid.UUID) ([]string, error) {
	var handles []string
	err := tx.Table("models m").Distinct("m.handle").
		Joins("JOIN model_targets t ON t.model_id = m.id").
		Where("t.org_id = ? AND t.provider_id = ? AND m.org_id = ?", orgID, providerID, orgID).Order("m.handle").Pluck("m.handle", &handles).Error
	return handles, err
}

// --- Model endpoints -----------------------------------------------------------------------------------------------

type modelEndpointRepo struct {
	db *gorm.DB
}

func modelEndpointResponse(e *models.ModelEndpoint) *models.ModelEndpointResponse {
	return &models.ModelEndpointResponse{
		UUID: e.ID.String(), OrgID: e.OrgID.String(), Handle: e.Handle, DisplayName: e.DisplayName,
		Description: deref(e.Description), Version: e.Version, Context: e.Context, InboundFormat: e.InboundFormat,
		CreatedBy: deref(e.CreatedBy), CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt,
		BuiltIn: e.Handle == models.BuiltInModelEndpointHandle,
	}
}

// modelCounts counts, per endpoint handle, the organization's Models that name it, through the
// model_endpoint_refs (org_id, endpoint_handle) index.
func modelCounts(ctx context.Context, db *gorm.DB, orgID uuid.UUID) (map[string][]string, error) {
	var rows []struct {
		EndpointHandle string
		Handle         string
	}
	if err := db.WithContext(ctx).Table("model_endpoint_refs r").Select("r.endpoint_handle, m.handle").
		Joins("JOIN models m ON m.org_id = r.org_id AND m.id = r.model_id").
		Where("r.org_id = ?", orgID).Order("m.handle").Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, r := range rows {
		out[r.EndpointHandle] = append(out[r.EndpointHandle], r.Handle)
	}
	return out, nil
}

func (r *modelEndpointRepo) List(ctx context.Context, ouID string) ([]*models.ModelEndpointResponse, error) {
	orgID, err := EnsureOrg(ctx, r.db, ouID)
	if err != nil {
		return nil, err
	}
	// The rows and their counts are read from one snapshot, so each count is its endpoint's.
	var rows []models.ModelEndpoint
	var counts map[string][]string
	err = dbx.ReadSnapshot(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		if err := tx.Where("org_id = ?", orgID).Order("created_at, id").Find(&rows).Error; err != nil {
			return err
		}
		counts, err = modelCounts(ctx, tx, orgID)
		return err
	})
	if err != nil {
		return nil, err
	}
	builtIn := models.BuiltInModelEndpoint(orgID.String())
	out := []*models.ModelEndpointResponse{&builtIn}
	for i := range rows {
		e := modelEndpointResponse(&rows[i])
		if e.BuiltIn {
			out[0] = e // imported from a gateway: the row stands for the built-in endpoint
			continue
		}
		out = append(out, e)
	}
	for _, e := range out {
		e.ModelCount = len(counts[e.Handle])
	}
	return out, nil
}

func (r *modelEndpointRepo) row(ctx context.Context, db *gorm.DB, orgID uuid.UUID, handle string) (*models.ModelEndpoint, error) {
	var e models.ModelEndpoint
	err := db.WithContext(ctx).Where("org_id = ? AND handle = ?", orgID, handle).First(&e).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && e.Handle != handle) {
		return nil, utils.ErrModelEndpointNotFound // SQL Server pads the strings it compares: only the exact handle
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

func (r *modelEndpointRepo) Get(ctx context.Context, ouID, handle string) (*models.ModelEndpointResponse, error) {
	orgID, err := EnsureOrg(ctx, r.db, ouID)
	if err != nil {
		return nil, err
	}
	// The row, or the built-in stand-in when there is none, and its count are read from one snapshot.
	var counts map[string][]string
	var e *models.ModelEndpoint
	err = dbx.ReadSnapshot(r.db.WithContext(ctx), func(tx *gorm.DB) error {
		if counts, err = modelCounts(ctx, tx, orgID); err != nil {
			return err
		}
		e, err = r.row(ctx, tx, orgID, handle)
		if errors.Is(err, utils.ErrModelEndpointNotFound) {
			return nil // decided below, from this snapshot's answer
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if e == nil && handle == models.BuiltInModelEndpointHandle {
		builtIn := models.BuiltInModelEndpoint(orgID.String())
		builtIn.ModelCount = len(counts[handle])
		return &builtIn, nil
	}
	if e == nil {
		return nil, utils.ErrModelEndpointNotFound
	}
	out := modelEndpointResponse(e)
	out.ModelCount = len(counts[handle])
	return out, nil
}

func (r *modelEndpointRepo) Create(ctx context.Context, ouID string, in ModelEndpointInput) (*models.ModelEndpointResponse, error) {
	if in.Handle == models.BuiltInModelEndpointHandle {
		return nil, utils.ErrModelEndpointBuiltIn
	}
	orgID, err := EnsureOrg(ctx, r.db, ouID)
	if err != nil {
		return nil, err
	}
	var out *models.ModelEndpointResponse
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		out, err = r.CreateTx(ctx, tx, orgID, in)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// endpointConflict is what an endpoint create clashed with: an endpoint with its handle, or else one at its context.
func endpointConflict(tx *gorm.DB, orgID uuid.UUID, handle string) error {
	var n int64
	if err := tx.Model(&models.ModelEndpoint{}).Where("org_id = ? AND handle = ?", orgID, handle).Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return utils.ErrModelEndpointExists
	}
	return utils.ErrModelEndpointContextTaken
}

func (r *modelEndpointRepo) CreateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in ModelEndpointInput) (*models.ModelEndpointResponse, error) {
	tx = tx.WithContext(ctx)
	now := dbx.Now()
	e := models.ModelEndpoint{
		ID: NewID(), OrgID: orgID, Handle: in.Handle, DisplayName: in.DisplayName, Description: optional(in.Description),
		Version: in.Version, Context: in.Context, InboundFormat: in.InboundFormat, CreatedBy: optional(in.CreatedBy),
		CreatedAt: now, UpdatedAt: now,
	}
	inserted, err := dbx.InsertIfAbsent(tx, &e)
	if err != nil {
		return nil, err
	}
	if !inserted {
		return nil, endpointConflict(tx, orgID, in.Handle)
	}
	out := modelEndpointResponse(&e)
	if err := emitModelEndpoint(ctx, tx, modkit.EventModelEndpointCreated, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *modelEndpointRepo) LockTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, handle string) (*models.ModelEndpoint, error) {
	return r.lockEndpoint(ctx, tx, orgID, handle)
}

// lockEndpoint locks the endpoint's row in tx until it ends and returns it.
func (r *modelEndpointRepo) lockEndpoint(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, handle string) (*models.ModelEndpoint, error) {
	err := dbx.LockRow(tx.WithContext(ctx), models.ModelEndpoint{}.TableName(), "updated_at", "org_id = ? AND handle = ?", orgID, handle)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, utils.ErrModelEndpointNotFound
	}
	if err != nil {
		return nil, err
	}
	return r.row(ctx, tx, orgID, handle)
}

func (r *modelEndpointRepo) Update(ctx context.Context, ouID string, in ModelEndpointInput) (*models.ModelEndpointResponse, error) {
	if in.Handle == models.BuiltInModelEndpointHandle {
		return nil, utils.ErrModelEndpointBuiltIn
	}
	orgID, err := EnsureOrg(ctx, r.db, ouID)
	if err != nil {
		return nil, err
	}
	var out *models.ModelEndpointResponse
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		out, err = r.UpdateTx(ctx, tx, orgID, in)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (r *modelEndpointRepo) UpdateTx(ctx context.Context, tx *gorm.DB, orgID uuid.UUID, in ModelEndpointInput) (*models.ModelEndpointResponse, error) {
	tx = tx.WithContext(ctx)
	e, err := r.lockEndpoint(ctx, tx, orgID, in.Handle)
	if err != nil {
		return nil, err
	}
	if err := guardManagedUpdate(ctx, tx, models.ManagedKindModelEndpoint, e.ID, func() []string {
		return modelEndpointChanges(e, in)
	}); err != nil {
		return nil, err
	}
	e.DisplayName, e.Description, e.Version = in.DisplayName, optional(in.Description), in.Version
	e.Context, e.InboundFormat, e.UpdatedAt = in.Context, in.InboundFormat, dbx.Now()
	if err := tx.Model(&models.ModelEndpoint{}).Where("id = ?", e.ID).
		Select("display_name", "description", "version", "context", "inbound_format", "updated_at").Updates(e).Error; dberr.IsDuplicateKey(err) {
		return nil, utils.ErrModelEndpointContextTaken
	} else if err != nil {
		return nil, err
	}
	out := modelEndpointResponse(e)
	if err := emitModelEndpoint(ctx, tx, modkit.EventModelEndpointUpdated, out); err != nil {
		return nil, err
	}
	counts, err := modelCounts(ctx, tx, orgID)
	if err != nil {
		return nil, err
	}
	out.ModelCount = len(counts[out.Handle])
	return out, nil
}

// modelEndpointChanges names the fields an update changes, but the description, which users may edit on a managed
// endpoint.
func modelEndpointChanges(e *models.ModelEndpoint, in ModelEndpointInput) []string {
	var fields []string
	for _, f := range []struct {
		name          string
		stored, input string
	}{
		{"displayName", e.DisplayName, in.DisplayName},
		{"version", e.Version, in.Version},
		{"context", e.Context, in.Context},
		{"inboundFormat", e.InboundFormat, in.InboundFormat},
	} {
		if f.stored != f.input {
			fields = append(fields, f.name)
		}
	}
	return fields
}

func (r *modelEndpointRepo) Delete(ctx context.Context, ouID, handle string) error {
	if handle == models.BuiltInModelEndpointHandle {
		return utils.ErrModelEndpointBuiltIn
	}
	orgID, err := EnsureOrg(ctx, r.db, ouID)
	if err != nil {
		return err
	}
	e, err := r.row(ctx, r.db, orgID, handle)
	if err != nil {
		return err
	}
	// Models that name the endpoint keep it, whatever the modules say.
	counts, err := modelCounts(ctx, r.db, orgID)
	if err != nil {
		return err
	}
	if using := counts[handle]; len(using) > 0 {
		return &ModelEndpointInUseError{Endpoint: handle, Models: using}
	}
	stored := modelEndpointResponse(e)
	object, err := objectOf(ModelEndpointForModules(stored))
	if err != nil {
		return err
	}
	op := coreext.Begin(ctx, modkit.ResourceModelEndpoint)
	req := modkit.HookRequest{Action: modkit.ActionDelete, OrgID: stored.OrgID, ID: stored.UUID, Object: object}
	if err := op.Run(ctx, nil, modkit.Validate, req); err != nil {
		return err
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		locked, err := r.lockEndpoint(ctx, tx, orgID, handle)
		if err != nil {
			return err
		}
		if locked.ID != e.ID {
			return utils.ErrModelEndpointNotFound
		}
		if err := guardManagedDelete(ctx, tx, models.ManagedKindModelEndpoint, locked.ID); err != nil {
			return err
		}
		// A Model writes after locking the endpoints it names, so one created since the check above is seen here.
		counts, err := modelCounts(ctx, tx, orgID)
		if err != nil {
			return err
		}
		if using := counts[handle]; len(using) > 0 {
			return &ModelEndpointInUseError{Endpoint: handle, Models: using}
		}
		stored = modelEndpointResponse(locked)
		if req.Object, err = objectOf(ModelEndpointForModules(stored)); err != nil {
			return err
		}
		if err := op.Run(ctx, tx, modkit.Finalize, req); err != nil {
			return err
		}
		if err := tx.Delete(&models.ModelEndpoint{}, "id = ?", locked.ID).Error; err != nil {
			return err
		}
		return emit(ctx, op, tx, modkit.EventModelEndpointDeleted, stored.OrgID, stored.Handle, req.Object)
	})
}

// emitModelEndpoint raises a model endpoint event in tx.
func emitModelEndpoint(ctx context.Context, tx *gorm.DB, eventType string, e *models.ModelEndpointResponse) error {
	object, err := objectOf(ModelEndpointForModules(e))
	if err != nil {
		return err
	}
	if err := addManaged(ctx, tx, models.ManagedKindModelEndpoint, e.UUID, object); err != nil {
		return err
	}
	return emit(ctx, coreext.Begin(ctx, modkit.ResourceModelEndpoint), tx, eventType, e.OrgID, e.Handle, object)
}
