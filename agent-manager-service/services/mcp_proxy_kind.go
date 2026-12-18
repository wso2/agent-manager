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

package services

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/eventhub"
	"github.com/wso2/agent-manager/agent-manager-service/middleware/logger"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
	"github.com/wso2/agent-manager/agent-manager-service/utils/ssrf"
)

// mcpArtifact is what one (endpoint, environment) artifact of an MCP proxy renders from.
type mcpArtifact struct {
	// deployable is the endpoint's config flattened for the environment (buildMCPProxyEnvArtifact).
	deployable  *models.MCPProxy
	proxyHandle string
	scopes      []models.MCPProxyScope
	// projectScoped: a project proxy's binding.
	projectScoped bool
	// resolvedUpstream: the binding of a project proxy with a source, whose in-cluster upstream AMS resolved
	// itself. A project proxy registered by URL calls a caller-supplied URL, checked as any other.
	resolvedUpstream bool
	// source is the proxy the deployable was flattened from (its context/vhost give the public URL).
	source *models.MCPProxy
}

// newMCPArtifact is what the binding ee of endpoint renders from.
func newMCPArtifact(
	proxy *models.MCPProxy, endpoint *models.MCPProxyEndpoint, ee *models.MCPProxyEndpointEnvironment,
	scopes []models.MCPProxyScope,
) *mcpArtifact {
	return &mcpArtifact{
		deployable:       buildMCPProxyEnvArtifact(proxy, endpoint, ee),
		proxyHandle:      mcpSourceHandle(proxy),
		scopes:           scopes,
		projectScoped:    proxy.ProjectUUID != nil,
		resolvedUpstream: proxy.ProjectUUID != nil && proxy.Configuration.Source != nil,
		source:           proxy,
	}
}

// MCPProxyKind deploys MCP proxies: one artifact per (endpoint, environment), recorded in
// mcp_proxy_endpoint_environments and placed on the environment's egress gateway. MCP proxies are never
// undeployed, only deleted. Gateways store each artifact under its UUID.
type MCPProxyKind struct {
	gatewayRepo    repositories.GatewayRepository
	deploymentRepo repositories.DeploymentRepository
	// discoveries queues a project binding's capability discovery once it is live; nil queues none.
	discoveries repositories.MCPCapabilityDiscoveryRepository
	load        func(ctx context.Context, artifact models.ArtifactRef) (*mcpArtifact, error)
}

// NewMCPProxyKind reads MCP proxies through the request's transaction when there is one.
func NewMCPProxyKind(
	gatewayRepo repositories.GatewayRepository, deploymentRepo repositories.DeploymentRepository,
	discoveries repositories.MCPCapabilityDiscoveryRepository,
) *MCPProxyKind {
	return &MCPProxyKind{gatewayRepo: gatewayRepo, deploymentRepo: deploymentRepo, discoveries: discoveries, load: loadMCPArtifact}
}

// AfterLive queues the capability discovery of a project proxy binding that has just gone live, unless its caller
// gave capabilities. Every deploy queues it again, so a new release's tools replace the old ones.
func (k *MCPProxyKind) AfterLive(ctx context.Context, tx *gorm.DB, p models.Placement, _ uuid.UUID) error {
	if k.discoveries == nil {
		return nil
	}
	var binding models.MCPProxyEndpointEnvironment
	err := tx.WithContext(ctx).Where("artifact_uuid = ?", p.ArtifactUUID).Take(&binding).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to read the MCP proxy binding: %w", err)
	}
	proxy, err := repositories.NewMCPProxyRepo(tx).GetByUUID(ctx, binding.MCPProxyUUID.String(), p.OUID)
	if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, utils.ErrMCPProxyNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to read the MCP proxy: %w", err)
	}
	if proxy.ProjectUUID == nil {
		return nil
	}
	for i := range proxy.Endpoints {
		if proxy.Endpoints[i].UUID == binding.EndpointUUID && !callerGaveCapabilities(proxy.Endpoints[i].Configuration) {
			return k.discoveries.WithTx(tx).Enqueue(ctx, p.ArtifactUUID)
		}
	}
	return nil
}

