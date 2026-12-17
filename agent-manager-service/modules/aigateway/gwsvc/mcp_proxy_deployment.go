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
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
)

const (
	apiVersionMCPProxy              = "gateway.api-platform.wso2.com/v1"
	kindMCPProxy                    = "Mcp"
	mcpSetHeadersPolicyName         = "set-headers"
	mcpRemoveHeadersPolicyName      = "remove-headers"
	mcpLogMessagePolicyName         = "log-message"
	mcpBackendAuthPolicyName        = mcpSetHeadersPolicyName
	mcpBackendAuthPolicyVersion     = "v1"
	mcpBackendAuthPolicyDisplayName = "Backend Authentication Header"
	mcpAuthPolicyName               = "mcp-auth"
	mcpAuthPolicyVersion            = "v1"
	mcpAuthzPolicyName              = "mcp-authz"
	mcpAuthzPolicyVersion           = "v1"
	mcpIdentityIssuerKeyManager     = "ThunderKeyManager"
)

type mcpPolicyMergeStrategy string

const (
	mcpPolicyMergeStrategyMerge    mcpPolicyMergeStrategy = "merge"
	mcpPolicyMergeStrategyOverride mcpPolicyMergeStrategy = "override"
)

var mcpPolicyMergeStrategies = map[string]mcpPolicyMergeStrategy{
	mcpSetHeadersPolicyName:    mcpPolicyMergeStrategyMerge,
	mcpRemoveHeadersPolicyName: mcpPolicyMergeStrategyMerge,
	mcpLogMessagePolicyName:    mcpPolicyMergeStrategyMerge,
}

// MCPProxyDeploymentYAML represents the deployment YAML consumed by the gateway.
type MCPProxyDeploymentYAML struct {
	ApiVersion string                 `yaml:"apiVersion" json:"apiVersion"`
	Kind       string                 `yaml:"kind" json:"kind"`
	Metadata   DeploymentMetadata     `yaml:"metadata" json:"metadata"`
	Spec       MCPProxyDeploymentSpec `yaml:"spec" json:"spec"`
}

// MCPProxyDeploymentSpec represents the deployment spec section.
type MCPProxyDeploymentSpec struct {
	DisplayName  string               `yaml:"displayName" json:"displayName"`
	Version      string               `yaml:"version" json:"version"`
	Context      string               `yaml:"context" json:"context"`
	Vhost        *string              `yaml:"vhost" json:"vhost"`
	Upstream     MCPProxyUpstream     `yaml:"upstream" json:"upstream"`
	Resilience   *gwmodels.Resilience `yaml:"resilience,omitempty" json:"resilience,omitempty"`
	SpecVersions []string             `yaml:"specVersions,omitempty" json:"specVersions,omitempty"`
	Policies     []gwmodels.MCPPolicy `yaml:"policies,omitempty" json:"policies,omitempty"`
}

// MCPProxyUpstream represents the flat upstream shape expected by the gateway.
type MCPProxyUpstream struct {
	URL string `yaml:"url,omitempty" json:"url,omitempty"`
	Ref string `yaml:"ref,omitempty" json:"ref,omitempty"`
}

// deployMCPArtifact deploys one (endpoint, environment) artifact, saved in its binding in tx, on gateway, or, with
// no gateway, only validates it by rendering.
func (s *MCPProxyService) deployMCPArtifact(
	ctx context.Context, tx *gorm.DB, artifact *gwmodels.MCPProxy, ouID string, env uuid.UUID, gateway *uuid.UUID,
) error {
	record := reconcile.Record{
		ArtifactRef: gwmodels.ArtifactRef{
			OUID: ouID, ArtifactUUID: artifact.UUID, Kind: gwmodels.KindMCPMapping, Handle: artifact.Handle,
		},
		EnvironmentUUID:  env,
		RequestedGateway: gateway,
	}
	_, err := s.core.DeployRecord(ctx, tx, s.kind, record)
	return err
}

// mcpProxyEnvArtifactHandle builds the stable, org-unique handle/name for the single
// gateway artifact an MCP proxy endpoint deploys for one environment. The org-level proxy
// handle is unique per org; the endpoint handle (unique within the proxy) and the
// environment-UUID suffix distinguish the per-(endpoint,environment) artifacts, so the
// triple satisfies the artifacts table's UNIQUE(handle, org) constraint.
func mcpProxyEnvArtifactHandle(proxyHandle, endpointHandle, envID string) string {
	suffix := strings.ReplaceAll(strings.TrimSpace(envID), "-", "")
	return fmt.Sprintf("%s-%s-%s", proxyHandle, strings.TrimSpace(endpointHandle), suffix)
}

