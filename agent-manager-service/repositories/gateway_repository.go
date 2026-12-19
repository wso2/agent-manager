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

package repositories

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// IdentityProviderWithContext is an identity provider mirror row enriched with the
// gateway and environment it is registered to, for the org-wide listing.
// EnvironmentUUID is the OpenChoreo environment id from gateway_environment_mappings;
// there is no local environments table, so the env name is resolved separately.
type IdentityProviderWithContext struct {
	models.GatewayIdentityProvider
	GatewayName     string `gorm:"column:gateway_name"`
	EnvironmentUUID string `gorm:"column:environment_uuid"`
}

// GatewayFilterOptions defines filtering options for gateway queries
type GatewayFilterOptions struct {
	OrganizationID string
	// FunctionalityType filters on one exact role (ingress, egress, both).
	FunctionalityType *string
	// FunctionalityTypeIn filters on a role set, e.g. models.IngressGatewayRoles.
	// Applied as IN (?) alongside, not instead of, FunctionalityType.
	FunctionalityTypeIn []string
	Status              *bool   // Filter by is_active
	Hosting             string  // Filter by hosting (managed, self_hosted); empty for any
	EnvironmentID       *string // Filter by environment (via gateway_environment_mappings)
	Limit               int     // Pagination limit (0 = no limit)
	Offset              int     // Pagination offset
}

// GatewayFailureWindow bounds which disconnected gateways count as failed.
//
// Half-open, [NotOlderThan, StaleBefore): a gateway's updated_at must be before
// StaleBefore and at or after NotOlderThan. Both bounds are needed because
// updated_at is when liveness last changed, which conflates two very different
// situations — a gateway that dropped five minutes ago, and one nobody has
// touched in months.
type GatewayFailureWindow struct {
	// StaleBefore excludes gateways that only just disconnected: down, but not
	// yet down long enough to be worth reporting.
	StaleBefore time.Time
	// NotOlderThan excludes gateways nothing has touched since before it —
	// decommissioned or abandoned rows, which would otherwise be reported as
	// failing forever and drown out the ones that just broke.
	NotOlderThan time.Time
}

// GatewayFailureCounts is the result of one cross-organization health sweep:
// how many gateways exist and how many of them have been disconnected past the
// caller's threshold. Returned together because they come from a single query —
// two separate counts could be taken either side of a status change and report
// a fleet state that never existed.
type GatewayFailureCounts struct {
	// Total is every gateway in the deployment, abandoned ones included.
	Total int64
	// Failed is the gateways inside the failure window.
	Failed int64
	// Abandoned is the disconnected gateways older than the window's far edge.
	// Reported separately because they are excluded from the denominator the
	// failure percentage is taken over — see GatewayFailureWindow.
	Abandoned int64
}

