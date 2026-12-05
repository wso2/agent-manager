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

package gwsvc

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"

	"github.com/google/uuid"
	"golang.org/x/sync/singleflight"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconfig"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwspec"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// PlatformGatewayService handles gateway business logic for API Platform integration
type PlatformGatewayService struct {
	gatewayRepo gwrepo.GatewayRepository
	tokenCache  *TokenCache
	// placer places environment-addressed gateway artifacts once a gateway is mapped to their environment. Nil
	// places nothing; the reconcile worker's slow placement pass still covers the mapping.
	placer EnvironmentPlacer
	// guard refuses to unmap a gateway from an environment it still serves. Nil refuses nothing.
	guard EnvironmentGuard
	// failure sets the platform gateway failure summary.
	failure gwconfig.Failure
	// tokenEvents closes a gateway's socket when the token it uses is revoked.
	tokenEvents GatewayTokenEvents
	// credentials gives each token a gateway-controller workload credential. Nil issues none.
	credentials GatewayCredentials
	// verifyTokenSfg serializes the DB lookup in VerifyToken per tokenPrefix, so a
	// burst of concurrent requests for the same (often forged) prefix triggers one
	// repository call instead of one per request. Different prefixes still run
	// concurrently — this is per-key, not a global lock.
	verifyTokenSfg singleflight.Group
}

// NewPlatformGatewayService creates a new platform gateway service.
func NewPlatformGatewayService(gatewayRepo gwrepo.GatewayRepository) *PlatformGatewayService {
	// Initialize token cache with 5 minute TTL
	tokenCache := NewTokenCache(5 * time.Minute)

	return &PlatformGatewayService{
		gatewayRepo: gatewayRepo,
		tokenCache:  tokenCache,
	}
}

// EnvironmentPlacer queues placing an environment's unplaced gateway artifacts on its gateways, and rendering them,
// without waiting for it (reconcile.Worker).
type EnvironmentPlacer interface {
	RequestPlaceEnv(ouID string, env uuid.UUID)
}

// WithEnvironmentPlacer makes every new gateway-environment mapping place the environment's artifacts after it
// commits. It is set after construction because the placer's kinds are built from services.
func (s *PlatformGatewayService) WithEnvironmentPlacer(placer EnvironmentPlacer) *PlatformGatewayService {
	s.placer = placer
	return s
}

// EnvironmentGuard reports whether a gateway holds placed rows for an environment's environment-addressed records,
// read through tx (reconcile.Core).
type EnvironmentGuard interface {
	ServesEnvironment(ctx context.Context, tx *gorm.DB, env, gateway uuid.UUID) (bool, error)
}

// WithEnvironmentGuard refuses to unmap a gateway from an environment while guard says it serves it.
func (s *PlatformGatewayService) WithEnvironmentGuard(guard EnvironmentGuard) *PlatformGatewayService {
	s.guard = guard
	return s
}

// GatewayTokenEvents tells the replica holding a gateway's socket that one of
// its tokens was revoked.
type GatewayTokenEvents interface {
	BroadcastGatewayTokenRevoked(gatewayID, tokenPrefix string) error
}

// WithTokenEvents makes revoking a token close the gateway's socket that uses it.
func (s *PlatformGatewayService) WithTokenEvents(e GatewayTokenEvents) *PlatformGatewayService {
	s.tokenEvents = e
	return s
}

// WithCredentials issues a gateway-controller workload credential with each token, and revokes it with the token
// and when the gateway is deleted.
func (s *PlatformGatewayService) WithCredentials(c GatewayCredentials) *PlatformGatewayService {
	s.credentials = c
	return s
}

// WithFailureSettings sets the window and threshold of the platform gateway failure summary.
func (s *PlatformGatewayService) WithFailureSettings(f gwconfig.Failure) *PlatformGatewayService {
	s.failure = f
	return s
}

// FailureSettings are the window and threshold of the platform gateway failure summary.
func (s *PlatformGatewayService) FailureSettings() gwconfig.Failure { return s.failure }

// placeEnvironments asks the worker to place the environments just mapped to a gateway of ouID. The request doesn't
// wait: rendering can call out of AMS, and a failure is retried by the worker's slow pass.
func (s *PlatformGatewayService) placeEnvironments(ouID string, environmentIDs []string) {
	if s.placer == nil {
		return
	}
	for _, environmentID := range environmentIDs {
		if env, err := uuid.Parse(environmentID); err == nil {
			s.placer.RequestPlaceEnv(ouID, env)
		}
	}
}

// GatewayResponse represents the gateway DTO
type GatewayResponse struct {
	ID                string                 `json:"id"`
	OrganizationID    string                 `json:"organizationId"`
	Token             string                 `json:"token,omitempty"`
	Name              string                 `json:"name"`
	DisplayName       string                 `json:"displayName"`
	Description       string                 `json:"description"`
	Properties        map[string]interface{} `json:"properties,omitempty"`
	Vhost             string                 `json:"vhost"`
	RuntimeURL        string                 `json:"runtimeUrl,omitempty"`
	IsCritical        bool                   `json:"isCritical"`
	FunctionalityType string                 `json:"functionalityType"`
	IsActive          bool                   `json:"isActive"`
	Hosting           string                 `json:"hosting"`
	// IdentityProviderMode is how a custom identity provider change reaches this
	// gateway; see identityProviderMode.
	IdentityProviderMode string    `json:"identityProviderMode"`
	CreatedAt            time.Time `json:"createdAt"`
	UpdatedAt            time.Time `json:"updatedAt"`
}

// gatewayHostingWire is the gateway's hosting as the API emits it: uppercase, like roles.
func gatewayHostingWire(gw *gwmodels.Gateway) string {
	if gw.IsManaged() {
		return string(gwspec.GATEWAYHOSTING_MANAGED)
	}
	return string(gwspec.GATEWAYHOSTING_SELF_HOSTED)
}

// Identity provider modes, as the API emits them. This service never patches a
// gateway's config, so it reports only these two; the API also defines APPLIED for a
// service that does.
const (
	// IdentityProviderModeManual: the gateway's owner edits its config.toml (self-hosted).
	IdentityProviderModeManual = "MANUAL"
	// IdentityProviderModeUnsupported: nothing applies a custom identity provider to the
	// gateway (managed), so adding one is refused; removing one is allowed.
	IdentityProviderModeUnsupported = "UNSUPPORTED"
)

// identityProviderMode is how a custom identity provider change reaches a gateway.
func identityProviderMode(gw *gwmodels.Gateway) string {
	if gw.IsManaged() {
		return IdentityProviderModeUnsupported
	}
	return IdentityProviderModeManual
}

// toGatewayResponse maps a stored gateway to its DTO; the one-time token is never part of it.
func toGatewayResponse(gw *gwmodels.Gateway) *GatewayResponse {
	return &GatewayResponse{
		IdentityProviderMode: identityProviderMode(gw),
		ID:                   gw.UUID.String(),
		OrganizationID:       gw.OUID,
		Name:                 gw.Name,
		DisplayName:          gw.DisplayName,
		Description:          gw.Description,
		Properties:           gw.Properties,
		Vhost:                gw.Vhost,
		RuntimeURL:           gw.RuntimeURL,
		IsCritical:           gw.IsCritical,
		FunctionalityType:    gw.GatewayFunctionalityType,
		IsActive:             gw.IsActive,
		Hosting:              gatewayHostingWire(gw),
		CreatedAt:            gw.CreatedAt,
		UpdatedAt:            gw.UpdatedAt,
	}
}

// GatewayListResponse represents a list of gateways
type GatewayListResponse struct {
	Count      int               `json:"count"`
	List       []GatewayResponse `json:"list"`
	Pagination Pagination        `json:"pagination"`
}

