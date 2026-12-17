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
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/identityv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"gopkg.in/yaml.v3"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/eventhub"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtx"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/ssrf"
)

// mcpArtifact is what one (endpoint, environment) artifact of an MCP proxy renders from.
type mcpArtifact struct {
	// deployable is the endpoint's config flattened for the environment (buildMCPProxyEnvArtifact).
	deployable   *gwmodels.MCPProxy
	proxyHandle  string
	scopes       []gwmodels.MCPProxyScope
	source       *gwmodels.MCPProxy
	environment  uuid.UUID
	issuers      []gwmodels.MCPProxyIssuer
	externalAuth bool
	// projectScoped: a project proxy's binding, whose upstream AMS resolved itself.
	projectScoped bool
}

// newMCPArtifact is what the binding ee of endpoint renders from.
func newMCPArtifact(
	proxy *gwmodels.MCPProxy, endpoint *gwmodels.MCPProxyEndpoint, ee *gwmodels.MCPProxyEndpointEnvironment,
	scopes []gwmodels.MCPProxyScope,
) *mcpArtifact {
	return &mcpArtifact{
		deployable:  buildMCPProxyEnvArtifact(proxy, endpoint, ee),
		proxyHandle: mcpSourceHandle(proxy),
		scopes:      scopes,
		source:      proxy, environment: ee.EnvironmentUUID, issuers: nil,
		projectScoped: proxy.PublishedFromAgent(),
	}
}

// MCPProxyKind deploys MCP proxies: one artifact per (endpoint, environment), recorded in
// mcp_proxy_endpoint_environments and placed on the environment's egress gateway. MCP proxies are never
// undeployed, only deleted. Gateways store each artifact under its UUID.
type MCPProxyKind struct {
	db        *gorm.DB
	directory identityv1.Directory
	// core reads the MCP server a proxy fronts, whose upstream decides where it may be placed.
	core           modkit.CoreAPI
	gatewayRepo    gwrepo.GatewayRepository
	deploymentRepo gwrepo.DeploymentRepository
	// plans and events send a deployment's subscriptions to its gateway once it serves it (AfterLive).
	plans  *SubscriptionPlans
	events *GatewayEventsService
	load   func(ctx context.Context, artifact gwmodels.ArtifactRef) (*mcpArtifact, error)
}

// NewMCPProxyKind reads MCP proxies through the request's transaction when there is one.
func NewMCPProxyKind(db *gorm.DB, core modkit.CoreAPI, gatewayRepo gwrepo.GatewayRepository,
	deploymentRepo gwrepo.DeploymentRepository, plans *SubscriptionPlans, events *GatewayEventsService,
) *MCPProxyKind {
	return &MCPProxyKind{
		db: db, directory: nil, core: core, gatewayRepo: gatewayRepo, deploymentRepo: deploymentRepo, plans: plans, events: events,
		load: func(ctx context.Context, a gwmodels.ArtifactRef) (*mcpArtifact, error) {
			return loadMCPArtifact(ctx, gwtx.Or(ctx, db), a)
		},
	}
}