// GatewayRepository defines the interface for gateway data access
//
//go:generate moq -rm -fmt goimports -skip-ensure -pkg repomocks -out repomocks/gateway_repository_mock.go . GatewayRepository:GatewayRepositoryMock
type GatewayRepository interface {
	// Gateway operations
	Create(gateway *models.Gateway) error
	GetByUUID(gatewayId string) (*models.Gateway, error)
	GetByOrganizationID(ctx context.Context, ouID string) ([]*models.Gateway, error)
	GetByNameAndOrgID(name, ouID string) (*models.Gateway, error)
	List() ([]*models.Gateway, error)
	ListWithFilters(filters GatewayFilterOptions) ([]*models.Gateway, error)
	ListWithFiltersCtx(ctx context.Context, filters GatewayFilterOptions) ([]*models.Gateway, error)
	CountWithFilters(filters GatewayFilterOptions) (int64, error)
	Delete(gatewayID, ouID string) error
	UpdateGateway(gateway *models.Gateway) error
	// MarkConnected marks the gateway active for a connection whose activation time is
	// activatedAt (when the connection was accepted, truncated to the microsecond). The connection
	// keeps activatedAt and hands it to MarkDisconnected when it closes.
	// Returns gorm.ErrRecordNotFound when the gateway does not exist or is soft-deleted.
	MarkConnected(ctx context.Context, gatewayID string, activatedAt time.Time) error
	// MarkDisconnected marks the gateway inactive, but only if nothing has changed the row since
	// activatedAt. It reports whether it did: false means the gateway has reconnected since (on
	// this replica or another), so it stays active, or the gateway no longer exists.
	MarkDisconnected(ctx context.Context, gatewayID string, activatedAt time.Time) (bool, error)

	// Cross-organization fleet health. Both deliberately carry no ou_id
	// predicate — they back the platform-admin failure summary, which reports
	// on every tenant at once. Nothing else may call them.
	CountFailureSummaryAllOrgs(ctx context.Context, window GatewayFailureWindow) (GatewayFailureCounts, error)
	ListFailedGatewaysAllOrgs(ctx context.Context, window GatewayFailureWindow, limit int) ([]*models.Gateway, error)

	// Transaction-scoped operations. The ingress cap is enforced in the service under
	// pg_advisory_xact_lock, so the service needs to drive a transaction it can also
	// insert the gateway row and its mappings into.
	Transaction(fn func(tx *gorm.DB) error) error
	AcquireEnvironmentLock(tx *gorm.DB, environmentID string) error
	AcquireGatewayLock(tx *gorm.DB, gatewayID string) error
	CreateTx(tx *gorm.DB, gateway *models.Gateway) error
	CreateEnvironmentMappingTx(tx *gorm.DB, mapping *models.GatewayEnvironmentMapping) error
	CountIngressCapableInEnvironment(tx *gorm.DB, environmentID string) (int64, error)

	// Gateway association checking operations
	HasGatewayDeployments(gatewayID, ouID string) (bool, error)

	// Token operations
	// CreateTokenWithinLimit inserts an active token unless its gateway already has maxActive
	// active tokens, returning utils.ErrGatewayTokenLimitReached instead.
	CreateTokenWithinLimit(token *models.GatewayToken, maxActive int) error
	GetActiveTokensByGatewayUUID(gatewayId string) ([]*models.GatewayToken, error)
	GetTokenByUUID(tokenId string) (*models.GatewayToken, error)
	GetActiveTokenByPrefix(ctx context.Context, tokenPrefix string) (*models.GatewayToken, error)
	IsGatewayTokenActive(ctx context.Context, tokenID uuid.UUID) (bool, error)
	RevokeToken(tokenId string) error

	// Gateway-Environment mapping operations
	CreateEnvironmentMapping(mapping *models.GatewayEnvironmentMapping) error
	DeleteEnvironmentMapping(gatewayID, environmentID string) error
	// DeleteEnvironmentMappingsByEnvironmentID removes every gateway↔env mapping for this env.
	// Returns the number of rows deleted. Used during env deletion to cascade clean the link table.
	DeleteEnvironmentMappingsByEnvironmentID(environmentID string) (int64, error)
	GetEnvironmentMappingsByGatewayID(gatewayID string) ([]models.GatewayEnvironmentMapping, error)
	GetEnvironmentMappingsByGatewayIDs(gatewayIDs []string) (map[string][]models.GatewayEnvironmentMapping, error)
	GetEnvironmentMappingsByEnvironmentID(environmentID string) ([]models.GatewayEnvironmentMapping, error)
	EnvironmentMappingExists(gatewayID, environmentID string) (bool, error)

	// Identity provider mirror operations
	UpsertIdentityProvider(provider *models.GatewayIdentityProvider) error
	DeleteIdentityProvider(gatewayID, name string) error
	ListIdentityProvidersByGateway(gatewayID string) ([]models.GatewayIdentityProvider, error)
	ListIdentityProvidersByEnvironment(environmentID string) ([]models.GatewayIdentityProvider, error)
	ListIdentityProvidersByOrg(ouID string) ([]IdentityProviderWithContext, error)

	// WithTx returns the repository bound to tx.
	WithTx(tx *gorm.DB) GatewayRepository
}

// GatewayRepo implements GatewayRepository using GORM
type GatewayRepo struct {
	db *gorm.DB
}

// NewGatewayRepo creates a new gateway repository
func NewGatewayRepo(db *gorm.DB) GatewayRepository {
	return &GatewayRepo{db: db}
}

// WithTx returns the repository bound to tx.
func (r *GatewayRepo) WithTx(tx *gorm.DB) GatewayRepository {
	return &GatewayRepo{db: tx}
}

// Create inserts a new gateway
func (r *GatewayRepo) Create(gateway *models.Gateway) error {
	gateway.CreatedAt = time.Now()
	gateway.UpdatedAt = time.Now()
	gateway.IsActive = false // Set default value to false at registration
	return r.db.Create(gateway).Error
}

// GetByUUID retrieves a gateway by ID
func (r *GatewayRepo) GetByUUID(gatewayId string) (*models.Gateway, error) {
	var gateway models.Gateway
	err := r.db.Where("uuid = ?", gatewayId).First(&gateway).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		return nil, err
	}
	return &gateway, nil
}

// GetByOrganizationID retrieves all gateways for an organization
func (r *GatewayRepo) GetByOrganizationID(ctx context.Context, ouID string) ([]*models.Gateway, error) {
	var gateways []*models.Gateway
	err := r.db.WithContext(ctx).Where("ou_id = ?", ouID).
		Order("created_at DESC").
		Find(&gateways).Error
	return gateways, err
}

