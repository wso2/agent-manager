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
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwaudit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dberr"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
)

// Limits on what an owner may configure per issuer.
const (
	maxIssuerAudienceLen   = 512
	maxIssuerLen           = 512 // the issuer column's size
	maxToolRuleClaims      = 10
	maxIssuerTools         = 500
	maxClaimValues         = 20
	maxClaimValueLen       = 256
	maxClaimNameLen        = 128
	maxToolNameLen         = 255
	agentIdentityTrustedID = "trusted_idp"
)

// reservedRuleClaims are checked by the gateway itself (the audience has its own field), so a rule may not use them.
var reservedRuleClaims = map[string]struct{}{"iss": {}, "aud": {}, "exp": {}, "nbf": {}, "iat": {}, "jti": {}}

// MCPProxyIssuerService manages the external token issuers an MCP proxy accepts, their audience and tool rules.
type MCPProxyIssuerService interface {
	List(ctx context.Context, ouID, proxyHandle string) ([]gwmodels.MCPProxyIssuerView, error)
	ExternalAuthConfigured(ctx context.Context, ouID, proxyHandle string) (bool, error)
	Get(ctx context.Context, ouID, proxyHandle, issuerID string) (*gwmodels.MCPProxyIssuerView, error)
	Create(ctx context.Context, ouID, proxyHandle string, in gwmodels.MCPProxyIssuerInput) (*gwmodels.MCPProxyIssuerView, error)
	Update(ctx context.Context, ouID, proxyHandle, issuerID string, in gwmodels.MCPProxyIssuerInput) (*gwmodels.MCPProxyIssuerView, error)
	UpdateIfMatch(ctx context.Context, ouID, proxyHandle, issuerID string, in gwmodels.MCPProxyIssuerInput, revision string) (*gwmodels.MCPProxyIssuerView, error)
	Delete(ctx context.Context, ouID, proxyHandle, issuerID string) error
	DeleteIfMatch(ctx context.Context, ouID, proxyHandle, issuerID, revision string) error
}

func (s *mcpProxyIssuerService) ExternalAuthConfigured(ctx context.Context, ouID, proxyHandle string) (bool, error) {
	proxy, err := s.resolveProxy(ctx, ouID, proxyHandle, false)
	if err != nil {
		return false, err
	}
	configured, err := s.repo.UsesExternalIssuers(ctx, ouID, proxy.UUID)
	if err != nil || configured {
		return configured, err
	}
	// Older proxies may have issuer rows from before the persistent marker existed.
	issuers, err := s.repo.ListByProxy(ctx, ouID, proxy.UUID)
	if err != nil {
		return false, err
	}
	if len(issuers) > 0 {
		return true, nil
	}
	// A concurrent delete of the last legacy issuer removes it and inserts the marker in one commit, so re-read the
	// marker rather than report an unconfigured proxy.
	return s.repo.UsesExternalIssuers(ctx, ouID, proxy.UUID)
}

// MCPProxyIssuerProxies is the MCPProxyService surface the issuer service needs.
type MCPProxyIssuerProxies interface {
	RedeployMCPProxy(ctx context.Context, proxy *gwmodels.MCPProxy, ouID string) error
	MCPResourceServerIdentifier(ctx context.Context, ouID string, envID uuid.UUID, proxy *gwmodels.MCPProxy) (string, error)
	// RequireIssuersEditable refuses issuer writes to a proxy owned outside the API: one a gateway created in a
	// project.
	RequireIssuersEditable(ctx context.Context, ouID string, proxy *gwmodels.MCPProxy) error
}

type mcpProxyIssuerService struct {
	repo      gwrepo.MCPProxyIssuerRepository
	proxyRepo gwrepo.MCPProxyRepository
	core      modkit.CoreAPI
	proxies   MCPProxyIssuerProxies
	logger    *slog.Logger
}

// NewMCPProxyIssuerService creates the MCP proxy issuer service.
func NewMCPProxyIssuerService(
	repo gwrepo.MCPProxyIssuerRepository,
	proxyRepo gwrepo.MCPProxyRepository,
	core modkit.CoreAPI,
	proxies MCPProxyIssuerProxies,
	logger *slog.Logger,
) MCPProxyIssuerService {
	return &mcpProxyIssuerService{repo: repo, proxyRepo: proxyRepo, core: core, proxies: proxies, logger: logger}
}