// loadMCPArtifact finds the artifact's (endpoint, environment) binding; gorm.ErrRecordNotFound when it is gone.
func loadMCPArtifact(ctx context.Context, artifact models.ArtifactRef) (*mcpArtifact, error) {
	tx := db.DB(ctx)
	var binding models.MCPProxyEndpointEnvironment
	if err := tx.Where("artifact_uuid = ?", artifact.ArtifactUUID).Take(&binding).Error; err != nil {
		return nil, err
	}
	proxy, err := repositories.NewMCPProxyRepo(tx).GetByUUID(ctx, binding.MCPProxyUUID.String(), artifact.OUID)
	if err != nil {
		return nil, err
	}
	for i := range proxy.Endpoints {
		endpoint := &proxy.Endpoints[i]
		if endpoint.UUID != binding.EndpointUUID {
			continue
		}
		scopes, err := repositories.NewMCPProxyScopeRepository(tx).ListByProxy(ctx, proxy.UUID)
		if err != nil {
			return nil, fmt.Errorf("failed to load proxy scopes: %w", err)
		}
		return newMCPArtifact(proxy, endpoint, &binding, scopes), nil
	}
	return nil, gorm.ErrRecordNotFound
}

// mcpSourceHandle is the proxy's own handle, which its scope policies are prefixed with.
func mcpSourceHandle(proxy *models.MCPProxy) string {
	if proxy.Artifact != nil && proxy.Artifact.Handle != "" {
		return proxy.Artifact.Handle
	}
	return proxy.Handle
}

func (k *MCPProxyKind) Name() string        { return "Mcp" }
func (k *MCPProxyKind) RendersInline() bool { return true }

// ArtifactKinds: a proxy's per-(endpoint, environment) artifacts are McpProxyMapping rows; McpProxy is the proxy.
func (k *MCPProxyKind) ArtifactKinds() []string {
	return []string{models.KindMCPProxy, models.KindMCPMapping}
}

func (k *MCPProxyKind) GatewayArtifactID(artifact models.ArtifactRef) string {
	return artifact.ArtifactUUID.String()
}

func (k *MCPProxyKind) Render(ctx context.Context, artifact models.ArtifactRef) (reconcile.Rendered, error) {
	a, err := k.load(ctx, artifact)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return reconcile.Rendered{}, reconcile.ErrRecordGone
	}
	if err != nil {
		return reconcile.Rendered{}, err
	}
	audiences, err := k.audiencesFor(ctx, artifact, a)
	if err != nil {
		return reconcile.Rendered{}, err
	}
	content, err := renderMCPProxy(a.deployable, a.proxyHandle, a.scopes, audiences...)
	if err != nil {
		return reconcile.Rendered{}, reconcile.Permanent(fmt.Errorf("%w: invalid MCP proxy configuration: %w", utils.ErrInvalidInput, err))
	}
	return renderedDeployment(a.deployable.Handle, []byte(content)), nil
}

// Drifted detects a stored Agent Identity policy with grouped scope rules that the current renderer would replace.
func (k *MCPProxyKind) Drifted(ctx context.Context, p models.Placement) (string, bool, error) {
	deployment, err := k.deploymentRepo.GetPullable(ctx, p.OUID, p.ArtifactUUID, p.GatewayUUID.String())
	if err != nil || deployment == nil {
		return "", false, err
	}
	stored, err := groupedMCPIdentityRules(deployment.Content)
	if err != nil {
		return "", false, err
	}
	if len(stored) == 0 {
		return k.audienceDrifted(ctx, p, deployment.Content)
	}

	rendered, err := k.Render(reconcile.WithRenderGateway(ctx, p.GatewayUUID), p.ArtifactRef)
	if errors.Is(err, reconcile.ErrRecordGone) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	// A grouped rule is current when the fresh render keeps it: a tool set to "any" in identity.toolScopeMatch,
	// or a caller-authored policy. Re-render only if a stored grouped rule would go, or if the audience changed,
	// which the retained grouped rules must not hide.
	current, err := groupedMCPIdentityRules(rendered.Content)
	if err != nil {
		return "", false, err
	}
	for rule := range stored {
		if _, kept := current[rule]; !kept {
			return "MCP tool scope enforcement changed", true, nil
		}
	}
	return audienceChanged(deployment.Content, rendered.Content)
}