// loadMCPArtifact finds the artifact's (endpoint, environment) binding; gorm.ErrRecordNotFound when it is gone.
func loadMCPArtifact(ctx context.Context, tx *gorm.DB, artifact gwmodels.ArtifactRef) (*mcpArtifact, error) {
	var binding gwmodels.MCPProxyEndpointEnvironment
	if err := tx.WithContext(ctx).Where("artifact_id = ? AND org_id = ?", artifact.ArtifactUUID, artifact.OUID).Take(&binding).Error; err != nil {
		return nil, err
	}
	proxy, err := gwrepo.NewMCPProxyRepo(tx, nil).GetByUUID(ctx, binding.MCPProxyUUID.String(), artifact.OUID)
	if err != nil {
		return nil, err
	}
	for i := range proxy.Endpoints {
		endpoint := &proxy.Endpoints[i]
		if endpoint.UUID != binding.EndpointUUID {
			continue
		}
		scopes, err := gwrepo.NewMCPProxyScopeRepository(tx).ListByProxy(ctx, proxy.UUID)
		if err != nil {
			return nil, fmt.Errorf("failed to load proxy scopes: %w", err)
		}
		a := newMCPArtifact(proxy, endpoint, &binding, scopes)
		if mcpIdentityEnabled(endpoint.Configuration.Security) {
			a.issuers, err = gwrepo.NewMCPProxyIssuerRepository(tx).ListByProxy(ctx, artifact.OUID, proxy.UUID)
			if err != nil {
				return nil, err
			}
		}
		// Read after the issuers: the mark is only ever added, in the transaction that deletes an issuer, so an
		// issuer list found empty by a concurrent delete is always followed by a mark that is found. Read first,
		// the two could disagree and the proxy fall back to platform tokens for the moment between them.
		var modes int64
		if err := tx.WithContext(ctx).Model(&gwmodels.MCPProxyExternalAuth{}).Where("org_id = ? AND mcp_proxy_id = ?", artifact.OUID, proxy.UUID).Count(&modes).Error; err != nil {
			return nil, fmt.Errorf("read MCP authorization mode: %w", err)
		}
		a.externalAuth = modes > 0
		return a, nil
	}
	return nil, gorm.ErrRecordNotFound
}

// mcpSourceHandle is the proxy's own handle, which its scope policies are prefixed with.
func mcpSourceHandle(proxy *gwmodels.MCPProxy) string {
	if proxy.Artifact != nil && proxy.Artifact.Handle != "" {
		return proxy.Artifact.Handle
	}
	return proxy.Handle
}

func (k *MCPProxyKind) Name() string        { return "Mcp" }
func (k *MCPProxyKind) RendersInline() bool { return true }

// ArtifactKinds: a proxy's per-(endpoint, environment) artifacts are McpProxyMapping rows; McpProxy is the proxy.
func (k *MCPProxyKind) ArtifactKinds() []string {
	return []string{gwmodels.KindMCPProxy, gwmodels.KindMCPMapping}
}

func (k *MCPProxyKind) GatewayArtifactID(artifact gwmodels.ArtifactRef) string {
	return artifact.ArtifactUUID.String()
}

// Render validates without a placement; RenderOn receives the actual selected gateway from reconciliation.
func (k *MCPProxyKind) Render(ctx context.Context, artifact gwmodels.ArtifactRef) (reconcile.Rendered, error) {
	return k.RenderOn(ctx, artifact, uuid.Nil)
}

func (k *MCPProxyKind) RenderOn(ctx context.Context, artifact gwmodels.ArtifactRef, target uuid.UUID) (reconcile.Rendered, error) {
	a, err := k.load(ctx, artifact)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return reconcile.Rendered{}, reconcile.ErrRecordGone
	}
	if err != nil {
		return reconcile.Rendered{}, err
	}
	if a.externalAuth && len(a.issuers) == 0 && mcpIdentityEnabled(a.deployable.Configuration.Security) {
		return reconcile.Rendered{}, reconcile.InputNotReady("no accepted MCP token issuer is configured; configure an issuer before redeploying")
	}
	var content string
	if len(a.issuers) == 0 || !mcpIdentityEnabled(a.deployable.Configuration.Security) {
		content, err = renderMCPProxy(a.deployable, a.proxyHandle, a.scopes)
	} else {
		var issuers []mcpRenderIssuer
		issuers, err = k.renderIssuers(ctx, artifact, a, target)
		if err == nil {
			var deployment *MCPProxyDeploymentYAML
			deployment, err = buildMCPProxyDeploymentWithIssuers(a.deployable, a.proxyHandle, a.scopes, issuers)
			if err != nil {
				// The build reads nothing: its error is the stored authorization, which a retry cannot fix.
				err = reconcile.Permanent(err)
			} else {
				var raw []byte
				raw, err = yaml.Marshal(deployment)
				content = string(raw)
			}
		}
	}
	if err != nil {
		if len(a.issuers) == 0 {
			return reconcile.Rendered{}, reconcile.Permanent(fmt.Errorf("%w: invalid MCP proxy configuration: %w", httpx.ErrInvalidInput, err))
		}
		return reconcile.Rendered{}, err
	}
	return renderedDeployment(a.deployable.Handle, []byte(content)), nil
}

