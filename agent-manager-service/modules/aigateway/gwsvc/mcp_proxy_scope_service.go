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
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/identityv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dberr"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// MCPProxyScopeService manages per-proxy MCP scopes: validation, CRUD, and
// (in later tasks) Thunder cleanup + re-emit.
type MCPProxyScopeService interface {
	List(ctx context.Context, ouID, proxyHandle string) (*gwmodels.MCPProxyScopesResult, error)
	Create(ctx context.Context, ouID, proxyHandle string, in gwmodels.MCPProxyScopeInput) (*gwmodels.MCPProxyScopeResult, error)
	Update(ctx context.Context, ouID, proxyHandle, action string, in gwmodels.MCPProxyScopeUpdateInput) (*gwmodels.MCPProxyScopeResult, error)
	Delete(ctx context.Context, ouID, proxyHandle, action string) error
	ListEnvironmentScopes(ctx context.Context, ouID, envName string) ([]gwmodels.EnvironmentScopeEntry, error)
}

// MCPProxyRedeployer is the narrow MCPProxyService surface scope mutations
// need: gateway re-emission and resource-server ensure after a DB write.
type MCPProxyRedeployer interface {
	RedeployMCPProxy(ctx context.Context, proxy *gwmodels.MCPProxy, ouID string) error
	// EnsureResourceServersForProxy registers proxy's resource server and
	// actions in every identity-secured, deployed environment.
	EnsureResourceServersForProxy(ctx context.Context, ouID string, proxy *gwmodels.MCPProxy, actions []string)
}

type mcpProxyScopeService struct {
	scopeRepo    gwrepo.MCPProxyScopeRepository
	proxyRepo    gwrepo.MCPProxyRepository
	infraManager modkit.CoreAPI
	resolver     identityv1.Directory
	proxySvc     MCPProxyRedeployer
	logger       *slog.Logger
	guard        *ImportGuard
}

// NewMCPProxyScopeService creates a new per-proxy MCP scope service.
func NewMCPProxyScopeService(
	scopeRepo gwrepo.MCPProxyScopeRepository,
	proxyRepo gwrepo.MCPProxyRepository,
	infraManager modkit.CoreAPI,
	resolver identityv1.Directory,
	proxySvc MCPProxyRedeployer,
	logger *slog.Logger,
	guard *ImportGuard,
) MCPProxyScopeService {
	return &mcpProxyScopeService{
		scopeRepo:    scopeRepo,
		proxyRepo:    proxyRepo,
		infraManager: infraManager,
		resolver:     resolver,
		proxySvc:     proxySvc,
		logger:       logger,
		guard:        guard,
	}
}

// mcpScopeActionRe constrains scope actions. No ":" (the scope string splits on the
// first ":") and no "/" (Thunder would accept it; we keep scope strings flat).
// 100 mirrors Thunder's per-handle cap; the combined permission column allows 1000.
var mcpScopeActionRe = regexp.MustCompile(`^[A-Za-z0-9._\-]{1,100}$`)

// proxyHandleOf returns the proxy's artifact handle, the authoritative source
// (gwmodels.MCPProxy.Handle is a gorm:"-" transient that repos never populate).
func proxyHandleOf(proxy *gwmodels.MCPProxy) string {
	if proxy.Artifact != nil && proxy.Artifact.Handle != "" {
		return proxy.Artifact.Handle
	}
	return proxy.Handle
}

func (s *mcpProxyScopeService) resolveProxy(ctx context.Context, ouID, proxyHandle string) (*gwmodels.MCPProxy, error) {
	proxy, err := s.proxyRepo.GetByHandle(ctx, proxyHandle, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("%w: proxy handle %q", gwerr.ErrMCPProxyNotFound, proxyHandle)
		}
		return nil, fmt.Errorf("failed to resolve MCP proxy %q: %w", proxyHandle, err)
	}
	return proxy, nil
}

// resolveOrgOwnedProxy is resolveProxy for mutations: a project's proxy cannot be
// changed, so it yields gwerr.ErrMCPProxyProjectOwned.
func (s *mcpProxyScopeService) resolveOrgOwnedProxy(ctx context.Context, ouID, proxyHandle string) (*gwmodels.MCPProxy, error) {
	proxy, err := s.resolveProxy(ctx, ouID, proxyHandle)
	if err != nil {
		return nil, err
	}
	// A gateway's proxy is read-only whichever level it is at; the guard may clean up a detached import.
	if s.guard != nil {
		if err := s.guard.RequireEditable(ctx, ouID, proxy.UUID); err != nil {
			return nil, err
		}
	}
	if proxy.PublishedFromAgent() {
		return nil, gwerr.ErrMCPProxyProjectOwned
	}
	return proxy, nil
}

