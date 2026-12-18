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
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/mcpcatalogv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/identityv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsecret"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dberr"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/sqlnames"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/ssrf"
)

// mcpProxyHandleRe constrains proxy handles to kebab-case. The handle becomes the
// Thunder resource-server handle (delimiter ":"), so it must never contain ":" and
// must fit Thunder's 100-char handle cap; kebab is a strict subset of both.
var mcpProxyHandleRe = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// maxMCPProxyDeploymentHandleLength bounds the per-(endpoint,environment) gateway artifact
// name/displayName that deployment builds via mcpProxyEnvArtifactHandle. The gateway rejects a
// displayName outside 1-100 chars, and that rejection happens asynchronously after Create/Update
// has already returned 201/200, so a too-long handle deploys nothing while the caller sees
// success — surfacing later only as 404s on the MCP route. Validate it up front instead and fail
// with a clear, actionable error.
const maxMCPProxyDeploymentHandleLength = 100

// mcpSpecVersionJune2025 is the MCP version a gateway is given for an upstream that names none.
const mcpSpecVersionJune2025 = "2025-06-18"

// MCPProxyService handles MCP proxy operations.
type MCPProxyService struct {
	coreAPI              modkit.CoreAPI
	db                   *gorm.DB
	tx                   TxRunner
	repo                 gwrepo.MCPProxyRepository
	endpointRepo         gwrepo.MCPProxyEndpointRepository
	deploymentRepo       gwrepo.DeploymentRepository
	gatewayRepo          gwrepo.GatewayRepository
	envMCPMappingRepo    gwrepo.EnvAgentMCPMappingRepository
	artifactRepo         gwrepo.ArtifactRepository
	agentConfigRepo      gwrepo.AgentConfigurationRepository
	mcpProxyScopeRepo    gwrepo.MCPProxyScopeRepository
	gatewayEventsService *GatewayEventsService
	apiKeyBroadcaster    apiKeyBroadcaster
	// plans is how the proxy finds the subscription plans it may offer (subscription.plans/v1).
	plans           *SubscriptionPlans
	logger          *slog.Logger
	secrets         modkit.Secrets
	resolver        identityv1.Directory
	core            *reconcile.Core
	kind            *MCPProxyKind
	isExternalAgent externalAgentLookup
	// publishDeleted publishes mcpcatalogv1.ProxyDeleted in a delete's transaction
	// (UseDeletePublisher); nil publishes nothing.
	publishDeleted func(ctx context.Context, tx *gorm.DB, d mcpcatalogv1.ProxyDeletion) error
	// prober reads a URL proxy's upstream (mcp.probe/v1, from the core); nil reads nothing.
	prober *MCPProbe
	guard  *ImportGuard
	// policyHub supplies the public policy catalog merged into the MCP policy listing; nil disables it.
	policyHub PolicyHubClient
}

// WithImportGuard makes the service keep a proxy that a gateway created to its description.
func (s *MCPProxyService) WithImportGuard(g *ImportGuard) *MCPProxyService {
	s.guard = g
	return s
}

// imported reports whether a gateway still manages the proxy. It may clean up a detached import, so a caller runs it
// before it opens a transaction or reads the placement it acts on.
func (s *MCPProxyService) imported(ctx context.Context, orgUUID string, proxyID uuid.UUID) (bool, error) {
	if s.guard == nil {
		return false, nil
	}
	return s.guard.Imported(ctx, orgUUID, proxyID)
}

// RequireIssuersEditable refuses issuer writes to a proxy a gateway created and still manages, at either level:
// the gateway owns its settings, as it does a scope's. A project proxy keeps the refusal it always had
// (gwerr.ErrMCPProxyProjectOwned), from when a gateway owned every project proxy; an org proxy is read-only
// (gwerr.ErrArtifactReadOnly) until it is detached.
func (s *MCPProxyService) RequireIssuersEditable(ctx context.Context, orgUUID string, proxy *gwmodels.MCPProxy) error {
	imported, err := s.imported(ctx, orgUUID, proxy.UUID)
	if err != nil {
		return err
	}
	if !imported {
		return nil
	}
	if proxy.ProjectUUID != nil {
		return gwerr.ErrMCPProxyProjectOwned
	}
	return gwerr.ErrArtifactReadOnly
}

// importMarks are the marks of the proxies that a gateway created and still manages, found with one lookup.
func (s *MCPProxyService) importMarks(ctx context.Context, orgUUID string, ids []uuid.UUID) (map[uuid.UUID]gwmodels.ImportedArtifact, error) {
	if s.guard == nil {
		return map[uuid.UUID]gwmodels.ImportedArtifact{}, nil
	}
	return s.guard.ImportedOf(ctx, orgUUID, ids)
}

// externalAgentLookup reports whether the named agent of an organization is an external agent
// (one that does not run on the platform). An unknown agent fails with httpx.ErrNotFound.
type externalAgentLookup func(ctx context.Context, ouID, agentName string) (bool, error)

// NewMCPProxyService creates a new MCP proxy service.
func NewMCPProxyService(
	db *gorm.DB,
	repo gwrepo.MCPProxyRepository,
	endpointRepo gwrepo.MCPProxyEndpointRepository,
	deploymentRepo gwrepo.DeploymentRepository,
	gatewayRepo gwrepo.GatewayRepository,
	envMCPMappingRepo gwrepo.EnvAgentMCPMappingRepository,
	agentConfigRepo gwrepo.AgentConfigurationRepository,
	gatewayEventsService *GatewayEventsService,
	apiKeyRepo gwrepo.APIKeyRepository,
	logger *slog.Logger,
	secrets modkit.Secrets,
	mcpProxyScopeRepo gwrepo.MCPProxyScopeRepository,
	resolver identityv1.Directory,
	core *reconcile.Core,
	kind *MCPProxyKind,
	ocClient modkit.CoreAPI,
	plans *SubscriptionPlans,
	policyHub PolicyHubClient,
) *MCPProxyService {
	return &MCPProxyService{
		coreAPI:              ocClient,
		isExternalAgent:      externalAgentLookupFrom(ocClient),
		policyHub:            policyHub,
		core:                 core,
		kind:                 kind,
		db:                   db,
		tx:                   NewTxRunner(db),
		repo:                 repo,
		endpointRepo:         endpointRepo,
		deploymentRepo:       deploymentRepo,
		gatewayRepo:          gatewayRepo,
		envMCPMappingRepo:    envMCPMappingRepo,
		agentConfigRepo:      agentConfigRepo,
		artifactRepo:         gwrepo.NewArtifactRepo(db, nil),
		mcpProxyScopeRepo:    mcpProxyScopeRepo,
		gatewayEventsService: gatewayEventsService,
		apiKeyBroadcaster: apiKeyBroadcaster{
			gatewayRepo:    gatewayRepo,
			gatewayService: gatewayEventsService,
			apiKeyRepo:     apiKeyRepo,
		},
		plans:    plans,
		logger:   logger,
		secrets:  secrets,
		resolver: resolver,
	}
}

// externalAgentLookupFrom reads an agent's provisioning type from its agent record. The
// component is looked up by organization and name only, so no project is passed.
func externalAgentLookupFrom(ocClient modkit.CoreAPI) externalAgentLookup {
	if ocClient == nil {
		return nil
	}
	return func(ctx context.Context, ouID, agentName string) (bool, error) {
		component, err := LookupAgent(ctx, ocClient, ouID, "", agentName)
		if err != nil {
			return false, err
		}
		return isExternalProvisioned(component), nil
	}
}

// mcpDeployErrorIsFatal reports whether a gateway-resolution error is one of the four
// placement errors: caller misconfiguration that must surface as a 4xx. errNoGatewayForEnvironment
// is not one: it is a timing condition, and mapping a gateway places the binding.
func mcpDeployErrorIsFatal(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, errNoEgressGatewayForEnvironment) ||
		errors.Is(err, errAmbiguousEgressGateway) ||
		errors.Is(err, errInvalidEgressGateway) ||
		errors.Is(err, errPlacementFixed)
}

// mcpDeployRejection is the 4xx a save's deploy error maps to: an artifact that can't render, a context that clashes
// on the gateway, or one of the four placement errors; nil for any other error.
func mcpDeployRejection(err error) error {
	switch {
	case mcpDeployErrorIsFatal(err):
		return fmt.Errorf("%w: %w", httpx.ErrInvalidInput, err)
	case errors.Is(err, httpx.ErrInvalidInput), errors.Is(err, gwerr.ErrContextInUse):
		return err
	}
	return nil
}

// deploySavedMCPProxy re-reads the proxy saved in tx, with the request's explicit gateways, and deploys its
// per-environment artifacts in tx.
func (s *MCPProxyService) deploySavedMCPProxy(
	ctx context.Context, tx *gorm.DB, handle, orgUUID string, endpoints []gwmodels.MCPProxyEndpointDTO,
) error {
	saved, err := s.repo.GetByHandleForUpdate(ctx, tx, handle, orgUUID)
	if err != nil {
		return fmt.Errorf("failed to read the saved MCP proxy: %w", err)
	}
	applyRequestedGatewayUUIDs(saved, endpoints)
	return s.deployMCPProxyEndpoints(ctx, tx, saved, orgUUID)
}

// Create creates a new MCP proxy. It fronts an MCP server (spec.mcpServer) or a URL (spec.upstream), lives in the
// organization or, with the project-id annotation, in a project, and is placed on the gateways spec.gateways names.
//
// The proxy keeps one internal endpoint, which carries its gateway settings and deploys one gateway artifact per
// environment of its gateways (uq_proxy_env_single): those (endpoint, environment) rows carry the stable
// per-deployment artifact identity that agents later reuse.
func (s *MCPProxyService) Create(ctx context.Context, orgUUID, createdBy string, req *gwmodels.MCPProxyDTO) (*gwmodels.MCPProxyDTO, error) {
	if req == nil {
		return nil, httpx.ErrInvalidInput
	}

	handle := strings.TrimSpace(req.ID)
	name := strings.TrimSpace(req.Name)
	version := strings.TrimSpace(req.Version)
	if handle == "" || name == "" || version == "" {
		return nil, httpx.ErrInvalidInput
	}

	if len(handle) > 100 || !mcpProxyHandleRe.MatchString(handle) {
		return nil, fmt.Errorf("%w: proxy id must be kebab-case (lowercase letters, digits, single hyphens) and at most 100 characters", httpx.ErrInvalidInput)
	}

	project, err := s.requestProject(ctx, orgUUID, req.ProjectName)
	if err != nil {
		return nil, err
	}
	src, err := s.resolveMCPProxySource(ctx, orgUUID, handle, project, req, nil)
	if err != nil {
		return nil, err
	}
	if src.server != nil {
		if taken, err := s.repo.ExistsForServer(ctx, orgUUID, src.server.ID); err != nil {
			return nil, fmt.Errorf("failed to check the MCP server's proxy: %w", err)
		} else if taken {
			return nil, fmt.Errorf("%w: MCP server %q already has a proxy", gwerr.ErrMCPProxyExists, src.server.Handle)
		}
	}

	requested := singleMCPEndpoint(req, defaultMCPEndpointHandle, req.Gateways)
	// A proxy may be created on no gateway: it is deployed when an update names some.
	if err := s.resolveMCPEndpointGateways(orgUUID, requested, true); err != nil {
		return nil, err
	}
	if err := validateMCPEndpoints(requested, true); err != nil {
		return nil, err
	}
	if err := validateMCPProxyDeploymentHandleLengths(handle, requested); err != nil {
		return nil, err
	}
	if err := s.validateMCPEndpointSecurity(ctx, orgUUID, requested, nil); err != nil {
		return nil, err
	}
	exempt, err := s.validateMCPEndpointPlacement(ctx, orgUUID, uuid.Nil, src.url(), requested, nil)
	if err != nil {
		return nil, err
	}
	deployEndpoints := pinExemptGateways(requested, exempt)
	endpoints := buildMCPEndpointsForStorage(requested, nil)
	endpoints[0].config.Upstream = src.upstream

	plans, err := s.offeredPlans(ctx, orgUUID, req.SubscriptionPlans, nil)
	if err != nil {
		return nil, err
	}

	exists, err := s.repo.Exists(ctx, handle, orgUUID)
	if err != nil {
		return nil, fmt.Errorf("failed to check MCP proxy existence: %w", err)
	}
	if exists {
		return nil, fmt.Errorf("%w: proxy id %q is already in use", gwerr.ErrMCPProxyExists, handle)
	}

	proxy := &gwmodels.MCPProxy{
		UUID:        uuid.Must(uuid.NewV7()),
		Description: valueOrEmpty(req.Description),
		CreatedBy:   createdBy,
		Status:      gwmodels.StatusCreated,
		Configuration: gwmodels.MCPProxyConfig{
			Name:    name,
			Version: version,
			Context: req.Context,
			Vhost:   req.Vhost,
			// Offered here; enforced at the gateway once agents subscribe.
			SubscriptionPlans: plans,
		},
	}
	applyMCPProxySource(proxy, src, nil)
	var projectUUID, projectName *string
	if project != nil {
		projectUUID, projectName = &project.ID, &project.Name
	}

	secretPath := gwsecret.MCPProxy(proxy.UUID)
	ctx, err = gwsecret.Prepare(ctx, s.secrets, orgUUID, secretPath, upstreamAuthOf(endpoints[0].config.Upstream))
	if err != nil {
		return nil, err
	}
	// The endpoint's gateway artifacts are deployed in the creating transaction. They are the only artifacts the
	// proxy contributes to any gateway; agent configurations that reference it deploy nothing and instead reuse
	// them. An environment with no gateway yet is placed when one is mapped.
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.lockAddedPlans(ctx, tx, orgUUID, plans, nil); err != nil {
			return err
		}
		if auth := upstreamAuthOf(endpoints[0].config.Upstream); auth != nil {
			if err := gwsecret.Seal(ctx, s.secrets.In(tx), orgUUID, secretPath, auth); err != nil {
				return err
			}
		}
		// A project proxy's artifact is named by its handle, so its display name may repeat across projects.
		artifactName := gwmodels.MCPProxyArtifactName(projectName, handle, name)
		if err := s.repo.Create(ctx, tx, proxy, handle, artifactName, version, orgUUID, projectUUID, projectName); err != nil {
			return err
		}
		if err := s.persistMCPEndpoints(ctx, tx, proxy.UUID, handle, version, endpoints, orgUUID); err != nil {
			return err
		}
		return s.deploySavedMCPProxy(ctx, tx, handle, orgUUID, deployEndpoints)
	}); err != nil {
		if rejected := mcpDeployRejection(err); rejected != nil {
			return nil, rejected
		}
		if mapped := mapMCPProxyWriteError(err); mapped != nil {
			return nil, mapped
		}
		return nil, fmt.Errorf("failed to create MCP proxy: %w", err)
	}

	created, err := s.repo.GetByHandle(ctx, handle, orgUUID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrMCPProxyNotFound
		}
		return nil, fmt.Errorf("failed to retrieve MCP proxy: %w", err)
	}

	go s.ensureResourceServersForCurrentScopes(context.WithoutCancel(ctx), orgUUID, created)
	dto := convertModelMCPProxyToSpec(created)
	s.reportWrittenMCPPlacement(ctx, orgUUID, created, dto, requested)
	flattenMCPProxyDTO(dto, created, serverHandleOf(src.server))
	return dto, nil
}