// Drifted uses the existing durable drift hook for trusted issuer (identity provider), manifest, gateway URL and binding changes,
// including deferred activations and teardown. Failures queue a render too; they never select legacy policies.
func (k *MCPProxyKind) Drifted(ctx context.Context, p gwmodels.Placement) (string, bool, error) {
	a, err := k.load(ctx, p.ArtifactRef)
	if err != nil {
		return "", false, err
	}
	// A previous per-issuer deployment still needs replacing when its last issuer is deleted.
	stored, err := k.deploymentRepo.GetPullable(ctx, p.OUID, p.ArtifactUUID, p.GatewayUUID.String())
	if err != nil {
		return "", false, err
	}
	if stored == nil {
		return "", false, nil
	}
	if !a.externalAuth && len(a.issuers) == 0 && !carriesSystemIssuerAuthz(stored.Content) {
		return "", false, nil
	}
	rendered, err := k.RenderOn(ctx, p.ArtifactRef, p.GatewayUUID)
	if err != nil {
		//nolint:nilerr // queue a failed authorization render so its stale grant is withdrawn
		return "MCP authorization inputs unavailable", true, nil
	}
	return "MCP authorization inputs changed", !bytes.Equal(stored.Content, rendered.Content), nil
}

// DescribeRenderError is the reason a binding shows for a failed render: CONTEXT_IN_USE for a context clash, the
// error itself otherwise.
func (k *MCPProxyKind) DescribeRenderError(err error) string {
	if errors.Is(err, gwerr.ErrMCPContextInUse) {
		return gwerr.ErrCodeContextInUse
	}
	return err.Error()
}

func (k *MCPProxyKind) DeployEvent(ref reconcile.EventRef) eventhub.Event {
	payload := &gwmodels.MCPProxyDeploymentEvent{
		ProxyID: ref.ArtifactUUID.String(), DeploymentID: ref.DeploymentID, PerformedAt: ref.PerformedAt,
	}
	return eventhub.NewGatewayEvent("mcpproxy.deployed", "CREATE", payload.ProxyID, payload)
}

// AfterLive sends the subscriptions to the proxy, each after its plan, to the gateway that now serves this
// artifact. A gateway pulls subscriptions only when it connects, so one already connected would otherwise refuse
// every subscriber on a new endpoint or environment until it reconnected. The gateway stores or replaces each,
// so a redeploy that sends them again changes nothing.
func (k *MCPProxyKind) AfterLive(ctx context.Context, tx *gorm.DB, p gwmodels.Placement, _ uuid.UUID) error {
	if k.plans == nil || k.events == nil {
		return nil
	}
	source, ok := k.plans.Source()
	if !ok {
		return nil
	}
	return replaySubscriptions(ctx, tx, source, NewSubscriptionArtifacts(tx), k.events, p)
}

// UndeployEvent is sent only when the core undeploys a row whose binding went away before it rendered.
func (k *MCPProxyKind) UndeployEvent(ref reconcile.EventRef) eventhub.Event {
	payload := &gwmodels.MCPProxyUndeploymentEvent{ProxyID: ref.ArtifactUUID.String(), PerformedAt: ref.PerformedAt}
	return eventhub.NewGatewayEvent("mcpproxy.undeployed", "DELETE", payload.ProxyID, payload)
}

func (k *MCPProxyKind) DeleteEvent(artifact gwmodels.ArtifactRef) eventhub.Event {
	payload := &gwmodels.MCPProxyDeletionEvent{ProxyID: artifact.ArtifactUUID.String()}
	return eventhub.NewGatewayEvent("mcpproxy.deleted", "DELETE", payload.ProxyID, payload)
}

