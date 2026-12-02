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

package gwrepo

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// ModelRepository persists Models, their targets and model endpoints.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg gwrepomocks -out gwrepomocks/model_repository_mock.go . ModelRepository:ModelRepositoryMock
type ModelRepository interface {
	// CreateModel inserts the Model's artifact, row and targets.
	CreateModel(ctx context.Context, m *gwmodels.Model) error
	// UpdateModel rewrites the Model's artifact name and version, row and targets.
	UpdateModel(ctx context.Context, m *gwmodels.Model) error
	// GetModel returns the Model with its artifact and targets; gorm.ErrRecordNotFound when it is not the org's.
	GetModel(ctx context.Context, ouID string, modelID uuid.UUID) (*gwmodels.Model, error)
	// ListModels returns a page of the org's Models (with targets) and the total that match filter.
	ListModels(ctx context.Context, ouID string, filter gwmodels.ModelListFilter, limit, offset int) ([]*gwmodels.Model, int64, error)
	// DeleteModel removes the Model; its row and targets cascade from the artifact.
	DeleteModel(ctx context.Context, ouID string, modelID uuid.UUID) error
	// ModelNameTaken reports whether another Model of the org already uses modelName.
	ModelNameTaken(ctx context.Context, ouID, modelName string, except uuid.UUID) (bool, error)
	// ModelsUsingProvider returns the handles of the org's Models with a target on the provider.
	ModelsUsingProvider(ctx context.Context, ouID string, providerID uuid.UUID) ([]string, error)
	// ModelCountsByProvider counts the Models using each of the given providers.
	ModelCountsByProvider(ctx context.Context, ouID string, providerIDs []uuid.UUID) (map[uuid.UUID]int, error)
	// ModelsUsingEndpoint returns the handles of the org's Models that name the endpoint.
	ModelsUsingEndpoint(ctx context.Context, ouID, endpointHandle string) ([]string, error)
	// Providers returns the providers the targets name, keyed by UUID.
	Providers(ctx context.Context, ouID string, providerIDs []uuid.UUID) (map[uuid.UUID]gwmodels.ModelProviderRef, error)
	// ArtifactID resolves an artifact of a kind in the org from its handle or UUID; gorm.ErrRecordNotFound when
	// there is none.
	ArtifactID(ctx context.Context, ouID, kind, ref string) (uuid.UUID, error)

	CreateEndpoint(ctx context.Context, e *gwmodels.ModelEndpoint) error
	UpdateEndpoint(ctx context.Context, e *gwmodels.ModelEndpoint) error
	GetEndpoint(ctx context.Context, ouID string, endpointID uuid.UUID) (*gwmodels.ModelEndpoint, error)
	GetEndpointByHandle(ctx context.Context, ouID, handle string) (*gwmodels.ModelEndpoint, error)
	ListEndpoints(ctx context.Context, ouID string, limit, offset int) ([]*gwmodels.ModelEndpoint, int64, error)
	DeleteEndpoint(ctx context.Context, ouID string, endpointID uuid.UUID) error
}

// ModelRepo implements ModelRepository with GORM. Every method runs in the request's transaction when there is one.
type ModelRepo struct {
	db *gorm.DB
}

// NewModelRepo creates the Model repository.
func NewModelRepo(db *gorm.DB) ModelRepository {
	return &ModelRepo{db: db}
}

func (r *ModelRepo) conn(ctx context.Context) *gorm.DB {
	return gwtx.Or(ctx, r.db).WithContext(ctx)
}

// inTx runs fn in the request's transaction, or in a new one.
func (r *ModelRepo) inTx(ctx context.Context, fn func(tx *gorm.DB) error) error {
	if tx := gwtx.From(ctx); tx != nil {
		return fn(tx.WithContext(ctx))
	}
	return r.db.WithContext(ctx).Transaction(fn)
}

func modelArtifact(m *gwmodels.Model, now time.Time) *gwmodels.Artifact {
	return &gwmodels.Artifact{
		UUID: m.UUID, Handle: m.Configuration.Handle, Name: m.Configuration.Name, Version: m.Configuration.Version,
		Kind: gwmodels.KindModel, OUID: m.OrgID, CreatedAt: now, UpdatedAt: now,
	}
}