// proxyToolUnion is the names of the tools of the MCP server the proxy fronts, read through the core. An empty map
// means no tools are known (a project proxy fronts no server, or the server lists none): validation is then
// permissive (strict-when-known policy).
func (s *mcpProxyScopeService) proxyToolUnion(ctx context.Context, ouID string, proxy *gwmodels.MCPProxy) (map[string]struct{}, error) {
	union := map[string]struct{}{}
	if proxy.MCPServerID == nil {
		return union, nil
	}
	server, err := s.infraManager.GetMCPServerByID(ctx, ouID, *proxy.MCPServerID)
	if err != nil {
		return nil, fmt.Errorf("failed to read the MCP server of proxy %q: %w", proxyHandleOf(proxy), err)
	}
	names, err := MCPServerToolNames(server)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		union[name] = struct{}{}
	}
	return union, nil
}

// validateScopeTools normalizes a scope's tool list and, when the proxy's
// capabilities are known, restricts it to tools the proxy actually discovered.
// An empty list is legal and yields an empty (never nil) slice: a scope bound to
// no tools is a declared-but-unbound catalog entry, grantable to a role but
// enforced on nothing — see
// TestAppendMCPIdentityAuthPolicies_ScopeWithNoToolsEmitsAuthOnly. Non-nil
// matters — tools is a jsonb column, and nil would persist as null.
func validateScopeTools(tools []string, union map[string]struct{}) ([]string, error) {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(tools))
	for _, tl := range tools {
		tl = strings.TrimSpace(tl)
		if tl == "" {
			return nil, fmt.Errorf("%w: tool names must be non-empty", httpx.ErrInvalidInput)
		}
		if _, dup := seen[tl]; dup {
			return nil, fmt.Errorf("%w: duplicate tool %q", httpx.ErrInvalidInput, tl)
		}
		if len(union) > 0 {
			if _, known := union[tl]; !known {
				return nil, fmt.Errorf("%w: tool %q is not among the proxy's discovered tools", httpx.ErrInvalidInput, tl)
			}
		}
		seen[tl] = struct{}{}
		out = append(out, tl)
	}
	sort.Strings(out)
	return out, nil
}

func (s *mcpProxyScopeService) Create(ctx context.Context, ouID, proxyHandle string, in gwmodels.MCPProxyScopeInput) (*gwmodels.MCPProxyScopeResult, error) {
	if !mcpScopeActionRe.MatchString(in.Action) {
		return nil, fmt.Errorf("%w: action must match ^[A-Za-z0-9._\\-]{1,100}$", httpx.ErrInvalidInput)
	}

	proxy, err := s.resolveOrgOwnedProxy(ctx, ouID, proxyHandle)
	if err != nil {
		return nil, err
	}

	if _, err := s.scopeRepo.Get(ctx, proxy.UUID, in.Action); err == nil {
		return nil, fmt.Errorf("%w: scope action %q already exists on proxy %q", httpx.ErrConflict, in.Action, proxyHandle)
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("failed to check scope existence: %w", err)
	}

	union, err := s.proxyToolUnion(ctx, ouID, proxy)
	if err != nil {
		return nil, err
	}
	tools, err := validateScopeTools(in.Tools, union)
	if err != nil {
		return nil, err
	}

	scope := &gwmodels.MCPProxyScope{
		MCPProxyUUID: proxy.UUID,
		Action:       in.Action,
		Description:  in.Description,
		Tools:        tools,
	}
	if err := s.scopeRepo.Create(ctx, scope); err != nil {
		// A concurrent create can win the race between the Get check above and
		// this insert; the unique constraint (uq_mcp_proxy_scopes_proxy_action)
		// then fires. Map it to a conflict so the API returns 409.
		if dberr.IsDuplicateKey(err) {
			return nil, fmt.Errorf("%w: scope action %q already exists on proxy %q", httpx.ErrConflict, in.Action, proxyHandle)
		}
		return nil, fmt.Errorf("failed to create mcp proxy scope: %w", err)
	}

	go s.ensureResourceServerEverywhere(context.WithoutCancel(ctx), ouID, proxy)

	if err := s.proxySvc.RedeployMCPProxy(ctx, proxy, ouID); err != nil {
		return nil, fmt.Errorf("scope created but gateway re-emission failed (retry by redeploying the proxy): %w", err)
	}

	return &gwmodels.MCPProxyScopeResult{
		ProxyHandle: proxyHandleOf(proxy),
		Scope:       *scope,
	}, nil
}