// TokenRotationResponse represents the response for token rotation
type TokenRotationResponse struct {
	ID        string `json:"id"`
	GatewayID string `json:"gatewayId"`
	Token     string `json:"token"`
	// WorkloadCredential is the gateway-controller workload credential issued with the token, if any.
	WorkloadCredential string    `json:"workloadCredential,omitempty"`
	CreatedAt          time.Time `json:"createdAt"`
	Message            string    `json:"message"`
}

// GatewayTokenInfo represents a token's metadata (no secret values exposed)
type GatewayTokenInfo struct {
	ID string `json:"id"`
	// Prefix is the token's first tokenPrefixShownLen characters, enough to match a
	// token in use to its entry but not to authenticate with.
	Prefix    string     `json:"prefix"`
	Status    string     `json:"status"`
	CreatedAt time.Time  `json:"createdAt"`
	RevokedAt *time.Time `json:"revokedAt,omitempty"`
}

// GatewayTokenListResponse represents a list of token metadata
type GatewayTokenListResponse struct {
	Count int                `json:"count"`
	List  []GatewayTokenInfo `json:"list"`
}

// GatewayStatusResponse represents lightweight gateway status
type GatewayStatusResponse struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	IsActive   bool   `json:"isActive"`
	IsCritical bool   `json:"isCritical"`
}

// GatewayStatusListResponse represents a list of gateway statuses
type GatewayStatusListResponse struct {
	Count      int                     `json:"count"`
	List       []GatewayStatusResponse `json:"list"`
	Pagination Pagination              `json:"pagination"`
}