// buildMCPProxyEnvArtifact flattens one endpoint's config into the flat, single-environment
// MCPProxy that the deployment YAML builder consumes. Unlike the agent-scoped mapping
// (buildAgentMCPConfigProxy) this is the proxy's OWN artifact: the context/version/vhost
// inherit from the parent proxy's shared metadata — shared by every agent that references
// it — and the artifact identity is the stable (endpoint, environment) ArtifactUUID.
//
// A project proxy is served at its project-prefixed context (mcpGatewayContext) under the
// display name "<project> <name>"; an org proxy's context and display name (its handle) are
// unchanged.
func buildMCPProxyEnvArtifact(source *gwmodels.MCPProxy, endpoint *gwmodels.MCPProxyEndpoint, ee *gwmodels.MCPProxyEndpointEnvironment) *gwmodels.MCPProxy {
	proxyHandle := source.Handle
	if source.Artifact != nil && source.Artifact.Handle != "" {
		proxyHandle = source.Artifact.Handle
	}
	handle := mcpProxyEnvArtifactHandle(proxyHandle, endpoint.Handle, ee.EnvironmentUUID.String())

	version := source.Version
	if source.Artifact != nil && source.Artifact.Version != "" {
		version = source.Artifact.Version
	}
	if version == "" {
		version = source.Configuration.Version
	}

	cfg := endpoint.Configuration
	var upstream gwmodels.UpstreamConfig
	if cfg.Upstream != nil {
		endpointCopy := *cfg.Upstream
		upstream.Main = &endpointCopy
	}

	contextPath := source.Configuration.Context
	// The gateway display name only; the artifacts row keeps the handle as its name, which keeps
	// uq_artifact_name_version_ou_id apart from the proxy's own row and its other environments.
	var displayArtifact *gwmodels.Artifact
	if source.ProjectUUID != nil {
		gatewayContext := mcpGatewayContext(source, "")
		contextPath = &gatewayContext
		displayArtifact = &gwmodels.Artifact{
			UUID: ee.ArtifactUUID, Handle: handle, Version: version, Kind: gwmodels.KindMCPMapping,
			Name: gwmodels.MCPProxyGatewayDisplayName(source.ProjectName, source.Configuration.Name),
		}
	}

	return &gwmodels.MCPProxy{
		UUID:        ee.ArtifactUUID,
		Description: source.Description,
		Status:      source.Status,
		Artifact:    displayArtifact,
		MCPServerID: source.MCPServerID,
		Configuration: gwmodels.MCPProxyConfig{
			Name:       handle,
			Version:    version,
			Context:    contextPath,
			Vhost:      source.Configuration.Vhost,
			Upstream:   upstream,
			Resilience: cfg.Resilience,
			Policies:   cfg.Policies,
			Security:   cfg.Security,
			// A URL proxy's versions, as fetched from its upstream; a server-backed proxy gets its server's at pull.
			SpecVersions: source.Configuration.SpecVersions,
		},
		OrganizationName: source.OrganizationName,
		ID:               handle,
		Name:             handle,
		Handle:           handle,
		Version:          version,
	}
}

// ensureMCPProxyEnvArtifactRow creates, in tx, the artifacts row backing a per-environment gateway artifact when it
// does not already exist. The deployments and deployment_status foreign keys require the row to be present before a
// deployment can be recorded. The row is keyed by its stable UUID (deployProxy.UUID == the binding's ArtifactUUID),
// not its handle: a preserved artifact whose environment remapped to a different endpoint carries a new handle but
// the same UUID.
func (s *MCPProxyService) ensureMCPProxyEnvArtifactRow(tx *gorm.DB, deployProxy *gwmodels.MCPProxy, ouID string) error {
	if s.artifactRepo == nil {
		return nil
	}
	var existing int64
	if err := tx.Model(&gwmodels.Artifact{}).Where("id = ? AND org_id = ?", deployProxy.UUID, ouID).
		Count(&existing).Error; err != nil {
		return fmt.Errorf("failed to check MCP proxy environment artifact: %w", err)
	}
	if existing > 0 {
		return nil
	}
	now := time.Now()
	return s.artifactRepo.Create(tx, &gwmodels.Artifact{
		UUID:      deployProxy.UUID,
		Handle:    deployProxy.Handle,
		Name:      deployProxy.Name,
		Version:   deployProxy.Version,
		Kind:      gwmodels.KindMCPMapping,
		OUID:      ouID,
		CreatedAt: now,
		UpdatedAt: now,
	})
}

// mcpEnvDeploy is one (endpoint, environment) artifact of a save and the gateway it deploys on; nil when the
// environment has none.
type mcpEnvDeploy struct {
	artifact *gwmodels.MCPProxy
	env      uuid.UUID
	gateway  *uuid.UUID
	label    string
}