func (s *mcpProxyIssuerService) resolveProxy(ctx context.Context, ouID, handle string, forWrite bool) (*gwmodels.MCPProxy, error) {
	proxy, err := s.proxyRepo.GetByHandle(ctx, handle, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrMCPProxyNotFound
		}
		return nil, fmt.Errorf("failed to resolve MCP proxy: %w", err)
	}
	if forWrite && proxy.PublishedFromAgent() {
		return nil, gwerr.ErrMCPProxyProjectOwned
	}
	if forWrite && s.proxies != nil {
		if err := s.proxies.RequireIssuersEditable(ctx, ouID, proxy); err != nil {
			return nil, err
		}
	}
	return proxy, nil
}

// proxyToolNames are the tool names of the MCP server the proxy fronts; empty when none are known.
func (s *mcpProxyIssuerService) proxyToolNames(ctx context.Context, ouID string, proxy *gwmodels.MCPProxy) ([]string, error) {
	if proxy.MCPServerID == nil {
		return nil, nil
	}
	server, err := s.core.GetMCPServerByID(ctx, ouID, *proxy.MCPServerID)
	if err != nil {
		return nil, fmt.Errorf("failed to read the MCP server of the proxy: %w", err)
	}
	return MCPServerToolNames(server)
}

func (s *mcpProxyIssuerService) issuerUUID(id string) (uuid.UUID, error) {
	u, err := uuid.Parse(id)
	if err != nil {
		return uuid.Nil, gwerr.ErrMCPProxyIssuerNotFound
	}
	return u, nil
}

func (s *mcpProxyIssuerService) List(ctx context.Context, ouID, proxyHandle string) ([]gwmodels.MCPProxyIssuerView, error) {
	proxy, err := s.resolveProxy(ctx, ouID, proxyHandle, false)
	if err != nil {
		return nil, err
	}
	issuers, err := s.repo.ListByProxy(ctx, ouID, proxy.UUID)
	if err != nil {
		return nil, err
	}
	return s.views(ctx, ouID, proxy, issuers)
}

func (s *mcpProxyIssuerService) Get(ctx context.Context, ouID, proxyHandle, issuerID string) (*gwmodels.MCPProxyIssuerView, error) {
	proxy, err := s.resolveProxy(ctx, ouID, proxyHandle, false)
	if err != nil {
		return nil, err
	}
	issuer, err := s.load(ctx, ouID, proxy, issuerID)
	if err != nil {
		return nil, err
	}
	views, err := s.views(ctx, ouID, proxy, []gwmodels.MCPProxyIssuer{*issuer})
	if err != nil {
		return nil, err
	}
	return &views[0], nil
}

func (s *mcpProxyIssuerService) load(ctx context.Context, ouID string, proxy *gwmodels.MCPProxy, issuerID string) (*gwmodels.MCPProxyIssuer, error) {
	id, err := s.issuerUUID(issuerID)
	if err != nil {
		return nil, err
	}
	issuer, err := s.repo.Get(ctx, ouID, proxy.UUID, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrMCPProxyIssuerNotFound
		}
		return nil, fmt.Errorf("failed to load MCP proxy issuer: %w", err)
	}
	return issuer, nil
}

func (s *mcpProxyIssuerService) Create(ctx context.Context, ouID, proxyHandle string, in gwmodels.MCPProxyIssuerInput) (*gwmodels.MCPProxyIssuerView, error) {
	proxy, err := s.resolveProxy(ctx, ouID, proxyHandle, true)
	if err != nil {
		return nil, err
	}
	issuerURL := strings.TrimSpace(in.Issuer)
	if issuerURL == "" || len(issuerURL) > maxIssuerLen {
		return nil, fmt.Errorf("%w: spec.issuer is required and must be at most %d characters", httpx.ErrInvalidInput, maxIssuerLen)
	}
	if err := s.requireTrustedIssuer(ctx, ouID, issuerURL); err != nil {
		return nil, err
	}
	issuer, err := s.build(ctx, ouID, proxy, in)
	if err != nil {
		return nil, err
	}
	// The agents are read before the core check, which runs outside the lock (no core call runs while it is held);
	// any agent that connects after this read is new under the lock, so the write is refused instead of missing it.
	seen, err := s.repo.ConnectedAgentIDs(ctx, ouID, proxy.UUID)
	if err != nil {
		return nil, err
	}
	if thunder, err := s.hasConnectedThunderAgents(ctx, ouID, seen); err != nil {
		return nil, err
	} else if thunder {
		return nil, fmt.Errorf("%w: agents that use the platform identity are connected to this proxy; disconnect them before adding an external issuer", httpx.ErrConflict)
	}
	issuer.Issuer = issuerURL
	err = s.repo.WithProxyLock(ctx, ouID, proxy.UUID, func(ctx context.Context) error {
		if err := s.requireNoNewAgents(ctx, ouID, proxy, seen); err != nil {
			return err
		}
		if ok, err := s.repo.IssuerConfigured(ctx, ouID, proxy.UUID, issuerURL); err != nil {
			return err
		} else if ok {
			return fmt.Errorf("%w: this issuer is already configured on the proxy", httpx.ErrConflict)
		}
		issuers, err := s.repo.ListByProxy(ctx, ouID, proxy.UUID)
		if err != nil {
			return err
		}
		if err := requireCommonAudience(issuers, uuid.Nil, issuer.Audience); err != nil {
			return err
		}
		if err := s.repo.Create(ctx, issuer); err != nil {
			if dberr.IsDuplicateKey(err) {
				return fmt.Errorf("%w: this issuer is already configured on the proxy", httpx.ErrConflict)
			}
			return err
		}
		return nil
	})
	if err != nil {
		return nil, lockedWriteError(err)
	}
	auditIssuerChange(ctx, issuer, nil)
	s.logChange(ctx, ouID, "create", proxy, issuer)
	return s.afterWrite(ctx, ouID, proxy, issuer)
}