// UnplacedRecords are the (endpoint, environment) bindings with no row yet,
// in environments with a gateway of the kind's role.
func (k *MCPProxyKind) UnplacedRecords(
	ctx context.Context, ouID string, env *uuid.UUID, afterKey string, limit int,
) ([]reconcile.Record, error) {
	condition, args := reconcile.UnplacedCondition(reconcile.RecordColumns{
		OUID: "a.org_id", ArtifactUUID: "a.id", EnvironmentUUID: "b.environment_id",
	}, gwmodels.EgressGatewayRoles, ouID, env)
	var rows []struct {
		OUID            string    `gorm:"column:org_id"`
		ArtifactUUID    uuid.UUID `gorm:"column:artifact_id"`
		Kind            string    `gorm:"column:kind"`
		Handle          string    `gorm:"column:handle"`
		EnvironmentUUID uuid.UUID `gorm:"column:environment_id"`
	}
	q := gwtx.Or(ctx, k.db).Table("mod_ai_gateway_mcp_proxy_endpoint_environments b").
		Select("a.org_id, a.id AS artifact_id, a.kind, a.handle, b.environment_id").
		Joins("JOIN mod_ai_gateway_artifacts a ON a.id = b.artifact_id").
		Where(condition, args...)
	if afterKey != "" {
		q = q.Where("a.id > ?", afterKey)
	}
	err := q.Order("a.id").Limit(limit).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list unplaced MCP proxy artifacts: %w", err)
	}
	records := make([]reconcile.Record, 0, len(rows))
	for _, r := range rows {
		records = append(records, reconcile.Record{
			ArtifactRef:     gwmodels.ArtifactRef{OUID: r.OUID, ArtifactUUID: r.ArtifactUUID, Kind: r.Kind, Handle: r.Handle},
			EnvironmentUUID: r.EnvironmentUUID,
			Key:             r.ArtifactUUID.String(),
		})
	}
	return records, nil
}

// PlacedOn: an (endpoint, environment) binding in env whose artifact is placed on gateway.
func (k *MCPProxyKind) PlacedOn(ctx context.Context, tx *gorm.DB, env, gateway uuid.UUID) (bool, error) {
	condition, args := reconcile.PlacedCondition(reconcile.RecordColumns{
		OUID: "a.org_id", ArtifactUUID: "a.id", EnvironmentUUID: "b.environment_id",
	}, env, gateway)
	return placedOn(ctx, tx, `SELECT 1 AS placed FROM mod_ai_gateway_mcp_proxy_endpoint_environments b JOIN mod_ai_gateway_artifacts a ON a.id = b.artifact_id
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

// isProjectScoped reports whether the artifact is a project proxy's binding. A project binding's upstream is an
// in-cluster address that a customer-run, self-hosted gateway has no route to, so it is never placed on one. An
// artifact that is gone is not: Render reports it.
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

// upstreamIsPublic re-runs the private-address check on the artifact's upstream, the MCP server's it fronts, for a
// managed target. An artifact that is gone passes: Render reports it. A project proxy's binding passes too: its
// upstream is the in-cluster address AMS resolved from the project's own release binding, never a caller-supplied
// URL.
func (k *MCPProxyKind) upstreamIsPublic(ctx context.Context, record reconcile.Record, gateway *gwmodels.Gateway) (bool, error) {
	a, err := k.load(ctx, record.ArtifactRef)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if a.projectScoped {
		return true, nil
	}
	var urls []string
	if id := a.deployable.MCPServerID; id != nil {
		server, err := k.core.GetMCPServerByID(ctx, record.OUID, *id)
		if err != nil {
			return false, fmt.Errorf("read the MCP server %s the proxy fronts: %w", *id, err)
		}
		urls = append(urls, server.Upstream.URL)
	}
	upstream := a.deployable.Configuration.Upstream
	for _, endpoint := range []*gwmodels.UpstreamEndpoint{upstream.Main, upstream.Sandbox} {
		if endpoint != nil {
			urls = append(urls, endpoint.URL)
		}
	}
	for _, url := range urls {
		if err := ssrf.ValidateURL(ctx, strings.TrimSpace(url)); err != nil {
			logger.GetLogger(ctx).Warn("Not placing MCP proxy on a managed gateway; its upstream is not public",
				"ouID", record.OUID, "artifactUUID", record.ArtifactUUID, "environmentUUID", record.EnvironmentUUID,
				"gatewayUUID", gateway.UUID, "error", err)
			return false, nil
		}
	}
	return true, nil
}