// deployMCPProxyEndpoints deploys (or refreshes) the single gateway artifact of every (endpoint, environment)
// binding of the proxy saved in tx, in tx. Any error is returned for the caller to abort the save: a render or
// placement error is the client's (4xx). With no gateway in an environment the artifact is only validated; mapping a
// gateway places it. Gateways are deployed in gateway order, the order their event locks are taken in.
func (s *MCPProxyService) deployMCPProxyEndpoints(ctx context.Context, tx *gorm.DB, proxy *gwmodels.MCPProxy, ouID string) error {
	var deploys []mcpEnvDeploy
	for i := range proxy.Endpoints {
		endpoint := &proxy.Endpoints[i]
		for j := range endpoint.Environments {
			ee := &endpoint.Environments[j]
			label := fmt.Sprintf("endpoint %q environment %q", endpoint.Handle, ee.EnvironmentUUID)
			if ee.ArtifactUUID == uuid.Nil {
				return fmt.Errorf("%s: missing artifact id", label)
			}
			gateway, err := s.mcpEnvGateway(ctx, tx, proxy, ee, ouID)
			if err != nil {
				return fmt.Errorf("%s: %w", label, err)
			}
			deploys = append(deploys, mcpEnvDeploy{
				artifact: buildMCPProxyEnvArtifact(proxy, endpoint, ee), env: ee.EnvironmentUUID, gateway: gateway, label: label,
			})
		}
	}
	for _, d := range deploys {
		if err := s.ensureMCPProxyEnvArtifactRow(tx, d.artifact, ouID); err != nil {
			return fmt.Errorf("%s: %w", d.label, err)
		}
	}
	sort.SliceStable(deploys, func(i, j int) bool { return gatewayOrderKey(deploys[i].gateway) < gatewayOrderKey(deploys[j].gateway) })
	if err := s.lockMCPGateways(tx, deploys); err != nil {
		return err
	}
	if err := s.lockMCPStatusRows(ctx, tx, deploys, ouID); err != nil {
		return err
	}
	for _, d := range deploys {
		if err := s.deployMCPArtifact(ctx, tx, d.artifact, ouID, d.env, d.gateway); err != nil {
			return fmt.Errorf("%s: deploy: %w", d.label, err)
		}
	}
	return nil
}

// lockMCPGateways takes the gateway lock of every binding with a gateway, in gateway order (deploys is sorted), before
// lockMCPStatusRows. A render's write-back takes its gateway's lock and then writes the status row, so a save that held
// status rows while waiting for a gateway could deadlock with it. The deploy takes the same locks again, which a
// transaction-level advisory lock allows.
func (s *MCPProxyService) lockMCPGateways(tx *gorm.DB, deploys []mcpEnvDeploy) error {
	if s.gatewayRepo == nil {
		return nil
	}
	var last uuid.UUID
	for _, d := range deploys {
		if d.gateway == nil || *d.gateway == last {
			continue
		}
		last = *d.gateway
		if err := s.gatewayRepo.AcquireGatewayLock(tx, last.String()); err != nil {
			return fmt.Errorf("failed to lock gateway %s: %w", last, err)
		}
	}
	return nil
}

// lockMCPStatusRows takes the save's status-row locks after its gateway locks (lockMCPGateways) and before its first
// event: deploying binding a publishes on the gateway before binding b's row is written.
func (s *MCPProxyService) lockMCPStatusRows(ctx context.Context, tx *gorm.DB, deploys []mcpEnvDeploy, ouID string) error {
	if s.deploymentRepo == nil {
		return nil
	}
	artifactUUIDs := make([]uuid.UUID, 0, len(deploys))
	for _, d := range deploys {
		artifactUUIDs = append(artifactUUIDs, d.artifact.UUID)
	}
	return s.deploymentRepo.LockStatusRows(ctx, tx, ouID, artifactUUIDs)
}

// mcpEnvGateway is the gateway the binding deploys on: anchored on the gateway it is already placed on, whatever the
// placement's status, so a second egress gateway in the environment never re-homes it, or the request's explicit
// gateway, validated here. Nil when the environment has no gateway. It reads through the save's transaction tx.
func (s *MCPProxyService) mcpEnvGateway(
	ctx context.Context, tx *gorm.DB, proxy *gwmodels.MCPProxy, ee *gwmodels.MCPProxyEndpointEnvironment, ouID string,
) (*uuid.UUID, error) {
	var placed []string
	if s.deploymentRepo != nil {
		ids, err := s.deploymentRepo.WithTx(tx).PlacedGateways(ctx, ouID, ee.ArtifactUUID)
		if err != nil {
			return nil, fmt.Errorf("failed to list existing deployments: %w", err)
		}
		placed = ids
	}
	gateway, err := resolveEgressGatewayForArtifact(s.gatewayRepo.WithTx(tx), ouID, ee.EnvironmentUUID, placed, ee.RequestedGatewayUUID)
	if errors.Is(err, errNoGatewayForEnvironment) {
		s.logger.Info("No gateway mapped to the environment; validating the MCP proxy endpoint only",
			"proxyUUID", proxy.UUID, "environment", ee.EnvironmentUUID)
		return nil, nil //nolint:nilnil // No gateway: validate only.
	}
	if err != nil {
		return nil, fmt.Errorf("resolve gateway: %w", err)
	}
	return &gateway.UUID, nil
}

