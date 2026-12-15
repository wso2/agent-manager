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
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/eventhub"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtx"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// LLMProxyKind deploys LLM proxies. Gateways store a proxy under its handle. A proxy is deployed to a gateway the
// public route names, or to its environment's egress gateway from an agent's model configuration
// (env_agent_model_mapping) or a monitor (monitor_llm_mapping).
type LLMProxyKind struct {
	db             *gorm.DB
	gatewayRepo    gwrepo.GatewayRepository
	deploymentRepo gwrepo.DeploymentRepository
	load           func(ctx context.Context, artifact gwmodels.ArtifactRef) (*gwmodels.LLMProxy, *gwmodels.LLMProvider, error)
	vhostOf        func(tx *gorm.DB, artifact gwmodels.ArtifactRef) string
	projectName    ProjectNamer
	// agentOf names the project and agent of an agent's proxy, both empty for any other proxy.
	agentOf func(ctx context.Context, ouID string, proxyID uuid.UUID) (project, agent string, err error)
}

// NewLLMProxyKind reads proxies and their providers through the request's transaction when there is one.
func NewLLMProxyKind(
	db *gorm.DB, core modkit.CoreAPI, gatewayRepo gwrepo.GatewayRepository, deploymentRepo gwrepo.DeploymentRepository,
	projectName ProjectNamer,
) *LLMProxyKind {
	return &LLMProxyKind{
		db: db, gatewayRepo: gatewayRepo, deploymentRepo: deploymentRepo, vhostOf: proxyEventVhost, projectName: projectName,
		load: func(ctx context.Context, a gwmodels.ArtifactRef) (*gwmodels.LLMProxy, *gwmodels.LLMProvider, error) {
			return loadLLMProxy(ctx, gwtx.Or(ctx, db), core, a)
		},
		agentOf: func(ctx context.Context, ouID string, proxyID uuid.UUID) (string, string, error) {
			return agentOfProxy(gwtx.Or(ctx, db), ouID, proxyID)
		},
	}
}

func loadLLMProxy(
	ctx context.Context, tx *gorm.DB, core modkit.CoreAPI, artifact gwmodels.ArtifactRef,
) (*gwmodels.LLMProxy, *gwmodels.LLMProvider, error) {
	proxy, err := gwrepo.NewLLMProxyRepo(tx, nil).GetByIDCtx(ctx, artifact.Handle, artifact.OUID)
	if err != nil {
		return nil, nil, err
	}
	provider, err := gwrepo.NewLLMProviderRepo(tx, core).GetByUUID(ctx, proxy.Configuration.Provider, artifact.OUID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil, reconcile.Permanent(gwerr.ErrLLMProviderNotFound)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get provider: %w", err)
	}
	return proxy, provider, nil
}

// agentOfProxy reads the agent whose model configuration holds the proxy. An agent that no longer exists is
// reported as none, with a warning.
func agentOfProxy(tx *gorm.DB, ouID string, proxyID uuid.UUID) (string, string, error) {
	var rows []struct {
		AgentID uuid.UUID `gorm:"column:agent_id"`
	}
	err := tx.Table("mod_ai_gateway_agent_model_config_llm m").
		Select("c.agent_id").
		Joins("JOIN mod_ai_gateway_agent_model_configs c ON c.id = m.config_id").
		Where("m.org_id = ? AND m.llm_proxy_id = ?", ouID, proxyID).
		Limit(1).Scan(&rows).Error
	if err != nil || len(rows) == 0 {
		return "", "", err
	}
	project, agent, err := gwmodels.AgentNamesByID(tx, ouID, rows[0].AgentID)
	if errors.Is(err, gwmodels.ErrAgentRefNotFound) {
		slog.Warn("The agent of LLM proxy no longer exists; rendering the proxy without an agent annotation",
			"proxyID", proxyID, "agentID", rows[0].AgentID)
		return "", "", nil
	}
	return project, agent, err
}

// withAgent adds the agent-id, and the project-id if missing, to the annotations of an agent's proxy that carries
// no agent-id, so a proxy of any age is stamped when it is rendered. It returns a copy when it adds anything.
func (k *LLMProxyKind) withAgent(
	ctx context.Context, ouID string, proxy *gwmodels.LLMProxy, annotations map[string]string,
) (map[string]string, error) {
	if k.agentOf == nil || annotations[AnnotationAgentID] != "" {
		return annotations, nil
	}
	project, agent, err := k.agentOf(ctx, ouID, proxy.UUID)
	if err != nil {
		return nil, fmt.Errorf("failed to read the agent of LLM proxy %q: %w", proxy.Handle, err)
	}
	// An agent is named within its project, so they go together.
	if project == "" || agent == "" {
		return annotations, nil
	}
	out := make(map[string]string, len(annotations)+2)
	for key, value := range annotations {
		out[key] = value
	}
	out[AnnotationAgentID] = agent
	if out[AnnotationProjectID] == "" {
		out[AnnotationProjectID] = project
	}
	return out, nil
}

