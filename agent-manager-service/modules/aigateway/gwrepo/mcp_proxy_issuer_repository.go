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
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
)

// MCPProxyIssuerRepository persists the issuers an MCP proxy accepts and their per-tool claim rules.
// Every query filters by org_id.
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg gwrepomocks -out gwrepomocks/mcp_proxy_issuer_repository_mock.go . MCPProxyIssuerRepository:MCPProxyIssuerRepositoryMock
type MCPProxyIssuerRepository interface {
	// WithProxyLock runs fn in a transaction that holds a row lock on the proxy, so issuer writes (and the checks
	// that decide them) of one proxy run one at a time. The ctx fn receives carries the transaction, which every
	// method of this repository then uses. Returns gorm.ErrRecordNotFound (unwrapped) when the proxy is gone.
	WithProxyLock(ctx context.Context, orgID string, proxyUUID uuid.UUID, fn func(ctx context.Context) error) error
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
	// UsesExternalIssuers reports whether the proxy was ever set up for external issuers. The mark outlives its last
	// issuer, so the proxy never falls back to platform identity tokens without its owner.
	UsesExternalIssuers(ctx context.Context, orgID string, proxyUUID uuid.UUID) (bool, error)
	// PruneRulesForServer deletes the tool rules of the proxies fronting the MCP server whose tool is not in keep,
	// and returns how many it deleted. A rule saved at or after notAfter is kept: it may name a tool the caller's
	// tool list predates. Tool names are compared without trailing spaces, as SQL Server does.
	PruneRulesForServer(ctx context.Context, orgID, serverID string, keep []string, notAfter time.Time) (int64, error)
	// ConnectedAgentIDs returns the distinct agents whose MCP configuration uses the proxy in an environment
	// that is not excluded, or holds the proxy reference with no environment mapping yet.
	ConnectedAgentIDs(ctx context.Context, orgID string, proxyUUID uuid.UUID) ([]string, error)
}

type mcpProxyIssuerRepository struct{ db *gorm.DB }

// NewMCPProxyIssuerRepository creates the MCP proxy issuer repository.
func NewMCPProxyIssuerRepository(db *gorm.DB) MCPProxyIssuerRepository {
	return &mcpProxyIssuerRepository{db: dbx.WithoutSQLValues(db)}
}

// conn is the open transaction of ctx (see WithProxyLock), else the database.
func (r *mcpProxyIssuerRepository) conn(ctx context.Context) *gorm.DB { return gwtx.Or(ctx, r.db) }

func (r *mcpProxyIssuerRepository) WithProxyLock(ctx context.Context, orgID string, proxyUUID uuid.UUID, fn func(ctx context.Context) error) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := dbx.LockRow(tx, gwmodels.MCPProxy{}.TableName(), "id", "org_id = ? AND id = ?", orgID, proxyUUID); err != nil {
			return err
		}
		return fn(gwtx.With(ctx, tx))
	})
}

// issuerRuleRow is one row of the issuers LEFT JOIN rules read; the rule columns are null for an issuer without rules.
type issuerRuleRow struct {
	IssuerID      uuid.UUID  `gorm:"column:issuer_id"`
	OrgID         string     `gorm:"column:org_id"`
	MCPProxyID    uuid.UUID  `gorm:"column:mcp_proxy_id"`
	Issuer        string     `gorm:"column:issuer"`
	Audience      *string    `gorm:"column:audience"`
	CreatedAt     time.Time  `gorm:"column:created_at"`
	UpdatedAt     time.Time  `gorm:"column:updated_at"`
	RuleID        *uuid.UUID `gorm:"column:rule_id"`
	ToolName      *string    `gorm:"column:tool_name"`
	Claims        *string    `gorm:"column:claims"`
	RuleCreatedAt *time.Time `gorm:"column:rule_created_at"`
	RuleUpdatedAt *time.Time `gorm:"column:rule_updated_at"`
}