// gatewayOrderKey sorts no gateway first.
func gatewayOrderKey(gateway *uuid.UUID) string {
	if gateway == nil {
		return ""
	}
	return gateway.String()
}

// RedeployMCPProxy re-renders the proxy's artifacts wherever they are placed, because an input outside the proxy
// changed (its scopes). Inline: the gateways get the new policies before the request returns. Every artifact is
// rendered first, so a configuration that doesn't render is returned before any redeploy is queued.
func (s *MCPProxyService) RedeployMCPProxy(ctx context.Context, proxy *gwmodels.MCPProxy, ouID string) error {
	// Reread the proxy: a save that added an environment and committed after the caller read it was rendered with
	// the inputs before this change, and must be re-rendered too. Saves lock the proxy row, as issuer writes do.
	fresh, err := s.repo.GetByUUID(ctx, proxy.UUID.String(), ouID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil // deleted since: its artifacts went with it
	}
	if err != nil {
		return fmt.Errorf("reread the MCP proxy to redeploy: %w", err)
	}
	artifacts := mcpProxyArtifacts(fresh, ouID)
	// Legacy callers retain validation before queueing. External authorization failures must
	// reach the durable render queue so the failure hook can withdraw an older grant.
	for _, artifact := range artifacts {
		a, err := s.kind.load(ctx, artifact)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue // already gone, as reconcile.ErrRecordGone below
		}
		if err != nil {
			return err
		}
		if a.externalAuth || len(a.issuers) > 0 {
			continue
		}
		if _, err := s.kind.Render(ctx, artifact); err != nil && !errors.Is(err, reconcile.ErrRecordGone) {
			return err
		}
	}
	var errs []error
	for _, artifact := range artifacts {
		errs = append(errs, s.core.MarkStale(ctx, artifact.Kind, ouID, artifact.ArtifactUUID, nil,
			"the proxy's authorization inputs changed"))
	}
	return errors.Join(errs...)
}

// mcpProxyArtifacts are the proxy's per-(endpoint, environment) gateway artifacts.
func mcpProxyArtifacts(proxy *gwmodels.MCPProxy, ouID string) []gwmodels.ArtifactRef {
	var artifacts []gwmodels.ArtifactRef
	for _, endpoint := range proxy.Endpoints {
		for _, ee := range endpoint.Environments {
			if ee.ArtifactUUID == uuid.Nil {
				continue
			}
			artifacts = append(artifacts, gwmodels.ArtifactRef{OUID: ouID, ArtifactUUID: ee.ArtifactUUID, Kind: gwmodels.KindMCPMapping})
		}
	}
	return artifacts
}

// deleteMCPProxyEnvironmentArtifacts deletes the given per-environment gateway artifacts and their deployments, each
// in one transaction with its delete events. Used when environments are removed from a proxy and when the proxy
// itself is deleted. Best-effort: per-artifact failures are aggregated.
func (s *MCPProxyService) deleteMCPProxyEnvironmentArtifacts(ctx context.Context, artifactUUIDs []uuid.UUID, ouID string) error {
	var errs []error
	for _, artifactUUID := range artifactUUIDs {
		if artifactUUID == uuid.Nil {
			continue
		}
		ref := gwmodels.ArtifactRef{OUID: ouID, ArtifactUUID: artifactUUID, Kind: gwmodels.KindMCPMapping}
		if err := s.tx(ctx, func(tx *gorm.DB) error {
			events, err := s.core.PrepareDelete(ctx, tx, ref)
			if err != nil {
				return err
			}
			if err := deleteMCPArtifactRows(tx, artifactUUID, ouID); err != nil {
				return err
			}
			return events.Publish(ctx, tx)
		}); err != nil {
			errs = append(errs, fmt.Errorf("artifact %s: %w", artifactUUID, err))
		}
	}
	return errors.Join(errs...)
}

// deleteMCPArtifactRows deletes a per-environment gateway artifact with its deployments and status rows, in tx.
func deleteMCPArtifactRows(tx *gorm.DB, artifactUUID uuid.UUID, ouID string) error {
	if err := tx.Where("artifact_id = ? AND org_id = ?", artifactUUID, ouID).
		Delete(&gwmodels.DeploymentStatusRecord{}).Error; err != nil {
		return err
	}
	if err := tx.Where("artifact_id = ? AND org_id = ?", artifactUUID, ouID).
		Delete(&gwmodels.Deployment{}).Error; err != nil {
		return err
	}
	var inOrg int64
	if err := tx.Model(&gwmodels.Artifact{}).Where("id = ? AND org_id = ?", artifactUUID, ouID).Count(&inOrg).Error; err != nil {
		return err
	}
	if inOrg == 0 {
		return nil
	}
	return gwrepo.NewArtifactRepo(tx, nil).Delete(tx, artifactUUID.String())
}