func (k *LLMProxyKind) Name() string        { return gwmodels.KindLLMProxy }
func (k *LLMProxyKind) RendersInline() bool { return true }

func (k *LLMProxyKind) GatewayArtifactID(artifact gwmodels.ArtifactRef) string {
	return artifact.Handle
}

// Render re-checks the proxy itself: a proxy deployed by the public route has no per-environment record, and an
// agent's or monitor's proxy is deleted with its record.
func (k *LLMProxyKind) Render(ctx context.Context, artifact gwmodels.ArtifactRef) (reconcile.Rendered, error) {
	proxy, provider, err := k.load(ctx, artifact)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return reconcile.Rendered{}, reconcile.ErrRecordGone
	}
	if err != nil {
		return reconcile.Rendered{}, err
	}
	annotations, err := proxyAnnotations(ctx, k.projectName, artifact.OUID, proxy)
	if err != nil {
		return reconcile.Rendered{}, err // transient: retried
	}
	annotations, err = k.withAgent(ctx, artifact.OUID, proxy, annotations)
	if err != nil {
		return reconcile.Rendered{}, err // transient: retried
	}
	content, err := renderLLMProxy(proxy, provider, annotations)
	if err != nil {
		return reconcile.Rendered{}, reconcile.Permanent(fmt.Errorf("%w: invalid LLM proxy configuration: %w", httpx.ErrInvalidInput, err))
	}
	return renderedDeployment(artifact.Handle, []byte(content)), nil
}

// proxyEventVhost is the vhost a proxy's events carry: the proxy row's, read in the event's transaction.
func proxyEventVhost(tx *gorm.DB, artifact gwmodels.ArtifactRef) string {
	if tx == nil {
		return ""
	}
	proxy, err := gwrepo.NewLLMProxyRepo(tx, nil).GetByIDCtx(context.Background(), artifact.Handle, artifact.OUID)
	if err != nil {
		return ""
	}
	return proxyVhost(proxy)
}

func (k *LLMProxyKind) DeployEvent(ref reconcile.EventRef) eventhub.Event {
	payload := &gwmodels.LLMProxyDeploymentEvent{
		ProxyID:        ref.Handle,
		DeploymentID:   ref.DeploymentID,
		PerformedAt:    ref.PerformedAt,
		Vhost:          k.vhost(ref),
		Environment:    "production",
		GatewayID:      ref.GatewayUUID.String(),
		OrganizationID: ref.OUID,
		Status:         string(gwmodels.DeploymentStatusDeployed),
	}
	return eventhub.NewGatewayEvent("llmproxy.deployed", "CREATE", payload.ProxyID, payload)
}

func (k *LLMProxyKind) UndeployEvent(ref reconcile.EventRef) eventhub.Event {
	payload := &gwmodels.LLMProxyUndeploymentEvent{
		ProxyID:        ref.Handle,
		PerformedAt:    ref.PerformedAt,
		Vhost:          k.vhost(ref),
		Environment:    "production",
		GatewayID:      ref.GatewayUUID.String(),
		OrganizationID: ref.OUID,
	}
	return eventhub.NewGatewayEvent("llmproxy.undeployed", "DELETE", payload.ProxyID, payload)
}

// DeleteEvent drops the proxy's config from the gateway: an undeploy keeps it and its policy chains.
func (k *LLMProxyKind) DeleteEvent(artifact gwmodels.ArtifactRef) eventhub.Event {
	payload := &gwmodels.LLMProxyDeletionEvent{ProxyID: artifact.Handle}
	return eventhub.NewGatewayEvent("llmproxy.deleted", "DELETE", payload.ProxyID, payload)
}

func (k *LLMProxyKind) vhost(ref reconcile.EventRef) string {
	if k.vhostOf == nil {
		return ""
	}
	return k.vhostOf(ref.Tx, ref.ArtifactRef)
}

