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

package gwrepo

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// ModelRepo reads the core's Models and model endpoints with the gateway config the gateway keeps of them, and
// writes that config. One the core does not have is gorm.ErrRecordNotFound.
type ModelRepo struct {
	db   *gorm.DB
	core modkit.CoreAPI
}

// DB is the repository's database handle.
func (r *ModelRepo) DB() *gorm.DB { return r.db }

// Core is the core read API the repository reads through.
func (r *ModelRepo) Core() modkit.CoreAPI { return r.core }

// NewModelRepo returns the Model repository on db, reading the core through core.
func NewModelRepo(db *gorm.DB, core modkit.CoreAPI) *ModelRepo { return &ModelRepo{db: db, core: core} }

func coreRead(err error, what string) error {
	if errors.Is(err, modkit.ErrNotFound) {
		return gorm.ErrRecordNotFound
	}
	return fmt.Errorf("failed to read the %s: %w", what, err)
}

// GetModel reads the Model with the id.
func (r *ModelRepo) GetModel(ctx context.Context, orgID string, id uuid.UUID) (*gwmodels.Model, error) {
	cm, err := r.core.GetModelByID(ctx, orgID, id.String())
	if err != nil {
		return nil, coreRead(err, "Model")
	}
	out, err := r.assembleModels(ctx, orgID, []modkit.Model{cm})
	if err != nil {
		return nil, err
	}
	return out[0], nil
}

// GetModelByHandle reads the Model with the handle.
func (r *ModelRepo) GetModelByHandle(ctx context.Context, orgID, handle string) (*gwmodels.Model, error) {
	cm, err := r.core.GetModel(ctx, orgID, handle)
	if err != nil {
		return nil, coreRead(err, "Model")
	}
	out, err := r.assembleModels(ctx, orgID, []modkit.Model{cm})
	if err != nil {
		return nil, err
	}
	return out[0], nil
}

// ListModels lists the organization's Models, oldest first.
func (r *ModelRepo) ListModels(ctx context.Context, orgID string) ([]*gwmodels.Model, error) {
	all, err := r.core.ListModels(ctx, orgID)
	if err != nil {
		return nil, fmt.Errorf("failed to list the Models: %w", err)
	}
	return r.assembleModels(ctx, orgID, all)
}

// artifacts reads the organization's artifacts of kind with the ids, by id.
func (r *ModelRepo) artifacts(ctx context.Context, orgID, kind string, ids []uuid.UUID) (map[uuid.UUID]*gwmodels.Artifact, error) {
	out := map[uuid.UUID]*gwmodels.Artifact{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []gwmodels.Artifact
	if err := r.db.WithContext(ctx).Where("org_id = ? AND kind = ? AND id IN ?", orgID, kind, ids).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to read the %s artifacts: %w", kind, err)
	}
	for i := range rows {
		out[rows[i].UUID] = &rows[i]
	}
	return out, nil
}

func (r *ModelRepo) assembleModels(ctx context.Context, orgID string, core []modkit.Model) ([]*gwmodels.Model, error) {
	ids := make([]uuid.UUID, 0, len(core))
	for _, cm := range core {
		id, err := uuid.Parse(cm.ID)
		if err != nil {
			return nil, fmt.Errorf("the core's Model %q has an invalid id %q: %w", cm.Handle, cm.ID, err)
		}
		ids = append(ids, id)
	}
	configs := map[uuid.UUID]*gwmodels.ModelGateway{}
	if len(ids) > 0 {
		var rows []gwmodels.ModelGateway
		if err := r.db.WithContext(ctx).Where("org_id = ? AND model_id IN ?", orgID, ids).Find(&rows).Error; err != nil {
			return nil, fmt.Errorf("failed to read the Models' gateway configs: %w", err)
		}
		for i := range rows {
			configs[rows[i].ModelID] = &rows[i]
		}
	}
	artifacts, err := r.artifacts(ctx, orgID, gwmodels.KindModel, ids)
	if err != nil {
		return nil, err
	}
	out := make([]*gwmodels.Model, 0, len(core))
	for i, cm := range core {
		out = append(out, &gwmodels.Model{UUID: ids[i], OrgID: orgID, Core: cm, Gateway: configs[ids[i]], Artifact: artifacts[ids[i]]})
	}
	return out, nil
}

// GetEndpoint reads the endpoint with the id.
func (r *ModelRepo) GetEndpoint(ctx context.Context, orgID string, id uuid.UUID) (*gwmodels.ModelEndpoint, error) {
	ce, err := r.core.GetModelEndpointByID(ctx, orgID, id.String())
	if err != nil {
		return nil, coreRead(err, "model endpoint")
	}
	out, err := r.assembleEndpoints(ctx, orgID, []modkit.ModelEndpoint{ce})
	if err != nil {
		return nil, err
	}
	return out[0], nil
}