// serverHandleOf is the handle of the server a proxy fronts, nil for none.
func serverHandleOf(server *modkit.MCPServer) *string {
	if server == nil {
		return nil
	}
	h := server.Handle
	return &h
}

// List retrieves MCP proxies for an organization. With a nil projectUUID it returns
// org-level proxies only; with one, it also includes that project's proxies (the agent
// Tools picker); with allProjects, org-level proxies and every project's. Callers resolve
// the project to its UUID first.
func (s *MCPProxyService) List(ctx context.Context, orgUUID string, projectUUID *string, allProjects bool, limit, offset int) (*gwmodels.MCPProxyListResponse, error) {
	proxies, total64, err := s.repo.List(ctx, orgUUID, gwrepo.MCPProxyListFilter{
		AllProjects:     allProjects,
		ProjectUUID:     projectUUID,
		IncludeOrgOwned: projectUUID != nil,
		Limit:           limit,
		Offset:          offset,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list MCP proxies: %w", err)
	}
	total := int(total64)

	resp := &gwmodels.MCPProxyListResponse{
		Count: len(proxies),
		List:  make([]gwmodels.MCPProxyListItem, 0, len(proxies)),
		Pagination: gwmodels.PaginationInfo{
			Count:  total,
			Limit:  limit,
			Offset: offset,
		},
	}
	servers, err := s.serverHandles(ctx, orgUUID)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(proxies))
	for _, proxy := range proxies {
		ids = append(ids, proxy.UUID)
	}
	marks, err := s.importMarks(ctx, orgUUID, ids)
	if err != nil {
		return nil, err
	}
	// Only imported rows report where they run: the console needs it to hold their Delete back.
	var imported []*gwmodels.MCPProxy
	for _, proxy := range proxies {
		if _, ok := marks[proxy.UUID]; ok {
			imported = append(imported, proxy)
		}
	}
	placed, err := s.listMCPPlacement(ctx, orgUUID, imported)
	if err != nil {
		return nil, err
	}
	for _, proxy := range proxies {
		item := convertModelMCPProxyToListItem(proxy)
		item.McpServer = servers.of(proxy)
		if mark, ok := marks[proxy.UUID]; ok {
			item.Import = &mark
			item.Placement = placed[proxy.UUID]
		}
		resp.List = append(resp.List, item)
	}
	return resp, nil
}

// ListAvailableMCPPolicies returns the MCP policy catalog: policies installed on the gateways the proxy is checked
// against, merged with the public policy hub. When proxyID (a handle) is set and the proxy is placed on gateways,
// those gateways are used (deployed scope); otherwise the org's active managed gateways (org_managed scope).
// Policies are saved per endpoint, so endpointID (an endpoint handle) narrows that to the one endpoint's bindings.
// When environmentUUID is also set, only the binding in that environment counts; a proxy with no binding
// there falls back to the org's gateways. endpointID and environmentUUID without a proxyID are ignored.
// An unknown proxy fails with gwerr.ErrMCPProxyNotFound; a malformed environmentUUID, or an endpointID that names
// no endpoint of the proxy, with httpx.ErrInvalidInput.
func (s *MCPProxyService) ListAvailableMCPPolicies(
	ctx context.Context, orgUUID, proxyID, endpointID, environmentUUID string,
) (*gwmodels.PolicyCatalogResponse, error) {
	// A malformed environmentUuid is refused even without a proxyId, where a valid one goes unused.
	// filterByEnv is tracked separately: the all-zero UUID is a valid value, not "no filter".
	var envFilter uuid.UUID
	filterByEnv := false
	if env := strings.TrimSpace(environmentUUID); env != "" {
		parsed, err := uuid.Parse(env)
		if err != nil {
			return nil, fmt.Errorf("%w: environmentUuid must be a UUID", httpx.ErrInvalidInput)
		}
		envFilter, filterByEnv = parsed, true
	}
	var artifactUUIDs []uuid.UUID
	if handle := strings.TrimSpace(proxyID); handle != "" {
		proxy, err := s.repo.GetByHandle(ctx, handle, orgUUID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, gwerr.ErrMCPProxyNotFound
			}
			return nil, fmt.Errorf("failed to get MCP proxy: %w", err)
		}
		endpointHandle := strings.TrimSpace(endpointID)
		if endpointHandle != "" && !slices.ContainsFunc(proxy.Endpoints, func(e gwmodels.MCPProxyEndpoint) bool {
			return e.Handle == endpointHandle
		}) {
			return nil, fmt.Errorf("%w: endpointId names no endpoint of the MCP proxy", httpx.ErrInvalidInput)
		}
		// Deployments are keyed by each (endpoint, environment) artifact UUID, never by the proxy's own.
		for _, endpoint := range proxy.Endpoints {
			if endpointHandle != "" && endpoint.Handle != endpointHandle {
				continue
			}
			for _, binding := range endpoint.Environments {
				if filterByEnv && binding.EnvironmentUUID != envFilter {
					continue
				}
				if binding.ArtifactUUID != uuid.Nil {
					artifactUUIDs = append(artifactUUIDs, binding.ArtifactUUID)
				}
			}
		}
	}
	return buildCatalogResponse(ctx, gwmodels.PolicyCatalogKindMCP, s.gatewayRepo, s.deploymentRepo, s.policyHub, orgUUID, artifactUUIDs)
}

// Get retrieves an MCP proxy by handle.
func (s *MCPProxyService) Get(ctx context.Context, orgUUID, proxyID string) (*gwmodels.MCPProxyDTO, error) {
	handle := strings.TrimSpace(proxyID)
	if handle == "" {
		return nil, httpx.ErrInvalidInput
	}

	proxy, err := s.repo.GetByHandle(ctx, handle, orgUUID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrMCPProxyNotFound
		}
		return nil, fmt.Errorf("failed to get MCP proxy: %w", err)
	}

	dto := convertModelMCPProxyToSpec(proxy)
	var server *string
	if dto != nil && proxy.MCPServerID != nil {
		servers, err := s.serverHandles(ctx, orgUUID)
		if err != nil {
			return nil, err
		}
		server = servers.of(proxy)
	}
	marks, err := s.importMarks(ctx, orgUUID, []uuid.UUID{proxy.UUID})
	if err != nil {
		return nil, err
	}
	if mark, ok := marks[proxy.UUID]; ok && dto != nil {
		dto.Import = &mark
	}
	if err := s.reportMCPPlacement(ctx, orgUUID, proxy, dto); err != nil {
		return nil, err
	}
	flattenMCPProxyDTO(dto, proxy, server)
	return dto, nil
}

// Update modifies an existing MCP proxy and redeploys it to active gateways. Returns
// the DTO for the response and the underlying model so the caller can cascade further
// work (e.g. redeploying agent-scoped mapping artifacts).
type expectedMCPProxyRevisionKey struct{}

// ExpectMCPProxyRevision makes Update refuse with a conflict unless the proxy was last updated at updatedAt, the
// updatedAt of the read its request was built from. A caller that fills the fields it leaves unchanged from that read
// uses it, so a change saved since is not written back over. Without it Update applies the request as REST does.
func ExpectMCPProxyRevision(ctx context.Context, updatedAt time.Time) context.Context {
	return context.WithValue(ctx, expectedMCPProxyRevisionKey{}, updatedAt)
}

func checkExpectedMCPProxyRevision(ctx context.Context, proxy *gwmodels.MCPProxy) error {
	want, ok := ctx.Value(expectedMCPProxyRevisionKey{}).(time.Time)
	if !ok {
		return nil
	}
	if proxy.Artifact == nil || !proxy.Artifact.UpdatedAt.Equal(want) {
		return fmt.Errorf("%w: the MCP proxy was changed after it was read for this update; read it again and retry",
			httpx.ErrConflict)
	}
	return nil
}