// groupedMCPIdentityRules is the set of Agent Identity mcp-authz tool rules that list more than one scope (any
// one of which passes), keyed by tool and scopes.
func groupedMCPIdentityRules(content []byte) (map[string]struct{}, error) {
	if !bytes.Contains(content, []byte(mcpAuthzPolicyName)) {
		return map[string]struct{}{}, nil
	}
	var deployment MCPProxyDeploymentYAML
	if err := yaml.Unmarshal(content, &deployment); err != nil {
		return nil, fmt.Errorf("failed to read MCP deployment scope rules: %w", err)
	}

	identityAuth := slices.ContainsFunc(deployment.Spec.Policies, func(policy models.MCPPolicy) bool {
		issuers, _ := policy.Params["issuers"].([]any)
		return policy.Name == mcpAuthPolicyName && policy.Version == mcpAuthPolicyVersion &&
			len(issuers) == 1 && issuers[0] == mcpIdentityIssuerKeyManager
	})
	if !identityAuth {
		return map[string]struct{}{}, nil
	}
	grouped := map[string]struct{}{}
	for _, policy := range deployment.Spec.Policies {
		if policy.Name != mcpAuthzPolicyName || policy.Version != mcpAuthzPolicyVersion {
			continue
		}
		tools, _ := policy.Params["tools"].([]any)
		for _, tool := range tools {
			rule, _ := tool.(map[string]any)
			required, _ := rule["requiredScopes"].([]any)
			if len(required) < 2 {
				continue
			}
			scopes := make([]string, 0, len(required))
			for _, scope := range required {
				scopes = append(scopes, fmt.Sprint(scope))
			}
			slices.Sort(scopes)
			grouped[fmt.Sprint(rule["name"])+"\x00"+strings.Join(scopes, "\x00")] = struct{}{}
		}
	}
	return grouped, nil
}

// DescribeRenderError is the reason a binding shows for a failed render: CONTEXT_IN_USE for a context clash, the
// error itself otherwise.
func (k *MCPProxyKind) DescribeRenderError(err error) string {
	if errors.Is(err, utils.ErrMCPContextInUse) {
		return utils.ErrCodeContextInUse
	}
	return err.Error()
}

func (k *MCPProxyKind) DeployEvent(ref reconcile.EventRef) eventhub.Event {
	payload := &models.MCPProxyDeploymentEvent{
		ProxyID: ref.ArtifactUUID.String(), DeploymentID: ref.DeploymentID, PerformedAt: ref.PerformedAt,
	}
	return eventhub.NewGatewayEvent("mcpproxy.deployed", "CREATE", payload.ProxyID, payload)
}

// UndeployEvent is sent only when the core undeploys a row whose binding went away before it rendered.
func (k *MCPProxyKind) UndeployEvent(ref reconcile.EventRef) eventhub.Event {
	payload := &models.MCPProxyUndeploymentEvent{ProxyID: ref.ArtifactUUID.String(), PerformedAt: ref.PerformedAt}
	return eventhub.NewGatewayEvent("mcpproxy.undeployed", "DELETE", payload.ProxyID, payload)
}

func (k *MCPProxyKind) DeleteEvent(artifact models.ArtifactRef) eventhub.Event {
	payload := &models.MCPProxyDeletionEvent{ProxyID: artifact.ArtifactUUID.String()}
	return eventhub.NewGatewayEvent("mcpproxy.deleted", "DELETE", payload.ProxyID, payload)
}