// requireNoNewAgents runs inside the proxy lock, the lock an agent's connection takes to re-check the proxy's issuers:
// it refuses the write when an agent connected since seen was read, as the checks made on seen did not cover it.
func (s *mcpProxyIssuerService) requireNoNewAgents(ctx context.Context, ouID string, proxy *gwmodels.MCPProxy, seen []string) error {
	now, err := s.repo.ConnectedAgentIDs(ctx, ouID, proxy.UUID)
	if err != nil {
		return err
	}
	for _, id := range now {
		if !slices.Contains(seen, id) {
			return fmt.Errorf("%w: an agent connected to the MCP proxy while saving; retry", httpx.ErrConflict)
		}
	}
	return nil
}

// lockedWriteError maps what WithProxyLock returns: a record-not-found that escapes it is the proxy's, as the write
// maps its own issuer-not-found inside.
func lockedWriteError(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return gwerr.ErrMCPProxyNotFound
	}
	return err
}

func issuerRevision(issuer gwmodels.MCPProxyIssuer) string {
	return issuer.UpdatedAt.UTC().Format(time.RFC3339Nano)
}

func requireIssuerRevision(issuer gwmodels.MCPProxyIssuer, expected string) error {
	if expected != "" && issuerRevision(issuer) != expected {
		return fmt.Errorf("%w: issuer settings changed; reload before saving", httpx.ErrConflict)
	}
	return nil
}

func (s *mcpProxyIssuerService) Update(ctx context.Context, ouID, proxyHandle, issuerID string, in gwmodels.MCPProxyIssuerInput) (*gwmodels.MCPProxyIssuerView, error) {
	return s.UpdateIfMatch(ctx, ouID, proxyHandle, issuerID, in, "")
}

func (s *mcpProxyIssuerService) UpdateIfMatch(ctx context.Context, ouID, proxyHandle, issuerID string, in gwmodels.MCPProxyIssuerInput, revision string) (*gwmodels.MCPProxyIssuerView, error) {
	proxy, err := s.resolveProxy(ctx, ouID, proxyHandle, true)
	if err != nil {
		return nil, err
	}
	existing, err := s.load(ctx, ouID, proxy, issuerID)
	if err != nil {
		return nil, err
	}
	if err := s.requireTrustedIssuer(ctx, ouID, existing.Issuer); err != nil {
		return nil, err
	}
	issuer, err := s.build(ctx, ouID, proxy, in)
	if err != nil {
		return nil, err
	}
	var before *string
	var beforeRules []gwmodels.MCPProxyToolRule
	err = s.repo.WithProxyLock(ctx, ouID, proxy.UUID, func(ctx context.Context) error {
		issuers, err := s.repo.ListByProxy(ctx, ouID, proxy.UUID)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(issuers, func(i gwmodels.MCPProxyIssuer) bool { return i.UUID == existing.UUID })
		if i < 0 {
			return gwerr.ErrMCPProxyIssuerNotFound
		}
		if err := requireIssuerRevision(issuers[i], revision); err != nil {
			return err
		}
		before, beforeRules = issuers[i].Audience, issuers[i].Rules
		if err := requireCommonAudience(issuers, existing.UUID, issuer.Audience); err != nil {
			return err
		}
		issuer.UUID, issuer.Issuer = existing.UUID, existing.Issuer
		if err := s.repo.Replace(ctx, issuer); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return gwerr.ErrMCPProxyIssuerNotFound
			}
			return err
		}
		return nil
	})
	if err != nil {
		return nil, lockedWriteError(err)
	}
	issuer.CreatedAt = existing.CreatedAt
	changed := !equalAudience(before, issuer.Audience)
	auditIssuerChange(ctx, issuer, &changed)
	modkit.AuditDetail(ctx, "removedToolNames", removedToolNames(beforeRules, issuer.Rules))
	modkit.AuditDetail(ctx, "removedClaimKeys", removedClaimKeys(beforeRules, issuer.Rules))
	s.logChange(ctx, ouID, "update", proxy, issuer)
	return s.afterWrite(ctx, ouID, proxy, issuer)
}