// GetByNameAndOrgID checks if a gateway with the given name exists within an organization
func (r *GatewayRepo) GetByNameAndOrgID(name, ouID string) (*models.Gateway, error) {
	var gateway models.Gateway
	err := r.db.Where("name = ? AND ou_id = ?", name, ouID).First(&gateway).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, utils.ErrGatewayNotFound
		}
		return nil, err
	}
	return &gateway, nil
}

// List retrieves all gateways
func (r *GatewayRepo) List() ([]*models.Gateway, error) {
	var gateways []*models.Gateway
	err := r.db.Order("created_at DESC").Find(&gateways).Error
	return gateways, err
}

// ListWithFilters retrieves gateways with optional filtering and pagination
func (r *GatewayRepo) ListWithFilters(filters GatewayFilterOptions) ([]*models.Gateway, error) {
	return r.ListWithFiltersCtx(context.Background(), filters)
}

func (r *GatewayRepo) ListWithFiltersCtx(ctx context.Context, filters GatewayFilterOptions) ([]*models.Gateway, error) {
	query := r.buildFilterQuery(filters).WithContext(ctx)

	// Apply pagination at database level
	if filters.Limit > 0 {
		query = query.Limit(filters.Limit)
	}
	if filters.Offset > 0 {
		query = query.Offset(filters.Offset)
	}

	var gateways []*models.Gateway
	err := query.Order("gateways.created_at DESC").Find(&gateways).Error
	return gateways, err
}

// CountWithFilters counts gateways matching the filter criteria (excluding pagination)
func (r *GatewayRepo) CountWithFilters(filters GatewayFilterOptions) (int64, error) {
	// Create query without pagination
	filterCopy := filters
	filterCopy.Limit = 0
	filterCopy.Offset = 0
	query := r.buildFilterQuery(filterCopy)

	var count int64
	err := query.Count(&count).Error
	return count, err
}

// buildFilterQuery constructs the base query with all filters applied
func (r *GatewayRepo) buildFilterQuery(filters GatewayFilterOptions) *gorm.DB {
	query := r.db.Model(&models.Gateway{})

	// Filter by organization
	if filters.OrganizationID != "" {
		query = query.Where("ou_id = ?", filters.OrganizationID)
	}

	// Filter by functionality type
	if filters.FunctionalityType != nil && *filters.FunctionalityType != "" {
		query = query.Where("gateway_functionality_type = ?", *filters.FunctionalityType)
	}

	// Filter by a set of functionality types
	if len(filters.FunctionalityTypeIn) > 0 {
		query = query.Where("gateway_functionality_type IN ?", filters.FunctionalityTypeIn)
	}

	if filters.Hosting != "" {
		query = query.Where("hosting = ?", filters.Hosting)
	}

	// Filter by status (is_active)
	if filters.Status != nil {
		query = query.Where("is_active = ?", *filters.Status)
	}

	// Filter by environment (via gateway_environment_mappings)
	if filters.EnvironmentID != nil && *filters.EnvironmentID != "" {
		query = query.Joins("INNER JOIN gateway_environment_mappings ON gateway_environment_mappings.gateway_uuid = gateways.uuid").
			Where("gateway_environment_mappings.environment_uuid = ?", *filters.EnvironmentID).
			Distinct()
	}

	return query
}

// Delete soft-deletes a gateway with organization isolation (sets deleted_at).
// Soft delete does not trigger FK ON DELETE CASCADE, so active tokens are
// revoked and its deployments and status rows are removed explicitly here, except UNDEPLOYED status
// rows of a finished undeploy (nothing owed): they are kept with no deployment so the user's undeploy
// outlives the gateway. Other child tables (environment mappings, identity providers) are left in place and
// must be filtered by gateways.deleted_at at the read site. The budgets it pushed stay: which gateway made
// a budget is not kept.
func (r *GatewayRepo) Delete(gatewayID, ouID string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		result := tx.Where("uuid = ? AND ou_id = ?", gatewayID, ouID).
			Delete(&models.Gateway{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return utils.ErrGatewayNotFound
		}

		if err := tx.Model(&models.GatewayToken{}).
			Where("gateway_uuid = ? AND status = ?", gatewayID, "active").
			Updates(map[string]interface{}{
				"status":     "revoked",
				"revoked_at": time.Now(),
			}).Error; err != nil {
			return err
		}

		// A finished undeploy outlives the gateway, detached from its deployment: with no row at
		// all the placement pass would deploy the artifact again on another gateway. A row still
		// owed a deploy goes, so the artifact is placed again.
		finished, undeployed := finishedUndeploy()
		if err := tx.Model(&models.DeploymentStatusRecord{}).
			Where("gateway_uuid = ? AND ou_id = ? AND "+finished, gatewayID, ouID, undeployed).
			UpdateColumn("deployment_id", nil).Error; err != nil {
			return err
		}

		// The other rows go: a PENDING row has no deployment to cascade with, and would keep
		// rendering for a gateway that no longer exists.
		if err := tx.Where("gateway_uuid = ? AND ou_id = ? AND NOT ("+finished+")", gatewayID, ouID, undeployed).
			Delete(&models.DeploymentStatusRecord{}).Error; err != nil {
			return err
		}

		// Without the cascade the deployments would keep listing as ARCHIVED on a
		// gateway that no longer exists.
		if err := tx.Where("gateway_uuid = ? AND ou_id = ?", gatewayID, ouID).
			Delete(&models.Deployment{}).Error; err != nil {
			return err
		}

		return nil
	})
}