func endpointArtifact(e *gwmodels.ModelEndpoint, now time.Time) *gwmodels.Artifact {
	return &gwmodels.Artifact{
		UUID: e.UUID, Handle: e.Configuration.Handle, Name: e.Configuration.Name, Version: e.Configuration.Version,
		Kind: gwmodels.KindModelEndpoint, OUID: e.OrgID, CreatedAt: now, UpdatedAt: now,
	}
}

func (r *ModelRepo) writeTargets(tx *gorm.DB, m *gwmodels.Model) error {
	if err := tx.Where("model_id = ?", m.UUID).Delete(&gwmodels.ModelTarget{}).Error; err != nil {
		return fmt.Errorf("failed to clear model targets: %w", err)
	}
	for i := range m.Targets {
		m.Targets[i].ModelID = m.UUID
		m.Targets[i].OrgID = m.OrgID
		m.Targets[i].Position = i
	}
	if len(m.Targets) == 0 {
		return nil
	}
	if err := tx.Create(&m.Targets).Error; err != nil {
		return fmt.Errorf("failed to write model targets: %w", err)
	}
	return nil
}

// CreateModel inserts the Model's artifact, row and targets.
func (r *ModelRepo) CreateModel(ctx context.Context, m *gwmodels.Model) error {
	if m.UUID == uuid.Nil {
		m.UUID = uuid.Must(uuid.NewV7())
	}
	if m.Status == "" {
		m.Status = gwmodels.StatusCreated
	}
	return r.inTx(ctx, func(tx *gorm.DB) error {
		now := dbx.Now()
		if err := NewArtifactRepo(tx, nil).Create(tx, modelArtifact(m, now)); err != nil {
			return fmt.Errorf("failed to create artifact: %w", err)
		}
		if err := tx.Omit("Artifact").Create(m).Error; err != nil {
			return fmt.Errorf("failed to create model: %w", err)
		}
		return r.writeTargets(tx, m)
	})
}

// UpdateModel rewrites the Model's artifact name and version, row and targets.
func (r *ModelRepo) UpdateModel(ctx context.Context, m *gwmodels.Model) error {
	return r.inTx(ctx, func(tx *gorm.DB) error {
		res := tx.Model(&gwmodels.Artifact{}).
			Where("id = ? AND org_id = ? AND kind = ?", m.UUID, m.OrgID, gwmodels.KindModel).
			Updates(map[string]interface{}{
				"name": m.Configuration.Name, "version": m.Configuration.Version, "updated_at": dbx.Now(),
			})
		if res.Error != nil {
			return fmt.Errorf("failed to update artifact: %w", res.Error)
		}
		if res.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		// A struct update, so the configuration goes through its JSON serializer.
		if err := tx.Model(&gwmodels.Model{}).Where("id = ? AND org_id = ?", m.UUID, m.OrgID).
			Select("description", "model_name", "configuration").Omit("Artifact").
			Updates(&gwmodels.Model{Description: m.Description, ModelName: m.ModelName, Configuration: m.Configuration}).Error; err != nil {
			return fmt.Errorf("failed to update model: %w", err)
		}
		return r.writeTargets(tx, m)
	})
}

func (r *ModelRepo) loadTargets(db *gorm.DB, models []*gwmodels.Model) error {
	if len(models) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(models))
	byID := make(map[uuid.UUID]*gwmodels.Model, len(models))
	for i, m := range models {
		ids[i] = m.UUID
		byID[m.UUID] = m
		m.Targets = nil
	}
	var targets []gwmodels.ModelTarget
	if err := db.Where("model_id IN ?", ids).Order("model_id, position").Find(&targets).Error; err != nil {
		return fmt.Errorf("failed to load model targets: %w", err)
	}
	for _, t := range targets {
		if m := byID[t.ModelID]; m != nil {
			m.Targets = append(m.Targets, t)
		}
	}
	return nil
}

// GetModel returns the Model with its artifact and targets.
func (r *ModelRepo) GetModel(ctx context.Context, ouID string, modelID uuid.UUID) (*gwmodels.Model, error) {
	db := r.conn(ctx)
	var m gwmodels.Model
	err := db.Preload("Artifact").
		Joins("JOIN mod_ai_gateway_artifacts a ON mod_ai_gateway_models.id = a.id").
		Where("a.id = ? AND a.org_id = ? AND a.kind = ?", modelID, ouID, gwmodels.KindModel).
		First(&m).Error
	if err != nil {
		return nil, err
	}
	if err := r.loadTargets(db, []*gwmodels.Model{&m}); err != nil {
		return nil, err
	}
	return &m, nil
}