func (s *MCPProxyService) Update(ctx context.Context, orgUUID, proxyID string, req *gwmodels.MCPProxyDTO) (*gwmodels.MCPProxyDTO, error) {
	if req == nil {
		return nil, httpx.ErrInvalidInput
	}

	handle := strings.TrimSpace(proxyID)
	if handle == "" {
		return nil, httpx.ErrInvalidInput
	}
	if strings.TrimSpace(req.ID) != "" && strings.TrimSpace(req.ID) != handle {
		return nil, httpx.ErrInvalidInput
	}

	name := strings.TrimSpace(req.Name)
	version := strings.TrimSpace(req.Version)
	if name == "" || version == "" {
		return nil, httpx.ErrInvalidInput
	}

	// Refuse a missing or project proxy before any validation or network work;
	// both are re-checked on the locked row below, which catches a proxy deleted
	// or moved in between. The proxy's current endpoints anchor the checks that follow.
	existingProxy, err := s.repo.GetByHandle(ctx, handle, orgUUID)
	if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, gwerr.ErrMCPProxyNotFound) || (err == nil && existingProxy == nil) {
		return nil, gwerr.ErrMCPProxyNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get MCP proxy before update: %w", err)
	}
	if existingProxy.PublishedFromAgent() {
		return nil, gwerr.ErrMCPProxyProjectOwned
	}
	// The project is fixed once the proxy is made.
	if !sameProject(req.ProjectName, existingProxy.ProjectName) {
		return nil, fmt.Errorf("%w: the project-id annotation cannot change", httpx.ErrInvalidInput)
	}
	imported, err := s.imported(ctx, orgUUID, existingProxy.UUID)
	if err != nil {
		return nil, fmt.Errorf("failed to check the origin of MCP proxy %q: %w", handle, err)
	}
	if imported {
		return s.updateImported(ctx, orgUUID, handle, existingProxy, req)
	}
	if len(existingProxy.Endpoints) > 1 {
		return nil, fmt.Errorf("%w: MCP proxy %q has more than one endpoint, which this API no longer edits; delete and create it again",
			httpx.ErrInvalidInput, handle)
	}

	// Validate outside the transaction so the placement check's DB reads and network lookups don't hold the row
	// lock. The upstream credential is sealed inside it, keeping the stored one when the request leaves it out.
	var project *modkit.Project
	if existingProxy.ProjectUUID != nil {
		project = &modkit.Project{ID: *existingProxy.ProjectUUID, Name: valueOrEmpty(existingProxy.ProjectName)}
	}
	src, err := s.resolveMCPProxySource(ctx, orgUUID, handle, project, req, existingProxy)
	if err != nil {
		return nil, err
	}
	endpointHandle := mcpEndpointHandleOf(existingProxy)
	requested := singleMCPEndpoint(req, endpointHandle, req.Gateways)
	if req.Gateways == nil {
		// Left out, the gateways stay as they are: the endpoint keeps its environments, each anchored on the gateway
		// it is placed on.
		requested[0].Environments = currentMCPEndpointEnvironments(existingProxy)
	} else if err := s.resolveMCPEndpointGateways(orgUUID, requested, true); err != nil {
		// An empty list leaves the proxy on no gateway: it is kept, undeployed, until an update names some.
		return nil, err
	}
	if err := validateMCPEndpoints(requested, true); err != nil {
		return nil, err
	}
	if err := validateMCPProxyDeploymentHandleLengths(handle, requested); err != nil {
		return nil, err
	}
	// Anchor the identity-security probe on each environment's existing deployment instead
	// of re-selecting from the environment — mirrors indexExistingMCPEndpoints below, done
	// here (outside the transaction) because the probe itself performs DB reads.
	existingArtifactByEnv := indexExistingMCPEndpoints(existingProxy.Endpoints).artifactByEnv
	proxyUUID := existingProxy.UUID
	if err := s.validateMCPEndpointSecurity(ctx, orgUUID, requested, existingArtifactByEnv); err != nil {
		return nil, err
	}
	exempt, err := s.validateMCPEndpointPlacement(ctx, orgUUID, proxyUUID, src.url(), requested, existingArtifactByEnv)
	if err != nil {
		return nil, err
	}
	deployEndpoints := pinExemptGateways(requested, exempt)
	var currentPlans []string
	if existingProxy != nil {
		currentPlans = existingProxy.Configuration.SubscriptionPlans
	}
	plans, err := s.offeredPlans(ctx, orgUUID, req.SubscriptionPlans, currentPlans)
	if err != nil {
		return nil, err
	}

	// Captured inside the transaction so removed-(endpoint,env) artifacts can be torn down
	// from their gateways after the update commits. Keyed by environment UUID because
	// uq_proxy_env_single guarantees at most one artifact per environment per proxy, so an
	// environment's artifact identity is stable even if it moves between endpoints.
	previousEnvArtifacts := map[string]uuid.UUID{}
	secretPath := gwsecret.MCPProxy(proxyUUID)
	ctx, err = gwsecret.Prepare(ctx, s.secrets, orgUUID, secretPath, upstreamAuthOf(src.upstream))
	if err != nil {
		return nil, err
	}
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		proxy, err := s.repo.GetByHandleForUpdate(ctx, tx, handle, orgUUID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return gwerr.ErrMCPProxyNotFound
			}
			return fmt.Errorf("failed to get MCP proxy before update: %w", err)
		}
		if proxy.UUID != proxyUUID {
			return gwerr.ErrMCPProxyNotFound
		}
		if proxy.PublishedFromAgent() {
			return gwerr.ErrMCPProxyProjectOwned
		}
		if err := checkExpectedMCPProxyRevision(ctx, proxy); err != nil {
			return err
		}
		// Left out, the gateways are the ones read before the lock: an update that placed or undeployed the proxy
		// since would be undone, so it is refused and the caller reads the proxy again.
		if req.Gateways == nil && !sameEnvironments(currentMCPEndpointEnvironments(proxy), requested[0].Environments) {
			return fmt.Errorf("%w: the MCP proxy's gateways changed while this update was checked; read it again",
				httpx.ErrConflict)
		}
		// An import that appeared since the first check is still the gateway's to configure.
		if s.guard != nil {
			mark, err := s.guard.imports.Mark(ctx, tx, orgUUID, proxy.UUID)
			if err != nil {
				return fmt.Errorf("failed to read the import mark of MCP proxy %q: %w", handle, err)
			}
			if mark != nil {
				return gwerr.ErrArtifactReadOnly
			}
		}
		if src.keptCredentialMoved(proxy) {
			return errMCPUpstreamMoved
		}
		if src.upstream != nil {
			// No auth deletes the stored credential; a kept one is checked to be this proxy's.
			if err := gwsecret.Seal(ctx, s.secrets.In(tx), orgUUID, secretPath, upstreamAuthOf(src.upstream)); err != nil {
				return err
			}
		}

		// Index the existing graph so buildMCPEndpointsForStorage can preserve per-env
		// artifact UUIDs (agent bindings resolve (proxy, env) -> artifact_uuid).
		existing := indexExistingMCPEndpoints(proxy.Endpoints)
		for env, artifactUUID := range existing.artifactByEnv {
			previousEnvArtifacts[env] = artifactUUID
		}

		endpoints := buildMCPEndpointsForStorage(requested, &existing)
		endpoints[0].config.Upstream = src.upstream
		previous := proxy.Configuration

		proxy.Description = valueOrEmpty(req.Description)
		proxy.Name = name
		proxy.Version = version
		// Left out of the request, the offered plans stay as they are.
		if req.SubscriptionPlans == nil {
			plans = proxy.Configuration.SubscriptionPlans
		} else if h := unretainablePlan(plans, currentPlans, proxy.Configuration.SubscriptionPlans); h != "" {
			// The plans were checked against the proxy as read before the lock; another update has since removed
			// one this request keeps, so keeping it would add it back unchecked.
			return fmt.Errorf("%w: subscription plan %q was removed from the MCP proxy while saving; reload it and save again",
				httpx.ErrConflict, h)
		}
		if err := s.lockAddedPlans(ctx, tx, orgUUID, plans, proxy.Configuration.SubscriptionPlans); err != nil {
			return err
		}
		proxy.Configuration = gwmodels.MCPProxyConfig{
			Name:              name,
			Version:           version,
			Context:           req.Context,
			Vhost:             req.Vhost,
			SubscriptionPlans: plans,
		}
		applyMCPProxySource(proxy, src, &previous)

		if err := s.repo.Update(ctx, tx, proxy, orgUUID); err != nil {
			return err
		}

		// Endpoint config is fully specified on each PUT, so reconcile by replacing the
		// endpoint set: delete existing endpoints (cascade removes their join rows) and
		// re-insert. Preserved env artifact UUIDs keep agent bindings resolving.
		for _, endpoint := range proxy.Endpoints {
			if err := s.endpointRepo.DeleteEndpoint(ctx, tx, endpoint.UUID); err != nil &&
				!errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("failed to delete existing MCP proxy endpoint: %w", err)
			}
		}
		proxyHandle := handle
		if proxy.Artifact != nil && proxy.Artifact.Handle != "" {
			proxyHandle = proxy.Artifact.Handle
		}
		if err := s.persistMCPEndpoints(ctx, tx, proxy.UUID, proxyHandle, version, endpoints, orgUUID); err != nil {
			return err
		}
		// Redeploy the (endpoint,env) artifacts so they pick up the new upstream / auth / policies / context.
		return s.deploySavedMCPProxy(ctx, tx, handle, orgUUID, deployEndpoints)
	}); err != nil {
		if rejected := mcpDeployRejection(err); rejected != nil {
			return nil, rejected
		}
		if errors.Is(err, gwerr.ErrMCPProxyNotFound) {
			return nil, err
		}
		if mapped := mapMCPProxyWriteError(err); mapped != nil {
			return nil, mapped
		}
		return nil, fmt.Errorf("failed to update MCP proxy: %w", err)
	}

	updated, err := s.repo.GetByHandle(ctx, handle, orgUUID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrMCPProxyNotFound
		}
		return nil, fmt.Errorf("failed to retrieve MCP proxy: %w", err)
	}

	// Tear down the artifacts of environments no longer bound.
	stillBound := map[string]struct{}{}
	for _, endpoint := range updated.Endpoints {
		for _, ee := range endpoint.Environments {
			stillBound[ee.EnvironmentUUID.String()] = struct{}{}
		}
	}
	var removedArtifacts []uuid.UUID
	for env, artifactUUID := range previousEnvArtifacts {
		if _, ok := stillBound[env]; !ok {
			removedArtifacts = append(removedArtifacts, artifactUUID)
		}
	}
	if len(removedArtifacts) > 0 {
		if err := s.deleteMCPProxyEnvironmentArtifacts(ctx, removedArtifacts, orgUUID); err != nil {
			s.logger.Warn("Failed to delete removed MCP proxy endpoint artifacts", "proxyID", updated.UUID, "error", err)
		}
	}

	// Re-ensure resource servers now that bindings are live.
	go s.ensureResourceServersForCurrentScopes(context.WithoutCancel(ctx), orgUUID, updated)

	dto := convertModelMCPProxyToSpec(updated)
	s.reportWrittenMCPPlacement(ctx, orgUUID, updated, dto, requested)
	flattenMCPProxyDTO(dto, updated, serverHandleOf(src.server))
	return dto, nil
}

// withSortedGateways is a copy of dto whose gateway lists are in name order, so that the same gateways listed in
// another order compare as equal.
func withSortedGateways(dto *gwmodels.MCPProxyDTO) *gwmodels.MCPProxyDTO {
	out := *dto
	out.Gateways = slices.Sorted(slices.Values(dto.Gateways))
	out.Endpoints = make([]gwmodels.MCPProxyEndpointDTO, len(dto.Endpoints))
	for i, endpoint := range dto.Endpoints {
		endpoint.Gateways = slices.Sorted(slices.Values(endpoint.Gateways))
		out.Endpoints[i] = endpoint
	}
	return &out
}

// updateImported saves only the description of an MCP proxy a gateway created. Its endpoints, context, plans and the
// rest are the gateway's, so a request that changes any of them is refused.
func (s *MCPProxyService) updateImported(
	ctx context.Context, orgUUID, handle string, existing *gwmodels.MCPProxy, req *gwmodels.MCPProxyDTO,
) (*gwmodels.MCPProxyDTO, error) {
	if req.SubscriptionPlans != nil && !samePlans(*req.SubscriptionPlans, existing.Configuration.SubscriptionPlans) {
		return nil, gwerr.ErrArtifactReadOnly
	}
	current, err := s.Get(ctx, orgUUID, handle)
	if err != nil {
		return nil, err
	}
	// Everything but the description is the gateway's; the request is compared as the document renders it.
	changed, err := gwutil.SpecChanged(withSortedGateways(current), withSortedGateways(req), "description", "id", "createdAt", "createdBy", "updatedAt",
		"inCatalog", "projectName", "subscriptionPlans")
	if err != nil {
		return nil, fmt.Errorf("failed to compare MCP proxy %q: %w", handle, err)
	}
	if changed {
		return nil, gwerr.ErrArtifactReadOnly
	}
	if err := s.tx(ctx, func(tx *gorm.DB) error {
		proxy, err := s.repo.GetByHandleForUpdate(ctx, tx, handle, orgUUID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return gwerr.ErrMCPProxyNotFound
			}
			return fmt.Errorf("failed to get MCP proxy before update: %w", err)
		}
		// The handle may have moved to another proxy since it was checked, perhaps a project's.
		if proxy.UUID != existing.UUID {
			return gwerr.ErrMCPProxyNotFound
		}
		if proxy.ProjectUUID != nil {
			return gwerr.ErrMCPProxyProjectOwned
		}
		// Under the lock, so a description read for this update cannot replace one saved since.
		if err := checkExpectedMCPProxyRevision(ctx, proxy); err != nil {
			return err
		}
		proxy.Description = valueOrEmpty(req.Description)
		return s.repo.Update(ctx, tx, proxy, orgUUID)
	}); err != nil {
		if errors.Is(err, gwerr.ErrMCPProxyNotFound) || errors.Is(err, gwerr.ErrMCPProxyProjectOwned) {
			return nil, err
		}
		return nil, fmt.Errorf("failed to update MCP proxy: %w", err)
	}
	return s.Get(ctx, orgUUID, handle)
}

