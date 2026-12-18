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
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// LLMProviderRepository reads the core's LLM providers with the gateway config the gateway keeps of them, and
// writes that config. A provider the core does not have is gorm.ErrRecordNotFound.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg gwrepomocks -out gwrepomocks/llm_provider_repository_mock.go . LLMProviderRepository:LLMProviderRepositoryMock
type LLMProviderRepository interface {
	GetByUUID(ctx context.Context, providerID, orgUUID string) (*gwmodels.LLMProvider, error)
	GetByHandle(ctx context.Context, handle, orgUUID string) (*gwmodels.LLMProvider, error)
	// List lists a page of the organization's providers, oldest first, and how many it has.
	List(ctx context.Context, orgUUID string, limit, offset int) ([]*gwmodels.LLMProvider, int, error)
	// SaveGatewayConfig writes the provider's gateway config, creating its artifact, under the provider's id and
	// handle, the first time.
	SaveGatewayConfig(ctx context.Context, p *gwmodels.LLMProvider) error
	// SaveGatewayConfigTx is SaveGatewayConfig on tx, which it writes through with no savepoint, so a managed
	// unit may call it.
	SaveGatewayConfigTx(ctx context.Context, tx *gorm.DB, p *gwmodels.LLMProvider) error
	HasAssociatedProxies(ctx context.Context, providerUUID uuid.UUID) (bool, error)
	// BudgetsUsing returns the names of the organization's budgets whose llmProvider filter
	// names the provider: deleting it is refused while any does.
	BudgetsUsing(ctx context.Context, ouID, handle string) ([]string, error)
}

// LLMProviderRepo implements LLMProviderRepository on the module's tables and the core's read API.
type LLMProviderRepo struct {
	db   *gorm.DB
	core modkit.CoreAPI
}

// NewLLMProviderRepo creates the repository; db may be a transaction, whose writes the reads see.
func NewLLMProviderRepo(db *gorm.DB, core modkit.CoreAPI) LLMProviderRepository {
	return &LLMProviderRepo{db: db, core: core}
}

// GetByUUID reads the provider with the id.
func (r *LLMProviderRepo) GetByUUID(ctx context.Context, providerID, orgUUID string) (*gwmodels.LLMProvider, error) {
	if _, err := uuid.Parse(providerID); err != nil {
		return nil, gorm.ErrRecordNotFound
	}
	cp, err := r.core.GetLLMProviderByID(ctx, orgUUID, providerID)
	return r.withGatewayConfig(ctx, cp, orgUUID, err)
}

// GetByHandle reads the provider with the handle.
func (r *LLMProviderRepo) GetByHandle(ctx context.Context, handle, orgUUID string) (*gwmodels.LLMProvider, error) {
	cp, err := r.core.GetLLMProvider(ctx, orgUUID, handle)
	return r.withGatewayConfig(ctx, cp, orgUUID, err)
}

func (r *LLMProviderRepo) withGatewayConfig(
	ctx context.Context, cp modkit.LLMProvider, orgUUID string, err error,
) (*gwmodels.LLMProvider, error) {
	if errors.Is(err, modkit.ErrNotFound) {
		return nil, gorm.ErrRecordNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read the LLM provider: %w", err)
	}
	providers, err := r.assemble(ctx, orgUUID, []modkit.LLMProvider{cp})
	if err != nil {
		return nil, err
	}
	return providers[0], nil
}

// List lists a page of the organization's providers, oldest first, and how many it has, from one read of the core.
func (r *LLMProviderRepo) List(ctx context.Context, orgUUID string, limit, offset int) ([]*gwmodels.LLMProvider, int, error) {
	all, err := r.core.ListLLMProviders(ctx, orgUUID)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list the LLM providers: %w", err)
	}
	total := len(all)
	if offset >= total {
		return []*gwmodels.LLMProvider{}, total, nil
	}
	page := all[offset:]
	if limit > 0 && limit < len(page) {
		page = page[:limit]
	}
	providers, err := r.assemble(ctx, orgUUID, page)
	return providers, total, err
}