// UnplacedRecords are the (endpoint, environment) bindings with no row yet,
// in environments with a gateway of the kind's role.
func (k *MCPProxyKind) UnplacedRecords(
	ctx context.Context, ouID string, env *uuid.UUID, afterKey string, limit int,
) ([]reconcile.Record, error) {
	condition, args := reconcile.UnplacedCondition(reconcile.RecordColumns{
		OUID: "a.ou_id", ArtifactUUID: "a.uuid", EnvironmentUUID: "b.environment_uuid",
	}, models.EgressGatewayRoles, ouID, env)
	var rows []struct {
		OUID            string    `gorm:"column:ou_id"`
		ArtifactUUID    uuid.UUID `gorm:"column:artifact_uuid"`
		Kind            string    `gorm:"column:kind"`
		Handle          string    `gorm:"column:handle"`
		EnvironmentUUID uuid.UUID `gorm:"column:environment_uuid"`
	}
	err := db.DB(ctx).Raw(`SELECT a.ou_id, a.uuid AS artifact_uuid, a.kind, a.handle, b.environment_uuid
		FROM mcp_proxy_endpoint_environments b JOIN artifacts a ON a.uuid = b.artifact_uuid
		WHERE `+condition+` AND a.uuid::text > ?
		ORDER BY a.uuid::text LIMIT ?`, append(args, afterKey, limit)...).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list unplaced MCP proxy artifacts: %w", err)
	}
	records := make([]reconcile.Record, 0, len(rows))
	for _, r := range rows {
		records = append(records, reconcile.Record{
			ArtifactRef:     models.ArtifactRef{OUID: r.OUID, ArtifactUUID: r.ArtifactUUID, Kind: r.Kind, Handle: r.Handle},
			EnvironmentUUID: r.EnvironmentUUID,
			Key:             r.ArtifactUUID.String(),
		})
	}
	return records, nil
}

// PlacedOn: an (endpoint, environment) binding in env whose artifact is placed on gateway.
func (k *MCPProxyKind) PlacedOn(ctx context.Context, tx *gorm.DB, env, gateway uuid.UUID) (bool, error) {
	condition, args := reconcile.PlacedCondition(reconcile.RecordColumns{
		OUID: "a.ou_id", ArtifactUUID: "a.uuid", EnvironmentUUID: "b.environment_uuid",
	}, env, gateway)
	return placedOn(ctx, tx, `SELECT 1 FROM mcp_proxy_endpoint_environments b JOIN artifacts a ON a.uuid = b.artifact_uuid
		WHERE `+condition, args)
}

// Targets is the environment's egress gateway, anchored on where the artifact is already placed. A managed
// target is not taken unless the upstream is public: a private upstream was accepted for a self-hosted
// gateway, and an anchor that has gone away falls back to the environment's managed gateway.
func (k *MCPProxyKind) Targets(ctx context.Context, record reconcile.Record) (uuid.UUID, bool, error) {
	deployments, gateways := placementReposIn(ctx, k.deploymentRepo, k.gatewayRepo)
	anchors, err := deployments.PlacedGateways(ctx, record.OUID, record.ArtifactUUID)
	if err != nil {
		return uuid.Nil, false, err
	}
	gateway, err := resolveEgressGatewayForArtifact(gateways, record.OUID, record.EnvironmentUUID, anchors, nil)
	if errors.Is(err, errNoGatewayForEnvironment) || errors.Is(err, errNoEgressGatewayForEnvironment) {
		return uuid.Nil, false, nil
	}
	if err != nil {
		return uuid.Nil, false, err
	}
	if gatewayNeedsPublicUpstream(gateway) {
		public, err := k.upstreamIsPublic(ctx, record, gateway)
		if err != nil || !public {
			return uuid.Nil, false, err
		}
	}
	if !gateway.IsManaged() {
		projectScoped, err := k.isProjectScoped(ctx, record)
		if err != nil || projectScoped {
			return uuid.Nil, false, err
		}
	}
	return gateway.UUID, true, nil
}