// samePlans reports whether both lists hold the same plan handles, in any order.
func samePlans(a, b []string) bool {
	want := make(map[string]struct{}, len(b))
	for _, p := range b {
		want[p] = struct{}{}
	}
	got := make(map[string]struct{}, len(a))
	for _, p := range a {
		got[p] = struct{}{}
	}
	if len(got) != len(want) {
		return false
	}
	for p := range got {
		if _, ok := want[p]; !ok {
			return false
		}
	}
	return true
}

// Delete removes an MCP proxy by handle. MCP proxy mappings are deployable artifacts
// derived from an MCP proxy, so the source proxy cannot be deleted while mappings exist.
// A project proxy is deleted the same way once the agent it exposes is gone, whether or
// not its project still exists: its project cannot be deleted while it has one.
func (s *MCPProxyService) Delete(ctx context.Context, orgUUID, proxyID string) error {
	handle := strings.TrimSpace(proxyID)
	if handle == "" {
		return httpx.ErrInvalidInput
	}

	proxy, err := s.repo.GetByHandle(gwmodels.LoadingToDelete(ctx), handle, orgUUID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return gwerr.ErrMCPProxyNotFound
		}
		return fmt.Errorf("failed to get MCP proxy before delete: %w", err)
	}
	imported, err := s.imported(ctx, orgUUID, proxy.UUID)
	if err != nil {
		return fmt.Errorf("failed to check the origin of MCP proxy %q: %w", handle, err)
	}
	sentOnly, err := s.guard.DeletesToSentGatewaysOnly(ctx, orgUUID, imported, proxy.MCPServerID)
	if err != nil {
		return err
	}
	if imported {
		// A gateway still running the proxy keeps it; the check is repeated under the lock in the delete.
		if err := requireImportUndeployed(ctx, s.deploymentRepo, orgUUID, mcpBindingArtifacts(proxy)...); err != nil {
			return err
		}
	}
	// A proxy a gateway created keeps the gateway's rules; any other server-backed proxy goes with its server.
	if !imported && deletesWithItsServer(proxy) {
		owned, err := s.namedAfterItsServer(ctx, orgUUID, proxy)
		if err != nil {
			return err
		}
		if owned {
			return fmt.Errorf("%w; delete the MCP server, or undeploy the proxy with spec.gateways: []", gwerr.ErrMCPProxyServerOwned)
		}
	}
	if err := s.ensureMCPProxyNotInUse(ctx, orgUUID, proxy); err != nil {
		return err
	}
	if err := s.ensureSourceAgentGone(ctx, orgUUID, proxy); err != nil {
		return err
	}
	return s.deleteLoadedMCPProxy(ctx, orgUUID, proxy, imported, sentOnly)
}

// mcpBindingArtifacts are the artifacts of the proxy's (endpoint, environment) bindings, which carry its deployments.
func mcpBindingArtifacts(proxy *gwmodels.MCPProxy) []uuid.UUID {
	var ids []uuid.UUID
	for _, endpoint := range proxy.Endpoints {
		for _, ee := range endpoint.Environments {
			if ee.ArtifactUUID != uuid.Nil {
				ids = append(ids, ee.ArtifactUUID)
			}
		}
	}
	return ids
}

// deletesWithItsServer reports whether proxy is deleted only with its MCP server: deleting it alone would leave the
// server unfronted, with no way to make its proxy again but through the server. A proxy an agent published is not
// the server's. Nor is one made before proxies had one endpoint: the API no longer edits it, so deleting it is the
// only way to take it off its gateways.
func deletesWithItsServer(proxy *gwmodels.MCPProxy) bool {
	return proxy.MCPServerID != nil && !proxy.PublishedFromAgent() && len(proxy.Endpoints) <= 1
}

// namedAfterItsServer reports whether proxy carries its MCP server's handle, as every proxy the server's create
// makes does. One made before proxies were named after their server, or whose server is gone, is deleted on its own.
func (s *MCPProxyService) namedAfterItsServer(ctx context.Context, orgUUID string, proxy *gwmodels.MCPProxy) (bool, error) {
	server, err := s.coreAPI.GetMCPServerByID(ctx, orgUUID, *proxy.MCPServerID)
	if errors.Is(err, modkit.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to read the MCP server of MCP proxy %q: %w", proxyHandleOf(proxy), err)
	}
	return server.Handle == proxyHandleOf(proxy), nil
}

// UseDeletePublisher sets what publishes mcpcatalogv1.ProxyDeleted for each deleted
// proxy, in the delete's transaction, so a module that keeps records of MCP proxies
// (the AI Hub's listings) removes them. Set once, when the module starts.
func (s *MCPProxyService) UseDeletePublisher(
	publish func(ctx context.Context, tx *gorm.DB, d mcpcatalogv1.ProxyDeletion) error,
) {
	s.publishDeleted = publish
}

// ensureSourceAgentGone refuses (gwerr.ErrMCPProxySourceAgentExists) to delete a project
// proxy while the agent whose MCP endpoint it exposes, its source component, still exists:
// the delete would take that endpoint off the gateways and nothing would put it back. A
// proxy whose project is gone has no agent left.
func (s *MCPProxyService) ensureSourceAgentGone(ctx context.Context, orgUUID string, proxy *gwmodels.MCPProxy) error {
	source := proxy.Configuration.Source
	if proxy.ProjectName == nil || source == nil || source.ComponentName == "" {
		return nil
	}
	agent, err := s.coreAPI.GetAgentByName(ctx, orgUUID, *proxy.ProjectName, source.ComponentName)
	if errors.Is(err, modkit.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to read the source agent of MCP proxy %s: %w", proxy.UUID, err)
	}
	if agent.ProjectName != *proxy.ProjectName {
		return nil
	}
	return gwerr.ErrMCPProxySourceAgentExists
}

// ensureMCPProxyNotInUse refuses (gwerr.ErrMCPProxyHasMappings) while an agent still
// references the proxy. Shared by the org and project delete paths.
func (s *MCPProxyService) ensureMCPProxyNotInUse(ctx context.Context, orgUUID string, proxy *gwmodels.MCPProxy) error {
	var mappings []gwmodels.EnvAgentMCPMapping
	var err error
	if s.envMCPMappingRepo != nil {
		mappings, err = s.envMCPMappingRepo.ListByMCPProxy(ctx, proxy.UUID)
		if err != nil {
			return fmt.Errorf("failed to list MCP mappings before delete: %w", err)
		}
	}
	if len(mappings) > 0 {
		return gwerr.ErrMCPProxyHasMappings
	}

	// An agent's MCP connection references a proxy in two places: a mapping row per
	// environment it is bound in, and a row in agent_mcp_config_proxy, which is
	// environment-independent. A connection can hold the second with none of the first —
	// that is the state a proxy deployable in no environment leaves behind, and the state
	// the binding reconcile exists to complete once one becomes available.
	//
	// The mapping check above cannot see it, and deleting would strand the connection for
	// good: its variables stay injected but empty, no reconcile can claim it without a
	// proxy to claim it for, and promotion refuses it with nothing left to self-heal from.
	//
	// This read sits outside the delete transaction, so it is a fast path that returns a
	// clean error rather than the invariant itself: agent_mcp_config_proxy.mcp_proxy_uuid
	// is ON DELETE RESTRICT, and MCPProxyRepo.DeleteTx maps its 23503 violation onto the same
	// error, which is what actually closes the window against a reference committed after
	// this read.
	if s.agentConfigRepo != nil {
		configs, cfgErr := s.agentConfigRepo.ListMCPConfigsByProxy(ctx, orgUUID, proxy.UUID)
		if cfgErr != nil {
			return fmt.Errorf("failed to list agent configurations before delete: %w", cfgErr)
		}
		if len(configs) > 0 {
			return gwerr.ErrMCPProxyHasMappings
		}
	}
	return nil
}

// deleteLoadedMCPProxy deletes the proxy and tears down its per-(endpoint,environment) gateway
// artifacts in one transaction. The caller has already loaded the proxy and checked it is not
// in use.
//
// The proxy row goes first, so an agent reference committed since that check makes its
// ON DELETE RESTRICT key refuse the delete before anything is torn down. The artifacts'
// delete events are written in the same transaction: a failed teardown rolls the whole
// delete back, and a committed one has its gateways' removal recorded durably.
func (s *MCPProxyService) deleteLoadedMCPProxy(ctx context.Context, orgUUID string, proxy *gwmodels.MCPProxy, imported, sentOnly bool) error {
	// The scope, endpoint and join rows cascade-delete with the proxy, so read them first:
	// the Thunder cleanup needs every scope string to strip from role permissions.
	scopes, err := s.mcpProxyScopeRepo.ListByProxy(ctx, proxy.UUID)
	if err != nil {
		return fmt.Errorf("failed to list MCP proxy scopes before delete: %w", err)
	}
	var artifactUUIDs []uuid.UUID
	endpointEnvs, err := s.endpointRepo.ListEndpointEnvironmentsByProxy(ctx, proxy.UUID)
	if err != nil {
		return fmt.Errorf("failed to list MCP proxy endpoint environments before delete: %w", err)
	}
	for _, ee := range endpointEnvs {
		if ee.ArtifactUUID != uuid.Nil {
			artifactUUIDs = append(artifactUUIDs, ee.ArtifactUUID)
		}
	}

	if err := s.tx(ctx, func(tx *gorm.DB) error {
		if imported {
			// A push can bind the proxy to another environment, or record an import as deployed, after the check in
			// Delete. Every import locks the proxy row first, so this waits for it and then reads the bindings again.
			n, err := dbx.LockRows(tx.WithContext(ctx), gwmodels.MCPProxy{}.TableName(), "status", "id = ?", proxy.UUID)
			if err != nil {
				return fmt.Errorf("failed to lock MCP proxy %s: %w", proxy.UUID, err)
			}
			if n == 0 {
				return gwerr.ErrMCPProxyNotFound
			}
			var envs []gwmodels.MCPProxyEndpointEnvironment
			if err := tx.WithContext(ctx).Where("mcp_proxy_id = ?", proxy.UUID).Find(&envs).Error; err != nil {
				return fmt.Errorf("failed to list the MCP proxy's bindings: %w", err)
			}
			artifactUUIDs = artifactUUIDs[:0]
			for _, ee := range envs {
				if ee.ArtifactUUID != uuid.Nil {
					artifactUUIDs = append(artifactUUIDs, ee.ArtifactUUID)
				}
			}
			if err := s.deploymentRepo.LockStatusRows(ctx, tx, orgUUID, artifactUUIDs); err != nil {
				return err
			}
			if err := requireImportUndeployed(ctx, s.deploymentRepo.WithTx(tx), orgUUID, artifactUUIDs...); err != nil {
				return err
			}
		}
		if err := s.repo.DeleteTx(ctx, tx, proxy.UUID, orgUUID); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return gwerr.ErrMCPProxyNotFound
			}
			return err
		}
		if err := s.deleteEndpointSecrets(ctx, tx, orgUUID, proxy); err != nil {
			return err
		}
		// A URL proxy's upstream credential; any other proxy has none of its own.
		if proxy.FrontsURL() {
			if err := s.secrets.In(tx).Delete(ctx, orgUUID, gwsecret.MCPProxy(proxy.UUID)); err != nil {
				return fmt.Errorf("failed to delete the upstream credential of MCP proxy %s: %w", proxy.UUID, err)
			}
		}
		events, err := s.prepareMCPArtifactDeletes(ctx, tx, orgUUID, artifactUUIDs, sentOnly)
		if err != nil {
			return err
		}
		for _, artifactUUID := range artifactUUIDs {
			if err := deleteMCPArtifactRows(tx, artifactUUID, orgUUID); err != nil {
				return err
			}
		}
		if s.publishDeleted != nil {
			deletion := mcpcatalogv1.ProxyDeletion{OrgID: orgUUID, ProxyID: proxy.UUID.String()}
			if err := s.publishDeleted(ctx, tx, deletion); err != nil {
				return fmt.Errorf("failed to publish the delete of MCP proxy %s: %w", proxy.UUID, err)
			}
		}
		return reconcile.MergeDeleteEvents(events...).Publish(ctx, tx)
	}); err != nil {
		if errors.Is(err, gwerr.ErrMCPProxyNotFound) || errors.Is(err, gwerr.ErrMCPProxyHasMappings) ||
			errors.Is(err, gwerr.ErrArtifactDeployed) {
			return err
		}
		return fmt.Errorf("failed to delete MCP proxy: %w", err)
	}

	s.cleanupProxyResourceServers(ctx, orgUUID, proxy, scopes)

	return nil
}