// prepareMCPArtifactDeletes builds the artifacts' delete events in tx, before their rows are deleted. A proxy a
// gateway created tells only the gateways the control plane sent it to, never the other active ones.
func (s *MCPProxyService) prepareMCPArtifactDeletes(
	ctx context.Context, tx *gorm.DB, ouID string, artifactUUIDs []uuid.UUID, sentOnly bool,
) ([]reconcile.DeleteEvents, error) {
	events := make([]reconcile.DeleteEvents, 0, len(artifactUUIDs))
	for _, artifactUUID := range artifactUUIDs {
		ref := gwmodels.ArtifactRef{OUID: ouID, ArtifactUUID: artifactUUID, Kind: gwmodels.KindMCPMapping}
		artifactEvents, err := prepareDeleteEvents(ctx, tx, s.core, ref, sentOnly)
		if err != nil {
			return nil, err
		}
		events = append(events, artifactEvents)
	}
	return events, nil
}

func (s *MCPProxyService) generateMCPProxyDeploymentYAML(proxy *gwmodels.MCPProxy, proxyHandle string, scopes []gwmodels.MCPProxyScope) (string, error) {
	return renderMCPProxy(proxy, proxyHandle, scopes)
}

// renderMCPProxy is one (endpoint, environment) artifact's gateway configuration; proxyHandle is the source proxy's
// handle the scope policies are prefixed with. A proxy that fronts an MCP server renders its gateway settings only:
// the gateway's pull adds the server's upstream, credential and MCP versions (completeMCPProxyDeployment).
func renderMCPProxy(proxy *gwmodels.MCPProxy, proxyHandle string, scopes []gwmodels.MCPProxyScope) (string, error) {
	deployment, err := buildMCPProxyDeploymentYAML(proxy, proxyHandle, scopes)
	if err != nil {
		return "", err
	}
	yamlBytes, err := yaml.Marshal(deployment)
	if err != nil {
		return "", fmt.Errorf("failed to marshal MCP proxy deployment YAML: %w", err)
	}
	return string(yamlBytes), nil
}

func buildMCPProxyDeploymentYAML(proxy *gwmodels.MCPProxy, proxyHandle string, scopes []gwmodels.MCPProxyScope) (*MCPProxyDeploymentYAML, error) {
	return buildMCPProxyDeploymentWithIssuers(proxy, proxyHandle, scopes, nil)
}

func buildMCPProxyDeploymentWithIssuers(proxy *gwmodels.MCPProxy, proxyHandle string, scopes []gwmodels.MCPProxyScope, issuers []mcpRenderIssuer) (*MCPProxyDeploymentYAML, error) {
	contextValue := "/"
	if proxy.Configuration.Context != nil && strings.TrimSpace(*proxy.Configuration.Context) != "" {
		contextValue = *proxy.Configuration.Context
	}

	// The gateway always gets the MCP versions as the specVersions list: the default one here, which the pull
	// replaces with the versions of the MCP server the proxy fronts.
	specVersions := []string{mcpSpecVersionJune2025}
	if len(proxy.Configuration.SpecVersions) > 0 {
		specVersions = slices.Clone(proxy.Configuration.SpecVersions)
	}

	upstream := MCPProxyUpstream{}
	var upstreamAuth *gwmodels.UpstreamAuth
	if proxy.Configuration.Upstream.Main != nil {
		upstream.URL = strings.TrimSpace(proxy.Configuration.Upstream.Main.URL)
		upstream.Ref = strings.TrimSpace(proxy.Configuration.Upstream.Main.Ref)
		upstreamAuth = proxy.Configuration.Upstream.Main.Auth
	}
	if upstream.URL == "" && upstream.Ref == "" && proxy.MCPServerID == nil {
		return nil, fmt.Errorf("upstream URL or ref is required")
	}
	policies, err := appendMCPAPIKeyAuthPolicy(proxy.Configuration.Policies, proxy.Configuration.Security)
	if err != nil {
		return nil, err
	}
	if len(issuers) > 0 && mcpIdentityEnabled(proxy.Configuration.Security) {
		policies, err = appendMCPPerIssuerPolicies(policies, proxyHandle, scopes, issuers)
		if err != nil {
			return nil, err
		}
	} else {
		policies = appendMCPIdentityAuthPolicies(policies, proxy.Configuration.Security, proxyHandle, scopes)
	}
	policies = appendMCPBackendAuthPolicy(policies, upstreamAuth)
	policies = mergeMCPPoliciesForDeployment(normalizeMCPPoliciesForDeployment(policies))
	handle := proxy.Handle
	displayName := proxy.Name
	version := proxy.Version
	if proxy.Artifact != nil {
		handle = proxy.Artifact.Handle
		displayName = proxy.Artifact.Name
		version = proxy.Artifact.Version
	}
	if displayName == "" {
		displayName = proxy.Configuration.Name
	}
	if version == "" {
		version = proxy.Configuration.Version
	}
	if handle == "" {
		handle = proxy.UUID.String()
	}

	return &MCPProxyDeploymentYAML{
		ApiVersion: apiVersionMCPProxy,
		Kind:       kindMCPProxy,
		Metadata:   DeploymentMetadata{Name: handle},
		Spec: MCPProxyDeploymentSpec{
			DisplayName:  displayName,
			Version:      version,
			Context:      contextValue,
			Vhost:        proxy.Configuration.Vhost,
			Upstream:     upstream,
			Resilience:   proxy.Configuration.Resilience,
			SpecVersions: specVersions,
			Policies:     policies,
		},
	}, nil
}