// ListModels returns a page of the org's Models and the total that match filter, newest first.
func (r *ModelRepo) ListModels(
	ctx context.Context, ouID string, filter gwmodels.ModelListFilter, limit, offset int,
) ([]*gwmodels.Model, int64, error) {
	db := r.conn(ctx)
	q := db.Model(&gwmodels.Model{}).
		Joins("JOIN mod_ai_gateway_artifacts a ON mod_ai_gateway_models.id = a.id").
		Where("a.org_id = ? AND a.kind = ?", ouID, gwmodels.KindModel)
	if filter.ProviderID != nil {
		q = q.Where("mod_ai_gateway_models.id IN (?)",
			db.Model(&gwmodels.ModelTarget{}).Select("model_id").Where("org_id = ? AND provider_id = ?", ouID, *filter.ProviderID))
	}
	if filter.ModelIDs != nil {
		if len(filter.ModelIDs) == 0 {
			return []*gwmodels.Model{}, 0, nil
		}
		q = q.Where("mod_ai_gateway_models.id IN ?", filter.ModelIDs)
	}
	if filter.Deployed != nil {
		deployed := db.Table("mod_ai_gateway_artifact_gateway_status").Select("artifact_id").
			Where("org_id = ? AND status = ? AND status_desired = ?", ouID, gwmodels.DeploymentStatusDeployed, gwmodels.DeploymentStatusDeployed)
		if *filter.Deployed {
			q = q.Where("mod_ai_gateway_models.id IN (?)", deployed)
		} else {
			q = q.Where("mod_ai_gateway_models.id NOT IN (?)", deployed)
		}
	}
	var all []*gwmodels.Model
	if err := q.Preload("Artifact").Order("a.created_at DESC").Find(&all).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to list models: %w", err)
	}
	// The endpoint filter reads the JSON configuration; it is applied in code so it works the same on every database.
	if filter.Endpoint != "" {
		kept := all[:0]
		for _, m := range all {
			for _, e := range m.Configuration.Endpoints {
				if e == filter.Endpoint {
					kept = append(kept, m)
					break
				}
			}
		}
		all = kept
	}
	total := int64(len(all))
	if offset >= len(all) {
		return []*gwmodels.Model{}, total, nil
	}
	end := offset + limit
	if end > len(all) {
		end = len(all)
	}
	page := all[offset:end]
	if err := r.loadTargets(db, page); err != nil {
		return nil, 0, err
	}
	return page, total, nil
}

// DeleteModel removes the Model; its row and targets cascade from the artifact.
func (r *ModelRepo) DeleteModel(ctx context.Context, ouID string, modelID uuid.UUID) error {
	return r.inTx(ctx, func(tx *gorm.DB) error {
		if err := tx.Where("model_id = ?", modelID).Delete(&gwmodels.ModelTarget{}).Error; err != nil {
			return fmt.Errorf("failed to delete model targets: %w", err)
		}
		if err := tx.Where("id = ? AND org_id = ?", modelID, ouID).Delete(&gwmodels.Model{}).Error; err != nil {
			return fmt.Errorf("failed to delete model: %w", err)
		}
		res := tx.Where("id = ? AND org_id = ? AND kind = ?", modelID, ouID, gwmodels.KindModel).Delete(&gwmodels.Artifact{})
		if res.Error != nil {
			return fmt.Errorf("failed to delete model artifact: %w", res.Error)
		}
		if res.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return nil
	})
}

// ModelNameTaken reports whether another Model of the org already uses modelName.
func (r *ModelRepo) ModelNameTaken(ctx context.Context, ouID, modelName string, except uuid.UUID) (bool, error) {
	var n int64
	err := r.conn(ctx).Model(&gwmodels.Model{}).
		Where("org_id = ? AND model_name = ? AND id <> ?", ouID, modelName, except).Count(&n).Error
	if err != nil {
		return false, fmt.Errorf("failed to check model name: %w", err)
	}
	return n > 0, nil
}

// ModelsUsingProvider returns the handles of the org's Models with a target on the provider, sorted.
func (r *ModelRepo) ModelsUsingProvider(ctx context.Context, ouID string, providerID uuid.UUID) ([]string, error) {
	var handles []string
	err := r.conn(ctx).Table("mod_ai_gateway_model_targets t").
		Joins("JOIN mod_ai_gateway_artifacts a ON a.id = t.model_id").
		Where("t.org_id = ? AND t.provider_id = ?", ouID, providerID).
		Distinct("a.handle").Order("a.handle").Pluck("a.handle", &handles).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list models using provider: %w", err)
	}
	return handles, nil
}

