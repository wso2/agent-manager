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
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// MCPProxyIssuerRepository persists the issuers an MCP proxy accepts and their per-tool claim rules.
// Every query filters by org_id.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg gwrepomocks -out gwrepomocks/mcp_proxy_issuer_repository_mock.go . MCPProxyIssuerRepository:MCPProxyIssuerRepositoryMock
type MCPProxyIssuerRepository interface {
	// ListByProxy returns the proxy's issuers with their rules, oldest first.
	ListByProxy(ctx context.Context, orgID string, proxyUUID uuid.UUID) ([]gwmodels.MCPProxyIssuer, error)
	// Get returns gorm.ErrRecordNotFound (unwrapped) when the proxy has no such issuer.
	Get(ctx context.Context, orgID string, proxyUUID, issuerUUID uuid.UUID) (*gwmodels.MCPProxyIssuer, error)
	// Create stores the issuer and its rules in one transaction.
	Create(ctx context.Context, issuer *gwmodels.MCPProxyIssuer) error
	// Replace sets the issuer's audience and replaces all its rules in one transaction.
	Replace(ctx context.Context, issuer *gwmodels.MCPProxyIssuer) error
	// Delete returns gorm.ErrRecordNotFound when absent; the rules go with the issuer.
	Delete(ctx context.Context, orgID string, proxyUUID, issuerUUID uuid.UUID) error
	// IssuerConfigured reports whether the proxy accepts tokens from the exact issuer.
	IssuerConfigured(ctx context.Context, orgID string, proxyUUID uuid.UUID, issuer string) (bool, error)
	// PruneRulesForServer deletes the tool rules of the proxies fronting the MCP server whose tool is not in keep,
	// and returns how many it deleted.
	PruneRulesForServer(ctx context.Context, orgID, serverID string, keep []string) (int64, error)
	// ConnectedAgentIDs returns the distinct agents whose MCP configuration uses the proxy in an environment
	// that is not excluded.
	ConnectedAgentIDs(ctx context.Context, orgID string, proxyUUID uuid.UUID) ([]string, error)
}

type mcpProxyIssuerRepository struct{ db *gorm.DB }

// NewMCPProxyIssuerRepository creates the MCP proxy issuer repository.
func NewMCPProxyIssuerRepository(db *gorm.DB) MCPProxyIssuerRepository {
	return &mcpProxyIssuerRepository{db: dbx.WithoutSQLValues(db)}
}

func (r *mcpProxyIssuerRepository) withRules(ctx context.Context, orgID string, issuers []gwmodels.MCPProxyIssuer) ([]gwmodels.MCPProxyIssuer, error) {
	if len(issuers) == 0 {
		return issuers, nil
	}
	ids := make([]uuid.UUID, len(issuers))
	byID := make(map[uuid.UUID]int, len(issuers))
	for i := range issuers {
		ids[i] = issuers[i].UUID
		byID[issuers[i].UUID] = i
		issuers[i].Rules = []gwmodels.MCPProxyToolRule{}
	}
	for _, chunk := range dbx.Chunks(ids) {
		var rules []gwmodels.MCPProxyToolRule
		if err := r.db.WithContext(ctx).Where("org_id = ? AND mcp_proxy_issuer_id IN ?", orgID, chunk).
			Order("tool_name").Find(&rules).Error; err != nil {
			return nil, fmt.Errorf("failed to list mcp proxy tool rules: %w", err)
		}
		for _, rule := range rules {
			i := byID[rule.IssuerUUID]
			issuers[i].Rules = append(issuers[i].Rules, rule)
		}
	}
	return issuers, nil
}

func replaceRules(tx *gorm.DB, issuer *gwmodels.MCPProxyIssuer) error {
	if err := tx.Where("org_id = ? AND mcp_proxy_issuer_id = ?", issuer.OrgID, issuer.UUID).
		Delete(&gwmodels.MCPProxyToolRule{}).Error; err != nil {
		return err
	}
	if len(issuer.Rules) == 0 {
		return nil
	}
	now := dbx.Now()
	for i := range issuer.Rules {
		rule := &issuer.Rules[i]
		rule.UUID = uuid.Must(uuid.NewV7())
		rule.OrgID, rule.IssuerUUID = issuer.OrgID, issuer.UUID
		rule.CreatedAt, rule.UpdatedAt = now, now
	}
	return tx.CreateInBatches(issuer.Rules, ruleInsertBatch).Error
}

// ruleInsertBatch keeps a multi-row insert under the databases' bind-variable limits (7 columns per row).
const ruleInsertBatch = 100

func (r *mcpProxyIssuerRepository) ListByProxy(ctx context.Context, orgID string, proxyUUID uuid.UUID) ([]gwmodels.MCPProxyIssuer, error) {
	var issuers []gwmodels.MCPProxyIssuer
	if err := r.db.WithContext(ctx).Where("org_id = ? AND mcp_proxy_id = ?", orgID, proxyUUID).
		Order("created_at asc, id asc").Find(&issuers).Error; err != nil {
		return nil, fmt.Errorf("failed to list mcp proxy issuers: %w", err)
	}
	return r.withRules(ctx, orgID, issuers)
}