func appendMCPBackendAuthPolicy(policies []gwmodels.MCPPolicy, auth *gwmodels.UpstreamAuth) []gwmodels.MCPPolicy {
	if auth == nil || auth.Header == nil || strings.TrimSpace(*auth.Header) == "" {
		return policies
	}

	header := strings.TrimSpace(*auth.Header)
	headerParam := map[string]interface{}{"name": header}
	switch {
	case auth.SecretRef != nil && *auth.SecretRef != "":
		headerParam["secretRef"] = *auth.SecretRef
	case auth.Value != nil && *auth.Value != "":
		headerParam["value"] = *auth.Value
	default:
		return policies
	}

	out := make([]gwmodels.MCPPolicy, 0, len(policies)+1)
	out = append(out, policies...)
	displayName := mcpBackendAuthPolicyDisplayName
	if slices.ContainsFunc(policies, isSystemIssuerAuthz) {
		displayName = mcpSystemBackendAuth
	}
	out = append(out, gwmodels.MCPPolicy{
		Name:        mcpBackendAuthPolicyName,
		Version:     mcpBackendAuthPolicyVersion,
		DisplayName: displayName,
		Params: map[string]interface{}{
			"request": map[string]interface{}{
				"headers": []interface{}{headerParam},
			},
		},
	})
	return out
}

func appendMCPAPIKeyAuthPolicy(policies []gwmodels.MCPPolicy, security *gwmodels.SecurityConfig) ([]gwmodels.MCPPolicy, error) {
	if security == nil || !isBoolTrue(security.Enabled) {
		return policies, nil
	}
	if security.APIKey == nil || !isBoolTrue(security.APIKey.Enabled) {
		return policies, nil
	}

	key := strings.TrimSpace(security.APIKey.Key)
	if key == "" {
		return nil, fmt.Errorf("invalid api key security configuration: key is required")
	}

	in := strings.ToLower(strings.TrimSpace(security.APIKey.In))
	if in != "header" && in != "query" {
		return nil, fmt.Errorf("invalid api key security configuration: in must be 'header' or 'query', got %q", security.APIKey.In)
	}

	// A proxy's own api-key-auth policy for the same key, such as a gateway's conditional one, stays the key check;
	// one for another key is replaced, so agents and the gateway agree on the header.
	if slices.ContainsFunc(policies, func(p gwmodels.MCPPolicy) bool {
		ownKey, ownIn, ok := pushedAPIKey(p.Params)
		return p.Name == apiKeyAuthPolicyName && ok && ownIn == in && sameAPIKeyName(ownKey, key, in)
	}) {
		return policies, nil
	}
	out := make([]gwmodels.MCPPolicy, 0, len(policies)+1)
	out = append(out, policies...)
	out = append(out, gwmodels.MCPPolicy{
		Name:    apiKeyAuthPolicyName,
		Version: apiKeyAuthPolicyVersion,
		Params: map[string]interface{}{
			"key": key,
			"in":  in,
		},
	})
	return out, nil
}