// GatewayArtifact represents an artifact deployed to a gateway
type GatewayArtifact struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Kind      string    `json:"kind"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// GatewayArtifactListResponse represents a list of gateway artifacts
type GatewayArtifactListResponse struct {
	Count      int               `json:"count"`
	List       []GatewayArtifact `json:"list"`
	Pagination Pagination        `json:"pagination"`
}

// Pagination represents pagination metadata
type Pagination struct {
	Total  int `json:"total"`
	Offset int `json:"offset"`
	Limit  int `json:"limit"`
}

// RegisterGateway registers a new gateway with organization validation
func (s *PlatformGatewayService) RegisterGateway(
	ouID, name, displayName, description, vhost, runtimeURL string,
	isCritical bool, functionalityType string,
	properties map[string]interface{},
	environmentIDs []string,
	hosting string,
) (*GatewayResponse, error) {
	// 1. Validate inputs. The trimmed values are the ones checked for uniqueness and stored.
	name, displayName = strings.TrimSpace(name), strings.TrimSpace(displayName)
	if err := s.validateGatewayInput(ouID, name, displayName, vhost); err != nil {
		return nil, err
	}
	if err := validateGatewayRuntimeURL(runtimeURL); err != nil {
		return nil, err
	}

	role, err := normalizeGatewayRole(functionalityType)
	if err != nil {
		return nil, err
	}

	// 3. Check gateway name uniqueness within organization
	existing, err := s.gatewayRepo.GetByNameAndOrgID(name, ouID)
	if err != nil && !errors.Is(err, gwerr.ErrGatewayNotFound) {
		return nil, fmt.Errorf("failed to check gateway name uniqueness: %w", err)
	}
	if existing != nil {
		return nil, gwerr.ErrGatewayAlreadyExists
	}

	// 4. Generate UUID for gateway
	gatewayID := uuid.New().String()

	// 5. Parse and create Gateway model
	gatewayUUID, err := uuid.Parse(gatewayID)
	if err != nil {
		return nil, fmt.Errorf("invalid gateway UUID: %w", err)
	}

	// Initialize properties as empty map if nil (database column is NOT NULL)
	if properties == nil {
		properties = make(map[string]interface{})
	}

	gateway := &gwmodels.Gateway{
		UUID:                     gatewayUUID,
		OUID:                     ouID,
		Name:                     name,
		DisplayName:              displayName,
		Description:              description,
		Properties:               properties,
		Vhost:                    vhost,
		RuntimeURL:               strings.TrimSpace(runtimeURL),
		IsCritical:               isCritical,
		GatewayFunctionalityType: role,
		Hosting:                  hosting,
		CreatedAt:                time.Now(),
		UpdatedAt:                time.Now(),
	}

	// Dedupe: a repeated environment ID would re-enter assignGatewayToEnvironmentTx in the
	// same tx, where the pooled-connection existence check cannot see the first insert.
	seenEnvIDs := make(map[string]struct{}, len(environmentIDs))
	uniqueEnvIDs := make([]string, 0, len(environmentIDs))
	for _, envID := range environmentIDs {
		if _, ok := seenEnvIDs[envID]; ok {
			continue
		}
		seenEnvIDs[envID] = struct{}{}
		uniqueEnvIDs = append(uniqueEnvIDs, envID)
	}

	if len(uniqueEnvIDs) > 1 {
		return nil, fmt.Errorf("%w: a gateway serves exactly one environment, got %d",
			gwerr.ErrGatewayEnvironmentFixed, len(uniqueEnvIDs))
	}

	if err := s.gatewayRepo.Transaction(func(tx *gorm.DB) error {
		if err := s.gatewayRepo.CreateTx(tx, gateway); err != nil {
			return fmt.Errorf("error while registering gateway: %w", err)
		}
		for _, envID := range uniqueEnvIDs {
			if err := s.assignGatewayToEnvironmentTx(tx, gateway, envID); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	s.placeEnvironments(gateway.OUID, uniqueEnvIDs)

	return toGatewayResponse(gateway), nil
}

// GatewayListFilters contains optional filters for listing gateways
type GatewayListFilters struct {
	FunctionalityType *string // Filter by gateway role (ingress, egress, both)
	Status            *bool   // Filter by is_active status
	EnvironmentID     *string // Filter by environment UUID
	Hosting           string  // Filter by hosting (managed, self_hosted); empty for any
}

// ListGateways retrieves gateways with constitution-compliant envelope structure and DB-level pagination
func (s *PlatformGatewayService) ListGateways(ouID *string, filters *GatewayListFilters, limit, offset int) (*GatewayListResponse, error) {
	// Build filter options
	filterOpts := gwrepo.GatewayFilterOptions{
		Limit:  limit,
		Offset: offset,
	}

	if ouID != nil && *ouID != "" {
		filterOpts.OrganizationID = *ouID
	}

	if filters != nil {
		if filters.FunctionalityType != nil {
			// Route the raw query value through the same alias normalization used at
			// registration (REGULAR -> both, AI -> egress) so the filter matches the
			// canonical roles actually stored in the database.
			normalized, err := normalizeGatewayRole(*filters.FunctionalityType)
			if err != nil {
				return nil, err
			}
			filterOpts.FunctionalityType = &normalized
		}
		filterOpts.Status = filters.Status
		filterOpts.EnvironmentID = filters.EnvironmentID
		filterOpts.Hosting = filters.Hosting
	}

	// Get total count (without pagination)
	total, err := s.gatewayRepo.CountWithFilters(filterOpts)
	if err != nil {
		return nil, fmt.Errorf("failed to count gateways: %w", err)
	}

	// Get paginated results
	gateways, err := s.gatewayRepo.ListWithFilters(filterOpts)
	if err != nil {
		return nil, fmt.Errorf("failed to list gateways: %w", err)
	}

	// Convert to DTOs
	responses := make([]GatewayResponse, 0, len(gateways))
	for _, gw := range gateways {
		responses = append(responses, *toGatewayResponse(gw))
	}

	// Build constitution-compliant list response with pagination metadata
	listResponse := &GatewayListResponse{
		Count: len(responses),
		List:  responses,
		Pagination: Pagination{
			Total:  int(total),
			Offset: offset,
			Limit:  limit,
		},
	}

	return listResponse, nil
}

// resolveGateway looks the identifier up as a UUID, falling back to a name lookup
// within the org. A non-UUID identifier used to be rejected with a bare error that
// matched no case in handleGatewayErrors and surfaced as HTTP 500.
func (s *PlatformGatewayService) resolveGateway(identifier, ouID string) (*gwmodels.Gateway, error) {
	if _, err := uuid.Parse(identifier); err != nil {
		return normalizeGatewayLookup(s.gatewayRepo.GetByNameAndOrgID(identifier, ouID))
	}
	return normalizeGatewayLookup(s.gatewayRepo.GetByUUID(identifier))
}

// normalizeGatewayLookup reduces either repository lookup's "no such row" shapes — a
// gorm not-found error, the repository's own sentinel, or a nil gateway with no error
// — to ErrGatewayNotFound, and wraps anything else with context. Both branches of
// resolveGateway need this: a raw repository error matches no case in
// handleGatewayErrors and surfaces as a 500, and a nil gateway returned without an
// error is dereferenced by GetGateway.
func normalizeGatewayLookup(gateway *gwmodels.Gateway, err error) (*gwmodels.Gateway, error) {
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, gwerr.ErrGatewayNotFound) {
			return nil, gwerr.ErrGatewayNotFound
		}
		return nil, fmt.Errorf("failed to get gateway: %w", err)
	}
	if gateway == nil {
		return nil, gwerr.ErrGatewayNotFound
	}
	return gateway, nil
}

// GetGateway retrieves a gateway by UUID or by name, matching what the spec
// advertises for the path parameter ("Gateway UUID or name").
func (s *PlatformGatewayService) GetGateway(gatewayID, ouID string) (*GatewayResponse, error) {
	gateway, err := s.resolveGateway(gatewayID, ouID)
	if err != nil {
		return nil, err
	}

	if gateway.OUID != ouID {
		return nil, gwerr.ErrGatewayNotFound
	}

	return toGatewayResponse(gateway), nil
}

// orgGateway returns the organization's gateway named by a UUID or, failing that shape, a name.
// Names can't be UUID-shaped, so each value selects at most one gateway.
func (s *PlatformGatewayService) orgGateway(gatewayID, ouID string) (*gwmodels.Gateway, error) {
	gateway, err := s.resolveGateway(strings.TrimSpace(gatewayID), ouID)
	if err != nil {
		return nil, err
	}
	if gateway.OUID != ouID {
		return nil, gwerr.ErrGatewayNotFound
	}
	return gateway, nil
}

// SaveGatewayPolicyManifest stores the policy manifest a gateway pushed in the manifest
// cache. A gateway pushes its full manifest each time its control-plane WebSocket
// (re)connects; the manifest is large and replaced by the next connect, so it is not
// written to the jsonb column. The cache keeps the newest copy per gateway: a push
// describes only the gateway that sent it.
func (s *PlatformGatewayService) SaveGatewayPolicyManifest(ctx context.Context, gatewayID string, manifest map[string]interface{}) error {
	gateway, err := s.gatewayRepo.GetByUUID(gatewayID)
	if err != nil {
		return err
	}
	if gateway == nil {
		return gwerr.ErrGatewayNotFound
	}
	slog.Info("Saving gateway policy manifest for gateway", "gatewayID", gatewayID)

	return gatewayManifestCache.Set(ctx, gateway.UUID.String(), manifest)
}

// UpdateGateway updates gateway details
func (s *PlatformGatewayService) UpdateGateway(
	gatewayID, ouID string,
	description, displayName *string,
	isCritical *bool,
	properties *map[string]interface{},
	runtimeURL *string,
) (*GatewayResponse, error) {
	// Get existing gateway
	gateway, err := s.gatewayRepo.GetByUUID(gatewayID)
	if err != nil {
		return nil, err
	}
	if gateway == nil {
		return nil, gwerr.ErrGatewayNotFound
	}
	if gateway.OUID != ouID {
		return nil, gwerr.ErrGatewayNotFound
	}

	if description != nil {
		gateway.Description = *description
	}
	if displayName != nil {
		if err := validateGatewayDisplayName(*displayName); err != nil {
			return nil, err
		}
		gateway.DisplayName = *displayName
	}
	if isCritical != nil {
		gateway.IsCritical = *isCritical
	}
	if properties != nil {
		gateway.Properties = *properties
	}
	// The address is mutable — unlike the role it is a fact about placement, so a stale
	// one is simply wrong. Validated on every write for the same reason as at registration.
	if runtimeURL != nil {
		if !gateway.IsManaged() && strings.TrimSpace(*runtimeURL) != "" {
			return nil, httpx.NewInvalidInputError("A self-hosted gateway has no runtime URL",
				"runtimeURL set on self-hosted gateway "+gateway.UUID.String())
		}
		if err := validateGatewayRuntimeURL(*runtimeURL); err != nil {
			return nil, err
		}
		gateway.RuntimeURL = strings.TrimSpace(*runtimeURL)
	}
	gateway.UpdatedAt = time.Now()

	err = s.gatewayRepo.UpdateGateway(gateway)
	if err != nil {
		return nil, err
	}

	return toGatewayResponse(gateway), nil
}

// DeleteGateway deletes a gateway after verifying no active deployments exist
func (s *PlatformGatewayService) DeleteGateway(ctx context.Context, gatewayID, ouID string) error {
	// Validate UUID format
	if _, err := uuid.Parse(gatewayID); err != nil {
		return errors.New("invalid UUID format")
	}

	// Verify gateway exists and belongs to organization
	gateway, err := s.gatewayRepo.GetByUUID(gatewayID)
	if err != nil {
		return err
	}
	if gateway == nil {
		return gwerr.ErrGatewayNotFound
	}
	if gateway.OUID != ouID {
		return gwerr.ErrGatewayNotFound
	}

	// Reject deletion if the gateway has active deployments (LLM providers/proxies)
	hasDeployments, err := s.gatewayRepo.HasGatewayDeployments(gatewayID, ouID)
	if err != nil {
		return fmt.Errorf("failed to check gateway deployments: %w", err)
	}
	if hasDeployments {
		return gwerr.ErrGatewayHasDeployments
	}

	// Its controller's credentials go first: a gateway that could not be deleted keeps no live credential it can't
	// account for, and one deleted keeps none at all.
	if s.credentials != nil {
		if err := s.credentials.RevokeGateway(ctx, gateway.UUID); err != nil {
			return err
		}
	}

	err = s.gatewayRepo.Delete(gatewayID, ouID)
	if err != nil {
		return err
	}

	// Invalidate all cached tokens for this gateway and drop its cached policy manifest.
	// The manifest is advisory, so failing to drop it doesn't fail a committed delete.
	s.tokenCache.InvalidateGateway(gateway.UUID)
	if err := gatewayManifestCache.Delete(context.Background(), gateway.UUID.String()); err != nil {
		slog.Warn("failed to drop deleted gateway's cached policy manifest", "gatewayID", gatewayID, "error", err)
	}
	slog.Info("gateway deleted and cache invalidated", "gatewayID", gatewayID)

	return nil
}

// VerifyToken verifies a plain-text token and returns the associated gateway
// Optimized O(1) approach using UUID prefix:
// 1. Extract UUID prefix from token (format: {UUID}-{random})
// 2. Single indexed DB lookup by prefix (WHERE token_prefix = ? AND status = 'active')
// 3. Verify token hash with constant-time comparison
// 4. Return gateway or cache result
//
// Takes ctx so that a client disconnecting mid-request (or an upstream timeout)
// actually cancels the in-flight DB query instead of letting it run to
// completion regardless. This endpoint is reachable with no authentication at
// all — any caller can submit an arbitrary UUID-shaped prefix — so a request
// that can't be cancelled turns into an amplification primitive: enough
// concurrent fake keys pin one DB connection each for the full query duration.
func (s *PlatformGatewayService) VerifyToken(ctx context.Context, plainToken string) (*gwmodels.PlatformGateway, error) {
	start := time.Now()
	defer func() {
		slog.Debug("token verification completed", "duration_ms", time.Since(start).Milliseconds())
	}()

	if plainToken == "" {
		slog.Warn("token verification failed: empty token")
		return nil, errors.New("token is required")
	}

	// Step 1: Extract UUID prefix from token (format: UUID-random)
	// Example: "550e8400-e29b-41d4-a716-446655440000-kQpL8vK9..."
	parts := strings.SplitN(plainToken, "-", 6) // UUID has 5 dashes, so split into 6 parts
	if len(parts) < 6 {
		slog.Warn("token verification failed: invalid token format")
		return nil, errors.New("invalid token")
	}

	// Reconstruct UUID prefix (first 5 parts joined with dashes)
	tokenPrefix := strings.Join(parts[:5], "-")

	// Validate UUID format
	if _, err := uuid.Parse(tokenPrefix); err != nil {
		slog.Warn("token verification failed: invalid UUID prefix")
		return nil, errors.New("invalid token")
	}

	// Step 2: Check cache first using prefix as key
	// This is O(1) lookup without any hashing required
	if entry, found := s.tokenCache.Get(tokenPrefix); found {
		// Verify token hash with constant-time comparison (cache stores hash+salt)
		if verifyToken(plainToken, entry.TokenHash, entry.Salt) {
			// Cache hit with valid hash - return cached gateway directly
			slog.Debug("token verified from cache", "tokenPrefix", tokenPrefix, "gatewayUUID", entry.GatewayUUID)
			return entry.Gateway, nil
		}
		// Hash mismatch - token was rotated/revoked, invalidate stale cache
		slog.Warn("cached token hash mismatch, invalidating cache", "tokenPrefix", tokenPrefix)
		s.tokenCache.Invalidate(tokenPrefix)
	}

	// Step 3: Skip the DB entirely for a prefix already confirmed absent recently.
	// Any caller can submit an arbitrary UUID-shaped prefix with no authentication,
	// so without this a burst of fake keys turns into one real DB query per key,
	// every time, forever.
	if s.tokenCache.IsKnownMiss(tokenPrefix) {
		slog.Debug("token verification failed: known-miss prefix, DB lookup skipped", "tokenPrefix", tokenPrefix)
		return nil, errors.New("invalid token")
	}

	// Steps 4-7: Cache miss - look up the token and gateway, serialized per
	// tokenPrefix via singleflight. A burst of concurrent requests for the same
	// prefix (fake or real) would otherwise each start their own DB round trip;
	// coalescing them into one caller-in-flight collapses that to a single
	// repository call, with the result (or error) shared to every waiter.
	// Different prefixes are unaffected and still proceed fully concurrently.
	type verifyResult struct {
		gateway *gwmodels.PlatformGateway
	}
	v, err, _ := s.verifyTokenSfg.Do(tokenPrefix, func() (interface{}, error) {
		// Re-check under the per-prefix key: another request for this exact
		// prefix may have already run to completion and recorded a miss while
		// this call was waiting to be admitted.
		if s.tokenCache.IsKnownMiss(tokenPrefix) {
			return nil, errors.New("invalid token")
		}

		token, tokenErr := s.gatewayRepo.GetActiveTokenByPrefix(ctx, tokenPrefix)
		if tokenErr != nil {
			if errors.Is(tokenErr, gorm.ErrRecordNotFound) {
				s.tokenCache.RecordMiss(tokenPrefix)
				slog.Warn("token verification failed: no active token with prefix", "tokenPrefix", tokenPrefix)
				return nil, errors.New("invalid token")
			}
			slog.Error("failed to lookup token by prefix", "tokenPrefix", tokenPrefix, "error", tokenErr)
			return nil, fmt.Errorf("failed to verify token: %w", tokenErr)
		}

		if token == nil {
			s.tokenCache.RecordMiss(tokenPrefix)
			slog.Warn("token verification failed: no active token with prefix", "tokenPrefix", tokenPrefix)
			return nil, errors.New("invalid token")
		}

		// Step 5: Verify token hash with constant-time comparison
		if !verifyToken(plainToken, token.TokenHash, token.Salt) {
			slog.Warn("token verification failed: hash mismatch", "tokenPrefix", tokenPrefix)
			return nil, errors.New("invalid token")
		}

		// Step 6: Get gateway (only on cache miss)
		gateway, gwErr := s.gatewayRepo.GetByUUID(token.GatewayUUID.String())
		if gwErr != nil {
			slog.Error("failed to get gateway for valid token", "gatewayUUID", token.GatewayUUID, "error", gwErr)
			return nil, fmt.Errorf("failed to get gateway: %w", gwErr)
		}

		if gateway == nil {
			slog.Warn("gateway not found for valid token", "gatewayUUID", token.GatewayUUID)
			return nil, gwerr.ErrGatewayNotFound
		}

		// Step 7: Cache the valid token using prefix as key (stores full gateway + hash + salt)
		s.tokenCache.Set(tokenPrefix, token.GatewayUUID, gateway, token.TokenHash, token.Salt)

		return verifyResult{gateway: gateway}, nil
	})
	if err != nil {
		return nil, err
	}
	gateway := v.(verifyResult).gateway
	slog.Info("token verified successfully and cached", "tokenPrefix", tokenPrefix, "gatewayUUID", gateway.UUID)

	return gateway, nil
}

// VerifyWorkload returns the gateway a gateway-controller workload token names: its subject is the gateway's id, in
// the token's organization.
func (s *PlatformGatewayService) VerifyWorkload(wl modkit.Workload) (*gwmodels.PlatformGateway, error) {
	if wl.Name != GatewayControllerWorkload {
		return nil, errors.New("not a gateway controller's workload token")
	}
	if _, err := uuid.Parse(wl.Subject); err != nil {
		return nil, errors.New("invalid workload token subject")
	}
	return s.orgGateway(wl.Subject, wl.OrgID)
}

// RotateToken generates a new token for a gateway (max 2 active tokens), with a gateway-controller workload
// credential.
func (s *PlatformGatewayService) RotateToken(ctx context.Context, gatewayID, ouID string) (*TokenRotationResponse, error) {
	// 1. Validate gateway exists
	gateway, err := s.orgGateway(gatewayID, ouID)
	if err != nil {
		return nil, err
	}
	gatewayID = gateway.UUID.String()

	// 2. Count active tokens
	activeCount, err := s.gatewayRepo.CountActiveTokens(gatewayID)
	if err != nil {
		return nil, fmt.Errorf("failed to count active tokens: %w", err)
	}

	// 3. Check max 2 active tokens limit
	if activeCount >= 2 {
		return nil, gwerr.ErrGatewayTokenLimitReached
	}

	// 4. Generate new plain-text token with unique prefix and salt
	plainToken, tokenPrefix, err := generateToken()
	if err != nil {
		return nil, fmt.Errorf("failed to generate token: %w", err)
	}

	saltBytes, err := generateSalt()
	if err != nil {
		return nil, fmt.Errorf("failed to generate salt: %w", err)
	}

	// 5. Hash new token
	tokenHash := hashToken(plainToken, saltBytes)
	saltHex := hex.EncodeToString(saltBytes)

	// 6. Create new GatewayToken model with prefix for fast lookup
	tokenID := uuid.New()
	gatewayToken := &gwmodels.GatewayToken{
		UUID:        tokenID,
		GatewayUUID: uuid.MustParse(gatewayID),
		TokenPrefix: tokenPrefix, // UUID prefix for indexed lookup
		TokenHash:   tokenHash,
		Salt:        saltHex,
		Status:      "active",
		CreatedAt:   time.Now(),
		RevokedAt:   nil,
	}

	// 7. Insert token using repository
	if err := s.gatewayRepo.CreateToken(gatewayToken); err != nil {
		return nil, fmt.Errorf("failed to create token: %w", err)
	}

	// 8. Issue the controller's workload credential with it. Without one the token is revoked again, so a token
	// is never handed out without its credential.
	var credential string
	if s.credentials != nil {
		if credential, err = s.credentials.Issue(ctx, gateway, tokenID); err != nil {
			if revokeErr := s.gatewayRepo.RevokeToken(tokenID.String()); revokeErr != nil {
				slog.Error("failed to revoke a token issued without its workload credential", "tokenID", tokenID, "error", revokeErr)
			}
			return nil, err
		}
	}

	// 9. Return TokenRotationResponse
	response := &TokenRotationResponse{
		ID:                 tokenID.String(),
		GatewayID:          gatewayID,
		Token:              plainToken,
		WorkloadCredential: credential,
		CreatedAt:          gatewayToken.CreatedAt,
		Message:            "New token generated successfully. Old token remains active until revoked.",
	}

	return response, nil
}

// ListTokens retrieves all active tokens for a gateway (metadata only - no secret values)
func (s *PlatformGatewayService) ListTokens(gatewayID, ouID string) (*GatewayTokenListResponse, error) {
	// 1. Validate gateway exists and belongs to organization
	gateway, err := s.orgGateway(gatewayID, ouID)
	if err != nil {
		return nil, err
	}
	gatewayID = gateway.UUID.String()

	// 2. Fetch all active tokens for the gateway
	activeTokens, err := s.gatewayRepo.GetActiveTokensByGatewayUUID(gatewayID)
	if err != nil {
		return nil, fmt.Errorf("failed to get tokens: %w", err)
	}

	// 3. Map to metadata DTOs (never expose hash/salt or the full lookup prefix)
	tokens := make([]GatewayTokenInfo, 0, len(activeTokens))
	for _, t := range activeTokens {
		tokens = append(tokens, GatewayTokenInfo{
			ID:        t.UUID.String(),
			Prefix:    shownTokenPrefix(t.TokenPrefix),
			Status:    t.Status,
			CreatedAt: t.CreatedAt,
			RevokedAt: t.RevokedAt,
		})
	}

	return &GatewayTokenListResponse{
		Count: len(tokens),
		List:  tokens,
	}, nil
}

// RevokeTokenByID revokes a token, and the workload credential issued with it, and invalidates it from cache
func (s *PlatformGatewayService) RevokeTokenByID(ctx context.Context, tokenID, gatewayID, ouID string) error {
	// 1. Validate gateway exists and belongs to organization
	gateway, err := s.orgGateway(gatewayID, ouID)
	if err != nil {
		return err
	}
	gatewayID = gateway.UUID.String()

	// 2. Get token details before revocation (for cache invalidation)
	token, err := s.gatewayRepo.GetTokenByUUID(tokenID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return gwerr.ErrGatewayTokenNotFound
		}
		return fmt.Errorf("failed to get token: %w", err)
	}

	// Verify token belongs to the specified gateway
	if token.GatewayUUID.String() != gatewayID {
		return gwerr.ErrGatewayTokenNotFound
	}

	// 3. Revoke the workload credential issued with it, then the token in database
	if s.credentials != nil {
		if err := s.credentials.RevokeToken(ctx, token.UUID); err != nil {
			return err
		}
	}
	if err := s.gatewayRepo.RevokeToken(tokenID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return gwerr.ErrGatewayTokenNotFound
		}
		return fmt.Errorf("failed to revoke token: %w", err)
	}

	// 4. Invalidate from cache using token prefix
	s.tokenCache.Invalidate(token.TokenPrefix)
	slog.Info("token revoked and cache invalidated", "tokenID", tokenID, "tokenPrefix", token.TokenPrefix, "gatewayID", gatewayID)

	// 5. Close the gateway's live socket if it uses the token. The token is
	// already revoked, so a failure here only delays the close until the
	// controller next reconnects.
	if s.tokenEvents != nil {
		if err := s.tokenEvents.BroadcastGatewayTokenRevoked(gatewayID, token.TokenPrefix); err != nil {
			slog.Warn("failed to publish the token revocation to the gateway's socket", "gatewayID", gatewayID, "error", err)
		}
	}

	return nil
}

// InvalidateGatewayTokensCache invalidates all cached tokens for a gateway
// Useful when a gateway is deleted or its security context changes
func (s *PlatformGatewayService) InvalidateGatewayTokensCache(gatewayUUID uuid.UUID) {
	s.tokenCache.InvalidateGateway(gatewayUUID)
}

// GetGatewayStatus retrieves gateway status information for polling
func (s *PlatformGatewayService) GetGatewayStatus(ctx context.Context, ouID string, gatewayID *string) (*GatewayStatusListResponse, error) {
	// Validate organizationId is provided and valid
	if strings.TrimSpace(ouID) == "" {
		return nil, errors.New("organization name is required")
	}

	var gateways []*gwmodels.Gateway
	var err error

	// If gatewayId is provided, get specific gateway
	if gatewayID != nil && *gatewayID != "" {
		gateway, err := s.gatewayRepo.GetByUUID(*gatewayID)
		if err != nil {
			return nil, fmt.Errorf("failed to get gateway: %w", err)
		}
		if gateway == nil {
			return nil, gwerr.ErrGatewayNotFound
		}
		// Check organization access
		if gateway.OUID != ouID {
			return nil, gwerr.ErrGatewayNotFound
		}
		gateways = []*gwmodels.Gateway{gateway}
	} else {
		// Get all gateways for organization
		gateways, err = s.gatewayRepo.GetByOrganizationID(ctx, ouID)
		if err != nil {
			return nil, fmt.Errorf("failed to list gateways: %w", err)
		}
	}

	// Convert to lightweight status DTOs
	statusResponses := make([]GatewayStatusResponse, 0, len(gateways))
	for _, gw := range gateways {
		statusResponses = append(statusResponses, GatewayStatusResponse{
			ID:         gw.UUID.String(),
			Name:       gw.Name,
			IsActive:   gw.IsActive,
			IsCritical: gw.IsCritical,
		})
	}

	// Build constitution-compliant list response
	listResponse := &GatewayStatusListResponse{
		Count: len(statusResponses),
		List:  statusResponses,
		Pagination: Pagination{
			Total:  len(statusResponses),
			Offset: 0,
			Limit:  len(statusResponses),
		},
	}

	return listResponse, nil
}

// UpdateGatewayActiveStatus updates the active status of a gateway
func (s *PlatformGatewayService) UpdateGatewayActiveStatus(gatewayID string, isActive bool) error {
	return s.gatewayRepo.UpdateActiveStatus(gatewayID, isActive)
}

// resolveGatewayUUID resolves a gateway identifier (UUID or name) to its UUID,
// scoped to the organization.
func (s *PlatformGatewayService) resolveGatewayUUID(gatewayID, ouID string) (string, error) {
	gw, err := s.orgGateway(gatewayID, ouID)
	if err != nil {
		return "", err
	}
	return gw.UUID.String(), nil
}

// UpsertIdentityProvider creates or updates an identity provider mirror row for a
// gateway. System provenance is derived from the well-known provider names.
//
// Only the mirror is written: a self-hosted gateway's owner adds the key manager to its
// config.toml (the console shows the entry). A custom provider is refused for a gateway
// whose mode is UNSUPPORTED (managed): nothing would apply it, yet agent OAuth
// validation would accept its issuer. System providers are recorded for any gateway.
func (s *PlatformGatewayService) UpsertIdentityProvider(ctx context.Context, gatewayID, ouID, name, issuer, jwksURI, description string, skipTLS bool) (*gwmodels.GatewayIdentityProvider, error) {
	if name == gwmodels.ReservedIdentityProviderName {
		return nil, httpx.ErrInvalidInput
	}
	gw, err := s.orgGateway(gatewayID, ouID)
	if err != nil {
		return nil, err
	}
	gwUUID := gw.UUID
	providerType, err := s.identityProviderType(gwUUID.String(), name)
	if err != nil {
		return nil, err
	}
	if providerType == gwmodels.IdentityProviderTypeCustom && identityProviderMode(gw) == IdentityProviderModeUnsupported {
		return nil, gwerr.ErrGatewayIdentityProviderUnsupported
	}
	now := time.Now()
	provider := &gwmodels.GatewayIdentityProvider{
		UUID:              uuid.New(),
		GatewayUUID:       gwUUID,
		Name:              name,
		Issuer:            issuer,
		JWKSUri:           jwksURI,
		Description:       description,
		Type:              providerType,
		JWKSSkipTLSVerify: skipTLS,
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	if err := s.gatewayRepo.UpsertIdentityProvider(provider); err != nil {
		return nil, err
	}
	return provider, nil
}

// identityProviderType classifies a provider by what is recorded, not by its name
// alone: a fixed well-known name (ThunderKeyManager) is system, and so is a name the
// platform already recorded as system on this gateway (an env-Thunder provider).
// Anything else is custom, including a new name that looks like an env-Thunder one,
// so a caller can neither skip the managed-gateway refusal nor record a provider
// that can't be removed by picking its name.
func (s *PlatformGatewayService) identityProviderType(gatewayUUID, name string) (string, error) {
	if gwmodels.IsWellKnownSystemIdentityProvider(name) {
		return gwmodels.IdentityProviderTypeSystem, nil
	}
	existing, err := s.gatewayRepo.ListIdentityProvidersByGateway(gatewayUUID)
	if err != nil {
		return "", fmt.Errorf("failed to list identity providers: %w", err)
	}
	for _, p := range existing {
		if p.Name == name && p.Type == gwmodels.IdentityProviderTypeSystem {
			return gwmodels.IdentityProviderTypeSystem, nil
		}
	}
	return gwmodels.IdentityProviderTypeCustom, nil
}

// DeleteIdentityProvider removes an identity provider mirror row for a gateway.
// System providers cannot be deleted (enforced in the repository, by recorded type).
func (s *PlatformGatewayService) DeleteIdentityProvider(ctx context.Context, gatewayID, ouID, name string) error {
	gw, err := s.orgGateway(gatewayID, ouID)
	if err != nil {
		return err
	}
	return s.gatewayRepo.DeleteIdentityProvider(gw.UUID.String(), name)
}

// ListIdentityProvidersByGateway lists the identity providers mirrored for a gateway.
func (s *PlatformGatewayService) ListIdentityProvidersByGateway(gatewayID, ouID string) ([]gwmodels.GatewayIdentityProvider, error) {
	gwUUIDStr, err := s.resolveGatewayUUID(gatewayID, ouID)
	if err != nil {
		return nil, err
	}
	return s.gatewayRepo.ListIdentityProvidersByGateway(gwUUIDStr)
}

// ListIdentityProvidersByEnvironment lists the identity providers available in an
// environment (union over the environment's gateways).
func (s *PlatformGatewayService) ListIdentityProvidersByEnvironment(environmentID string) ([]gwmodels.GatewayIdentityProvider, error) {
	return s.gatewayRepo.ListIdentityProvidersByEnvironment(environmentID)
}

// ListIdentityProvidersByOrg lists every identity provider across the org's
// gateways, enriched with gateway + environment context.
func (s *PlatformGatewayService) ListIdentityProvidersByOrg(ouID string) ([]gwrepo.IdentityProviderWithContext, error) {
	return s.gatewayRepo.ListIdentityProvidersByOrg(ouID)
}

// AssignGatewayToEnvironment maps a gateway to an environment, enforcing the
// one-ingress-capable-gateway-per-environment cap. This is the single membership choke
// point — RegisterGateway drives the same transactional helper.
func (s *PlatformGatewayService) AssignGatewayToEnvironment(gatewayID, environmentID string) error {
	if _, err := uuid.Parse(gatewayID); err != nil {
		return fmt.Errorf("%w: invalid gateway UUID %q", httpx.ErrBadRequest, gatewayID)
	}
	gateway, err := s.gatewayRepo.GetByUUID(gatewayID)
	if err != nil {
		return err
	}
	if gateway == nil {
		return gwerr.ErrGatewayNotFound
	}
	if !gateway.IsManaged() {
		if err := s.refuseSelfHostedNewEnvironment(gateway, environmentID); err != nil {
			return err
		}
	}
	if err := s.gatewayRepo.Transaction(func(tx *gorm.DB) error {
		return s.assignGatewayToEnvironmentTx(tx, gateway, environmentID)
	}); err != nil {
		return err
	}
	s.placeEnvironments(gateway.OUID, []string{environmentID})
	return nil
}

// refuseSelfHostedNewEnvironment refuses to map a self-hosted gateway to an environment it is not already mapped
// to. Registration maps it through assignGatewayToEnvironmentTx, so the check lives only on the public route.
func (s *PlatformGatewayService) refuseSelfHostedNewEnvironment(gateway *gwmodels.Gateway, environmentID string) error {
	envUUID, err := uuid.Parse(environmentID)
	if err != nil {
		return fmt.Errorf("%w: invalid environment UUID %q", httpx.ErrBadRequest, environmentID)
	}
	exists, err := s.gatewayRepo.EnvironmentMappingExists(gateway.UUID.String(), envUUID.String())
	if err != nil {
		return fmt.Errorf("failed to check existing mapping: %w", err)
	}
	if !exists {
		return errSelfHostedEnvironmentFixed
	}
	return nil
}

// assignGatewayToEnvironmentTx performs the capped, locked mapping insert inside an
// existing transaction.
//
// The advisory locks are taken before the existence check so the check-then-insert window
// is serialised per environment (ingress cap) and per gateway (one environment each). The existence check sits inside the lock so an
// idempotent re-assign of an already-mapped gateway returns before the count runs and
// can never count itself.
//
// Egress-capable gateways are never counted against the ingress cap: egress is uncapped.
// Every role is still refused a second environment.
func (s *PlatformGatewayService) assignGatewayToEnvironmentTx(
	tx *gorm.DB, gateway *gwmodels.Gateway, environmentID string,
) error {
	envUUID, err := uuid.Parse(environmentID)
	if err != nil {
		return fmt.Errorf("%w: invalid environment UUID %q", httpx.ErrBadRequest, environmentID)
	}
	envIDStr := envUUID.String()

	if err := s.gatewayRepo.AcquireGatewayLock(tx, gateway.UUID.String()); err != nil {
		return fmt.Errorf("failed to lock gateway %s: %w", gateway.UUID, err)
	}
	if err := s.gatewayRepo.AcquireEnvironmentLock(tx, envIDStr); err != nil {
		return fmt.Errorf("failed to lock environment %s: %w", envIDStr, err)
	}

	// Reads on the pooled connection (not tx) are safe here: the advisory lock is
	// held until commit, so a competing writer has already committed by the time
	// this lock grant returns, and READ COMMITTED guarantees that commit is visible.
	exists, err := s.gatewayRepo.EnvironmentMappingExists(gateway.UUID.String(), envIDStr)
	if err != nil {
		return fmt.Errorf("failed to check existing mapping: %w", err)
	}
	if exists {
		return nil // already assigned
	}

	mappings, err := s.gatewayRepo.GetEnvironmentMappingsByGatewayID(gateway.UUID.String())
	if err != nil {
		return fmt.Errorf("failed to read gateway mappings: %w", err)
	}
	if len(mappings) > 0 {
		return fmt.Errorf("%w: gateway %s is already mapped to environment %s",
			gwerr.ErrGatewayEnvironmentFixed, gateway.UUID, mappings[0].EnvironmentUUID)
	}

	if gateway.IsIngressCapable() {
		count, err := s.gatewayRepo.CountIngressCapableInEnvironment(tx, envIDStr)
		if err != nil {
			return err
		}
		if count > 0 {
			return fmt.Errorf("%w: environment %s already has an ingress gateway; "+
				"register this gateway with gatewayType EGRESS instead", gwerr.ErrGatewayIngressCapExceeded, envIDStr)
		}
	}

	mapping := &gwmodels.GatewayEnvironmentMapping{
		GatewayUUID:     gateway.UUID,
		EnvironmentUUID: envUUID,
	}
	if err := s.gatewayRepo.CreateEnvironmentMappingTx(tx, mapping); err != nil {
		return fmt.Errorf("failed to create gateway-environment mapping: %w", err)
	}
	return nil
}

// RemoveGatewayFromEnvironment deletes a mapping between a gateway and an environment. It is refused with
// gwerr.ErrGatewayServesEnvironment while any of the environment's agents, MCP proxies or LLM proxies is placed on
// the gateway: nothing would move them to another gateway.
func (s *PlatformGatewayService) RemoveGatewayFromEnvironment(ctx context.Context, gatewayID, environmentID string) error {
	gateway, err := uuid.Parse(gatewayID)
	if err != nil {
		return fmt.Errorf("invalid gateway UUID: %w", err)
	}
	env, err := uuid.Parse(environmentID)
	if err != nil {
		return fmt.Errorf("invalid environment UUID: %w", err)
	}
	if err := s.refuseSelfHostedEnvironmentChange(gatewayID); err != nil {
		return err
	}

	return s.gatewayRepo.Transaction(func(tx *gorm.DB) error {
		// The delete comes before the check: it waits for a placement holding the mapping FOR SHARE to commit, so
		// the check sees that placement's row.
		if err := s.gatewayRepo.WithTx(tx).DeleteEnvironmentMapping(gatewayID, environmentID); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errors.New("gateway-environment mapping not found")
			}
			return fmt.Errorf("failed to remove gateway from environment: %w", err)
		}
		return s.refuseWhileServing(ctx, tx, env, gateway)
	})
}

var errSelfHostedEnvironmentFixed = fmt.Errorf("%w: a self-hosted gateway stays in the environment it was registered for",
	gwerr.ErrGatewayEnvironmentFixed)

// refuseSelfHostedEnvironmentChange keeps a self-hosted gateway in the one environment it was registered for.
func (s *PlatformGatewayService) refuseSelfHostedEnvironmentChange(gatewayID string) error {
	gw, err := s.gatewayRepo.GetByUUID(gatewayID)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) && !errors.Is(err, gwerr.ErrGatewayNotFound) {
		return fmt.Errorf("failed to get gateway: %w", err)
	}
	if gw != nil && !gw.IsManaged() {
		return errSelfHostedEnvironmentFixed
	}
	return nil
}

func (s *PlatformGatewayService) refuseWhileServing(ctx context.Context, tx *gorm.DB, env, gateway uuid.UUID) error {
	if s.guard == nil {
		return nil
	}
	serves, err := s.guard.ServesEnvironment(ctx, tx, env, gateway)
	if err != nil {
		return fmt.Errorf("failed to check the gateway's deployments in the environment: %w", err)
	}
	if serves {
		return gwerr.ErrGatewayServesEnvironment
	}
	return nil
}

// GetGatewayEnvironmentMappings retrieves all environment mappings for a gateway
func (s *PlatformGatewayService) GetGatewayEnvironmentMappings(gatewayID string) ([]gwmodels.GatewayEnvironmentMapping, error) {
	// Validate UUID
	if _, err := uuid.Parse(gatewayID); err != nil {
		return nil, fmt.Errorf("invalid gateway UUID: %w", err)
	}

	mappings, err := s.gatewayRepo.GetEnvironmentMappingsByGatewayID(gatewayID)
	if err != nil {
		return nil, fmt.Errorf("failed to get gateway environment mappings: %w", err)
	}

	return mappings, nil
}

// GetGatewayEnvironmentMappingsBulk retrieves environment mappings for multiple gateways in bulk
// This avoids N+1 queries when fetching environments for a list of gateways
func (s *PlatformGatewayService) GetGatewayEnvironmentMappingsBulk(gatewayIDs []string) (map[string][]gwmodels.GatewayEnvironmentMapping, error) {
	// Validate UUIDs
	for _, id := range gatewayIDs {
		if _, err := uuid.Parse(id); err != nil {
			return nil, fmt.Errorf("invalid gateway UUID: %s: %w", id, err)
		}
	}

	mappings, err := s.gatewayRepo.GetEnvironmentMappingsByGatewayIDs(gatewayIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to get gateway environment mappings in bulk: %w", err)
	}

	return mappings, nil
}

// DeleteGatewayEnvironmentMappings deletes all environment mappings for a gateway
func (s *PlatformGatewayService) DeleteGatewayEnvironmentMappings(gatewayID string) error {
	// Validate UUID
	gwUUID, err := uuid.Parse(gatewayID)
	if err != nil {
		return fmt.Errorf("invalid gateway UUID: %w", err)
	}

	// Get all mappings
	mappings, err := s.gatewayRepo.GetEnvironmentMappingsByGatewayID(gatewayID)
	if err != nil {
		return fmt.Errorf("failed to get gateway environment mappings: %w", err)
	}

	// Delete each mapping
	for _, mapping := range mappings {
		if err := s.gatewayRepo.DeleteEnvironmentMapping(gwUUID.String(), mapping.EnvironmentUUID.String()); err != nil {
			slog.Warn("failed to delete gateway-environment mapping", "gatewayID", gatewayID, "environmentID", mapping.EnvironmentUUID, "error", err)
			// Continue with other mappings
		}
	}

	return nil
}

// validateGatewayInput validates gateway registration inputs
func (s *PlatformGatewayService) validateGatewayInput(ouID, name, displayName, vhost string) error {
	// Organization ID validation
	if strings.TrimSpace(ouID) == "" {
		return httpx.NewInvalidInputError("Organization is required", "organization name is required")
	}

	// Gateway name validation
	name = strings.TrimSpace(name)
	if name == "" {
		return httpx.NewInvalidInputError("Gateway name is required", "gateway name is required")
	}
	if len(name) < 3 {
		return httpx.NewInvalidInputError("Gateway name must be 3 to 64 characters", "gateway name must be at least 3 characters")
	}
	if len(name) > 64 {
		return httpx.NewInvalidInputError("Gateway name must be 3 to 64 characters", "gateway name must not exceed 64 characters")
	}

	// Check pattern: ^[a-z0-9-]+$
	namePattern := regexp.MustCompile(`^[a-z0-9-]+$`)
	if !namePattern.MatchString(name) {
		return httpx.NewInvalidInputError("Gateway name may contain only lowercase letters, numbers and hyphens", "gateway name must contain only lowercase letters, numbers, and hyphens")
	}

	// No leading/trailing hyphens
	if strings.HasPrefix(name, "-") || strings.HasSuffix(name, "-") {
		return httpx.NewInvalidInputError("Gateway name cannot start or end with a hyphen", "gateway name cannot start or end with a hyphen")
	}
	// A UUID-shaped name would be read as a UUID by every gateway route.
	if _, err := uuid.Parse(name); err == nil {
		return httpx.NewInvalidInputError("Gateway name cannot be a UUID", "gateway name must not be UUID-shaped")
	}

	if err := validateGatewayDisplayName(displayName); err != nil {
		return err
	}

	// VHost validation
	vhost = strings.TrimSpace(vhost)
	if vhost == "" {
		return httpx.NewInvalidInputError("Host is required", "vhost is required")
	}

	return nil
}

func validateGatewayDisplayName(displayName string) error {
	displayName = strings.TrimSpace(displayName)
	if displayName == "" {
		return httpx.NewInvalidInputError("Display name is required", "display name is required")
	}
	if len(displayName) > 128 {
		return httpx.NewInvalidInputError("Display name must not exceed 128 characters", "display name must not exceed 128 characters")
	}
	return nil
}

var dnsLabelPattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

// validateGatewayRuntimeURL enforces the shape of the stored in-cluster gateway address.
// Empty is legal and means "no internal address; use vhost".
//
// Validated rather than treated as opaque because the value is materialized into sandboxed
// agent pod env vars alongside the minted gateway API key. The port rule is the control that
// matters: the sandbox NetworkPolicy permits arbitrary destinations on exactly three ports —
// 80 and 443 via its public ipBlock rule, and 53 TCP+UDP via its DNS rule, which carries no
// `to:` selector and so reaches every address — so all three are refused. Host shape is
// defence in depth only, since a two-label host is indistinguishable from a public domain.
func validateGatewayRuntimeURL(runtimeURL string) error {
	runtimeURL = strings.TrimSpace(runtimeURL)
	if runtimeURL == "" {
		return nil
	}
	parsed, err := url.Parse(runtimeURL)
	if err != nil {
		return fmt.Errorf("%w: runtimeUrl is not a valid URL: %w", httpx.ErrBadRequest, err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("%w: runtimeUrl scheme must be http or https", httpx.ErrBadRequest)
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return fmt.Errorf("%w: runtimeUrl must not carry userinfo, a query or a fragment", httpx.ErrBadRequest)
	}
	// Any path, "/" included, would concatenate into a double slash Envoy does not merge.
	if parsed.Path != "" {
		return fmt.Errorf("%w: runtimeUrl must be a base URL without a path", httpx.ErrBadRequest)
	}
	port, err := strconv.Atoi(parsed.Port())
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("%w: runtimeUrl must specify an explicit numeric port", httpx.ErrBadRequest)
	}
	if port == 80 || port == 443 || port == 53 {
		return fmt.Errorf("%w: runtimeUrl must not use port 80, 443 or 53; the agent sandbox "+
			"egress policy permits arbitrary destinations on those ports", httpx.ErrBadRequest)
	}
	if !isClusterLocalHost(parsed.Hostname()) {
		return fmt.Errorf("%w: runtimeUrl host must be cluster-local: a dotless Service name, "+
			"name.namespace[.svc[.cluster.local]], or a private-range IP", httpx.ErrBadRequest)
	}
	return nil
}

// isClusterLocalHost matches in-cluster address shapes. Shape only — a two-label host is
// indistinguishable from a public domain, which is why the port rule above carries the weight.
func isClusterLocalHost(host string) bool {
	if host == "" {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		// Link-local is deliberately absent: it would admit the 169.254.169.254 metadata address.
		return ip.IsLoopback() || ip.IsPrivate()
	}
	labels := strings.Split(strings.TrimSuffix(host, "."), ".")
	switch len(labels) {
	case 1, 2: // "runtime" or "runtime.namespace"
	case 3:
		if labels[2] != "svc" {
			return false
		}
	case 5:
		if labels[2] != "svc" || labels[3] != "cluster" || labels[4] != "local" {
			return false
		}
	default:
		return false
	}
	for _, label := range labels {
		if !dnsLabelPattern.MatchString(label) {
			return false
		}
	}
	return true
}

// normalizeGatewayRole maps wire input to the canonical stored role.
//
// REGULAR and AI are accepted as deprecated input-only aliases: the gateway bootstrap
// job is the only thing that writes a role and it ships in a separately-versioned OCI
// chart, so old-chart-against-new-AMS is a routine combination. Responses always emit
// canonical values. REGULAR maps to "both" (not "ingress") because 100% of registrations
// in existence send REGULAR, and an ingress-only environment has no legal LLM/MCP target.
//
// "event" is no longer accepted. It never worked: the CHECK constraint from migration 002
// was IN ('regular','ai'), so an event gateway passed validation and then failed at INSERT.
func normalizeGatewayRole(functionalityType string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(functionalityType)) {
	case "":
		return "", fmt.Errorf("%w: gateway functionality type is required", httpx.ErrBadRequest)
	case gwmodels.GatewayRoleIngress:
		return gwmodels.GatewayRoleIngress, nil
	case gwmodels.GatewayRoleEgress, "ai":
		return gwmodels.GatewayRoleEgress, nil
	case gwmodels.GatewayRoleBoth, "regular":
		return gwmodels.GatewayRoleBoth, nil
	default:
		return "", fmt.Errorf("%w: gateway type must be one of: INGRESS, EGRESS, BOTH", httpx.ErrBadRequest)
	}
}

// Token Generation and Hashing Utilities

// tokenPrefixShownLen is how much of a token is listed: the first group of its UUID
// prefix, enough to tell tokens apart without revealing the full lookup key.
const tokenPrefixShownLen = 8

// shownTokenPrefix returns the part of a token's prefix that may be listed.
func shownTokenPrefix(prefix string) string {
	if len(prefix) <= tokenPrefixShownLen {
		return prefix
	}
	return prefix[:tokenPrefixShownLen]
}

// generateToken generates a cryptographically secure token with guaranteed uniqueness
// Format: {UUID}-{32-random-bytes-base64}
// The UUID prefix ensures uniqueness and enables fast indexed lookups
// The random suffix provides 256 bits of entropy for security
func generateToken() (token string, prefix string, err error) {
	// Generate UUID for uniqueness
	tokenUUID := uuid.New()
	prefix = tokenUUID.String()

	// Generate 32 random bytes for entropy
	randomBytes := make([]byte, 32)
	_, err = rand.Read(randomBytes)
	if err != nil {
		return "", "", errors.New("failed to generate secure random bytes")
	}

	// Encode random bytes as base64 (URL-safe, no padding)
	randomSuffix := base64.URLEncoding.WithPadding(base64.NoPadding).EncodeToString(randomBytes)

	// Combine: UUID-randomBytes
	token = fmt.Sprintf("%s-%s", prefix, randomSuffix)

	return token, prefix, nil
}

// generateSalt generates a cryptographically secure 32-byte random salt
func generateSalt() ([]byte, error) {
	salt := make([]byte, 32)
	_, err := rand.Read(salt)
	if err != nil {
		return nil, errors.New("failed to generate secure random salt")
	}
	return salt, nil
}

// hashToken computes SHA-256 hash of (token + salt) and returns hex-encoded string
func hashToken(plainToken string, salt []byte) string {
	h := sha256.New()
	h.Write([]byte(plainToken))
	h.Write(salt)
	tokenHash := h.Sum(nil)
	return hex.EncodeToString(tokenHash)
}

// verifyToken performs constant-time comparison of plain token against stored hash+salt
func verifyToken(plainToken string, storedHashHex string, storedSaltHex string) bool {
	storedSalt, err := hex.DecodeString(storedSaltHex)
	if err != nil {
		return false
	}
	storedHash, err := hex.DecodeString(storedHashHex)
	if err != nil {
		return false
	}
	h := sha256.New()
	h.Write([]byte(plainToken))
	h.Write(storedSalt)
	computedHash := h.Sum(nil)
	return subtle.ConstantTimeCompare(computedHash, storedHash) == 1
}