func (r *mcpProxyIssuerRepository) Get(ctx context.Context, orgID string, proxyUUID, issuerUUID uuid.UUID) (*gwmodels.MCPProxyIssuer, error) {
	var issuer gwmodels.MCPProxyIssuer
	if err := r.db.WithContext(ctx).Where("org_id = ? AND mcp_proxy_id = ? AND id = ?", orgID, proxyUUID, issuerUUID).
		First(&issuer).Error; err != nil {
		return nil, err
	}
	issuers, err := r.withRules(ctx, orgID, []gwmodels.MCPProxyIssuer{issuer})
	if err != nil {
		return nil, err
	}
	return &issuers[0], nil
}

func (r *mcpProxyIssuerRepository) Create(ctx context.Context, issuer *gwmodels.MCPProxyIssuer) error {
	if issuer.UUID == uuid.Nil {
		issuer.UUID = uuid.Must(uuid.NewV7())
	}
	now := dbx.Now()
	issuer.CreatedAt, issuer.UpdatedAt = now, now
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(issuer).Error; err != nil {
			return err
		}
		if _, err := dbx.InsertIfAbsent(tx, &gwmodels.MCPProxyExternalAuth{OrgID: issuer.OrgID, MCPProxyUUID: issuer.MCPProxyUUID}); err != nil {
			return fmt.Errorf("record explicit MCP issuer authorization: %w", err)
		}
		return replaceRules(tx, issuer)
	})
	if err != nil {
		return fmt.Errorf("failed to create mcp proxy issuer: %w", err)
	}
	return nil
}

func (r *mcpProxyIssuerRepository) Replace(ctx context.Context, issuer *gwmodels.MCPProxyIssuer) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&gwmodels.MCPProxyIssuer{}).
			Where("org_id = ? AND mcp_proxy_id = ? AND id = ?", issuer.OrgID, issuer.MCPProxyUUID, issuer.UUID).
			Updates(map[string]any{"audience": issuer.Audience, "updated_at": dbx.Now()})
		if res.Error != nil {
			return fmt.Errorf("failed to update mcp proxy issuer: %w", res.Error)
		}
		if res.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		if err := replaceRules(tx, issuer); err != nil {
			return fmt.Errorf("failed to replace mcp proxy tool rules: %w", err)
		}
		return nil
	})
}

func (r *mcpProxyIssuerRepository) Delete(ctx context.Context, orgID string, proxyUUID, issuerUUID uuid.UUID) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Where("org_id = ? AND mcp_proxy_id = ? AND id = ?", orgID, proxyUUID, issuerUUID).Delete(&gwmodels.MCPProxyIssuer{})
		if res.Error != nil {
			return fmt.Errorf("failed to delete mcp proxy issuer: %w", res.Error)
		}
		if res.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		// Also marks proxies configured before this migration, in the same deletion transaction.
		_, err := dbx.InsertIfAbsent(tx, &gwmodels.MCPProxyExternalAuth{OrgID: orgID, MCPProxyUUID: proxyUUID})
		return err
	})
}

func (r *mcpProxyIssuerRepository) IssuerConfigured(ctx context.Context, orgID string, proxyUUID uuid.UUID, issuer string) (bool, error) {
	var count int64
	if err := r.db.WithContext(ctx).Model(&gwmodels.MCPProxyIssuer{}).
		Where("org_id = ? AND mcp_proxy_id = ? AND issuer = ?", orgID, proxyUUID, issuer).Count(&count).Error; err != nil {
		return false, fmt.Errorf("failed to check mcp proxy issuer: %w", err)
	}
	return count > 0, nil
}

func (r *mcpProxyIssuerRepository) ConnectedAgentIDs(ctx context.Context, orgID string, proxyUUID uuid.UUID) ([]string, error) {
	var ids []string
	err := r.db.WithContext(ctx).
		Table("mod_ai_gateway_agent_model_config_mcp_envs AS e").
		Joins("JOIN mod_ai_gateway_agent_model_configs c ON c.org_id = e.org_id AND c.id = e.config_id").
		Where("e.org_id = ? AND e.mcp_proxy_id = ? AND e.excluded = ?", orgID, proxyUUID, false).
		Distinct().Pluck("c.agent_id", &ids).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list agents connected to the mcp proxy: %w", err)
	}
	return ids, nil
}

func (r *mcpProxyIssuerRepository) PruneRulesForServer(ctx context.Context, orgID, serverID string, keep []string) (int64, error) {
	q := r.db.WithContext(ctx).Where(`org_id = ? AND mcp_proxy_issuer_id IN (SELECT i.id FROM mod_ai_gateway_mcp_proxy_issuers i
		JOIN mod_ai_gateway_mcp_proxies p ON p.org_id = i.org_id AND p.id = i.mcp_proxy_id
		WHERE i.org_id = ? AND p.mcp_server_id = ?)`, orgID, orgID, serverID)
	if len(keep) > 0 {
		q = q.Where("tool_name NOT IN ?", keep)
	}
	res := q.Delete(&gwmodels.MCPProxyToolRule{})
	if res.Error != nil {
		return 0, fmt.Errorf("failed to prune mcp proxy tool rules: %w", res.Error)
	}
	return res.RowsAffected, nil
}