// appendMCPIdentityAuthPolicies emits the Agent Identity gateway policies for a
// flattened per-environment artifact: mcp-auth (JWT validation against the
// ThunderKeyManager key manager) and mcp-authz (per-tool requiredScopes
// enforcement). mcp-auth's requiredScopes is advertisement only — it becomes
// scopes_supported in the protected resource metadata and the scope hint in the
// WWW-Authenticate challenge, so clients learn what to request; mcp-auth strips
// it before delegating to jwt-auth (wso2/gateway-controllers commit 7045133,
// mcp-auth v1.1.1). Tools with no covering scope get no mcp-authz rule — gateway
// default-permit means authenticated-only.
func appendMCPIdentityAuthPolicies(policies []gwmodels.MCPPolicy, security *gwmodels.SecurityConfig, proxyHandle string, scopes []gwmodels.MCPProxyScope) []gwmodels.MCPPolicy {
	if !mcpIdentityEnabled(security) {
		return policies
	}

	// Invert scope->tools into one mcp-authz rule per tool. ONE rule per tool is
	// load-bearing: the gateway ANDs multiple matching rules together but ORs the
	// scopes inside a rule (checkScopes in wso2/gateway-controllers
	// policies/mcp-authz/mcp-authz.go:515 passes on the FIRST matching token
	// scope). A tool covered by several scopes must therefore carry them all in
	// a single rule's requiredScopes. NOTE: that policy's definition YAML
	// *describes* all-of semantics; the shipped code is any-of. Re-verify on any
	// gateway policy version bump.
	toolScopes := map[string][]string{}
	scopeSet := map[string]struct{}{}
	for _, sc := range scopes {
		str := sc.ScopeString(proxyHandle)
		scopeSet[str] = struct{}{}
		for _, tool := range sc.Tools {
			toolScopes[tool] = append(toolScopes[tool], str)
		}
	}
	toolNames := make([]string, 0, len(toolScopes))
	for tool := range toolScopes {
		toolNames = append(toolNames, tool)
	}
	sort.Strings(toolNames)
	toolRules := make([]map[string]interface{}, 0, len(toolNames))
	for _, tool := range toolNames {
		reqs := toolScopes[tool]
		sort.Strings(reqs)
		toolRules = append(toolRules, map[string]interface{}{"name": tool, "requiredScopes": reqs})
	}

	authParams := map[string]interface{}{
		"issuers": []interface{}{mcpIdentityIssuerKeyManager},
	}
	// Every scope of the proxy, including ones covering no tool: the union is what
	// a client should ask for, not what any single call enforces.
	if len(scopeSet) > 0 {
		union := make([]string, 0, len(scopeSet))
		for sc := range scopeSet {
			union = append(union, sc)
		}
		sort.Strings(union)
		authParams["requiredScopes"] = union
	}

	out := make([]gwmodels.MCPPolicy, 0, len(policies)+2)
	out = append(out, policies...)
	out = append(out, gwmodels.MCPPolicy{Name: mcpAuthPolicyName, Version: mcpAuthPolicyVersion, Params: authParams})
	if len(toolRules) > 0 {
		out = append(out, gwmodels.MCPPolicy{Name: mcpAuthzPolicyName, Version: mcpAuthzPolicyVersion, Params: map[string]interface{}{"tools": toolRules}})
	}
	return out
}

// mcpIdentityEnabled reports whether identity security is enabled for the given
// endpoint security config. Shared by gateway emission and Thunder scope
// cleanup so the identity gate can't drift between the two.
func mcpIdentityEnabled(security *gwmodels.SecurityConfig) bool {
	return security != nil && isBoolTrue(security.Enabled) &&
		security.Identity != nil && isBoolTrue(security.Identity.Enabled)
}

func normalizeMCPPoliciesForDeployment(policies []gwmodels.MCPPolicy) []gwmodels.MCPPolicy {
	if len(policies) == 0 {
		return nil
	}

	out := make([]gwmodels.MCPPolicy, 0, len(policies))
	for _, policy := range policies {
		out = append(out, gwmodels.MCPPolicy{
			Name:               policy.Name,
			Version:            normalizePolicyVersionToMajor(policy.Version),
			DisplayName:        policy.DisplayName,
			ExecutionCondition: policy.ExecutionCondition,
			Params:             policy.Params,
		})
	}
	return out
}

func mergeMCPPoliciesForDeployment(policies []gwmodels.MCPPolicy) []gwmodels.MCPPolicy {
	if len(policies) < 2 {
		return policies
	}

	out := make([]gwmodels.MCPPolicy, 0, len(policies))
	policyIndexes := map[string]int{}
	for _, policy := range policies {
		key := mcpPolicyIdentityKey(policy)
		existingIndex, ok := policyIndexes[key]
		if !ok {
			policyIndexes[key] = len(out)
			out = append(out, policy)
			continue
		}

		switch mcpPolicyMergeStrategyFor(policy.Name) {
		case mcpPolicyMergeStrategyMerge:
			out[existingIndex] = mergeMCPPolicyForDeployment(out[existingIndex], policy)
		default:
			out[existingIndex] = policy
		}
	}
	return out
}

func mcpPolicyIdentityKey(policy gwmodels.MCPPolicy) string {
	key := strings.TrimSpace(policy.Name) + "\x00" + strings.TrimSpace(policy.Version)
	if policy.Name == mcpSetHeadersPolicyName && policy.DisplayName == mcpSystemBackendAuth {
		return key + "\x00system-backend"
	}
	if isSystemIssuerAuthz(policy) {
		key += "\x00" + *policy.ExecutionCondition
	}
	return key
}