// UpdateGateway updates gateway details. The manifest column is deliberately not
// written here: gateway-reported manifests are large and re-pushed on every gateway
// (re)connect, so they live in the manifest cache instead. The column is left in place
// (and still read as a fallback) for rows written before that move.
func (r *GatewayRepo) UpdateGateway(gateway *models.Gateway) error {
	gateway.UpdatedAt = time.Now()
	res := r.db.Model(&models.Gateway{}).
		Where("uuid = ?", gateway.UUID).
		Updates(map[string]interface{}{
			"display_name": gateway.DisplayName,
			"description":  gateway.Description,
			"is_critical":  gateway.IsCritical,
			"properties":   gateway.Properties,
			"runtime_url":  gateway.RuntimeURL,
			"updated_at":   gateway.UpdatedAt,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// MarkConnected marks the gateway active for the connection activated at activatedAt.
//
// While the row is active, updated_at never moves backwards: a connection whose write lands after
// a newer connection's (it was accepted earlier but stalled) leaves the newer time in the row, so
// its own close, which compares against its older activatedAt, cannot deactivate the newer one.
// While the row is inactive no live connection owns it, so the write simply takes activatedAt;
// otherwise a disconnect's later timestamp would be kept and this connection's own close could
// never match.
func (r *GatewayRepo) MarkConnected(ctx context.Context, gatewayID string, activatedAt time.Time) error {
	res := r.db.WithContext(ctx).Model(&models.Gateway{}).
		Where("uuid = ?", gatewayID).
		Updates(map[string]interface{}{
			"is_active": true,
			"updated_at": gorm.Expr(
				"CASE WHEN is_active THEN GREATEST(COALESCE(updated_at, ?), ?) ELSE ? END",
				activatedAt, activatedAt, activatedAt),
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// MarkDisconnected marks the gateway inactive only while updated_at is still no later than the
// closing connection's activatedAt. Without the guard, an old connection that finishes closing
// after the gateway reconnected (to another replica, or to this one) overwrites the reconnect and
// leaves a connected gateway INACTIVE until its next reconnect, and deployments skip inactive
// gateways. A reconnect always writes a later updated_at, so the stale close changes nothing.
//
// Known trade-off: an edit to the gateway (UpdateGateway) also moves updated_at, so if the gateway
// is edited while connected, its next real disconnect leaves it marked active until it reconnects.
// Events for it queue in the event hub meanwhile, as for any disconnected gateway.
func (r *GatewayRepo) MarkDisconnected(ctx context.Context, gatewayID string, activatedAt time.Time) (bool, error) {
	res := r.db.WithContext(ctx).Model(&models.Gateway{}).
		Where("uuid = ? AND updated_at <= ?", gatewayID, activatedAt).
		Updates(map[string]interface{}{
			"is_active":  false,
			"updated_at": time.Now(),
		})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// CreateTokenWithinLimit inserts token as an active token of its gateway, unless the gateway
// already has maxActive active tokens, in which case it returns utils.ErrGatewayTokenLimitReached.
//
// The count and the insert run in one transaction under a per-gateway advisory lock. Counting and
// inserting as separate statements let concurrent rotations of one gateway each see room and all
// insert, leaving it with more active tokens than the limit. The schema cannot hold the limit
// itself: nothing but this path caps the active rows per gateway.
func (r *GatewayRepo) CreateTokenWithinLimit(token *models.GatewayToken, maxActive int) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		if err := advisoryXactLock(tx, gatewayTokenLockNamespace, token.GatewayUUID.String()); err != nil {
			return fmt.Errorf("failed to lock gateway tokens: %w", err)
		}
		var active int64
		if err := tx.Model(&models.GatewayToken{}).
			Where("gateway_uuid = ? AND status = ?", token.GatewayUUID, "active").
			Count(&active).Error; err != nil {
			return fmt.Errorf("failed to count active tokens: %w", err)
		}
		if active >= int64(maxActive) {
			return utils.ErrGatewayTokenLimitReached
		}
		token.CreatedAt = time.Now()
		return tx.Create(token).Error
	})
}

// GetActiveTokensByGatewayUUID retrieves all active tokens for a gateway
func (r *GatewayRepo) GetActiveTokensByGatewayUUID(gatewayId string) ([]*models.GatewayToken, error) {
	var tokens []*models.GatewayToken
	err := r.db.Where("gateway_uuid = ? AND status = ?", gatewayId, "active").
		Order("created_at DESC").
		Find(&tokens).Error
	return tokens, err
}

// GetTokenByUUID retrieves a specific token by UUID
func (r *GatewayRepo) GetTokenByUUID(tokenId string) (*models.GatewayToken, error) {
	var token models.GatewayToken
	err := r.db.Where("uuid = ?", tokenId).First(&token).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		return nil, err
	}
	return &token, nil
}

// GetActiveTokenByPrefix retrieves an active token by its unique prefix (UUID)
// This enables O(1) indexed lookup instead of O(N) full table scan.
// Takes ctx so a cancelled/timed-out request actually stops the query instead
// of continuing to hold a DB connection after the caller has given up.
func (r *GatewayRepo) GetActiveTokenByPrefix(ctx context.Context, tokenPrefix string) (*models.GatewayToken, error) {
	var token models.GatewayToken
	err := r.db.WithContext(ctx).Where("token_prefix = ? AND status = ?", tokenPrefix, "active").
		First(&token).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		return nil, err
	}
	return &token, nil
}

// IsGatewayTokenActive reads the current status for a previously verified token.
func (r *GatewayRepo) IsGatewayTokenActive(ctx context.Context, tokenID uuid.UUID) (bool, error) {
	var active bool
	err := r.db.WithContext(ctx).Raw(
		"SELECT EXISTS (SELECT 1 FROM gateway_tokens WHERE uuid = ? AND status = 'active')", tokenID,
	).Scan(&active).Error
	if err != nil {
		return false, fmt.Errorf("failed to read gateway token status: %w", err)
	}
	return active, nil
}

// RevokeToken updates token status to revoked
func (r *GatewayRepo) RevokeToken(tokenId string) error {
	now := time.Now()
	result := r.db.Model(&models.GatewayToken{}).
		Where("uuid = ?", tokenId).
		Updates(map[string]interface{}{
			"status":     "revoked",
			"revoked_at": now,
		})

	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// HasGatewayDeployments reports whether the gateway holds any artifact: a row that names a deployment and isn't
// UNDEPLOYED. PENDING rows were never sent, and UNDEPLOYED rows are kept for good.
func (r *GatewayRepo) HasGatewayDeployments(gatewayID, ouID string) (bool, error) {
	var count int64
	err := r.db.Model(&models.DeploymentStatusRecord{}).
		Where("gateway_uuid = ? AND ou_id = ? AND deployment_id IS NOT NULL AND status <> ?",
			gatewayID, ouID, models.DeploymentStatusUndeployed).
		Count(&count).Error
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// CreateEnvironmentMapping creates a mapping between a gateway and an environment
func (r *GatewayRepo) CreateEnvironmentMapping(mapping *models.GatewayEnvironmentMapping) error {
	return r.db.Create(mapping).Error
}

// DeleteEnvironmentMapping deletes a mapping between a gateway and an environment
func (r *GatewayRepo) DeleteEnvironmentMapping(gatewayID, environmentID string) error {
	result := r.db.Where("gateway_uuid = ? AND environment_uuid = ?", gatewayID, environmentID).
		Delete(&models.GatewayEnvironmentMapping{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// GetEnvironmentMappingsByGatewayID retrieves all environment mappings for a gateway
func (r *GatewayRepo) GetEnvironmentMappingsByGatewayID(gatewayID string) ([]models.GatewayEnvironmentMapping, error) {
	var mappings []models.GatewayEnvironmentMapping
	err := r.db.Where("gateway_uuid = ?", gatewayID).Find(&mappings).Error
	return mappings, err
}

// GetEnvironmentMappingsByGatewayIDs retrieves environment mappings for multiple gateways in bulk
// Returns a map of gatewayID -> []GatewayEnvironmentMapping
// This avoids N+1 queries when fetching environments for multiple gateways
func (r *GatewayRepo) GetEnvironmentMappingsByGatewayIDs(gatewayIDs []string) (map[string][]models.GatewayEnvironmentMapping, error) {
	if len(gatewayIDs) == 0 {
		return make(map[string][]models.GatewayEnvironmentMapping), nil
	}

	var mappings []models.GatewayEnvironmentMapping
	err := r.db.Where("gateway_uuid IN ?", gatewayIDs).Find(&mappings).Error
	if err != nil {
		return nil, err
	}

	// Group mappings by gateway UUID
	result := make(map[string][]models.GatewayEnvironmentMapping)
	for _, mapping := range mappings {
		gwID := mapping.GatewayUUID.String()
		result[gwID] = append(result[gwID], mapping)
	}

	return result, nil
}

// GetEnvironmentMappingsByEnvironmentID retrieves all gateway mappings for an environment
func (r *GatewayRepo) GetEnvironmentMappingsByEnvironmentID(environmentID string) ([]models.GatewayEnvironmentMapping, error) {
	var mappings []models.GatewayEnvironmentMapping
	err := r.db.Where("environment_uuid = ?", environmentID).Find(&mappings).Error
	return mappings, err
}

// DeleteEnvironmentMappingsByEnvironmentID removes every mapping pointing at the given env.
func (r *GatewayRepo) DeleteEnvironmentMappingsByEnvironmentID(environmentID string) (int64, error) {
	result := r.db.Where("environment_uuid = ?", environmentID).
		Delete(&models.GatewayEnvironmentMapping{})
	return result.RowsAffected, result.Error
}

// EnvironmentMappingExists checks if a mapping exists between a gateway and an environment
func (r *GatewayRepo) EnvironmentMappingExists(gatewayID, environmentID string) (bool, error) {
	var count int64
	err := r.db.Model(&models.GatewayEnvironmentMapping{}).
		Where("gateway_uuid = ? AND environment_uuid = ?", gatewayID, environmentID).
		Count(&count).Error
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// UpsertIdentityProvider creates or updates an identity provider mirror row,
// keyed by (gateway_uuid, name). The reserved internal provider is never mirrored.
func (r *GatewayRepo) UpsertIdentityProvider(provider *models.GatewayIdentityProvider) error {
	if provider.Name == models.ReservedIdentityProviderName {
		return utils.ErrInvalidInput
	}
	return r.db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "gateway_uuid"}, {Name: "name"}},
		DoUpdates: clause.AssignmentColumns([]string{"issuer", "jwks_uri", "description", "type", "jwks_skip_tls_verify", "updated_at"}),
	}).Create(provider).Error
}

// DeleteIdentityProvider removes an identity provider mirror row by gateway and
// name. System providers (and the reserved internal provider) cannot be deleted.
func (r *GatewayRepo) DeleteIdentityProvider(gatewayID, name string) error {
	if name == models.ReservedIdentityProviderName || models.IsSystemIdentityProvider(name) {
		return utils.ErrInvalidInput
	}
	var existing models.GatewayIdentityProvider
	err := r.db.Where("gateway_uuid = ? AND name = ?", gatewayID, name).First(&existing).Error
	if err != nil {
		return err
	}
	if existing.Type == models.IdentityProviderTypeSystem {
		return utils.ErrInvalidInput
	}
	return r.db.Where("gateway_uuid = ? AND name = ?", gatewayID, name).
		Delete(&models.GatewayIdentityProvider{}).Error
}

// ListIdentityProvidersByGateway returns the identity providers mirrored for a
// gateway, excluding the reserved internal provider.
func (r *GatewayRepo) ListIdentityProvidersByGateway(gatewayID string) ([]models.GatewayIdentityProvider, error) {
	var providers []models.GatewayIdentityProvider
	err := r.db.Where("gateway_uuid = ? AND name <> ?", gatewayID, models.ReservedIdentityProviderName).
		Order("name ASC").
		Find(&providers).Error
	return providers, err
}

// ListIdentityProvidersByEnvironment returns the union (deduped by name) of
// identity providers configured on the gateways mapped to an environment,
// excluding the reserved internal provider.
func (r *GatewayRepo) ListIdentityProvidersByEnvironment(environmentID string) ([]models.GatewayIdentityProvider, error) {
	var rows []models.GatewayIdentityProvider
	err := r.db.
		Joins("JOIN gateways ON gateways.uuid = gateway_identity_providers.gateway_uuid AND gateways.deleted_at IS NULL").
		Joins("JOIN gateway_environment_mappings ON gateway_environment_mappings.gateway_uuid = gateway_identity_providers.gateway_uuid").
		Where("gateway_environment_mappings.environment_uuid = ? AND gateway_identity_providers.name <> ?", environmentID, models.ReservedIdentityProviderName).
		Order("gateway_identity_providers.name ASC").
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	// Dedup by name — the same provider may exist on multiple gateways in the env.
	seen := make(map[string]bool)
	deduped := make([]models.GatewayIdentityProvider, 0, len(rows))
	for _, row := range rows {
		if seen[row.Name] {
			continue
		}
		seen[row.Name] = true
		deduped = append(deduped, row)
	}
	return deduped, nil
}

// ListIdentityProvidersByOrg returns every identity provider mirrored across the
// organization's gateways, enriched with gateway + environment context. The
// reserved internal provider is excluded. A provider whose gateway maps to
// multiple environments appears once per environment.
func (r *GatewayRepo) ListIdentityProvidersByOrg(ouID string) ([]IdentityProviderWithContext, error) {
	var results []IdentityProviderWithContext
	err := r.db.Table("gateway_identity_providers").
		Select("gateway_identity_providers.*, gateways.name AS gateway_name, gateway_environment_mappings.environment_uuid::text AS environment_uuid").
		Joins("JOIN gateways ON gateways.uuid = gateway_identity_providers.gateway_uuid AND gateways.deleted_at IS NULL").
		Joins("LEFT JOIN gateway_environment_mappings ON gateway_environment_mappings.gateway_uuid = gateway_identity_providers.gateway_uuid").
		Where("gateways.ou_id = ? AND gateway_identity_providers.name <> ?", ouID, models.ReservedIdentityProviderName).
		Order("gateway_identity_providers.name ASC").
		Scan(&results).Error
	return results, err
}

// Advisory lock namespaces, one per advisory lock user, so their keys cannot collide.
const (
	gatewayEnvLockNamespace    = 4711
	a2aProxyLockNamespace      = 4712
	agentVariableLockNamespace = 4713
	DriftScanLockNamespace     = 4714
	gatewayLockNamespace       = 4715
	// Locks held across work on other connections; see holdAdvisoryLock.
	agentThunderBindingLockNamespace = 4716
	llmProviderSyncLockNamespace     = 4717
	orgCredentialLockNamespace       = 4718
	eventDestinationLockNamespace    = 4719
	gatewayTokenLockNamespace        = 4720
	eventSubscriptionLockNamespace   = 4721
	shadowScanClaimLockNamespace     = 4722
)

// advisoryXactLock takes a transaction-scoped advisory lock on key within namespace, released on
// commit or rollback. hashtext maps the key to the int4 the two-key lock form takes.
func advisoryXactLock(tx *gorm.DB, namespace int, key string) error {
	return tx.Exec("SELECT pg_advisory_xact_lock(?, hashtext(?))", namespace, key).Error
}

// Transaction runs fn inside a database transaction.
func (r *GatewayRepo) Transaction(fn func(tx *gorm.DB) error) error {
	return r.db.Transaction(fn)
}

// AcquireEnvironmentLock takes a transaction-scoped advisory lock keyed on the
// environment UUID, serialising concurrent ingress-cap checks for that environment.
func (r *GatewayRepo) AcquireEnvironmentLock(tx *gorm.DB, environmentID string) error {
	return advisoryXactLock(tx, gatewayEnvLockNamespace, environmentID)
}

// AcquireGatewayLock takes a transaction-scoped advisory lock keyed on the gateway UUID,
// serialising concurrent environment assignments of one gateway.
func (r *GatewayRepo) AcquireGatewayLock(tx *gorm.DB, gatewayID string) error {
	return advisoryXactLock(tx, gatewayLockNamespace, gatewayID)
}

// CreateTx inserts a gateway inside an existing transaction. Mirrors Create,
// including the is_active=false default at registration.
func (r *GatewayRepo) CreateTx(tx *gorm.DB, gateway *models.Gateway) error {
	gateway.CreatedAt = time.Now()
	gateway.UpdatedAt = time.Now()
	gateway.IsActive = false
	return tx.Create(gateway).Error
}

// CreateEnvironmentMappingTx inserts a gateway↔environment mapping inside an
// existing transaction.
func (r *GatewayRepo) CreateEnvironmentMappingTx(tx *gorm.DB, mapping *models.GatewayEnvironmentMapping) error {
	return tx.Create(mapping).Error
}

// CountIngressCapableInEnvironment counts non-deleted ingress-capable gateways mapped
// to the environment. Deliberately omits is_active: the cap is a membership rule, and
// is_active is WebSocket liveness that flaps.
func (r *GatewayRepo) CountIngressCapableInEnvironment(tx *gorm.DB, environmentID string) (int64, error) {
	var count int64
	err := tx.Table("gateway_environment_mappings AS m").
		Joins("JOIN gateways g ON g.uuid = m.gateway_uuid").
		Where("m.environment_uuid = ?", environmentID).
		Where("g.deleted_at IS NULL").
		Where("g.gateway_functionality_type IN ?", models.IngressGatewayRoles).
		Count(&count).Error
	if err != nil {
		return 0, fmt.Errorf("failed to count ingress-capable gateways in environment %s: %w", environmentID, err)
	}
	return count, nil
}

// failedGatewayCondition is the SQL predicate for "failed": disconnected, down
// long enough to matter, and not so long that it is no longer news.
//
// is_active is WebSocket liveness and updated_at is when that liveness last
// changed (MarkConnected and MarkDisconnected write both together), so the pair reads as "has
// been down for a while" rather than "is down right now".
//
// Two consequences are inherent to the definition and not bugs here: a gateway
// whose row was edited while disconnected has a fresher updated_at and drops out
// until the staleness threshold passes again, and a gateway whose holding pod
// died without cleanup stays is_active=true and is never counted.
const failedGatewayCondition = managedGatewayCondition + " AND is_active = false AND updated_at < ? AND updated_at >= ?"

// abandonedGatewayCondition matches the rows past the window's far edge:
// disconnected, and untouched for longer than the caller is willing to call a
// failure. Decommissioned or forgotten, not broken.
//
// is_active = false is load-bearing, not incidental. updated_at is equally old
// on a gateway that has been connected without interruption for months, because
// nothing writes the column while a connection holds. Matching on age alone
// would classify the healthiest gateways in the fleet as abandoned and pull them
// out of the denominator, inflating the failure percentage instead of sharpening
// it. Only a gateway that is both old and down is abandoned.
const abandonedGatewayCondition = managedGatewayCondition + " AND is_active = false AND updated_at < ?"

// managedGatewayCondition limits the failure summary to the gateways the platform runs.
const managedGatewayCondition = "hosting = '" + models.GatewayHostingManaged + "'"

// CountFailureSummaryAllOrgs counts every managed gateway in the deployment, how many
// are failed, and how many are abandoned, in one round trip.
//
// Conditional aggregation rather than three queries: all three counts must
// describe the same instant, or the arithmetic between them (total - abandoned)
// describes a fleet that never existed. It is also one scan instead of three.
// deleted_at IS NULL is spelled out because raw SQL bypasses GORM's soft-delete
// scope.
//
// For a disconnected gateway the three buckets partition cleanly: too fresh to
// be failed, inside the window, or past it and abandoned.
func (r *GatewayRepo) CountFailureSummaryAllOrgs(
	ctx context.Context, window GatewayFailureWindow,
) (GatewayFailureCounts, error) {
	var counts GatewayFailureCounts
	err := r.db.WithContext(ctx).
		Table("gateways").
		Select("COUNT(*) AS total"+
			", COUNT(*) FILTER (WHERE "+failedGatewayCondition+") AS failed"+
			", COUNT(*) FILTER (WHERE "+abandonedGatewayCondition+") AS abandoned",
			window.StaleBefore, window.NotOlderThan, window.NotOlderThan).
		Where("deleted_at IS NULL AND " + managedGatewayCondition).
		Scan(&counts).Error
	if err != nil {
		return GatewayFailureCounts{}, fmt.Errorf("failed to count gateway failure summary: %w", err)
	}
	return counts, nil
}

// ListFailedGatewaysAllOrgs returns the failed gateways across every
// organization, oldest failure first, capped at limit rows.
//
// Oldest first because a truncated list should keep the longest-running
// failures, which are the ones worth naming. The cap is required, not
// defensive: this list is unbounded in the number of tenants and is served to a
// polling caller.
func (r *GatewayRepo) ListFailedGatewaysAllOrgs(
	ctx context.Context, window GatewayFailureWindow, limit int,
) ([]*models.Gateway, error) {
	if limit <= 0 {
		return []*models.Gateway{}, nil
	}
	var gateways []*models.Gateway
	err := r.db.WithContext(ctx).
		Model(&models.Gateway{}).
		Where(failedGatewayCondition, window.StaleBefore, window.NotOlderThan).
		// uuid breaks ties. Without it the "oldest N" page is not a stable set:
		// gateways that dropped in the same write batch share an updated_at, and
		// Postgres is free to order them differently between calls — so a capped
		// list could show a different subset each poll.
		Order("updated_at ASC, uuid ASC").
		Limit(limit).
		Find(&gateways).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list failed gateways: %w", err)
	}
	return gateways, nil
}