// readIssuers reads the proxy's issuers (one when issuerUUID is set) with their rules in ONE statement, so they
// come from one snapshot. Issuers are ordered by created_at, id; rules by tool_name.
func (r *mcpProxyIssuerRepository) readIssuers(ctx context.Context, orgID string, proxyUUID uuid.UUID, issuerUUID *uuid.UUID) ([]gwmodels.MCPProxyIssuer, error) {
	q := r.conn(ctx).Table(gwmodels.MCPProxyIssuer{}.TableName()+" AS i").
		Select(`i.id AS issuer_id, i.org_id, i.mcp_proxy_id, i.issuer, i.audience, i.created_at, i.updated_at,
			r.id AS rule_id, r.tool_name, r.claims, r.created_at AS rule_created_at, r.updated_at AS rule_updated_at`).
		Joins("LEFT JOIN "+gwmodels.MCPProxyToolRule{}.TableName()+" AS r ON r.org_id = i.org_id AND r.mcp_proxy_issuer_id = i.id").
		Where("i.org_id = ? AND i.mcp_proxy_id = ?", orgID, proxyUUID)
	if issuerUUID != nil {
		q = q.Where("i.id = ?", *issuerUUID)
	}
	var rows []issuerRuleRow
	if err := q.Order("i.created_at asc, i.id asc, r.tool_name asc").Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to list mcp proxy issuers: %w", err)
	}
	issuers := []gwmodels.MCPProxyIssuer{}
	for _, row := range rows {
		if n := len(issuers); n == 0 || issuers[n-1].UUID != row.IssuerID {
			issuers = append(issuers, gwmodels.MCPProxyIssuer{
				UUID: row.IssuerID, OrgID: row.OrgID, MCPProxyUUID: row.MCPProxyID, Issuer: row.Issuer,
				Audience: row.Audience, Rules: []gwmodels.MCPProxyToolRule{}, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
			})
		}
		if row.RuleID == nil || row.ToolName == nil || row.Claims == nil {
			continue
		}
		rule := gwmodels.MCPProxyToolRule{UUID: *row.RuleID, OrgID: row.OrgID, IssuerUUID: row.IssuerID, ToolName: *row.ToolName, Claims: *row.Claims}
		if row.RuleCreatedAt != nil {
			rule.CreatedAt = *row.RuleCreatedAt
		}
		if row.RuleUpdatedAt != nil {
			rule.UpdatedAt = *row.RuleUpdatedAt
		}
		issuers[len(issuers)-1].Rules = append(issuers[len(issuers)-1].Rules, rule)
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
		rule.ToolNameLength = len(rule.ToolName)
		rule.CreatedAt, rule.UpdatedAt = now, now
	}
	return tx.CreateInBatches(issuer.Rules, ruleInsertBatch).Error
}

// ruleInsertBatch keeps a multi-row insert under the databases' bind-variable limits (8 columns per row).
const ruleInsertBatch = 100

func (r *mcpProxyIssuerRepository) ListByProxy(ctx context.Context, orgID string, proxyUUID uuid.UUID) ([]gwmodels.MCPProxyIssuer, error) {
	return r.readIssuers(ctx, orgID, proxyUUID, nil)
}

func (r *mcpProxyIssuerRepository) Get(ctx context.Context, orgID string, proxyUUID, issuerUUID uuid.UUID) (*gwmodels.MCPProxyIssuer, error) {
	issuers, err := r.readIssuers(ctx, orgID, proxyUUID, &issuerUUID)
	if err != nil {
		return nil, err
	}
	if len(issuers) == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	return &issuers[0], nil
}

func (r *mcpProxyIssuerRepository) Create(ctx context.Context, issuer *gwmodels.MCPProxyIssuer) error {
	if issuer.UUID == uuid.Nil {
		issuer.UUID = uuid.Must(uuid.NewV7())
	}
	now := dbx.Now()
	issuer.CreatedAt, issuer.UpdatedAt = now, now
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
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
	issuer.UpdatedAt = dbx.Now()
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&gwmodels.MCPProxyIssuer{}).
			Where("org_id = ? AND mcp_proxy_id = ? AND id = ?", issuer.OrgID, issuer.MCPProxyUUID, issuer.UUID).
			Updates(map[string]any{"audience": issuer.Audience, "updated_at": issuer.UpdatedAt})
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
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Where("org_id = ? AND mcp_proxy_id = ? AND id = ?", orgID, proxyUUID, issuerUUID).Delete(&gwmodels.MCPProxyIssuer{})
		if res.Error != nil {
			return fmt.Errorf("failed to delete mcp proxy issuer: %w", res.Error)
		}
		if res.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		// Also marks proxies configured before this migration, in the same deletion transaction.
		if _, err := dbx.InsertIfAbsent(tx, &gwmodels.MCPProxyExternalAuth{OrgID: orgID, MCPProxyUUID: proxyUUID}); err != nil {
			return fmt.Errorf("record explicit MCP issuer authorization: %w", err)
		}
		return nil
	})
}

func (r *mcpProxyIssuerRepository) UsesExternalIssuers(ctx context.Context, orgID string, proxyUUID uuid.UUID) (bool, error) {
	var count int64
	if err := r.conn(ctx).WithContext(ctx).Model(&gwmodels.MCPProxyExternalAuth{}).
		Where("org_id = ? AND mcp_proxy_id = ?", orgID, proxyUUID).Count(&count).Error; err != nil {
		return false, fmt.Errorf("failed to read the mcp proxy authorization mode: %w", err)
	}
	return count > 0, nil
}

func (r *mcpProxyIssuerRepository) IssuerConfigured(ctx context.Context, orgID string, proxyUUID uuid.UUID, issuer string) (bool, error) {
	var count int64
	if err := r.conn(ctx).Model(&gwmodels.MCPProxyIssuer{}).
		Where("org_id = ? AND mcp_proxy_id = ? AND issuer = ?", orgID, proxyUUID, issuer).Count(&count).Error; err != nil {
		return false, fmt.Errorf("failed to check mcp proxy issuer: %w", err)
	}
	return count > 0, nil
}