// isProjectScoped reports whether the artifact is a project proxy's binding, which is never placed on a customer-run,
// self-hosted gateway: a sourced binding's upstream is an in-cluster address such a gateway has no route to, and a
// binding registered by URL is held to the same rule. An artifact that is gone is not: Render reports it.
func (k *MCPProxyKind) isProjectScoped(ctx context.Context, record reconcile.Record) (bool, error) {
	a, err := k.load(ctx, record.ArtifactRef)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if a.projectScoped {
		logger.GetLogger(ctx).Warn("Not placing a project MCP proxy binding on a self-hosted gateway",
			"ouID", record.OUID, "artifactUUID", record.ArtifactUUID, "environmentUUID", record.EnvironmentUUID)
	}
	return a.projectScoped, nil
}

// upstreamIsPublic re-runs the private-address check on the artifact's upstreams for a managed target. An
// artifact that is gone passes: Render reports it. A sourced project proxy's binding passes too: its upstream is the
// in-cluster address AMS resolved from the project's own release binding, never a caller-supplied URL.
func (k *MCPProxyKind) upstreamIsPublic(ctx context.Context, record reconcile.Record, gateway *models.Gateway) (bool, error) {
	a, err := k.load(ctx, record.ArtifactRef)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if a.resolvedUpstream {
		return true, nil
	}
	upstream := a.deployable.Configuration.Upstream
	for _, endpoint := range []*models.UpstreamEndpoint{upstream.Main, upstream.Sandbox} {
		if endpoint == nil {
			continue
		}
		if err := ssrf.ValidateURL(ctx, strings.TrimSpace(endpoint.URL)); err != nil {
			logger.GetLogger(ctx).Warn("Not placing MCP proxy on a managed gateway; its upstream is not public",
				"ouID", record.OUID, "artifactUUID", record.ArtifactUUID, "environmentUUID", record.EnvironmentUUID,
				"gatewayUUID", gateway.UUID, "error", err)
			return false, nil
		}
	}
	return true, nil
}

// mcpAudienceMinAuthVersion is the first mcp-auth release that forwards "audiences" to jwt-auth.
// Older releases ignore it (v1.0 to v1.1) or reject it (v1.1.2 to v1.2.x), so it is never sent to them.
var mcpAudienceMinAuthVersion = [3]int{1, 3, 0}

// audiencesFor is the token audience the gateway the binding is deployed on must enforce. It returns nil, nil
// for a deliberate "none": the flag is off, identity is off, the gateway's mcp-auth is too old, or the render
// is a save's validation render, which has no gateway yet and is never deployed. The gateway is the one the
// render is for (reconcile.RenderGateway), never re-resolved here, so a first deploy uses the gateway the
// caller named or the environment's target, managed or self-hosted. A real failure (database,
// canonicalization, stored content) is returned, never turned into "no audience", so a fault cannot
// silently switch enforcement off.
func (k *MCPProxyKind) audiencesFor(ctx context.Context, artifact models.ArtifactRef, a *mcpArtifact) ([]string, error) {
	if !mcpAudienceValidationEnabled() || !mcpIdentityEnabled(a.deployable.Configuration.Security) || a.source == nil {
		return nil, nil
	}
	gatewayID, ok := reconcile.RenderGateway(ctx)
	if !ok {
		return nil, nil
	}
	gateway, err := gatewaysIn(ctx, k.gatewayRepo).GetByUUID(gatewayID.String())
	if err != nil {
		return nil, fmt.Errorf("failed to load gateway %s for MCP audience: %w", gatewayID, err)
	}
	supported, reported := gatewaySupportsMCPAudiences(gateway)
	if !reported {
		// The manifest cache is empty after a restart until the gateway reconnects. Keep what is
		// already deployed instead of guessing, so a cold cache never switches enforcement off.
		deployment, err := k.deploymentRepo.GetPullable(ctx, artifact.OUID, artifact.ArtifactUUID, gateway.UUID.String())
		if err != nil {
			return nil, fmt.Errorf("failed to read the deployed MCP audience: %w", err)
		}
		if deployment == nil {
			return nil, nil
		}
		return storedMCPAudiences(deployment.Content)
	}
	if !supported {
		return nil, nil
	}
	audiences, err := mcpAudiencesFor(gateway, a.source)
	if err != nil {
		return nil, fmt.Errorf("failed to derive the MCP audience: %w", err)
	}
	return audiences, nil
}