// ModelCountsByProvider counts the Models using each of the given providers.
func (r *ModelRepo) ModelCountsByProvider(ctx context.Context, ouID string, providerIDs []uuid.UUID) (map[uuid.UUID]int, error) {
	counts := make(map[uuid.UUID]int, len(providerIDs))
	if len(providerIDs) == 0 {
		return counts, nil
	}
	var rows []struct {
		ProviderID uuid.UUID
		N          int
	}
	err := r.conn(ctx).Model(&gwmodels.ModelTarget{}).
		Select("provider_id, COUNT(DISTINCT model_id) AS n").
		Where("org_id = ? AND provider_id IN ?", ouID, providerIDs).
		Group("provider_id").Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("failed to count models by provider: %w", err)
	}
	for _, row := range rows {
		counts[row.ProviderID] = row.N
	}
	return counts, nil
}

// ModelsUsingEndpoint returns the handles of the org's Models that name the endpoint, sorted.
func (r *ModelRepo) ModelsUsingEndpoint(ctx context.Context, ouID, endpointHandle string) ([]string, error) {
	models, _, err := r.ListModels(ctx, ouID, gwmodels.ModelListFilter{Endpoint: endpointHandle}, maxModelsScanned, 0)
	if err != nil {
		return nil, err
	}
	handles := make([]string, 0, len(models))
	for _, m := range models {
		handles = append(handles, m.Configuration.Handle)
	}
	return handles, nil
}

// maxModelsScanned bounds a scan of an org's Models for a reference check.
const maxModelsScanned = 10000

// Providers returns the providers the targets name, keyed by UUID.
func (r *ModelRepo) Providers(ctx context.Context, ouID string, providerIDs []uuid.UUID) (map[uuid.UUID]gwmodels.ModelProviderRef, error) {
	out := make(map[uuid.UUID]gwmodels.ModelProviderRef, len(providerIDs))
	if len(providerIDs) == 0 {
		return out, nil
	}
	var providers []*gwmodels.LLMProvider
	err := r.conn(ctx).Preload("Artifact").
		Joins("JOIN mod_ai_gateway_artifacts a ON mod_ai_gateway_llm_providers.id = a.id").
		Where("a.org_id = ? AND a.kind = ? AND a.id IN ?", ouID, gwmodels.KindLLMProvider, providerIDs).
		Find(&providers).Error
	if err != nil {
		return nil, fmt.Errorf("failed to load providers: %w", err)
	}
	for _, p := range providers {
		ref := gwmodels.ModelProviderRef{
			UUID: p.UUID, Exposure: p.Configuration.ExposureOrDefault(), Template: p.TemplateHandle,
			Handle: p.Configuration.Handle, Name: p.Configuration.Name,
		}
		ref.RouteClosed = ref.Exposure != gwmodels.LLMProviderExposureNone && p.Configuration.AccessControl.AllowsNothing()
		if p.Artifact != nil {
			ref.Handle, ref.Name = p.Artifact.Handle, p.Artifact.Name
		}
		out[p.UUID] = ref
	}
	return out, nil
}

// CreateEndpoint inserts the endpoint's artifact and row.
func (r *ModelRepo) CreateEndpoint(ctx context.Context, e *gwmodels.ModelEndpoint) error {
	if e.UUID == uuid.Nil {
		e.UUID = uuid.Must(uuid.NewV7())
	}
	if e.Status == "" {
		e.Status = gwmodels.StatusCreated
	}
	return r.inTx(ctx, func(tx *gorm.DB) error {
		if err := NewArtifactRepo(tx, nil).Create(tx, endpointArtifact(e, dbx.Now())); err != nil {
			return fmt.Errorf("failed to create artifact: %w", err)
		}
		if err := tx.Omit("Artifact").Create(e).Error; err != nil {
			return fmt.Errorf("failed to create model endpoint: %w", err)
		}
		return nil
	})
}