// ConnectedAgentIDs also counts a connection that holds the proxy reference but has no environment mapping yet
// (mod_ai_gateway_agent_model_config_mcp), unless every environment row of it is excluded.
func (r *mcpProxyIssuerRepository) ConnectedAgentIDs(ctx context.Context, orgID string, proxyUUID uuid.UUID) ([]string, error) {
	var ids []string
	err := r.conn(ctx).Raw(`SELECT c.agent_id FROM mod_ai_gateway_agent_model_config_mcp_envs e
		JOIN mod_ai_gateway_agent_model_configs c ON c.org_id = e.org_id AND c.id = e.config_id
		WHERE e.org_id = ? AND e.mcp_proxy_id = ? AND e.excluded = ?
		UNION
		SELECT c.agent_id FROM mod_ai_gateway_agent_model_config_mcp m
		JOIN mod_ai_gateway_agent_model_configs c ON c.org_id = m.org_id AND c.id = m.config_id
		WHERE m.org_id = ? AND m.mcp_proxy_id = ?
		AND (NOT EXISTS (SELECT 1 FROM mod_ai_gateway_agent_model_config_mcp_envs x
				WHERE x.org_id = m.org_id AND x.config_id = m.config_id AND x.excluded = ?)
			OR EXISTS (SELECT 1 FROM mod_ai_gateway_agent_model_config_mcp_envs x
				WHERE x.org_id = m.org_id AND x.config_id = m.config_id AND x.excluded = ?))`,
		orgID, proxyUUID, false, orgID, proxyUUID, true, false).Scan(&ids).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list agents connected to the mcp proxy: %w", err)
	}
	return ids, nil
}

func (r *mcpProxyIssuerRepository) PruneRulesForServer(ctx context.Context, orgID, serverID string, keep []string, notAfter time.Time) (int64, error) {
	var proxyIDs []uuid.UUID
	if err := r.conn(ctx).Model(&gwmodels.MCPProxy{}).
		Where("org_id = ? AND mcp_server_id = ?", orgID, serverID).Pluck("id", &proxyIDs).Error; err != nil {
		return 0, fmt.Errorf("failed to list mcp proxies to prune: %w", err)
	}
	listed := make(map[string]struct{}, len(keep))
	for _, k := range keep {
		listed[k] = struct{}{}
	}
	var deleted int64
	for _, proxyID := range proxyIDs {
		// removed counts this proxy's deletions; they join deleted only once the transaction commits.
		var removed int64
		// A proxy lock serializes pruning with conditional issuer writes. Rule deletion and
		// revision changes commit together, so a stale editor cannot restore pruned rules.
		err := r.WithProxyLock(ctx, orgID, proxyID, func(locked context.Context) error {
			scoped := func() *gorm.DB {
				return r.conn(locked).Model(&gwmodels.MCPProxyToolRule{}).Where(`org_id = ? AND mcp_proxy_issuer_id IN
					(SELECT id FROM mod_ai_gateway_mcp_proxy_issuers WHERE org_id = ? AND mcp_proxy_id = ?) AND updated_at < ?`,
					orgID, orgID, proxyID, notAfter)
			}
			// Compare names in Go: SQL Server ignores trailing spaces in string comparisons.
			var rules []gwmodels.MCPProxyToolRule
			if err := scoped().Select("id", "tool_name", "mcp_proxy_issuer_id").Find(&rules).Error; err != nil {
				return fmt.Errorf("failed to list mcp proxy tool rules to prune: %w", err)
			}
			stale := make([]uuid.UUID, 0, len(rules))
			affected := make(map[uuid.UUID]struct{})
			for _, rule := range rules {
				if _, ok := listed[rule.ToolName]; !ok {
					stale = append(stale, rule.UUID)
					affected[rule.IssuerUUID] = struct{}{}
				}
			}
			removed = 0 // the callback may run again; count only this attempt
			for _, chunk := range dbx.Chunks(stale) {
				res := scoped().Where("id IN ?", chunk).Delete(&gwmodels.MCPProxyToolRule{})
				if res.Error != nil {
					return fmt.Errorf("failed to prune mcp proxy tool rules: %w", res.Error)
				}
				removed += res.RowsAffected
			}
			if removed == 0 {
				return nil
			}
			for issuerID := range affected {
				var issuer gwmodels.MCPProxyIssuer
				if err := r.conn(locked).Where("org_id = ? AND mcp_proxy_id = ? AND id = ?", orgID, proxyID, issuerID).First(&issuer).Error; err != nil {
					return fmt.Errorf("failed to read pruned mcp proxy issuer: %w", err)
				}
				next := dbx.Now()
				if !next.After(issuer.UpdatedAt) {
					next = issuer.UpdatedAt.Add(time.Microsecond)
				}
				if err := r.conn(locked).Model(&gwmodels.MCPProxyIssuer{}).
					Where("org_id = ? AND mcp_proxy_id = ? AND id = ?", orgID, proxyID, issuerID).
					Update("updated_at", next).Error; err != nil {
					return fmt.Errorf("failed to advance pruned mcp proxy issuer revision: %w", err)
				}
			}
			return nil
		})
		if err == nil {
			deleted += removed
		}
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue // The proxy was removed after the initial scan.
		}
		if err != nil {
			return deleted, err
		}
	}
	return deleted, nil
}