// deleteEndpointSecrets deletes, in tx, the upstream credentials a project proxy's endpoints sealed. An organization
// proxy has none: its upstream is the core server's.
func (s *MCPProxyService) deleteEndpointSecrets(ctx context.Context, tx *gorm.DB, orgUUID string, proxy *gwmodels.MCPProxy) error {
	if proxy.ProjectUUID == nil || s.secrets == nil {
		return nil
	}
	handles := []string{mcpImportEndpointHandle}
	for _, endpoint := range proxy.Endpoints {
		if endpoint.Handle != mcpImportEndpointHandle {
			handles = append(handles, endpoint.Handle)
		}
	}
	// An import's endpoint may already be dropped with its environment, so its path is always cleared.
	for _, handle := range handles {
		if err := s.secrets.In(tx).Delete(ctx, orgUUID, gwsecret.MCPEndpoint(proxy.UUID, handle)); err != nil {
			return fmt.Errorf("failed to delete the upstream credential of MCP proxy endpoint %q: %w", handle, err)
		}
	}
	return nil
}

// cleanupProxyResourceServers best-effort tears down the proxy's per-environment Thunder
// resource servers and strips their scope strings from every role, after the proxy row
// (and its cascaded scope rows) has already been deleted. Same endpoints->join-rows walk
// and env-UUID->name map as cleanupDeletedScope; never fails the caller. Does not gate on
// the endpoint's identity-security flag — see cleanupDeletedScope for why: RS ensure at
// role-write time doesn't check it either, so skipping cleanup here leaks the RS whenever
// security was disabled.
func (s *MCPProxyService) cleanupProxyResourceServers(ctx context.Context, ouID string, proxy *gwmodels.MCPProxy, scopes []gwmodels.MCPProxyScope) {
	handle := proxyHandleOf(proxy)
	actions := make([]string, len(scopes))
	for i, scope := range scopes {
		actions[i] = scope.Action
	}

	envs, err := ListEnvironments(ctx, s.coreAPI, ouID)
	if err != nil {
		s.logger.Warn("proxy delete: listing environments failed", "proxy", handle, "error", err)
		return
	}
	envName := make(map[string]string, len(envs)) // env UUID -> name (resolver keys on names)
	for _, env := range envs {
		envName[env.ID] = env.Name
	}

	provider := mcpResourceServerProviderFor(s.resolver, s.logger)
	for i := range proxy.Endpoints {
		endpoint := &proxy.Endpoints[i]
		for j := range endpoint.Environments {
			name, ok := envName[endpoint.Environments[j].EnvironmentUUID.String()]
			if !ok {
				continue // environment no longer exists — nothing to clean
			}
			request := MCPResourceServerRequest{
				OrganizationID: ouID, ProxyHandle: handle, DisplayName: mcpResourceServerDisplayName(proxy),
				Environment: name, Actions: actions,
			}
			if err := provider.DeleteMCPResourceServer(ctx, request); err != nil {
				s.logger.Warn("proxy delete: resource server delete failed", "env", name, "proxy", handle, "error", err)
			}
		}
	}
}

// RemoveEnvironmentFromEndpoints removes an environment's endpoint bindings from a proxy
// when that environment is deleted. For every endpoint of the proxy bound to the given
// environment it tears down the (endpoint,env) gateway artifact and deletes the join row.
// An org proxy's endpoint rows remain (they may still be bound to other environments). A
// project proxy's binding endpoint is bound to exactly that one environment and is named
// after it, so it is deleted with the environment: left behind, it would hold the handle a
// re-created environment of the same name needs (uq_mcp_endpoint_handle).
// Best-effort: per-binding failures are aggregated and returned but never abort the sweep.
func (s *MCPProxyService) RemoveEnvironmentFromEndpoints(ctx context.Context, proxy *gwmodels.MCPProxy, envUUID uuid.UUID, orgUUID string) error {
	if proxy == nil {
		return nil
	}
	var errs []error
	for i := range proxy.Endpoints {
		endpoint := &proxy.Endpoints[i]
		for j := range endpoint.Environments {
			ee := &endpoint.Environments[j]
			if ee.EnvironmentUUID != envUUID {
				continue
			}
			// Tear down the single gateway artifact this (endpoint,env) deployed before
			// removing the binding row.
			artifactGone := true
			if ee.ArtifactUUID != uuid.Nil {
				if err := s.deleteMCPProxyEnvironmentArtifacts(ctx, []uuid.UUID{ee.ArtifactUUID}, orgUUID); err != nil {
					artifactGone = false
					errs = append(errs, fmt.Errorf("delete env %s artifact for proxy %s endpoint %s: %w",
						envUUID, proxy.UUID, endpoint.Handle, err))
				}
			}
			// A project binding is found through its (endpoint, env) row: keep the row and the endpoint while the
			// artifact is still there, so a retry can find and remove all three.
			if proxy.PublishedFromAgent() && !artifactGone {
				continue
			}
			dropEndpoint := proxy.PublishedFromAgent() && len(endpoint.Environments) == 1
			if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				if err := s.endpointRepo.RemoveEndpointEnvironment(ctx, tx, endpoint.UUID, envUUID); err != nil &&
					!errors.Is(err, gorm.ErrRecordNotFound) {
					return err
				}
				if dropEndpoint {
					if err := s.endpointRepo.DeleteEndpoint(ctx, tx, endpoint.UUID); err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
						return err
					}
					// The credential an import sealed for the endpoint goes with it; Delete is idempotent.
					if s.secrets != nil {
						if err := s.secrets.In(tx).Delete(ctx, orgUUID, gwsecret.MCPEndpoint(proxy.UUID, endpoint.Handle)); err != nil {
							return err
						}
					}
				}
				return nil
			}); err != nil {
				errs = append(errs, fmt.Errorf("remove env %s binding from proxy %s endpoint %s: %w",
					envUUID, proxy.UUID, endpoint.Handle, err))
			}
		}
	}
	return errors.Join(errs...)
}

// mcpPolicyAvailableItem identifies one gateway-installed policy version.
type mcpPolicyAvailableItem struct {
	Name    string
	Version string
}

func extractGatewayPolicyManifestItems(value interface{}) []mcpPolicyAvailableItem {
	seen := map[string]struct{}{}
	items := make([]mcpPolicyAvailableItem, 0)
	var walk func(interface{})

	add := func(name, version string) {
		name = strings.TrimSpace(name)
		version = strings.TrimSpace(version)
		if name == "" || version == "" {
			return
		}
		key := name + "\x00" + version
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		items = append(items, mcpPolicyAvailableItem{Name: name, Version: version})
	}

	stringValue := func(v interface{}) string {
		if s, ok := v.(string); ok {
			return s
		}
		return ""
	}

	walk = func(current interface{}) {
		switch typed := current.(type) {
		case []interface{}:
			for _, item := range typed {
				walk(item)
			}
		case []map[string]interface{}:
			for _, item := range typed {
				walk(item)
			}
		case map[string]interface{}:
			name := stringValue(firstMapValue(typed, "name", "policyName", "id"))
			version := stringValue(firstMapValue(typed, "version", "policyVersion"))
			if name != "" && version != "" {
				add(name, version)
			}
			if name != "" {
				if versions, ok := firstMapValue(typed, "versions", "policyVersions").([]interface{}); ok {
					for _, rawVersion := range versions {
						add(name, stringValue(rawVersion))
					}
				}
				if versions, ok := firstMapValue(typed, "versions", "policyVersions").([]string); ok {
					for _, rawVersion := range versions {
						add(name, rawVersion)
					}
				}
			}
			for _, nested := range typed {
				walk(nested)
			}
		}
	}

	walk(value)
	return items
}

func firstMapValue(values map[string]interface{}, keys ...string) interface{} {
	for _, key := range keys {
		if value, ok := values[key]; ok {
			return value
		}
	}
	return nil
}

func valueOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func stringPtrIfNotEmpty(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func timePtrIfNotZero(value time.Time) *time.Time {
	if value.IsZero() {
		return nil
	}
	return &value
}

func copyMCPPolicies(policies []gwmodels.MCPPolicy) []gwmodels.MCPPolicy {
	if len(policies) == 0 {
		return nil
	}
	out := make([]gwmodels.MCPPolicy, len(policies))
	copy(out, policies)
	return out
}

// buildMCPEndpointDTOsForResponse maps the proxy's endpoints to response DTOs: their gateway
// settings. Environment bindings are reported as {environmentUuid} entries; the
// per-(endpoint,env) DeploymentStatus is filled in by the Get handler from the join rows.
func buildMCPEndpointDTOsForResponse(endpoints []gwmodels.MCPProxyEndpoint) []gwmodels.MCPProxyEndpointDTO {
	if len(endpoints) == 0 {
		return nil
	}
	out := make([]gwmodels.MCPProxyEndpointDTO, 0, len(endpoints))
	for _, endpoint := range endpoints {
		cfg := endpoint.Configuration
		dto := gwmodels.MCPProxyEndpointDTO{
			ID:         endpoint.Handle,
			Name:       endpoint.Name,
			Resilience: cfg.Resilience,
			Security:   cfg.Security,
		}
		if policies := copyMCPPolicies(cfg.Policies); policies != nil {
			dto.Policies = &policies
		}
		envs := make([]gwmodels.MCPEndpointEnvironmentDTO, 0, len(endpoint.Environments))
		for _, ee := range endpoint.Environments {
			envs = append(envs, gwmodels.MCPEndpointEnvironmentDTO{
				EnvironmentUUID: ee.EnvironmentUUID.String(),
			})
		}
		dto.Environments = envs
		out = append(out, dto)
	}
	return out
}

func defaultMCPProxySecurity(security *gwmodels.SecurityConfig) *gwmodels.SecurityConfig {
	enabled := true
	if security != nil {
		out := *security
		if out.Enabled == nil {
			out.Enabled = &enabled
		}
		if !isBoolTrue(out.Enabled) {
			return &out
		}
		if out.Identity != nil && isBoolTrue(out.Identity.Enabled) {
			// Agent Identity mode: no API-key defaulting. Mutual exclusion is
			// enforced in validateMCPEnvironments before this runs.
			identity := *out.Identity
			out.Identity = &identity
			out.APIKey = nil
			return &out
		}
		if out.APIKey == nil {
			out.APIKey = &gwmodels.APIKeySecurity{}
		} else {
			apiKey := *out.APIKey
			out.APIKey = &apiKey
		}
		if out.APIKey.Enabled == nil {
			out.APIKey.Enabled = &enabled
		}
		if isBoolTrue(out.APIKey.Enabled) {
			if strings.TrimSpace(out.APIKey.Key) == "" {
				out.APIKey.Key = "X-API-Key"
			}
			if strings.TrimSpace(out.APIKey.In) == "" {
				out.APIKey.In = "header"
			}
		}
		return &out
	}
	return &gwmodels.SecurityConfig{
		Enabled: &enabled,
		APIKey: &gwmodels.APIKeySecurity{
			Enabled: &enabled,
			Key:     "X-API-Key",
			In:      "header",
		},
	}
}

func convertModelMCPProxyToSpec(proxy *gwmodels.MCPProxy) *gwmodels.MCPProxyDTO {
	if proxy == nil {
		return nil
	}
	id := proxy.Handle
	name := proxy.Name
	version := proxy.Version
	createdAt := proxy.CreatedAt
	updatedAt := proxy.UpdatedAt
	inCatalog := false
	if proxy.Artifact != nil {
		id = proxy.Artifact.Handle
		name = proxy.Artifact.Name
		version = proxy.Artifact.Version
		createdAt = proxy.Artifact.CreatedAt
		updatedAt = proxy.Artifact.UpdatedAt
		inCatalog = proxy.Artifact.InCatalog
	}
	// A project proxy's artifact name is its handle (gwmodels.MCPProxyArtifactName); its display name is the
	// configured one.
	if name == "" || proxy.ProjectUUID != nil {
		name = proxy.Configuration.Name
	}
	if version == "" {
		version = proxy.Configuration.Version
	}
	return &gwmodels.MCPProxyDTO{
		Context:     proxy.Configuration.Context,
		CreatedAt:   timePtrIfNotZero(createdAt),
		CreatedBy:   stringPtrIfNotEmpty(proxy.CreatedBy),
		Description: stringPtrIfNotEmpty(proxy.Description),
		ID:          id,
		InCatalog:   inCatalog,
		Name:        name,
		Endpoints:   buildMCPEndpointDTOsForResponse(proxy.Endpoints),
		UpdatedAt:   timePtrIfNotZero(updatedAt),
		Version:     version,
		Vhost:       proxy.Configuration.Vhost,
		// Project proxies are published from a component and offer no plans.
		SubscriptionPlans: offeredPlansDTO(proxy.Configuration.SubscriptionPlans),
	}
}

func convertModelMCPProxyToListItem(proxy *gwmodels.MCPProxy) gwmodels.MCPProxyListItem {
	status := proxy.Status
	id := proxy.Handle
	name := proxy.Name
	version := proxy.Version
	createdAt := proxy.CreatedAt
	updatedAt := proxy.UpdatedAt
	if proxy.Artifact != nil {
		id = proxy.Artifact.Handle
		name = proxy.Artifact.Name
		version = proxy.Artifact.Version
		createdAt = proxy.Artifact.CreatedAt
		updatedAt = proxy.Artifact.UpdatedAt
	}
	// A project proxy's artifact name is its handle (gwmodels.MCPProxyArtifactName); its display name is the
	// configured one.
	if name == "" || proxy.ProjectUUID != nil {
		name = proxy.Configuration.Name
	}
	if version == "" {
		version = proxy.Configuration.Version
	}
	return gwmodels.MCPProxyListItem{
		Context:     proxy.Configuration.Context,
		CreatedAt:   timePtrIfNotZero(createdAt),
		CreatedBy:   stringPtrIfNotEmpty(proxy.CreatedBy),
		Description: stringPtrIfNotEmpty(proxy.Description),
		ID:          stringPtrIfNotEmpty(id),
		Name:        stringPtrIfNotEmpty(name),
		ProjectName: proxy.ProjectName,
		Status:      stringPtrIfNotEmpty(status),
		UpdatedAt:   timePtrIfNotZero(updatedAt),
		Version:     stringPtrIfNotEmpty(version),
	}
}

// validateMCPProxyDeploymentHandleLengths rejects a proxy whose deployed gateway artifact
// name/displayName would exceed the gateway's length limit. The console derives short endpoint
// handles, but a blank-name endpoint whose handle falls back to a long upstream hostname, or a
// direct API caller supplying its own long id, can push the composite past the limit. Catching
// it here turns a silent async deploy failure into an immediate, explicit 400.
func validateMCPProxyDeploymentHandleLengths(proxyHandle string, endpoints []gwmodels.MCPProxyEndpointDTO) error {
	for _, endpoint := range endpoints {
		endpointHandle := strings.TrimSpace(endpoint.ID)
		for _, env := range endpoint.Environments {
			// Build the exact string deployment will emit, so this check stays in lockstep with
			// the derivation instead of re-deriving its length by hand.
			artifactHandle := mcpProxyEnvArtifactHandle(proxyHandle, endpointHandle, env.EnvironmentUUID)
			if len(artifactHandle) > maxMCPProxyDeploymentHandleLength {
				return fmt.Errorf(
					"%w: endpoint %q would produce a %d-character gateway deployment name, exceeding the limit of %d; shorten the endpoint name/id or the proxy id",
					httpx.ErrInvalidInput, endpointHandle, len(artifactHandle), maxMCPProxyDeploymentHandleLength,
				)
			}
		}
	}
	return nil
}

// validateMCPEndpoints enforces the endpoint request structure: at least one endpoint,
// each with a non-empty handle (unique within the proxy) and at least one valid target
// environment UUID. It also enforces the hard rule that an environment maps to at most one
// endpoint within the proxy. The private-address check on the server's upstream depends on
// where the proxy is placed, so it lives in validateMCPEndpointPlacement.
//
// unplacedAllowed lets an endpoint target no environment (an update undeploying it); a create
// places every endpoint.
func validateMCPEndpoints(endpoints []gwmodels.MCPProxyEndpointDTO, unplacedAllowed bool) error {
	if len(endpoints) == 0 {
		return fmt.Errorf("%w: at least one endpoint is required", httpx.ErrInvalidInput)
	}
	seenHandles := make(map[string]struct{}, len(endpoints))
	// Enforces uq_proxy_env_single at the service layer: no environment may be bound to
	// two endpoints within the same proxy.
	envToEndpoint := map[string]string{}
	for _, endpoint := range endpoints {
		handle := strings.TrimSpace(endpoint.ID)
		if handle == "" {
			return fmt.Errorf("%w: an endpoint is missing an id", httpx.ErrInvalidInput)
		}
		if _, dup := seenHandles[handle]; dup {
			return fmt.Errorf("%w: duplicate endpoint id %q", httpx.ErrInvalidInput, handle)
		}
		seenHandles[handle] = struct{}{}

		// Structural security check (no network I/O): apiKey and identity are mutually
		// exclusive.
		if sec := endpoint.Security; sec != nil && isBoolTrue(sec.Enabled) {
			apiKeyOn := sec.APIKey != nil && isBoolTrue(sec.APIKey.Enabled)
			identityOn := sec.Identity != nil && isBoolTrue(sec.Identity.Enabled)
			if apiKeyOn && identityOn {
				return fmt.Errorf("%w: endpoint %q: apiKey and identity security are mutually exclusive", httpx.ErrInvalidInput, handle)
			}
		}

		if err := endpoint.Resilience.Validate(); err != nil {
			return fmt.Errorf("%w: endpoint %q: %w", httpx.ErrInvalidInput, handle, err)
		}
		// The renderer recognizes its own issuer policies by these names, so a user policy may not take them.
		for _, policy := range policiesFromPtr(endpoint.Policies) {
			name := strings.TrimSpace(policy.DisplayName)
			if strings.EqualFold(name, mcpSystemIssuerAuthz) || strings.EqualFold(name, mcpSystemBackendAuth) {
				return fmt.Errorf("%w: endpoint %q: policy display name %q is reserved", httpx.ErrInvalidInput, handle, name)
			}
		}

		if len(endpoint.Environments) == 0 && !unplacedAllowed {
			return fmt.Errorf("%w: endpoint %q must target at least one environment", httpx.ErrInvalidInput, handle)
		}
		seenEnvsInEndpoint := make(map[string]struct{}, len(endpoint.Environments))
		for _, env := range endpoint.Environments {
			envUUID := strings.TrimSpace(env.EnvironmentUUID)
			if envUUID == "" {
				return fmt.Errorf("%w: endpoint %q has an environment binding missing an environment id", httpx.ErrInvalidInput, handle)
			}
			if _, err := uuid.Parse(envUUID); err != nil {
				return fmt.Errorf("%w: endpoint %q has an invalid environment id %q: %w", httpx.ErrInvalidInput, handle, envUUID, err)
			}
			if _, dup := seenEnvsInEndpoint[envUUID]; dup {
				return fmt.Errorf("%w: endpoint %q lists environment %q more than once", httpx.ErrInvalidInput, handle, envUUID)
			}
			seenEnvsInEndpoint[envUUID] = struct{}{}
			if owner, bound := envToEndpoint[envUUID]; bound {
				return fmt.Errorf("%w: environment %q is targeted by endpoints %q and %q", gwerr.ErrMCPEnvAlreadyBound, envUUID, owner, handle)
			}
			envToEndpoint[envUUID] = handle
		}
	}
	return nil
}

// validateMCPEndpointSecurity enforces the cross-resource identity-mode rule: an
// identity-mode endpoint's target environments must each have a gateway advertising
// mcp-auth v1 + mcp-authz v1 in its policy manifest. It performs DB reads, so call
// it outside a transaction.
//
// existingArtifactByEnv is the proxy's current (environment UUID -> artifact UUID)
// mapping on update (nil on create, from indexExistingMCPEndpoints/GetByHandle — see
// callers). When an environment already has a deployed artifact, the probe anchors on
// that artifact's actual gateway — mirroring deployMCPProxyEndpoints — instead of
// re-selecting from the environment, so a second egress gateway never breaks validation
// for a binding that already works.
func (s *MCPProxyService) validateMCPEndpointSecurity(
	ctx context.Context, orgName string, endpoints []gwmodels.MCPProxyEndpointDTO, existingArtifactByEnv map[string]uuid.UUID,
) error {
	for _, endpoint := range endpoints {
		handle := strings.TrimSpace(endpoint.ID)
		if endpoint.Security == nil || !isBoolTrue(endpoint.Security.Enabled) ||
			endpoint.Security.Identity == nil || !isBoolTrue(endpoint.Security.Identity.Enabled) {
			continue
		}
		for _, env := range endpoint.Environments {
			envIDStr := strings.TrimSpace(env.EnvironmentUUID)
			envUUID, err := uuid.Parse(envIDStr)
			if err != nil {
				continue // already rejected by validateMCPEndpoints
			}

			var candidates []*gwmodels.Gateway
			if artifactUUID, ok := existingArtifactByEnv[envUUID.String()]; ok && artifactUUID != uuid.Nil {
				var deployed []string
				if s.deploymentRepo != nil {
					ids, depErr := s.deploymentRepo.PlacedGateways(ctx, orgName, artifactUUID)
					if depErr != nil {
						return fmt.Errorf("endpoint %q environment %q: list deployed gateways: %w", handle, env.EnvironmentUUID, depErr)
					}
					deployed = ids
				}
				// The named gateway settles an artifact that is not deployed anywhere yet, as it
				// does at deploy time, instead of the environment's gateways being ambiguous.
				gateway, gwErr := resolveEgressGatewayForArtifact(s.gatewayRepo, orgName, envUUID, deployed, requestedGatewayUUID(env))
				if errors.Is(gwErr, errNoGatewayForEnvironment) {
					continue // no gateway yet: allowed, deploys later; policies checked when one exists
				}
				// A gateway the request cannot use (another than the deployed one, or none it can
				// settle on) is the caller's to fix, as validateMCPEndpointPlacement reports it.
				if mcpDeployErrorIsFatal(gwErr) {
					return fmt.Errorf("%w: endpoint %q environment %q: %w", httpx.ErrInvalidInput, handle, env.EnvironmentUUID, gwErr)
				}
				if gwErr != nil {
					return fmt.Errorf("endpoint %q environment %q: resolve gateway: %w", handle, env.EnvironmentUUID, gwErr)
				}
				candidates = []*gwmodels.Gateway{gateway}
			} else {
				// No existing deployment to anchor on (create, or a genuinely new
				// binding): this is a read-only policy probe, not a placement decision —
				// actual placement is resolved at deploy time — so multiple egress-capable
				// gateways are tolerated here rather than treated as ambiguous. Accept only
				// if every candidate supports the required policies.
				//
				// A binding that names its gateway is deployed there only, so only that
				// gateway is checked: another gateway of the environment lacking the
				// policies would never serve this proxy.
				if requested := requestedGatewayUUID(env); requested != nil {
					named, gwErr := s.gatewayRepo.GetByUUID(*requested)
					if gwErr != nil {
						return fmt.Errorf("endpoint %q environment %q: read gateway %s: %w", handle, env.EnvironmentUUID, *requested, gwErr)
					}
					candidates = []*gwmodels.Gateway{named}
				} else {
					gws, gwErr := egressCandidatesForEnvironment(s.gatewayRepo, orgName, envUUID)
					if errors.Is(gwErr, errNoGatewayForEnvironment) {
						continue
					}
					if gwErr != nil {
						return fmt.Errorf("endpoint %q environment %q: resolve gateway: %w", handle, env.EnvironmentUUID, gwErr)
					}
					candidates = gws
				}
			}

			for _, gateway := range candidates {
				supported, reported := gatewayHasMCPIdentityPolicies(gateway)
				if !reported {
					continue // not reported yet: like no gateway, checked once it reports
				}
				if !supported {
					return fmt.Errorf("%w: endpoint %q environment %q: gateway %q does not support mcp-auth/mcp-authz v1 policies required for Agent Identity security", httpx.ErrInvalidInput, handle, env.EnvironmentUUID, gateway.Name)
				}
			}
		}
	}
	return nil
}

// errMCPIdentityOnSelfHostedGateway refuses Agent Identity security where the binding's gateway
// is self-hosted. Such a gateway takes its key managers from its operator's config.toml, which
// has no ThunderKeyManager, so mcp-auth would reject every identity token with a 401.
var errMCPIdentityOnSelfHostedGateway = fmt.Errorf("%w: Agent Identity isn't available on self-hosted gateways", httpx.ErrInvalidInput)

// validateMCPEndpointPlacement resolves the egress gateway for every (endpoint, environment)
// binding before the save's transaction opens, so a caller-supplied gatewayId that cannot host
// the binding fails the request before any row is locked. The deploy step in the transaction
// raises the same 400 and rolls the save back. Mirrors the placement check an LLM provider's
// gateway config save makes first. It performs DB reads, so call it outside a transaction.
//
// Only the fatal placement errors are enforced here; every other outcome (no gateway mapped
// yet, transient lookup failures) is left to the deploy step. Those outcomes still count as
// an unresolved target for the upstream's private-address check, which fails closed.
//
// existingArtifactByEnv is the proxy's current (environment -> artifact) mapping, nil on
// create. An environment with a deployed artifact anchors on that artifact's gateway, so
// errPlacementFixed also surfaces before the write rather than after it.
//
// proxyUUID is the proxy being updated, uuid.Nil on create. A proxy platform-hosted agents use
// may not move onto a self-hosted gateway (proxyUsersPolicy).
//
// An identity-mode endpoint may not resolve to a self-hosted gateway in any environment
// (errMCPIdentityOnSelfHostedGateway). Known gap: an environment whose anchor lookup fails is
// skipped below, so this check does not run for it.
//
// An endpoint whose environments all resolve to self-hosted gateways skips the upstream's
// private-address check. That exemption holds only for the gateways it was decided for, so
// the returned map names, per environment of such an endpoint, the self-hosted gateway it
// resolved to; the caller pins each one with pinExemptGateways before its transaction. With
// the pin, the deploy step's resolution either returns that gateway or fails with
// errInvalidEgressGateway or errPlacementFixed (a 400) when the environment's gateways
// changed in between. An environment left with no gateway at all is saved unplaced; placing
// it later goes through MCPProxyKind.Targets, which refuses a managed gateway for an
// upstream that is not public.
func (s *MCPProxyService) validateMCPEndpointPlacement(
	ctx context.Context, orgUUID string, proxyUUID uuid.UUID, upstreamURL string, endpoints []gwmodels.MCPProxyEndpointDTO,
	existingArtifactByEnv map[string]uuid.UUID,
) (map[string]uuid.UUID, error) {
	agentUse := &mcpProxyAgentUse{}
	exempt := map[string]uuid.UUID{}
	for _, endpoint := range endpoints {
		handle := strings.TrimSpace(endpoint.ID)
		// An endpoint an update leaves on no gateway is deployed nowhere, so nothing reaches the
		// upstream and there is no gateway to judge the address against; the address is checked
		// when a later update places it.
		if len(endpoint.Environments) == 0 {
			continue
		}
		// Only an endpoint whose every environment resolves to a self-hosted gateway may reach a private upstream.
		resolvedByEnv := make(map[string]uuid.UUID, len(endpoint.Environments))
		needsSSRFGuard := false
		for _, env := range endpoint.Environments {
			envIDStr := strings.TrimSpace(env.EnvironmentUUID)
			envUUID, err := uuid.Parse(envIDStr)
			if err != nil {
				needsSSRFGuard = true // already rejected by validateMCPEndpoints
				continue
			}

			deployed, ok := s.anchorGatewaysForEnvironment(ctx, orgUUID, existingArtifactByEnv[envUUID.String()])
			if !ok {
				// Anchor unknown: skip rather than resolve without it, since environment-only
				// selection could reject a binding the anchor would have resolved cleanly.
				needsSSRFGuard = true
				continue
			}

			gateway, err := resolveEgressGatewayForArtifact(s.gatewayRepo, orgUUID, envUUID, deployed, requestedGatewayUUID(env))
			if mcpDeployErrorIsFatal(err) {
				return nil, fmt.Errorf("%w: endpoint %q environment %q: %w", httpx.ErrInvalidInput, handle, envIDStr, err)
			}
			if err != nil || gateway == nil {
				needsSSRFGuard = true
				continue
			}
			allowExternal := false
			if identityRefuses(gateway, endpoint.Security) && proxyUUID != uuid.Nil && s.db != nil {
				var trustErr error
				allowExternal, trustErr = configuredIssuersTrustedOn(ctx, gwrepo.NewMCPProxyIssuerRepository(s.db), s.coreAPI, orgUUID, proxyUUID, gateway)
				if trustErr != nil {
					return nil, trustErr
				}
			}
			if identityRefuses(gateway, endpoint.Security) && !allowExternal {
				return nil, fmt.Errorf("%w: environment %s resolves to self-hosted gateway %s; use API key security",
					errMCPIdentityOnSelfHostedGateway, envIDStr, gateway.Name)
			}
			if !gateway.IsManaged() && !slices.Contains(deployed, gateway.UUID.String()) {
				users, err := s.proxyUsersPolicy(ctx, orgUUID, proxyUUID, envUUID, agentUse)
				if err != nil {
					return nil, err
				}
				if users.consumerRefuses(gateway) {
					return nil, fmt.Errorf("%w: environment %q: platform-hosted agents use this MCP proxy, so it cannot be placed on self-hosted gateway %q; use a separate MCP proxy for self-hosted gateways",
						httpx.ErrInvalidInput, envUUID, gateway.Name)
				}
			}
			needsSSRFGuard = needsSSRFGuard || gatewayNeedsPublicUpstream(gateway)
			resolvedByEnv[envUUID.String()] = gateway.UUID
		}

		if !needsSSRFGuard && len(resolvedByEnv) > 0 {
			maps.Copy(exempt, resolvedByEnv)
			continue
		}
		if err := ssrf.ValidateURL(ctx, strings.TrimSpace(upstreamURL)); err != nil {
			return nil, fmt.Errorf("%w: endpoint %q: the MCP server's upstream url: %w", ssrf.ErrInvalidURL, handle, err)
		}
	}
	return exempt, nil
}

// mcpProxyAgentUse caches, for one validation, which platform-hosted agents use the proxy.
type mcpProxyAgentUse struct {
	loaded             bool
	internalReferenced bool
	internalBoundInEnv map[uuid.UUID]bool
}

// proxyUsersPolicy is the placement policy of the agents that use the proxy's binding for envUUID:
// platformAgentPolicy while platform-hosted agents use the proxy, bound in that environment (a mapping
// row, which survives the environment being removed from the proxy and re-added) or recording the proxy
// at all (the binding reconcile or a promotion could bind it there later); externalAgentPolicy otherwise,
// including on create (proxyUUID is uuid.Nil).
//
// Agent use is read from ListMCPConfigsByProxy (the agent_mcp_config_proxy reference rows). A
// mapping row whose configuration is not in that list counts as platform-hosted (fail closed),
// so a stale mapping row of an external agent can refuse a placement that is in fact safe.
func (s *MCPProxyService) proxyUsersPolicy(
	ctx context.Context, orgUUID string, proxyUUID, envUUID uuid.UUID, use *mcpProxyAgentUse,
) (placementPolicy, error) {
	if proxyUUID == uuid.Nil {
		return externalAgentPolicy, nil
	}
	if !use.loaded {
		if err := s.loadMCPProxyAgentUse(ctx, orgUUID, proxyUUID, use); err != nil {
			return platformAgentPolicy, err
		}
	}
	if use.internalReferenced || use.internalBoundInEnv[envUUID] {
		return platformAgentPolicy, nil
	}
	return externalAgentPolicy, nil
}

// loadMCPProxyAgentUse finds the platform-hosted agents among those using the proxy, failing
// closed: a mapping row whose configuration no longer references the proxy names no agent, so
// it counts as platform-hosted. Once any referencing agent is platform-hosted every environment
// is refused, so the remaining agents are not looked up.
func (s *MCPProxyService) loadMCPProxyAgentUse(ctx context.Context, orgUUID string, proxyUUID uuid.UUID, use *mcpProxyAgentUse) error {
	use.internalBoundInEnv = map[uuid.UUID]bool{}
	var configs []gwmodels.AgentConfiguration
	if s.agentConfigRepo != nil {
		var err error
		configs, err = s.agentConfigRepo.ListMCPConfigsByProxy(ctx, orgUUID, proxyUUID)
		if err != nil {
			return fmt.Errorf("failed to list agent configurations of proxy %s: %w", proxyUUID, err)
		}
	}
	internal, err := s.anyInternalAgent(ctx, configs)
	if err != nil {
		return err
	}
	use.internalReferenced = internal
	if !internal && s.envMCPMappingRepo != nil {
		mappings, err := s.envMCPMappingRepo.ListByMCPProxy(ctx, proxyUUID)
		if err != nil {
			return fmt.Errorf("failed to list agent MCP mappings of proxy %s: %w", proxyUUID, err)
		}
		referencing := make(map[uuid.UUID]bool, len(configs))
		for _, config := range configs {
			referencing[config.UUID] = true
		}
		for _, m := range mappings {
			if !referencing[m.ConfigUUID] {
				use.internalBoundInEnv[m.EnvironmentUUID] = true
			}
		}
	}
	use.loaded = true
	return nil
}

// anyInternalAgent reports whether any configuration belongs to a platform-hosted agent, asking
// once per agent. An agent the platform store doesn't know is skipped: its configuration is an orphan.
// Any other lookup failure is returned, refusing the placement.
func (s *MCPProxyService) anyInternalAgent(ctx context.Context, configs []gwmodels.AgentConfiguration) (bool, error) {
	type agentKey struct{ ouID, name string }
	seen := map[agentKey]bool{}
	for _, config := range configs {
		key := agentKey{config.OUID, config.AgentID}
		if seen[key] {
			continue
		}
		seen[key] = true
		if s.isExternalAgent == nil {
			return true, nil
		}
		external, err := s.isExternalAgent(ctx, config.OUID, config.AgentID)
		if errors.Is(err, gwerr.ErrAgentNotFound) || errors.Is(err, httpx.ErrNotFound) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("failed to determine the type of agent %s using the MCP proxy: %w", config.AgentID, err)
		}
		if !external {
			return true, nil
		}
	}
	return false, nil
}