func (s *mcpProxyScopeService) Update(ctx context.Context, ouID, proxyHandle, action string, in gwmodels.MCPProxyScopeUpdateInput) (*gwmodels.MCPProxyScopeResult, error) {
	proxy, err := s.resolveOrgOwnedProxy(ctx, ouID, proxyHandle)
	if err != nil {
		return nil, err
	}

	existing, err := s.scopeRepo.Get(ctx, proxy.UUID, action)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrScopeNotFound
		}
		return nil, fmt.Errorf("failed to load scope: %w", err)
	}

	if in.Description != nil {
		existing.Description = *in.Description
	}
	if in.Tools != nil {
		union, err := s.proxyToolUnion(ctx, ouID, proxy)
		if err != nil {
			return nil, err
		}
		tools, err := validateScopeTools(in.Tools, union)
		if err != nil {
			return nil, err
		}
		existing.Tools = tools
	}

	if err := s.scopeRepo.Update(ctx, existing); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrScopeNotFound
		}
		return nil, fmt.Errorf("failed to update mcp proxy scope: %w", err)
	}

	go s.ensureResourceServerEverywhere(context.WithoutCancel(ctx), ouID, proxy)

	if err := s.proxySvc.RedeployMCPProxy(ctx, proxy, ouID); err != nil {
		return nil, fmt.Errorf("scope updated but gateway re-emission failed (retry by redeploying the proxy): %w", err)
	}

	return &gwmodels.MCPProxyScopeResult{
		ProxyHandle: proxyHandleOf(proxy),
		Scope:       *existing,
	}, nil
}

func (s *mcpProxyScopeService) Delete(ctx context.Context, ouID, proxyHandle, action string) error {
	proxy, err := s.resolveOrgOwnedProxy(ctx, ouID, proxyHandle)
	if err != nil {
		return err
	}

	if err := s.scopeRepo.Delete(ctx, proxy.UUID, action); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return gwerr.ErrScopeNotFound
		}
		return fmt.Errorf("failed to delete mcp proxy scope: %w", err)
	}

	s.cleanupDeletedScope(ctx, ouID, proxy, action)

	if err := s.proxySvc.RedeployMCPProxy(ctx, proxy, ouID); err != nil {
		return fmt.Errorf("scope deleted but gateway re-emission failed (retry by redeploying the proxy): %w", err)
	}
	return nil
}

// ensureResourceServerEverywhere loads proxy's current scopes and delegates
// to MCPProxyService.EnsureResourceServersForProxy.
func (s *mcpProxyScopeService) ensureResourceServerEverywhere(ctx context.Context, ouID string, proxy *gwmodels.MCPProxy) {
	hasIdentityEndpoint := false
	for i := range proxy.Endpoints {
		if mcpIdentityEnabled(proxy.Endpoints[i].Configuration.Security) {
			hasIdentityEndpoint = true
			break
		}
	}
	if !hasIdentityEndpoint {
		return
	}

	scopes, err := s.scopeRepo.ListByProxy(ctx, proxy.UUID)
	if err != nil {
		s.logger.Warn("ensure resource server (scope save): listing scopes failed", "proxy", proxyHandleOf(proxy), "error", err)
		return
	}
	actions := make([]string, 0, len(scopes))
	for _, sc := range scopes {
		actions = append(actions, sc.Action)
	}
	s.proxySvc.EnsureResourceServersForProxy(ctx, ouID, proxy, actions)
}

// cleanupDeletedScope best-effort removes the deleted scope's Thunder action and
// strips the dangling permission string from every role, in every environment the
// proxy is deployed to. Never returns an error — failures log. Does not gate on
// the endpoint's identity-security flag: a role can reference (and Thunder-ensure)
// a proxy's resource server regardless of that flag (agent_identity_controller.go
// resolveScopeGroups performs no such check), so cleanup must attempt the same
// unconditionally or it leaks the resource server whenever security was disabled.
func (s *mcpProxyScopeService) cleanupDeletedScope(ctx context.Context, ouID string, proxy *gwmodels.MCPProxy, action string) {
	handle := proxyHandleOf(proxy)
	scopeStr := handle + ":" + action

	envs, err := ListEnvironments(ctx, s.infraManager, ouID)
	if err != nil {
		s.logger.Warn("scope cleanup: listing environments failed", "scope", scopeStr, "error", err)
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
			request := MCPResourceServerRequest{OrganizationID: ouID, ProxyHandle: handle, Environment: name}
			if err := provider.RemoveMCPResourceServerAction(ctx, request, action); err != nil {
				s.logger.Warn("scope cleanup: action delete failed", "env", name, "scope", scopeStr, "error", err)
			}
		}
	}
}