// UpdateEndpoint rewrites the endpoint's artifact name and version and its row.
func (r *ModelRepo) UpdateEndpoint(ctx context.Context, e *gwmodels.ModelEndpoint) error {
	return r.inTx(ctx, func(tx *gorm.DB) error {
		res := tx.Model(&gwmodels.Artifact{}).
			Where("id = ? AND org_id = ? AND kind = ?", e.UUID, e.OrgID, gwmodels.KindModelEndpoint).
			Updates(map[string]interface{}{
				"name": e.Configuration.Name, "version": e.Configuration.Version, "updated_at": dbx.Now(),
			})
		if res.Error != nil {
			return fmt.Errorf("failed to update artifact: %w", res.Error)
		}
		if res.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return tx.Model(&gwmodels.ModelEndpoint{}).Where("id = ? AND org_id = ?", e.UUID, e.OrgID).
			Select("description", "configuration").Omit("Artifact").
			Updates(&gwmodels.ModelEndpoint{Description: e.Description, Configuration: e.Configuration}).Error
	})
}

func (r *ModelRepo) getEndpoint(ctx context.Context, where string, args ...interface{}) (*gwmodels.ModelEndpoint, error) {
	var e gwmodels.ModelEndpoint
	err := r.conn(ctx).Preload("Artifact").
		Joins("JOIN mod_ai_gateway_artifacts a ON mod_ai_gateway_model_endpoints.id = a.id").
		Where(where, args...).First(&e).Error
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// GetEndpoint returns the endpoint; gorm.ErrRecordNotFound when it is not the org's.
func (r *ModelRepo) GetEndpoint(ctx context.Context, ouID string, endpointID uuid.UUID) (*gwmodels.ModelEndpoint, error) {
	return r.getEndpoint(ctx, "a.id = ? AND a.org_id = ? AND a.kind = ?", endpointID, ouID, gwmodels.KindModelEndpoint)
}

// GetEndpointByHandle returns the org's endpoint with the handle; gorm.ErrRecordNotFound when there is none.
func (r *ModelRepo) GetEndpointByHandle(ctx context.Context, ouID, handle string) (*gwmodels.ModelEndpoint, error) {
	return r.getEndpoint(ctx, "a.handle = ? AND a.org_id = ? AND a.kind = ?", handle, ouID, gwmodels.KindModelEndpoint)
}

// ListEndpoints returns a page of the org's stored endpoints and their total, oldest first.
func (r *ModelRepo) ListEndpoints(ctx context.Context, ouID string, limit, offset int) ([]*gwmodels.ModelEndpoint, int64, error) {
	db := r.conn(ctx)
	q := db.Model(&gwmodels.ModelEndpoint{}).
		Joins("JOIN mod_ai_gateway_artifacts a ON mod_ai_gateway_model_endpoints.id = a.id").
		Where("a.org_id = ? AND a.kind = ?", ouID, gwmodels.KindModelEndpoint)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count model endpoints: %w", err)
	}
	var out []*gwmodels.ModelEndpoint
	if err := q.Preload("Artifact").Order("a.created_at ASC").Limit(limit).Offset(offset).Find(&out).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to list model endpoints: %w", err)
	}
	return out, total, nil
}

// DeleteEndpoint removes the endpoint and its artifact.
func (r *ModelRepo) DeleteEndpoint(ctx context.Context, ouID string, endpointID uuid.UUID) error {
	return r.inTx(ctx, func(tx *gorm.DB) error {
		if err := tx.Where("id = ? AND org_id = ?", endpointID, ouID).Delete(&gwmodels.ModelEndpoint{}).Error; err != nil {
			return fmt.Errorf("failed to delete model endpoint: %w", err)
		}
		res := tx.Where("id = ? AND org_id = ? AND kind = ?", endpointID, ouID, gwmodels.KindModelEndpoint).Delete(&gwmodels.Artifact{})
		if res.Error != nil {
			return fmt.Errorf("failed to delete model endpoint artifact: %w", res.Error)
		}
		if res.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return nil
	})
}

// ArtifactID resolves an artifact of a kind in the org from its handle or UUID.
func (r *ModelRepo) ArtifactID(ctx context.Context, ouID, kind, ref string) (uuid.UUID, error) {
	q := r.conn(ctx).Model(&gwmodels.Artifact{}).Where("org_id = ? AND kind = ?", ouID, kind)
	if id, err := uuid.Parse(ref); err == nil {
		q = q.Where("id = ?", id)
	} else {
		q = q.Where("handle = ?", ref)
	}
	var a gwmodels.Artifact
	if err := q.Select("id").First(&a).Error; err != nil {
		return uuid.Nil, err
	}
	return a.UUID, nil
}