// assemble joins the core's providers with their gateway configs and artifacts.
func (r *LLMProviderRepo) assemble(ctx context.Context, orgUUID string, core []modkit.LLMProvider) ([]*gwmodels.LLMProvider, error) {
	db := r.db.WithContext(ctx)
	ids := make([]uuid.UUID, 0, len(core))
	for _, cp := range core {
		id, err := uuid.Parse(cp.ID)
		if err != nil {
			return nil, fmt.Errorf("the core's LLM provider %q has an invalid id %q: %w", cp.Handle, cp.ID, err)
		}
		ids = append(ids, id)
	}
	var configs []gwmodels.LLMProviderGateway
	var artifacts []gwmodels.Artifact
	if len(ids) > 0 {
		if err := db.Where("org_id = ? AND provider_id IN ?", orgUUID, ids).Find(&configs).Error; err != nil {
			return nil, fmt.Errorf("failed to read the LLM providers' gateway configs: %w", err)
		}
		if err := db.Where("org_id = ? AND kind = ? AND id IN ?", orgUUID, gwmodels.KindLLMProvider, ids).
			Find(&artifacts).Error; err != nil {
			return nil, fmt.Errorf("failed to read the LLM providers' artifacts: %w", err)
		}
	}
	configByID := make(map[uuid.UUID]*gwmodels.LLMProviderGateway, len(configs))
	for i := range configs {
		configByID[configs[i].ProviderID] = &configs[i]
	}
	artifactByID := make(map[uuid.UUID]*gwmodels.Artifact, len(artifacts))
	for i := range artifacts {
		artifactByID[artifacts[i].UUID] = &artifacts[i]
	}
	out := make([]*gwmodels.LLMProvider, 0, len(core))
	for i, cp := range core {
		p, err := ProviderView(cp, orgUUID, configByID[ids[i]], artifactByID[ids[i]])
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// ProviderView is the core's provider with the gateway config and artifact the gateway keeps of it (nil when it
// keeps none). The upstream names no credential value.
func ProviderView(
	cp modkit.LLMProvider, orgUUID string, cfg *gwmodels.LLMProviderGateway, artifact *gwmodels.Artifact,
) (*gwmodels.LLMProvider, error) {
	id, err := uuid.Parse(cp.ID)
	if err != nil {
		return nil, fmt.Errorf("the core's LLM provider %q has an invalid id %q: %w", cp.Handle, cp.ID, err)
	}
	p := &gwmodels.LLMProvider{
		UUID:           id,
		OrgID:          orgUUID,
		Description:    cp.Description,
		TemplateHandle: cp.Template,
		OpenAPISpec:    cp.OpenAPI,
		Configuration: gwmodels.LLMProviderConfig{
			Name:     cp.DisplayName,
			Handle:   cp.Handle,
			Version:  gwmodels.LLMProviderArtifactVersion,
			Template: cp.Template,
			Upstream: &gwmodels.UpstreamConfig{Main: upstreamEndpoint(cp.Main), Sandbox: upstreamEndpoint(cp.Sandbox)},
		},
		Artifact: artifact,
	}
	if len(cp.ModelProviders) > 0 {
		if err := json.Unmarshal(cp.ModelProviders, &p.ModelProviders); err != nil {
			return nil, fmt.Errorf("failed to parse the model providers of LLM provider %q: %w", cp.Handle, err)
		}
	}
	if artifact != nil {
		p.InCatalog = artifact.InCatalog
	}
	if cfg != nil {
		p.CreatedBy = cfg.CreatedBy
		p.Configuration.Context = cfg.Context
		p.Configuration.VHost = cfg.VHost
		p.Configuration.Resilience = cfg.Resilience
		p.Configuration.AccessControl = cfg.AccessControl
		p.Configuration.RateLimiting = cfg.RateLimiting
		p.Configuration.Policies = cfg.Policies
		p.Configuration.Security = cfg.Security
		p.GatewayConfigUpdatedAt = cfg.UpdatedAt
		if cfg.Exposure != nil {
			p.Configuration.Exposure = *cfg.Exposure
		}
	}
	return p, nil
}

// upstreamEndpoint is a core endpoint without its credential.
func upstreamEndpoint(u *modkit.Upstream) *gwmodels.UpstreamEndpoint {
	if u == nil {
		return nil
	}
	e := &gwmodels.UpstreamEndpoint{URL: u.URL, Ref: u.Ref, APIVersion: u.APIVersion}
	if u.AuthType != "" || u.AuthHeader != "" {
		e.Auth = &gwmodels.UpstreamAuth{}
		if u.AuthType != "" {
			t := u.AuthType
			e.Auth.Type = &t
		}
		if u.AuthHeader != "" {
			h := u.AuthHeader
			e.Auth.Header = &h
		}
	}
	return e
}

// SaveGatewayConfig writes the provider's gateway config, creating its artifact the first time; a new artifact is in
// the catalog.
func (r *LLMProviderRepo) SaveGatewayConfig(ctx context.Context, p *gwmodels.LLMProvider) error {
	return r.db.WithContext(ctx).Transaction(func(db *gorm.DB) error { return saveGatewayConfig(db, p) })
}

func saveGatewayConfig(db *gorm.DB, p *gwmodels.LLMProvider) error {
	now := dbx.Now()
	if err := requireExpectedGatewayConfig(db, p); err != nil {
		return err
	}
	if err := ensureProviderArtifact(db, p, now); err != nil {
		return err
	}
	row := gatewayConfigRow(p, now)
	_, err := dbx.Upsert(db, &row, func(db *gorm.DB) error { return updateGatewayConfigRow(db, p, now) })
	if err != nil {
		return fmt.Errorf("failed to save the LLM provider's gateway config: %w", err)
	}
	return nil
}

// SaveGatewayConfigTx implements LLMProviderRepository. It reads before it writes, as dbx.Upsert opens a savepoint.
func (r *LLMProviderRepo) SaveGatewayConfigTx(ctx context.Context, tx *gorm.DB, p *gwmodels.LLMProvider) error {
	db := tx.WithContext(ctx)
	now := dbx.Now()
	if err := requireExpectedGatewayConfig(db, p); err != nil {
		return err
	}
	if err := ensureProviderArtifact(db, p, now); err != nil {
		return err
	}
	var count int64
	if err := db.Model(&gwmodels.LLMProviderGateway{}).Where("provider_id = ? AND org_id = ?", p.UUID, p.OrgID).
		Count(&count).Error; err != nil {
		return fmt.Errorf("failed to read the LLM provider's gateway config: %w", err)
	}
	var err error
	if count == 0 {
		row := gatewayConfigRow(p, now)
		err = db.Create(&row).Error
	} else {
		err = updateGatewayConfigRow(db, p, now)
	}
	if err != nil {
		return fmt.Errorf("failed to save the LLM provider's gateway config: %w", err)
	}
	return nil
}

// requireExpectedGatewayConfig refuses with ErrGatewayConfigChanged when p carries an expected revision that the
// stored gateway config no longer has. It locks the config row first, so the check holds until the transaction ends
// and two saves of the same provider cannot both pass it.
func requireExpectedGatewayConfig(db *gorm.DB, p *gwmodels.LLMProvider) error {
	if p.ExpectedGatewayConfigUpdatedAt == nil {
		return nil
	}
	if _, err := dbx.LockRows(db, gwmodels.LLMProviderGateway{}.TableName(), "updated_at",
		"provider_id = ? AND org_id = ?", p.UUID, p.OrgID); err != nil {
		return fmt.Errorf("failed to lock the LLM provider's gateway config: %w", err)
	}
	var stored gwmodels.LLMProviderGateway
	err := db.Where("provider_id = ? AND org_id = ?", p.UUID, p.OrgID).Take(&stored).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		if !p.ExpectedGatewayConfigUpdatedAt.IsZero() {
			return gwmodels.ErrGatewayConfigChanged
		}
		return nil
	case err != nil:
		return fmt.Errorf("failed to read the LLM provider's gateway config: %w", err)
	}
	if !stored.UpdatedAt.Equal(*p.ExpectedGatewayConfigUpdatedAt) {
		return gwmodels.ErrGatewayConfigChanged
	}
	return nil
}

// ensureProviderArtifact creates the provider's artifact when it has none; a new one is in the catalog.
func ensureProviderArtifact(db *gorm.DB, p *gwmodels.LLMProvider, now time.Time) error {
	var artifact gwmodels.Artifact
	err := db.Where("id = ? AND org_id = ?", p.UUID, p.OrgID).Take(&artifact).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		artifact = gwmodels.Artifact{
			UUID: p.UUID, Handle: p.Configuration.Handle, Name: p.Configuration.Handle,
			Version: gwmodels.LLMProviderArtifactVersion, Kind: gwmodels.KindLLMProvider, OUID: p.OrgID,
			InCatalog: true, CreatedAt: now, UpdatedAt: now,
		}
		if err := db.Create(&artifact).Error; err != nil {
			return fmt.Errorf("failed to create the LLM provider's artifact: %w", err)
		}
	case err != nil:
		return fmt.Errorf("failed to read the LLM provider's artifact: %w", err)
	case artifact.Kind != gwmodels.KindLLMProvider:
		return fmt.Errorf("artifact %s is a %s, not an LLM provider", p.UUID, artifact.Kind)
	}
	return nil
}