// sweepRolePermission strips scopeStr from every role carrying it, regardless of
// which resource-server group holds it — RemoveRolePermissions uses the ID from
// the matched group itself, so the caller doesn't need a resource-server ID up
// front (e.g. after a whole-RS delete, which returns none). A package-level func
// so both MCPProxyService.Delete and mcpProxyScopeService.cleanupDeletedScope can
// share it without duplicating the env-Thunder-OU-trap-prone ListRoles walk.
// ListRoles("") pages all roles WITH permissions populated, so filtering is
// in-memory (same pattern as GetGroupRoles, identity_client.go).
func sweepRolePermission(ctx context.Context, logger *slog.Logger, client identityv1.Client, envName, scopeStr string) {
	const pageSize = 50
	for offset := 0; ; {
		roles, total, err := client.ListRoles(ctx, "", offset, pageSize)
		if err != nil {
			logger.Warn("scope cleanup: role sweep aborted", "env", envName, "scope", scopeStr, "error", err)
			return
		}
		for _, role := range roles {
			for _, grp := range role.Permissions {
				if !slices.Contains(grp.Permissions, scopeStr) {
					continue
				}
				if err := client.RemoveRolePermissions(ctx, role.ID, identityv1.RolePermission{
					ResourceServerID: grp.ResourceServerID, Permissions: []string{scopeStr},
				}); err != nil {
					logger.Warn("scope cleanup: permission strip failed", "env", envName, "role", role.ID, "scope", scopeStr, "error", err)
				}
			}
		}
		offset += len(roles)
		if offset >= total || len(roles) == 0 {
			return
		}
	}
}

func (s *mcpProxyScopeService) List(ctx context.Context, ouID, proxyHandle string) (*gwmodels.MCPProxyScopesResult, error) {
	proxy, err := s.resolveProxy(ctx, ouID, proxyHandle)
	if err != nil {
		return nil, err
	}

	scopes, err := s.scopeRepo.ListByProxy(ctx, proxy.UUID)
	if err != nil {
		return nil, fmt.Errorf("failed to list mcp proxy scopes: %w", err)
	}

	return &gwmodels.MCPProxyScopesResult{
		ProxyHandle: proxyHandleOf(proxy),
		Scopes:      scopes,
	}, nil
}

func (s *mcpProxyScopeService) ListEnvironmentScopes(ctx context.Context, ouID, envName string) ([]gwmodels.EnvironmentScopeEntry, error) {
	envUUID, err := environmentUUIDByName(ctx, s.infraManager, ouID, envName)
	if err != nil {
		return nil, err
	}

	const pageSize = 100
	proxyByUUID := map[uuid.UUID]*gwmodels.MCPProxy{}
	var ordered []uuid.UUID
	for offset := 0; ; offset += pageSize {
		proxies, _, err := s.proxyRepo.List(ctx, ouID, gwrepo.MCPProxyListFilter{Limit: pageSize, Offset: offset})
		if err != nil {
			return nil, fmt.Errorf("failed to list mcp proxies: %w", err)
		}
		if len(proxies) == 0 {
			break
		}

		for _, proxy := range proxies {
			endpoint, ee := resolveMCPEndpointForEnv(proxy, envUUID.String())
			if endpoint == nil {
				continue
			}
			if !mcpIdentityEnabled(endpoint.Configuration.Security) {
				continue
			}
			if ee.ArtifactUUID == uuid.Nil {
				continue
			}
			if _, ok := proxyByUUID[proxy.UUID]; !ok {
				proxyByUUID[proxy.UUID] = proxy
				ordered = append(ordered, proxy.UUID)
			}
		}

		if len(proxies) < pageSize {
			break
		}
	}

	if len(ordered) == 0 {
		return []gwmodels.EnvironmentScopeEntry{}, nil
	}

	scopes, err := s.scopeRepo.ListByProxyUUIDs(ctx, ordered)
	if err != nil {
		return nil, fmt.Errorf("failed to list mcp proxy scopes: %w", err)
	}

	entries := make([]gwmodels.EnvironmentScopeEntry, 0, len(scopes))
	for _, sc := range scopes {
		proxy, ok := proxyByUUID[sc.MCPProxyUUID]
		if !ok {
			continue
		}
		handle := proxyHandleOf(proxy)
		entries = append(entries, gwmodels.EnvironmentScopeEntry{
			Scope:        sc.ScopeString(handle),
			Description:  sc.Description,
			MCPProxyID:   handle,
			MCPProxyName: proxy.Artifact.Name,
		})
	}

	sort.Slice(entries, func(i, j int) bool { return entries[i].Scope < entries[j].Scope })
	return entries, nil
}