func mcpPolicyMergeStrategyFor(policyName string) mcpPolicyMergeStrategy {
	if strategy, ok := mcpPolicyMergeStrategies[strings.TrimSpace(policyName)]; ok {
		return strategy
	}
	return mcpPolicyMergeStrategyOverride
}

func mergeMCPPolicyForDeployment(base, next gwmodels.MCPPolicy) gwmodels.MCPPolicy {
	merged := next
	merged.Params = mergeMCPPolicyParams(base.Params, next.Params)
	return merged
}

func mergeMCPPolicyParams(base, next map[string]interface{}) map[string]interface{} {
	if len(base) == 0 {
		return next
	}
	if len(next) == 0 {
		return base
	}

	out := cloneStringInterfaceMap(base)
	for key, nextValue := range next {
		baseValue, exists := out[key]
		if !exists {
			out[key] = nextValue
			continue
		}
		out[key] = mergeMCPPolicyParamValue(baseValue, nextValue)
	}
	return out
}

func mergeMCPPolicyParamValue(base, next interface{}) interface{} {
	baseMap, baseMapOK := base.(map[string]interface{})
	nextMap, nextMapOK := next.(map[string]interface{})
	if baseMapOK && nextMapOK {
		return mergeMCPPolicyParams(baseMap, nextMap)
	}

	baseBool, baseBoolOK := base.(bool)
	nextBool, nextBoolOK := next.(bool)
	if baseBoolOK && nextBoolOK {
		return baseBool || nextBool
	}

	if merged, ok := mergeStringSlices(base, next); ok {
		return merged
	}

	if merged, ok := mergeInterfaceSlices(base, next); ok {
		return merged
	}

	return next
}

func mergeStringSlices(base, next interface{}) (interface{}, bool) {
	baseStrings, baseOK := base.([]string)
	nextStrings, nextOK := next.([]string)
	if !baseOK || !nextOK {
		return nil, false
	}

	out := make([]string, 0, len(baseStrings)+len(nextStrings))
	seen := map[string]struct{}{}
	for _, value := range append(baseStrings, nextStrings...) {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out, true
}

func mergeInterfaceSlices(base, next interface{}) (interface{}, bool) {
	baseItems, baseOK := base.([]interface{})
	nextItems, nextOK := next.([]interface{})
	if !baseOK || !nextOK {
		return nil, false
	}

	out := make([]interface{}, 0, len(baseItems)+len(nextItems))
	out = append(out, baseItems...)
	for _, item := range nextItems {
		if stringValue, ok := item.(string); ok && containsStringInterface(out, stringValue) {
			continue
		}
		out = append(out, item)
	}
	return out, true
}

func containsStringInterface(items []interface{}, value string) bool {
	for _, item := range items {
		if item == value {
			return true
		}
	}
	return false
}

func cloneStringInterfaceMap(in map[string]interface{}) map[string]interface{} {
	if in == nil {
		return nil
	}
	out := make(map[string]interface{}, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

// completeMCPProxyDeployment fills a stored deployment of a proxy that fronts server, which holds the gateway
// settings only, with what the core keeps of the server now: its upstream, its MCP versions and, as a header the
// gateway sets on every upstream request, its credential (empty when it has none). A redeploy so reaches the
// gateway with the proxy's own settings and the server's current upstream.
func completeMCPProxyDeployment(content string, server modkit.MCPServer, credential string) (string, error) {
	upstream := server.Upstream
	if upstream.URL == "" && upstream.Ref == "" {
		return "", fmt.Errorf("MCP server %q has no upstream", server.Handle)
	}
	var deployment MCPProxyDeploymentYAML
	if err := yaml.Unmarshal([]byte(content), &deployment); err != nil {
		return "", fmt.Errorf("failed to parse the MCP proxy deployment: %w", err)
	}
	deployment.Spec.Upstream = MCPProxyUpstream{URL: strings.TrimSpace(upstream.URL), Ref: strings.TrimSpace(upstream.Ref)}
	if len(server.SpecVersions) > 0 {
		deployment.Spec.SpecVersions = server.SpecVersions
	}
	if upstream.AuthType != "" && upstream.AuthType != "none" && upstream.AuthHeader != "" && credential != "" {
		header := upstream.AuthHeader
		deployment.Spec.Policies = mergeMCPPoliciesForDeployment(normalizeMCPPoliciesForDeployment(
			appendMCPBackendAuthPolicy(deployment.Spec.Policies, &gwmodels.UpstreamAuth{Header: &header, Value: &credential})))
	}
	out, err := yaml.Marshal(deployment)
	if err != nil {
		return "", fmt.Errorf("failed to write the MCP proxy deployment: %w", err)
	}
	return string(out), nil
}