func gatewayConfigRow(p *gwmodels.LLMProvider, now time.Time) gwmodels.LLMProviderGateway {
	return gwmodels.LLMProviderGateway{
		ProviderID:    p.UUID,
		OrgID:         p.OrgID,
		Context:       p.Configuration.Context,
		VHost:         p.Configuration.VHost,
		Resilience:    p.Configuration.Resilience,
		AccessControl: p.Configuration.AccessControl,
		RateLimiting:  p.Configuration.RateLimiting,
		Policies:      p.Configuration.Policies,
		Security:      p.Configuration.Security,
		Exposure:      exposureColumn(p.Configuration.Exposure),
		CreatedBy:     p.CreatedBy,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
}

func updateGatewayConfigRow(db *gorm.DB, p *gwmodels.LLMProvider, now time.Time) error {
	return db.Model(&gwmodels.LLMProviderGateway{}).Where("provider_id = ? AND org_id = ?", p.UUID, p.OrgID).
		Updates(map[string]any{
			"context":        p.Configuration.Context,
			"vhost":          p.Configuration.VHost,
			"resilience":     dbx.JSON(p.Configuration.Resilience),
			"access_control": dbx.JSON(p.Configuration.AccessControl),
			"rate_limiting":  dbx.JSON(p.Configuration.RateLimiting),
			"policies":       dbx.JSON(p.Configuration.Policies),
			"security":       dbx.JSON(p.Configuration.Security),
			"exposure":       exposureColumn(p.Configuration.Exposure),
			"updated_at":     now,
		}).Error
}

// exposureColumn stores route, the default, as NULL.
func exposureColumn(exposure string) *string {
	if exposure == "" || exposure == gwmodels.LLMProviderExposureRoute {
		return nil
	}
	return &exposure
}

// HasAssociatedProxies reports whether any LLM proxy still references the given provider.
func (r *LLMProviderRepo) HasAssociatedProxies(ctx context.Context, providerUUID uuid.UUID) (bool, error) {
	var count int64
	if err := r.db.WithContext(ctx).Table("mod_ai_gateway_llm_proxies").
		Where("provider_id = ? OR id IN (?)", providerUUID, additionalProviderProxies(r.db, providerUUID)).
		Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

func (r *LLMProviderRepo) BudgetsUsing(ctx context.Context, ouID, handle string) ([]string, error) {
	return BudgetsUsing(r.db.WithContext(ctx), ouID, func(c gwmodels.BudgetConfig) bool {
		for _, f := range c.Filters {
			if f.Type == gwmodels.BudgetFilterLLMProvider && f.ID != nil && *f.ID == handle {
				return true
			}
		}
		return false
	})
}

// ModelsOnlyProviderHandles lists, in handle order, the handles of the organization's LLM providers whose gateway
// config sets exposure to none: they have no route of their own and only Models call them. A provider's artifact
// shares its id and takes its handle, so the module answers from its own tables.
func ModelsOnlyProviderHandles(ctx context.Context, db *gorm.DB, orgUUID string) ([]string, error) {
	handles := []string{}
	err := db.WithContext(ctx).Table("mod_ai_gateway_llm_providers p").
		Joins("JOIN mod_ai_gateway_artifacts a ON a.id = p.provider_id AND a.org_id = p.org_id").
		Where("p.org_id = ? AND p.exposure = ?", orgUUID, gwmodels.LLMProviderExposureNone).
		Order("a.handle").
		Pluck("a.handle", &handles).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list the Models-only LLM providers: %w", err)
	}
	return handles, nil
}

// ModelsOnlyProviderIDs lists, in id order, the ids of the organization's LLM providers whose gateway config sets
// exposure to none.
func ModelsOnlyProviderIDs(ctx context.Context, db *gorm.DB, orgUUID string) ([]uuid.UUID, error) {
	ids := []uuid.UUID{}
	err := db.WithContext(ctx).Table("mod_ai_gateway_llm_providers").
		Where("org_id = ? AND exposure = ?", orgUUID, gwmodels.LLMProviderExposureNone).
		Order("provider_id").Pluck("provider_id", &ids).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list the Models-only LLM providers: %w", err)
	}
	return ids, nil
}

// LLMProxiesUsing lists the handles of the organization's LLM proxies that front the provider, in handle order, at
// most limit of them, and how many there are.
func LLMProxiesUsing(db *gorm.DB, orgUUID, providerID string, limit int) ([]string, int64, error) {
	base := db.Table("mod_ai_gateway_llm_proxies p").
		Joins("JOIN mod_ai_gateway_artifacts a ON a.id = p.id AND a.org_id = p.org_id").
		Where("p.org_id = ? AND (p.provider_id = ? OR p.id IN (?))", orgUUID, providerID, additionalProviderProxies(db, providerID))
	var total int64
	if err := base.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var handles []string
	if total > 0 {
		if err := base.Session(&gorm.Session{}).Order("a.handle").Limit(limit).Pluck("a.handle", &handles).Error; err != nil {
			return nil, 0, err
		}
	}
	return handles, total, nil
}

// additionalProviderProxies selects the proxies that route to the provider as an additional provider.
func additionalProviderProxies(db *gorm.DB, providerID any) *gorm.DB {
	return db.Session(&gorm.Session{NewDB: true}).Table("mod_ai_gateway_llm_proxy_providers").
		Select("proxy_id").Where("provider_id = ?", providerID)
}