// anchorGatewaysForEnvironment returns the gateways artifactUUID is placed on, and whether
// that set could be determined at all. A nil artifact is a new binding: no anchor to look up,
// which is a known-empty set rather than an unknown one.
func (s *MCPProxyService) anchorGatewaysForEnvironment(ctx context.Context, orgUUID string, artifactUUID uuid.UUID) ([]string, bool) {
	if artifactUUID == uuid.Nil || s.deploymentRepo == nil {
		return nil, true
	}
	deployed, err := s.deploymentRepo.PlacedGateways(ctx, orgUUID, artifactUUID)
	if err != nil {
		s.logger.Warn("Skipping MCP placement pre-check; could not list existing deployments",
			"artifactUUID", artifactUUID, "error", err)
		return nil, false
	}
	return deployed, true
}

// requestedGatewayUUID extracts the caller's gatewayId for one environment binding, treating
// blank as unset. Matches applyRequestedGatewayUUIDs, which feeds the deploy step the same value.
func requestedGatewayUUID(env gwmodels.MCPEndpointEnvironmentDTO) *string {
	if env.GatewayID == nil {
		return nil
	}
	gwID := strings.TrimSpace(*env.GatewayID)
	if gwID == "" {
		return nil
	}
	return &gwID
}

// egressCandidatesForEnvironment returns every egress-capable gateway mapped to the
// environment, never erroring on multiplicity (unlike resolveEgressGatewayForEnvironment)
// — used only by the identity-security probe above, which checks policy support rather
// than choosing a placement.
func egressCandidatesForEnvironment(repo gwrepo.GatewayRepository, ouID string, envUUID uuid.UUID) ([]*gwmodels.Gateway, error) {
	envIDStr := envUUID.String()
	gateways, err := repo.ListWithFilters(gwrepo.GatewayFilterOptions{
		OrganizationID: ouID,
		EnvironmentID:  &envIDStr,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list gateways for environment %s: %w", envIDStr, err)
	}
	if len(gateways) == 0 {
		return nil, errNoGatewayForEnvironment
	}
	candidates := make([]*gwmodels.Gateway, 0, len(gateways))
	for _, gw := range gateways {
		if gw.IsEgressCapable() {
			candidates = append(candidates, gw)
		}
	}
	if len(candidates) == 0 {
		return nil, fmt.Errorf("%w (environment %s)", errNoEgressGatewayForEnvironment, envIDStr)
	}
	return candidates, nil
}

// gatewayHasMCPIdentityPolicies reports whether the gateway's policy manifest
// advertises both mcp-auth v1 and mcp-authz v1 (the policies identity mode emits), and
// whether the gateway has reported a manifest at all (see gatewayManifest).
func gatewayHasMCPIdentityPolicies(gateway *gwmodels.Gateway) (supported, reported bool) {
	manifest, reported := gatewayManifest(gateway)
	if !reported {
		return false, false
	}
	need := map[string]bool{"mcp-auth\x00v1": false, "mcp-authz\x00v1": false}
	for _, item := range extractGatewayPolicyManifestItems(manifest) {
		key := item.Name + "\x00" + normalizePolicyVersionToMajor(item.Version)
		if _, ok := need[key]; ok {
			need[key] = true
		}
	}
	return need["mcp-auth\x00v1"] && need["mcp-authz\x00v1"], true
}

// storableMCPEndpoint is the persistence-ready form of one endpoint: the endpoint config
// (with encrypted auth) plus the (environment UUID -> stable artifact UUID) bindings.
type storableMCPEndpoint struct {
	handle       string
	name         string
	config       gwmodels.MCPEndpointConfig
	envArtifacts map[string]uuid.UUID // environment UUID -> artifact UUID
}

// existingMCPEndpointIndex indexes a proxy's currently-stored endpoints so an update can
// preserve stable per-environment artifact UUIDs (agent bindings resolve (proxy, env) ->
// artifact_uuid).
type existingMCPEndpointIndex struct {
	// artifactByEnv is keyed by environment UUID: uq_proxy_env_single guarantees one
	// artifact per environment per proxy, so the identity survives an endpoint remap.
	artifactByEnv map[string]uuid.UUID
}

func indexExistingMCPEndpoints(endpoints []gwmodels.MCPProxyEndpoint) existingMCPEndpointIndex {
	idx := existingMCPEndpointIndex{artifactByEnv: map[string]uuid.UUID{}}
	for _, endpoint := range endpoints {
		for _, ee := range endpoint.Environments {
			if ee.ArtifactUUID != uuid.Nil {
				idx.artifactByEnv[ee.EnvironmentUUID.String()] = ee.ArtifactUUID
			}
		}
	}
	return idx
}

// buildMCPEndpointsForStorage normalizes incoming endpoint DTOs for persistence: it applies
// default security and allocates a stable artifact UUID per (endpoint, environment) binding,
// preserving the previous one when the environment stays bound. Call validateMCPEndpoints
// first. existing may be nil on create.
func buildMCPEndpointsForStorage(incoming []gwmodels.MCPProxyEndpointDTO, existing *existingMCPEndpointIndex) []storableMCPEndpoint {
	artifactByEnv := map[string]uuid.UUID{}
	if existing != nil {
		artifactByEnv = existing.artifactByEnv
	}

	out := make([]storableMCPEndpoint, 0, len(incoming))
	for _, incomingEndpoint := range incoming {
		handle := strings.TrimSpace(incomingEndpoint.ID)
		config := gwmodels.MCPEndpointConfig{
			Resilience: incomingEndpoint.Resilience,
			Policies:   copyMCPPolicies(policiesFromPtr(incomingEndpoint.Policies)),
			Security:   defaultMCPProxySecurity(incomingEndpoint.Security),
		}

		envArtifacts := make(map[string]uuid.UUID, len(incomingEndpoint.Environments))
		for _, env := range incomingEndpoint.Environments {
			envUUID := strings.TrimSpace(env.EnvironmentUUID)
			// The single gateway artifact deployed for this (endpoint, environment) is
			// identified by a stable UUID: preserve the previously stored one when the
			// environment stays bound, mint a new one otherwise.
			artifactUUID := artifactByEnv[envUUID]
			if artifactUUID == uuid.Nil {
				artifactUUID = uuid.New()
			}
			envArtifacts[envUUID] = artifactUUID
		}

		out = append(out, storableMCPEndpoint{
			handle:       handle,
			name:         strings.TrimSpace(incomingEndpoint.Name),
			config:       config,
			envArtifacts: envArtifacts,
		})
	}
	return out
}

// pinExemptGateways returns a copy of endpoints in which every environment in exempt that names no gatewayId names
// the gateway validateMCPEndpointPlacement approved it for. An explicit gatewayId is already the approved one.
func pinExemptGateways(endpoints []gwmodels.MCPProxyEndpointDTO, exempt map[string]uuid.UUID) []gwmodels.MCPProxyEndpointDTO {
	pinned := slices.Clone(endpoints)
	for i := range pinned {
		pinned[i].Environments = slices.Clone(pinned[i].Environments)
		for j := range pinned[i].Environments {
			env := &pinned[i].Environments[j]
			envKey, _ := canonicalEnvironmentUUID(env.EnvironmentUUID)
			gatewayUUID, ok := exempt[envKey]
			if !ok || requestedGatewayUUID(*env) != nil {
				continue
			}
			gatewayID := gatewayUUID.String()
			env.GatewayID = &gatewayID
		}
	}
	return pinned
}

// canonicalEnvironmentUUID spells a request's environment UUID the way stored bindings key it. uuid.Parse accepts
// upper case, braces and other forms the request body may carry.
func canonicalEnvironmentUUID(raw string) (string, bool) {
	envUUID, err := uuid.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", false
	}
	return envUUID.String(), true
}