// GetEndpointByHandle reads the endpoint with the handle, the built-in one included.
func (r *ModelRepo) GetEndpointByHandle(ctx context.Context, orgID, handle string) (*gwmodels.ModelEndpoint, error) {
	ce, err := r.core.GetModelEndpoint(ctx, orgID, handle)
	if err != nil {
		return nil, coreRead(err, "model endpoint")
	}
	out, err := r.assembleEndpoints(ctx, orgID, []modkit.ModelEndpoint{ce})
	if err != nil {
		return nil, err
	}
	return out[0], nil
}

// ListEndpoints lists the built-in endpoint and then the organization's, oldest first.
func (r *ModelRepo) ListEndpoints(ctx context.Context, orgID string) ([]*gwmodels.ModelEndpoint, error) {
	all, err := r.core.ListModelEndpoints(ctx, orgID)
	if err != nil {
		return nil, fmt.Errorf("failed to list the model endpoints: %w", err)
	}
	return r.assembleEndpoints(ctx, orgID, all)
}

func (r *ModelRepo) assembleEndpoints(ctx context.Context, orgID string, core []modkit.ModelEndpoint) ([]*gwmodels.ModelEndpoint, error) {
	ids := make([]uuid.UUID, len(core))
	var stored []uuid.UUID
	for i, ce := range core {
		if ce.ID == "" {
			continue // the built-in endpoint, until a gateway pushes it
		}
		id, err := uuid.Parse(ce.ID)
		if err != nil {
			return nil, fmt.Errorf("the core's model endpoint %q has an invalid id %q: %w", ce.Handle, ce.ID, err)
		}
		ids[i] = id
		stored = append(stored, id)
	}
	configs := map[uuid.UUID]*gwmodels.ModelEndpointGateway{}
	if len(stored) > 0 {
		var rows []gwmodels.ModelEndpointGateway
		if err := r.db.WithContext(ctx).Where("org_id = ? AND endpoint_id IN ?", orgID, stored).Find(&rows).Error; err != nil {
			return nil, fmt.Errorf("failed to read the model endpoints' gateway configs: %w", err)
		}
		for i := range rows {
			configs[rows[i].EndpointID] = &rows[i]
		}
	}
	artifacts, err := r.artifacts(ctx, orgID, gwmodels.KindModelEndpoint, stored)
	if err != nil {
		return nil, err
	}
	out := make([]*gwmodels.ModelEndpoint, 0, len(core))
	for i, ce := range core {
		e := &gwmodels.ModelEndpoint{UUID: ids[i], OrgID: orgID, Core: ce}
		if ids[i] != uuid.Nil {
			e.Gateway, e.Artifact = configs[ids[i]], artifacts[ids[i]]
		}
		out = append(out, e)
	}
	return out, nil
}

// ensureArtifact creates the artifact of a Model or endpoint the first time its gateway config is saved, and keeps
// its handle, name and version the core's.
func ensureArtifact(db *gorm.DB, id uuid.UUID, orgID, kind, handle, version string) error {
	now := dbx.Now()
	var artifact gwmodels.Artifact
	err := db.Where("id = ? AND org_id = ?", id, orgID).Take(&artifact).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		artifact = gwmodels.Artifact{
			UUID: id, Handle: handle, Name: handle, Version: version, Kind: kind, OUID: orgID,
			CreatedAt: now, UpdatedAt: now,
		}
		if err := db.Create(&artifact).Error; err != nil {
			return fmt.Errorf("failed to create the %s's artifact: %w", kind, err)
		}
		return nil
	case err != nil:
		return fmt.Errorf("failed to read the %s's artifact: %w", kind, err)
	case artifact.Kind != kind:
		return fmt.Errorf("artifact %s is a %s, not a %s", id, artifact.Kind, kind)
	}
	if artifact.Version == version {
		return nil
	}
	return db.Model(&gwmodels.Artifact{}).Where("id = ? AND org_id = ?", id, orgID).
		Updates(map[string]any{"version": version, "updated_at": now}).Error
}

// SaveModelGateway writes the Model's gateway config, creating its artifact the first time.
func (r *ModelRepo) SaveModelGateway(ctx context.Context, m *gwmodels.Model, cfg gwmodels.ModelGateway) error {
	return r.db.WithContext(ctx).Transaction(func(db *gorm.DB) error {
		return SaveModelGatewayTx(ctx, db, m.UUID, m.OrgID, m.Handle(), m.Core.Version, cfg)
	})
}