func equalAudience(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func (s *mcpProxyIssuerService) Delete(ctx context.Context, ouID, proxyHandle, issuerID string) error {
	return s.DeleteIfMatch(ctx, ouID, proxyHandle, issuerID, "")
}

func (s *mcpProxyIssuerService) DeleteIfMatch(ctx context.Context, ouID, proxyHandle, issuerID, revision string) error {
	proxy, err := s.resolveProxy(ctx, ouID, proxyHandle, true)
	if err != nil {
		return err
	}
	loaded, err := s.load(ctx, ouID, proxy, issuerID)
	if err != nil {
		return err
	}
	// The connected-agents check reads the core, so it runs before the lock; the issuer URL it depends on never
	// changes, whatever an update does to the rest. The agents are read first, so one that connects after is new
	// under the lock and the delete is refused instead of leaving it bound to an issuer that is gone.
	seen, err := s.repo.ConnectedAgentIDs(ctx, ouID, proxy.UUID)
	if err != nil {
		return err
	}
	agents, err := s.agentsUsingIssuer(ctx, ouID, seen, loaded.Issuer)
	if err != nil {
		return err
	}
	if len(agents) > 0 {
		return fmt.Errorf("%w: %d connected agents use this issuer; disconnect them first", httpx.ErrConflict, len(agents))
	}
	// Loaded again under the lock, so the version removed (and audited) is the one deleted, not one an update
	// replaced meanwhile.
	var issuer *gwmodels.MCPProxyIssuer
	err = s.repo.WithProxyLock(ctx, ouID, proxy.UUID, func(ctx context.Context) error {
		if err := s.requireNoNewAgents(ctx, ouID, proxy, seen); err != nil {
			return err
		}
		var err error
		if issuer, err = s.repo.Get(ctx, ouID, proxy.UUID, loaded.UUID); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return gwerr.ErrMCPProxyIssuerNotFound
			}
			return err
		}
		if err := requireIssuerRevision(*issuer, revision); err != nil {
			return err
		}
		if err := s.repo.Delete(ctx, ouID, proxy.UUID, issuer.UUID); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return gwerr.ErrMCPProxyIssuerNotFound
			}
			return err
		}
		return nil
	})
	if err != nil {
		return lockedWriteError(err)
	}
	auditIssuerChange(ctx, issuer, nil)
	s.logChange(ctx, ouID, "delete", proxy, issuer)
	if err := s.proxies.RedeployMCPProxy(ctx, proxy, ouID); err != nil {
		return fmt.Errorf("%w (retry by redeploying the proxy): %w", gwerr.ErrMCPProxyIssuerNotApplied, err)
	}
	return nil
}

// afterWrite re-emits the proxy (its rendering ignores issuers until the renderer reads them) and returns the view of
// the version this request saved, not a reload: a later request may have changed or removed the stored row. The write
// is committed, so a re-emission failure is the typed not-applied error, never a plain failure.
func (s *mcpProxyIssuerService) afterWrite(ctx context.Context, ouID string, proxy *gwmodels.MCPProxy, issuer *gwmodels.MCPProxyIssuer) (*gwmodels.MCPProxyIssuerView, error) {
	if err := s.proxies.RedeployMCPProxy(ctx, proxy, ouID); err != nil {
		return nil, fmt.Errorf("%w (retry by redeploying the proxy): %w", gwerr.ErrMCPProxyIssuerNotApplied, err)
	}
	views, err := s.views(ctx, ouID, proxy, []gwmodels.MCPProxyIssuer{*issuer})
	if err != nil {
		return nil, fmt.Errorf("%w (read the issuer instead of repeating the request): %w", gwerr.ErrMCPProxyIssuerSaved, err)
	}
	return &views[0], nil
}