// gatewaySupportsMCPAudiences reports whether the gateway's manifest has mcp-auth >= v1.3.0, and
// whether the gateway has reported a manifest at all.
func gatewaySupportsMCPAudiences(gateway *models.Gateway) (supported, reported bool) {
	manifest, reported := gatewayManifest(gateway)
	if !reported {
		return false, false
	}
	for _, item := range extractGatewayPolicyManifestItems(manifest) {
		if item.Name != mcpAuthPolicyName {
			continue
		}
		if v, ok := parseSemver(item.Version); ok && !semverLess(v, mcpAudienceMinAuthVersion) {
			return true, true
		}
	}
	return false, true
}

func parseSemver(raw string) ([3]int, bool) {
	var out [3]int
	parts := strings.SplitN(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(raw)), "v"), ".", 3)
	if len(parts) != 3 {
		return out, false
	}
	for i, part := range parts {
		if i == 2 {
			// Drop a pre-release or build suffix ("3-rc1", "3+meta"); an empty patch is malformed.
			part, _, _ = strings.Cut(part, "-")
			part, _, _ = strings.Cut(part, "+")
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

func semverLess(a, b [3]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// storedMCPAudiences are the audiences on the identity mcp-auth policy of a stored deployment.
func storedMCPAudiences(content []byte) ([]string, error) {
	if !bytes.Contains(content, []byte(mcpAuthPolicyName)) {
		return nil, nil
	}
	var deployment MCPProxyDeploymentYAML
	if err := yaml.Unmarshal(content, &deployment); err != nil {
		return nil, fmt.Errorf("failed to read MCP deployment audiences: %w", err)
	}
	for _, policy := range deployment.Spec.Policies {
		issuers, _ := policy.Params["issuers"].([]any)
		if policy.Name != mcpAuthPolicyName || policy.Version != mcpAuthPolicyVersion ||
			len(issuers) != 1 || issuers[0] != mcpIdentityIssuerKeyManager {
			continue
		}
		raw, _ := policy.Params["audiences"].([]any)
		out := make([]string, 0, len(raw))
		for _, v := range raw {
			if str, ok := v.(string); ok {
				out = append(out, str)
			}
		}
		return out, nil
	}
	return nil, nil
}

// audienceDrifted flags a stored deployment whose audience differs from what would be rendered now, so
// turning the flag on (or off), or a gateway upgrade, rolls out through the normal redeploy path.
func (k *MCPProxyKind) audienceDrifted(ctx context.Context, p models.Placement, stored []byte) (string, bool, error) {
	// With the flag off and no audience deployed there is nothing to roll out or back: skip the parse,
	// so the drift scan does exactly what it did before this setting existed.
	if !mcpAudienceValidationEnabled() && !bytes.Contains(stored, []byte("audiences")) {
		return "", false, nil
	}
	have, err := storedMCPAudiences(stored)
	if err != nil {
		return "", false, err
	}
	if len(have) == 0 && !mcpAudienceValidationEnabled() {
		return "", false, nil
	}
	rendered, err := k.Render(reconcile.WithRenderGateway(ctx, p.GatewayUUID), p.ArtifactRef)
	if errors.Is(err, reconcile.ErrRecordGone) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return audienceChanged(stored, rendered.Content)
}

// audienceChanged compares the audiences of the stored and the freshly rendered deployment.
func audienceChanged(stored, rendered []byte) (string, bool, error) {
	have, err := storedMCPAudiences(stored)
	if err != nil {
		return "", false, err
	}
	want, err := storedMCPAudiences(rendered)
	if err != nil {
		return "", false, err
	}
	if slices.Equal(have, want) {
		return "", false, nil
	}
	return "MCP token audience validation changed", true, nil
}

func mcpAudienceValidationEnabled() bool {
	cfg := config.GetConfig()
	return cfg != nil && cfg.MCPAudienceValidationEnabled
}