// SaveModelGatewayTx writes the gateway config of the core Model with the id in tx, creating its artifact the first
// time. It reads before it writes, as dbx.Upsert opens a savepoint and a managed unit (an import) refuses one.
func SaveModelGatewayTx(
	ctx context.Context, tx *gorm.DB, id uuid.UUID, orgID, handle, version string, cfg gwmodels.ModelGateway,
) error {
	db := tx.WithContext(ctx)
	if err := ensureArtifact(db, id, orgID, gwmodels.KindModel, handle, version); err != nil {
		return err
	}
	now := dbx.Now()
	cfg.ModelID, cfg.OrgID, cfg.CreatedAt, cfg.UpdatedAt = id, orgID, now, now
	err := createOrUpdate(db, &gwmodels.ModelGateway{}, &cfg, "model_id = ? AND org_id = ?", []any{id, orgID},
		map[string]any{
			"policies": dbx.JSON(cfg.Policies), "fault_policies": dbx.JSON(cfg.FaultPolicies), "updated_at": now,
		})
	if err != nil {
		return fmt.Errorf("failed to save the Model's gateway config: %w", err)
	}
	return nil
}

// SaveEndpointGateway writes the endpoint's gateway config, creating its artifact the first time.
func (r *ModelRepo) SaveEndpointGateway(ctx context.Context, e *gwmodels.ModelEndpoint, cfg gwmodels.ModelEndpointGateway) error {
	return r.db.WithContext(ctx).Transaction(func(db *gorm.DB) error {
		return SaveModelEndpointGatewayTx(ctx, db, e.UUID, e.OrgID, e.Handle(), e.Core.Version, cfg)
	})
}

// createOrUpdate creates row when no row of table matches where, and otherwise updates the match. It reads first
// rather than relying on a failed insert, which would need a savepoint: an import's managed unit refuses those.
func createOrUpdate(db *gorm.DB, table, row any, where string, args []any, updates map[string]any) error {
	var count int64
	if err := db.Model(table).Where(where, args...).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return db.Create(row).Error
	}
	return db.Model(table).Where(where, args...).Updates(updates).Error
}

// SaveModelEndpointGatewayTx writes the gateway config of the core endpoint with the id in tx, creating its artifact
// the first time. It reads before it writes, as an import's managed unit refuses a savepoint.
func SaveModelEndpointGatewayTx(
	ctx context.Context, tx *gorm.DB, id uuid.UUID, orgID, handle, version string, cfg gwmodels.ModelEndpointGateway,
) error {
	db := tx.WithContext(ctx)
	if err := ensureArtifact(db, id, orgID, gwmodels.KindModelEndpoint, handle, version); err != nil {
		return err
	}
	now := dbx.Now()
	cfg.EndpointID, cfg.OrgID, cfg.CreatedAt, cfg.UpdatedAt = id, orgID, now, now
	err := createOrUpdate(db, &gwmodels.ModelEndpointGateway{}, &cfg, "endpoint_id = ? AND org_id = ?",
		[]any{id, orgID}, map[string]any{
			"security": dbx.JSON(cfg.Security), "transformers": dbx.JSON(cfg.Transformers),
			"policies": dbx.JSON(cfg.Policies), "updated_at": now,
		})
	if err != nil {
		return fmt.Errorf("failed to save the model endpoint's gateway config: %w", err)
	}
	return nil
}

// Providers reads, by id, the providers a Model targets as its placement checks see them. A provider the core no
// longer has is left out.
func (r *ModelRepo) Providers(ctx context.Context, orgID string, ids []uuid.UUID) (map[uuid.UUID]gwmodels.ModelProviderRef, error) {
	out := make(map[uuid.UUID]gwmodels.ModelProviderRef, len(ids))
	repo := NewLLMProviderRepo(r.db, r.core)
	for _, id := range ids {
		p, err := repo.GetByUUID(ctx, id.String(), orgID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		ref := gwmodels.ModelProviderRef{
			UUID: p.UUID, Handle: p.Configuration.Handle, Template: p.TemplateHandle,
			Exposure: p.Configuration.ExposureOrDefault(), Deployable: p.HasGatewayConfig(),
		}
		ref.RouteClosed = p.HasGatewayConfig() && ref.Exposure != gwmodels.LLMProviderExposureNone &&
			p.Configuration.AccessControl.AllowsNothing()
		out[id] = ref
	}
	return out, nil
}