// applyRequestedGatewayUUIDs copies each request DTO's caller-specified gatewayId onto the
// matching (endpoint, environment) binding of a freshly-reloaded proxy, transiently and
// in-memory only — RequestedGatewayUUID is gorm:"-", so this never persists. Create/Update
// reload the proxy from the DB (losing any in-memory state) before deploying, so this must
// run on that reloaded copy, right before deployMCPProxyEndpoints. uq_proxy_env_single
// guarantees at most one binding per environment per proxy, so keying by environment UUID
// alone is unambiguous.
func applyRequestedGatewayUUIDs(proxy *gwmodels.MCPProxy, endpoints []gwmodels.MCPProxyEndpointDTO) {
	requested := map[string]*string{}
	for _, endpoint := range endpoints {
		for _, env := range endpoint.Environments {
			envUUID, valid := canonicalEnvironmentUUID(env.EnvironmentUUID)
			if !valid || env.GatewayID == nil {
				continue
			}
			gwID := strings.TrimSpace(*env.GatewayID)
			if gwID == "" {
				continue
			}
			requested[envUUID] = &gwID
		}
	}
	if len(requested) == 0 {
		return
	}
	for i := range proxy.Endpoints {
		endpoint := &proxy.Endpoints[i]
		for j := range endpoint.Environments {
			ee := &endpoint.Environments[j]
			if gwID, ok := requested[ee.EnvironmentUUID.String()]; ok {
				ee.RequestedGatewayUUID = gwID
			}
		}
	}
}

// persistMCPEndpoints inserts the endpoint rows and their (endpoint, environment) join rows
// for the proxy. The artifacts row backing each (endpoint, env) deployment is created lazily
// at deploy time (ensureMCPProxyEnvArtifactRow); here we only record the intended identity.
func (s *MCPProxyService) persistMCPEndpoints(ctx context.Context, tx *gorm.DB, proxyUUID uuid.UUID, proxyHandle, proxyVersion string, endpoints []storableMCPEndpoint, ouID string) error {
	now := time.Now()
	for _, endpoint := range endpoints {
		endpointUUID := uuid.New()
		row := &gwmodels.MCPProxyEndpoint{
			UUID:          endpointUUID,
			MCPProxyUUID:  proxyUUID,
			Handle:        endpoint.handle,
			Name:          endpoint.name,
			Status:        gwmodels.StatusCreated,
			Configuration: endpoint.config,
		}
		if err := s.endpointRepo.CreateEndpoint(ctx, tx, row); err != nil {
			return err
		}
		for envUUIDStr, artifactUUID := range endpoint.envArtifacts {
			envUUID, err := uuid.Parse(envUUIDStr)
			if err != nil {
				return fmt.Errorf("%w: invalid environment id %q: %w", httpx.ErrInvalidInput, envUUIDStr, err)
			}
			// The join row's artifact_uuid FKs to artifacts (fk_endpoint_env_artifact), so
			// the backing artifacts row must exist before the join row is inserted. Create
			// it now, in the same transaction, with the same stable handle the deploy path
			// (ensureMCPProxyEnvArtifactRow) computes — so deploy-time creation no-ops. On
			// update a preserved environment keeps its stable artifact UUID and row (join
			// rows cascade-delete, artifacts rows do not); the row is keyed by that UUID
			// (its primary key), so existence is checked by UUID — a preserved artifact
			// whose environment remapped to a different endpoint (new handle) is still
			// found, avoiding a primary-key collision on re-create.
			artifactHandle := mcpProxyEnvArtifactHandle(proxyHandle, endpoint.handle, envUUIDStr)
			if _, err := s.artifactRepo.GetByUUID(artifactUUID.String(), ouID); errors.Is(err, gwerr.ErrArtifactNotFound) || errors.Is(err, gorm.ErrRecordNotFound) {
				if err := s.artifactRepo.Create(tx.WithContext(ctx), &gwmodels.Artifact{
					UUID:      artifactUUID,
					Handle:    artifactHandle,
					Name:      artifactHandle,
					Version:   proxyVersion,
					Kind:      gwmodels.KindMCPMapping,
					OUID:      ouID,
					CreatedAt: now,
					UpdatedAt: now,
				}); err != nil {
					return fmt.Errorf("failed to create MCP proxy endpoint environment artifact: %w", err)
				}
			} else if err != nil {
				return fmt.Errorf("failed to check MCP proxy endpoint environment artifact: %w", err)
			}
			if err := s.endpointRepo.AddEndpointEnvironment(ctx, tx, &gwmodels.MCPProxyEndpointEnvironment{
				MCPProxyUUID:         proxyUUID,
				EndpointUUID:         endpointUUID,
				EnvironmentUUID:      envUUID,
				ArtifactUUID:         artifactUUID,
				Status:               gwmodels.StatusCreated,
				RequestedGatewayUUID: nil,
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

// The generated schema's names for the constraints mapMCPProxyWriteError recognizes.
var (
	uqProxyEnv = sqlnames.Constraint("uq", "mod_ai_gateway_mcp_proxy_endpoint_environments",
		[]string{"mcp_proxy_id", "environment_id"})
	pkEndpointEnv       = sqlnames.Constraint("pk", "mod_ai_gateway_mcp_proxy_endpoint_environments", nil)
	uqEndpointHandle    = sqlnames.Constraint("uq", "mod_ai_gateway_mcp_proxy_endpoints", []string{"mcp_proxy_id", "handle"})
	uqArtifactHandle    = sqlnames.Constraint("uq", "mod_ai_gateway_artifacts", []string{"org_id", "kind", "handle"})
	uqArtifactNameVersn = sqlnames.Constraint("uq", "mod_ai_gateway_artifacts", []string{"org_id", "kind", "name", "version"})
)

// mapMCPProxyWriteError maps unique violations from the write path to friendly sentinels. It distinguishes the
// proxy-handle collision from the name+version collision and the environment-already-bound collision (one proxy, or
// one endpoint, bound to an environment twice). Returns nil when err is not a recognized unique violation, so the
// caller falls back to a generic error.
func mapMCPProxyWriteError(err error) error {
	if !dberr.IsDuplicateKey(err) {
		return nil
	}
	switch dberr.ConstraintName(err) {
	case uqProxyEnv, pkEndpointEnv:
		return fmt.Errorf("%w", gwerr.ErrMCPEnvAlreadyBound)
	case uqEndpointHandle:
		return fmt.Errorf("%w: duplicate endpoint id", httpx.ErrInvalidInput)
	case uqArtifactHandle:
		// The key holds per artifact kind, so the handle is another MCP proxy's.
		return fmt.Errorf("%w: handle already in use: %w", gwerr.ErrMCPProxyExists, gwerr.ErrMCPProxyHandleInUse)
	case uqArtifactNameVersn:
		return fmt.Errorf("%w: another artifact already uses this name and version", httpx.ErrInvalidInput)
	default:
		return nil
	}
}

// policiesFromPtr dereferences the DTO's optional policies slice pointer.
func policiesFromPtr(policies *[]gwmodels.MCPPolicy) []gwmodels.MCPPolicy {
	if policies == nil {
		return nil
	}
	return *policies
}