// UnplacedRecords are the agents' proxies with no row yet, in environments with a gateway of the kind's role.
// Evaluation monitors are not part of AMP 2.x, so their proxies are never placed here.
func (k *LLMProxyKind) UnplacedRecords(
	ctx context.Context, ouID string, env *uuid.UUID, afterKey string, limit int,
) ([]reconcile.Record, error) {
	agents, agentArgs := reconcile.UnplacedCondition(reconcile.RecordColumns{
		OUID: "a.org_id", ArtifactUUID: "a.id", EnvironmentUUID: "m.environment_id",
	}, gwmodels.EgressGatewayRoles, ouID, env)
	q := gwtx.Or(ctx, k.db).Table("mod_ai_gateway_agent_model_config_llm m").
		Select("a.org_id, a.id AS artifact_id, a.handle, m.environment_id").
		Joins("JOIN mod_ai_gateway_artifacts a ON a.id = m.llm_proxy_id").
		Where(agents, agentArgs...)
	if artifact, environment, ok := strings.Cut(afterKey, "/"); ok {
		q = dbx.After(q, []string{"a.id", "m.environment_id"}, []any{artifact, environment})
	}
	var rows []struct {
		OUID            string    `gorm:"column:org_id"`
		ArtifactUUID    uuid.UUID `gorm:"column:artifact_id"`
		Handle          string    `gorm:"column:handle"`
		EnvironmentUUID uuid.UUID `gorm:"column:environment_id"`
	}
	if err := q.Order("a.id, m.environment_id").Limit(limit).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to list unplaced LLM proxies: %w", err)
	}
	records := make([]reconcile.Record, 0, len(rows))
	for _, r := range rows {
		records = append(records, reconcile.Record{
			ArtifactRef: gwmodels.ArtifactRef{
				OUID: r.OUID, ArtifactUUID: r.ArtifactUUID, Kind: gwmodels.KindLLMProxy, Handle: r.Handle,
			},
			EnvironmentUUID: r.EnvironmentUUID,
			Key:             r.ArtifactUUID.String() + "/" + r.EnvironmentUUID.String(),
		})
	}
	return records, nil
}

// PlacedOn: an agent's proxy in env placed on gateway. A proxy deployed by the public route has no
// per-environment record, so it never counts.
func (k *LLMProxyKind) PlacedOn(ctx context.Context, tx *gorm.DB, env, gateway uuid.UUID) (bool, error) {
	agents, agentArgs := reconcile.PlacedCondition(reconcile.RecordColumns{
		OUID: "a.org_id", ArtifactUUID: "a.id", EnvironmentUUID: "m.environment_id",
	}, env, gateway)
	return placedOn(ctx, tx, `SELECT 1 AS placed FROM mod_ai_gateway_agent_model_config_llm m JOIN mod_ai_gateway_artifacts a ON a.id = m.llm_proxy_id
			WHERE `+agents, agentArgs)
}

// placementPassPolicy is the policy the placement pass applies to every unplaced LLM proxy, whoever its consumer:
// an external agent's self-hosted placement is chosen when its binding is saved, never here.
var placementPassPolicy = platformAgentPolicy

// Targets is the environment's egress gateway, anchored on where the proxy, or else its provider, is placed, so
// a proxy lands next to its provider.
func (k *LLMProxyKind) Targets(ctx context.Context, record reconcile.Record) (uuid.UUID, bool, error) {
	proxy, _, err := k.load(ctx, record.ArtifactRef)
	if err != nil {
		return uuid.Nil, false, err
	}
	deployments, gateways := placementReposIn(ctx, k.deploymentRepo, k.gatewayRepo)
	placed, err := deployments.PlacedGateways(ctx, record.OUID, record.ArtifactUUID)
	if err != nil {
		return uuid.Nil, false, err
	}
	anchor, err := placedAnchor(gateways, record.EnvironmentUUID, placed, anyHosting)
	if err != nil {
		return uuid.Nil, false, err
	}
	if providerUUID, parseErr := uuid.Parse(proxy.Configuration.Provider); anchor == nil && parseErr == nil {
		providerGateways, err := deployments.PlacedGateways(ctx, record.OUID, providerUUID)
		if err != nil {
			return uuid.Nil, false, err
		}
		if anchor, err = placementPassPolicy.providerAnchor(gateways, record.EnvironmentUUID, providerGateways); err != nil {
			return uuid.Nil, false, err
		}
	}
	gateway, err := resolveEgressGatewayFromAnchor(gateways, record.OUID, record.EnvironmentUUID, anchor, nil)
	if errors.Is(err, errNoGatewayForEnvironment) || errors.Is(err, errNoEgressGatewayForEnvironment) {
		return uuid.Nil, false, nil
	}
	if err != nil {
		return uuid.Nil, false, err
	}
	// Only placement-pass records from UnplacedRecords (agent and monitor mappings) reach here: the public deploy
	// paths always name their gateway. An external agent's self-hosted placement is chosen when its binding is saved
	// (placementPolicy.providerGateway), so a self-hosted result here is refused and retried on every pass.
	if placementPassPolicy.consumerRefuses(gateway) {
		return uuid.Nil, false, errSelfHostedAnchor
	}
	return gateway.UUID, true, nil
}