func (s *mcpProxyIssuerService) logChange(ctx context.Context, ouID, op string, proxy *gwmodels.MCPProxy, issuer *gwmodels.MCPProxyIssuer) {
	s.logger.Info("MCP proxy issuer changed", "op", op, "ouID", ouID, "correlationID", logger.GetCorrelationId(ctx),
		"proxyId", proxy.UUID, "issuerId", issuer.UUID, "toolRuleCount", len(issuer.Rules), "audienceOverridden", issuer.Audience != nil)
}

// removedToolNames is the sorted names of the tools that had a rule before and have none after: restrictions removed.
func removedToolNames(before, after []gwmodels.MCPProxyToolRule) []string {
	kept := make(map[string]struct{}, len(after))
	for _, r := range after {
		kept[r.ToolName] = struct{}{}
	}
	removed := []string{}
	for _, r := range before {
		if _, ok := kept[r.ToolName]; !ok {
			removed = append(removed, r.ToolName)
		}
	}
	sort.Strings(removed)
	return removed
}

// removedClaimKeys reports claim keys removed from a tool rule, without recording claim values.
func removedClaimKeys(before, after []gwmodels.MCPProxyToolRule) []string {
	remaining := make(map[string]map[string]struct{}, len(after))
	for _, rule := range after {
		remaining[rule.ToolName] = ruleClaimKeys(rule)
	}
	removed := make(map[string]struct{})
	for _, rule := range before {
		for key := range ruleClaimKeys(rule) {
			if _, ok := remaining[rule.ToolName][key]; !ok {
				removed[key] = struct{}{}
			}
		}
	}
	keys := make([]string, 0, len(removed))
	for key := range removed {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func ruleClaimKeys(rule gwmodels.MCPProxyToolRule) map[string]struct{} {
	keys := make(map[string]struct{})
	var claims []gwmodels.MCPToolClaim
	if json.Unmarshal([]byte(rule.Claims), &claims) == nil {
		for _, claim := range claims {
			keys[claim.Claim] = struct{}{}
		}
	}
	return keys
}

// auditIssuerChange annotates the request's audit record once the change is committed, before the gateway is
// re-emitted, so a failed re-emission still leaves the record of the privilege change. It names the issuer by id and
// the tools and claim keys of its rules, never the issuer URL, claim values or audience. audienceChanged is set on
// an update only.
func auditIssuerChange(ctx context.Context, issuer *gwmodels.MCPProxyIssuer, audienceChanged *bool) {
	tools := make([]string, 0, len(issuer.Rules))
	keySet := map[string]struct{}{}
	for _, rule := range issuer.Rules {
		tools = append(tools, rule.ToolName)
		var claims []gwmodels.MCPToolClaim
		if json.Unmarshal([]byte(rule.Claims), &claims) == nil {
			for _, c := range claims {
				keySet[c.Claim] = struct{}{}
			}
		}
	}
	sort.Strings(tools)
	keys := make([]string, 0, len(keySet))
	for k := range keySet {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	modkit.AuditResource(ctx, gwaudit.ResourceMCPProxyIssuer, issuer.UUID.String(), "")
	modkit.AuditDetail(ctx, "toolRuleCount", len(issuer.Rules))
	modkit.AuditDetail(ctx, "toolNames", tools)
	modkit.AuditDetail(ctx, "claimKeys", keys)
	modkit.AuditDetail(ctx, "audienceOverridden", issuer.Audience != nil)
	if audienceChanged != nil {
		modkit.AuditDetail(ctx, "audienceChanged", *audienceChanged)
	}
}

// requireTrustedIssuer refuses an issuer that is not one of the organization's identity providers, and the
// platform's own issuer, whose rules stay the proxy's scopes.
func (s *mcpProxyIssuerService) requireTrustedIssuer(ctx context.Context, ouID, issuer string) error {
	trusted, err := s.core.ListTrustedIssuers(ctx, ouID)
	if err != nil {
		return fmt.Errorf("failed to list trusted issuers: %w", err)
	}
	for _, t := range trusted {
		if t.Issuer != issuer {
			continue
		}
		if t.Platform {
			return fmt.Errorf("%w: the platform identity provider is configured through the proxy's scopes", httpx.ErrInvalidInput)
		}
		return nil
	}
	return fmt.Errorf("%w: the issuer is not one of the organization's identity providers", httpx.ErrInvalidInput)
}

// build validates the input and returns the issuer (audience and rules) to store.
func (s *mcpProxyIssuerService) build(ctx context.Context, ouID string, proxy *gwmodels.MCPProxy, in gwmodels.MCPProxyIssuerInput) (*gwmodels.MCPProxyIssuer, error) {
	audience, overridden, err := validateIssuerAudience(in.Audience)
	if err != nil {
		return nil, err
	}
	var override *string
	if overridden {
		override = &audience
	}
	names, err := s.proxyToolNames(ctx, ouID, proxy)
	if err != nil {
		return nil, err
	}
	known := make(map[string]struct{}, len(names))
	for _, n := range names {
		known[n] = struct{}{}
	}
	rules, err := validateToolRules(in.Tools, known)
	if err != nil {
		return nil, err
	}
	return &gwmodels.MCPProxyIssuer{OrgID: ouID, MCPProxyUUID: proxy.UUID, Audience: override, Rules: rules}, nil
}

// validateIssuerAudience trims the audience and checks it is an absolute URI. set is false for nil, which means the
// proxy's public URL.
func validateIssuerAudience(audience *string) (value string, set bool, err error) {
	if audience == nil {
		return "", false, nil
	}
	a := strings.TrimSpace(*audience)
	if a == "" || len(a) > maxIssuerAudienceLen {
		return "", false, fmt.Errorf("%w: spec.audience must be an absolute URI of at most %d characters, or null", httpx.ErrInvalidInput, maxIssuerAudienceLen)
	}
	if strings.IndexFunc(a, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return "", false, fmt.Errorf("%w: spec.audience must not contain spaces or control characters", httpx.ErrInvalidInput)
	}
	if u, perr := url.Parse(a); perr != nil || !u.IsAbs() {
		return "", false, fmt.Errorf("%w: spec.audience must be an absolute URI", httpx.ErrInvalidInput)
	}
	return a, true, nil
}

// validateToolRules turns the tool rules into stored rows, keeping each tool name exactly as submitted. Tools with no claims get no row (open). known is the
// proxy's discovered tool names; when it is empty any name is accepted.
func validateToolRules(tools []gwmodels.MCPToolRuleInput, known map[string]struct{}) ([]gwmodels.MCPProxyToolRule, error) {
	if len(tools) > maxIssuerTools {
		return nil, fmt.Errorf("%w: at most %d tools can have rules per issuer", httpx.ErrInvalidInput, maxIssuerTools)
	}
	seen := make(map[string]struct{}, len(tools))
	rules := make([]gwmodels.MCPProxyToolRule, 0, len(tools))
	for _, tool := range tools {
		// Names are exact, as the server lists them (a name may carry spaces): only an empty or blank one is refused.
		name := tool.Name
		if strings.TrimSpace(name) == "" || len(name) > maxToolNameLen {
			return nil, fmt.Errorf("%w: tool names must be 1 to %d characters", httpx.ErrInvalidInput, maxToolNameLen)
		}
		if _, dup := seen[name]; dup {
			return nil, fmt.Errorf("%w: tool %q is listed twice", httpx.ErrInvalidInput, name)
		}
		seen[name] = struct{}{}
		if len(known) > 0 {
			if _, ok := known[name]; !ok {
				return nil, fmt.Errorf("%w: tool %q is not among the proxy's discovered tools", httpx.ErrInvalidInput, name)
			}
		}
		claims, err := validateClaims(name, tool.Claims)
		if err != nil {
			return nil, err
		}
		if len(claims) == 0 {
			continue
		}
		raw, err := json.Marshal(claims)
		if err != nil {
			return nil, fmt.Errorf("failed to encode tool rule: %w", err)
		}
		rules = append(rules, gwmodels.MCPProxyToolRule{ToolName: name, ToolNameLength: len(name), Claims: string(raw)})
	}
	sort.Slice(rules, func(i, j int) bool { return rules[i].ToolName < rules[j].ToolName })
	return rules, nil
}

func validateClaims(tool string, claims []gwmodels.MCPToolClaim) ([]gwmodels.MCPToolClaim, error) {
	if len(claims) > maxToolRuleClaims {
		return nil, fmt.Errorf("%w: tool %q has more than %d claims", httpx.ErrInvalidInput, tool, maxToolRuleClaims)
	}
	seen := make(map[string]struct{}, len(claims))
	out := make([]gwmodels.MCPToolClaim, 0, len(claims))
	for _, c := range claims {
		key := strings.TrimSpace(c.Claim)
		if key == "" || utf8.RuneCountInString(key) > maxClaimNameLen || hasUnsafeRune(key) {
			return nil, fmt.Errorf("%w: tool %q has an invalid claim name", httpx.ErrInvalidInput, tool)
		}
		if _, reserved := reservedRuleClaims[key]; reserved {
			return nil, fmt.Errorf("%w: claim %q cannot be used in a rule", httpx.ErrInvalidInput, key)
		}
		if _, dup := seen[key]; dup {
			return nil, fmt.Errorf("%w: tool %q lists claim %q twice", httpx.ErrInvalidInput, tool, key)
		}
		seen[key] = struct{}{}
		values, err := validateClaimValues(tool, key, c.Values)
		if err != nil {
			return nil, err
		}
		out = append(out, gwmodels.MCPToolClaim{Claim: key, Values: values})
	}
	return out, nil
}

func validateClaimValues(tool, claim string, values []string) ([]string, error) {
	if len(values) == 0 || len(values) > maxClaimValues {
		return nil, fmt.Errorf("%w: claim %q of tool %q needs 1 to %d values", httpx.ErrInvalidInput, claim, tool, maxClaimValues)
	}
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" || utf8.RuneCountInString(v) > maxClaimValueLen || hasUnsafeRune(v) {
			return nil, fmt.Errorf("%w: claim %q of tool %q has an empty, too long or invalid value", httpx.ErrInvalidInput, claim, tool)
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out, nil
}

// hasUnsafeRune reports control and format characters (including bidirectional overrides and zero-width ones).
func hasUnsafeRune(s string) bool {
	return !utf8.ValidString(s) || strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0
}

// connectedAgents are the agents with an active MCP binding to the proxy whose identity comes from the issuer.
func (s *mcpProxyIssuerService) connectedAgents(ctx context.Context, ouID string, proxy *gwmodels.MCPProxy, issuer string) ([]gwmodels.MCPAgentRef, error) {
	ids, err := s.repo.ConnectedAgentIDs(ctx, ouID, proxy.UUID)
	if err != nil {
		return nil, err
	}
	return s.agentsUsingIssuer(ctx, ouID, ids, issuer)
}

// agentsUsingIssuer is the agents among ids whose identity comes from issuer, sorted by project and name.
func (s *mcpProxyIssuerService) agentsUsingIssuer(ctx context.Context, ouID string, ids []string, issuer string) ([]gwmodels.MCPAgentRef, error) {
	refs := []gwmodels.MCPAgentRef{}
	for _, id := range ids {
		agent, err := s.core.GetAgent(ctx, ouID, id)
		if errors.Is(err, modkit.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("failed to read a connected agent: %w", err)
		}
		if agent.Identity != nil && agent.Identity.Source == agentIdentityTrustedID && agent.Identity.Issuer == issuer {
			refs = append(refs, gwmodels.MCPAgentRef{Name: agent.Name, Project: agent.ProjectName})
		}
	}
	sort.Slice(refs, func(i, j int) bool {
		if refs[i].Project != refs[j].Project {
			return refs[i].Project < refs[j].Project
		}
		return refs[i].Name < refs[j].Name
	})
	return refs, nil
}

// hasConnectedThunderAgents reports an agent among ids, those connected to the proxy, without an identity from a trusted identity
// provider: it uses Thunder tokens, which the gateway cannot accept beside external issuers on one proxy.
func (s *mcpProxyIssuerService) hasConnectedThunderAgents(ctx context.Context, ouID string, ids []string) (bool, error) {
	for _, id := range ids {
		agent, err := s.core.GetAgent(ctx, ouID, id)
		if errors.Is(err, modkit.ErrNotFound) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("failed to read a connected agent: %w", err)
		}
		if agent.Identity == nil || agent.Identity.Source != agentIdentityTrustedID {
			return true, nil
		}
	}
	return false, nil
}

// requireCommonAudience refuses an audience that differs from the other issuers' (self excluded): the gateway
// enforces one audience on every method. The issuers must all leave it empty, the proxy's own URL, or all set the same
// one. Mixing the two is refused even when they agree today, as the proxy's URL moves with its context, vhost and
// placement, which no issuer write sees.
func requireCommonAudience(issuers []gwmodels.MCPProxyIssuer, self uuid.UUID, audience *string) error {
	for _, other := range issuers {
		if other.UUID == self {
			continue
		}
		if (other.Audience == nil) != (audience == nil) || !equalAudience(other.Audience, audience) {
			return fmt.Errorf("%w: set the same spec.audience on every issuer of this proxy, or leave it empty on all of them", httpx.ErrInvalidInput)
		}
	}
	return nil
}

// views derives each issuer's trust, connected agents, effective audiences and per-tool access.
func (s *mcpProxyIssuerService) views(ctx context.Context, ouID string, proxy *gwmodels.MCPProxy, issuers []gwmodels.MCPProxyIssuer) ([]gwmodels.MCPProxyIssuerView, error) {
	views := make([]gwmodels.MCPProxyIssuerView, 0, len(issuers))
	if len(issuers) == 0 {
		return views, nil
	}
	registered, err := s.core.ListTrustedIssuers(ctx, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to list trusted issuers: %w", err)
	}
	trusted := make(map[string]struct{}, len(registered))
	for _, t := range registered {
		if !t.Platform {
			trusted[t.Issuer] = struct{}{}
		}
	}
	toolNames, err := s.proxyToolNames(ctx, ouID, proxy)
	if err != nil {
		return nil, err
	}
	// An issuer that sets its audience never reads the derived URLs, so they are only derived when one uses the default.
	derive := slices.ContainsFunc(issuers, func(i gwmodels.MCPProxyIssuer) bool { return i.Audience == nil })
	defaults, err := s.defaultAudiences(ctx, ouID, proxy, derive)
	if err != nil {
		return nil, err
	}
	for _, issuer := range issuers {
		agents, err := s.connectedAgents(ctx, ouID, proxy, issuer.Issuer)
		if err != nil {
			return nil, err
		}
		rules, access := ruleViews(issuer.Rules, toolNames)
		_, isTrusted := trusted[issuer.Issuer]
		views = append(views, gwmodels.MCPProxyIssuerView{
			Issuer: issuer, Rules: rules, ConnectedAgents: agents, Tools: access, Trusted: isTrusted,
			EffectiveAudiences: effectiveAudiences(defaults, issuer.Audience),
		})
	}
	return views, nil
}

// ruleViews decodes the stored rules and lists the access of every tool: the server's tools, or only the ruled ones
// when the server's tools are not known.
func ruleViews(rules []gwmodels.MCPProxyToolRule, serverTools []string) ([]gwmodels.MCPProxyToolRuleView, []gwmodels.MCPToolAccess) {
	views := make([]gwmodels.MCPProxyToolRuleView, 0, len(rules))
	restricted := make(map[string]struct{}, len(rules))
	for _, rule := range rules {
		var claims []gwmodels.MCPToolClaim
		if err := json.Unmarshal([]byte(rule.Claims), &claims); err != nil || len(claims) == 0 {
			continue // an unreadable rule is not shown as a restriction
		}
		views = append(views, gwmodels.MCPProxyToolRuleView{ToolName: rule.ToolName, Claims: claims})
		restricted[rule.ToolName] = struct{}{}
	}
	names := append([]string(nil), serverTools...)
	if len(names) == 0 {
		for name := range restricted {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	access := make([]gwmodels.MCPToolAccess, 0, len(names))
	for _, name := range names {
		_, isRestricted := restricted[name]
		access = append(access, gwmodels.MCPToolAccess{Name: name, Restricted: isRestricted})
	}
	return views, access
}

// defaultAudiences is the proxy's public URL per environment it is deployed to, the audience when none is set. An
// environment the proxy is not deployed to has none; any other failure is returned. Without derive, only the
// environments are listed, for issuers that set their audience.
func (s *mcpProxyIssuerService) defaultAudiences(ctx context.Context, ouID string, proxy *gwmodels.MCPProxy, derive bool) ([]gwmodels.MCPEnvironmentAudience, error) {
	envs, err := ListEnvironments(ctx, s.core, ouID)
	if err != nil {
		return nil, fmt.Errorf("failed to list environments: %w", err)
	}
	out := make([]gwmodels.MCPEnvironmentAudience, 0, len(envs))
	for _, env := range envs {
		envID, err := uuid.Parse(env.ID)
		if err != nil {
			continue
		}
		if !derive {
			out = append(out, gwmodels.MCPEnvironmentAudience{Environment: env.Name})
			continue
		}
		audience, err := s.proxies.MCPResourceServerIdentifier(ctx, ouID, envID, proxy)
		if err != nil {
			if !errors.Is(err, ErrMCPProxyNotDeployedToEnvironment) {
				return nil, fmt.Errorf("failed to derive the default audience of environment %q: %w", env.Name, err)
			}
			out = append(out, gwmodels.MCPEnvironmentAudience{Environment: env.Name})
			continue
		}
		out = append(out, gwmodels.MCPEnvironmentAudience{Environment: env.Name, Audience: audience})
	}
	return out, nil
}

// effectiveAudiences applies the issuer's override to each environment; an environment with neither an override nor a
// derivable default is left out.
func effectiveAudiences(defaults []gwmodels.MCPEnvironmentAudience, override *string) []gwmodels.MCPEnvironmentAudience {
	out := make([]gwmodels.MCPEnvironmentAudience, 0, len(defaults))
	for _, d := range defaults {
		if override != nil {
			d.Audience = *override
		}
		if d.Audience != "" {
			out = append(out, d)
		}
	}
	return out
}
