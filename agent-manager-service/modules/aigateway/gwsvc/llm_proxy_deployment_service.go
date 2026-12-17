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
	"sync"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

const (
	apiVersionLLMProxy = "gateway.api-platform.wso2.com/v1"
	kindLLMProxy       = "LlmProxy"
)

// LLMProxyDeploymentService handles LLM proxy deployment business logic
type LLMProxyDeploymentService struct {
	tx                   TxRunner
	deploymentRepo       gwrepo.DeploymentRepository
	proxyRepo            gwrepo.LLMProxyRepository
	providerRepo         gwrepo.LLMProviderRepository
	gatewayRepo          gwrepo.GatewayRepository
	gatewayEventsService *GatewayEventsService
	core                 *reconcile.Core
	kind                 *LLMProxyKind
	projectName          ProjectNamer
	guard                *ImportGuard
	// placementLocks serialise placement changes of one proxy, keyed by organization and handle.
	placementLocks sync.Map
}

// WithImportGuard makes the service refuse runtime changes to a proxy that a gateway created.
func (s *LLMProxyDeploymentService) WithImportGuard(g *ImportGuard) *LLMProxyDeploymentService {
	s.guard = g
	return s
}

// requireEditable is gwerr.ErrArtifactReadOnly while a gateway manages the proxy. It may clean up a detached import,
// so callers run it before they open a transaction and before they read the placement they act on.
func (s *LLMProxyDeploymentService) requireEditable(ctx context.Context, ouID string, proxyID uuid.UUID) error {
	if s.guard == nil {
		return nil
	}
	return s.guard.RequireEditable(ctx, ouID, proxyID)
}

// lockPlacement serialises the check and the deploy of one proxy, so two requests cannot each pass the one-gateway-
// per-environment rule against the same stale placement. It is process-local: replicas would need the same guarantee
// in the database.
func (s *LLMProxyDeploymentService) lockPlacement(ouID, proxyID string) func() {
	v, _ := s.placementLocks.LoadOrStore(ouID+"/"+proxyID, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// NewLLMProxyDeploymentService creates a new LLM proxy deployment service
func NewLLMProxyDeploymentService(
	tx TxRunner,
	deploymentRepo gwrepo.DeploymentRepository,
	proxyRepo gwrepo.LLMProxyRepository,
	providerRepo gwrepo.LLMProviderRepository,
	gatewayRepo gwrepo.GatewayRepository,
	gatewayEventsService *GatewayEventsService,
	core *reconcile.Core,
	kind *LLMProxyKind,
	projectName ProjectNamer,
) *LLMProxyDeploymentService {
	return &LLMProxyDeploymentService{
		core:                 core,
		kind:                 kind,
		projectName:          projectName,
		tx:                   tx,
		deploymentRepo:       deploymentRepo,
		proxyRepo:            proxyRepo,
		providerRepo:         providerRepo,
		gatewayRepo:          gatewayRepo,
		gatewayEventsService: gatewayEventsService,
	}
}

// LLMProxyDeploymentYAML represents the deployment YAML
type LLMProxyDeploymentYAML struct {
	ApiVersion string                 `yaml:"apiVersion" json:"apiVersion"`
	Kind       string                 `yaml:"kind" json:"kind"`
	Metadata   DeploymentMetadata     `yaml:"metadata" json:"metadata"`
	Spec       LLMProxyDeploymentSpec `yaml:"spec" json:"spec"`
}

// LLMProxyDeploymentSpec represents the spec section
type LLMProxyDeploymentSpec struct {
	DisplayName string                     `yaml:"displayName" json:"displayName"`
	Version     string                     `yaml:"version" json:"version"`
	Context     string                     `yaml:"context,omitempty" json:"context,omitempty"`
	VHost       string                     `yaml:"vhost,omitempty" json:"vhost,omitempty"`
	Provider    LLMProxyDeploymentProvider `yaml:"provider" json:"provider"`
	// AdditionalProviders are the providers besides Provider that the routing policy sends requests to.
	AdditionalProviders []LLMProxyDeploymentAdditionalProvider `yaml:"additionalProviders,omitempty" json:"additionalProviders,omitempty"`
	Resilience          *gwmodels.Resilience                   `yaml:"resilience,omitempty" json:"resilience,omitempty"`
	Policies            []gwmodels.LLMPolicy                   `yaml:"policies,omitempty" json:"policies,omitempty"`
	Security            *gwmodels.SecurityConfig               `yaml:"security,omitempty" json:"security,omitempty"`
}

// LLMProxyDeploymentProvider represents the provider configuration in the spec
type LLMProxyDeploymentProvider struct {
	ID   string                 `yaml:"id" json:"id"`
	Auth *gwmodels.UpstreamAuth `yaml:"auth,omitempty" json:"auth,omitempty"`
}

// LLMProxyDeploymentAdditionalProvider is an additional provider of a multi-provider proxy. id is the provider's
// handle, which the routing policy's targets name.
type LLMProxyDeploymentAdditionalProvider struct {
	ID          string                        `yaml:"id" json:"id"`
	Auth        *gwmodels.UpstreamAuth        `yaml:"auth,omitempty" json:"auth,omitempty"`
	Transformer *gwmodels.LLMProxyTransformer `yaml:"transformer,omitempty" json:"transformer,omitempty"`
}

// Routing policies an agent's multi-provider proxy is rendered with, and the operation they apply to.
const (
	modelRoundRobinPolicyName         = "model-round-robin"
	modelWeightedRoundRobinPolicyName = "model-weighted-round-robin"
	modelRoutingPolicyVersion         = "v1"
	modelRoutingPath                  = "/chat/completions"
)

// renderLLMProxyRouting renders a proxy's routing as the gateway's model routing policy, and its additional
// providers. A target on the primary provider names no provider: the policy then uses the primary.
func renderLLMProxyRouting(
	cfg gwmodels.LLMProxyConfig, primary *gwmodels.LLMProvider,
) ([]LLMProxyDeploymentAdditionalProvider, *gwmodels.LLMPolicy, error) {
	if cfg.Routing == nil {
		return nil, nil, nil
	}
	handles := make(map[string]string, len(cfg.AdditionalProviders))
	additional := make([]LLMProxyDeploymentAdditionalProvider, 0, len(cfg.AdditionalProviders))
	for _, ap := range cfg.AdditionalProviders {
		handles[ap.ProviderUUID] = ap.Handle
		additional = append(additional, LLMProxyDeploymentAdditionalProvider{
			ID: ap.Handle, Auth: ap.Auth, Transformer: ap.Transformer,
		})
	}
	weighted := cfg.Routing.Strategy == gwmodels.LLMRoutingStrategyWeighted
	models := make([]interface{}, 0, len(cfg.Routing.Targets))
	for _, t := range cfg.Routing.Targets {
		entry := map[string]interface{}{"model": t.Model}
		if t.ProviderUUID != primary.UUID.String() {
			handle, ok := handles[t.ProviderUUID]
			if !ok {
				return nil, nil, fmt.Errorf("routing target %q names provider %s, which is not one of the proxy's providers",
					t.Model, t.ProviderUUID)
			}
			entry["provider"] = handle
		}
		if weighted {
			weight := t.Weight
			if weight < 1 {
				weight = 1
			}
			entry["weight"] = weight
		}
		models = append(models, entry)
	}
	params := map[string]interface{}{"models": models}
	if cfg.Routing.SuspendDuration != nil {
		params["suspendDuration"] = *cfg.Routing.SuspendDuration
	}
	name := modelRoundRobinPolicyName
	if weighted {
		name = modelWeightedRoundRobinPolicyName
	}
	return additional, &gwmodels.LLMPolicy{
		Name:    name,
		Version: modelRoutingPolicyVersion,
		Paths:   []gwmodels.LLMPolicyPath{{Path: modelRoutingPath, Methods: []string{"POST"}, Params: params}},
	}, nil
}

// DeployForEnvironment deploys an agent's or monitor's proxy, whose per-environment record the caller has saved,
// on gateway, the environment's egress gateway the caller resolved. A render error is returned before anything is
// written.
func (s *LLMProxyDeploymentService) DeployForEnvironment(
	ctx context.Context, proxy *gwmodels.LLMProxy, ouID string, envUUID, gateway uuid.UUID,
) (*gwmodels.Deployment, error) {
	if err := s.requireEditable(ctx, ouID, proxy.UUID); err != nil {
		return nil, err
	}
	record := reconcile.Record{
		ArtifactRef:      proxyPlacement(proxy, proxy.Handle, ouID, gateway).ArtifactRef,
		EnvironmentUUID:  envUUID,
		RequestedGateway: &gateway,
	}
	var applied *reconcile.Applied
	err := s.tx(ctx, func(tx *gorm.DB) error {
		var err error
		applied, err = s.core.DeployRecord(ctx, tx, s.kind, record)
		return err
	})
	if err != nil {
		return nil, err
	}
	if applied.NoGateway {
		return nil, fmt.Errorf("gateway %s is no longer mapped to environment %s", gateway, envUUID)
	}
	return applied.Deployment, nil
}

// CurrentDeployment is the proxy's deployment the gateway is to serve; nil when none is.
func (s *LLMProxyDeploymentService) CurrentDeployment(
	ctx context.Context, proxy *gwmodels.LLMProxy, ouID string, gateway uuid.UUID,
) (*gwmodels.Deployment, error) {
	return s.deploymentRepo.GetPullable(ctx, ouID, proxy.UUID, gateway.String())
}

// Redeploy re-renders the proxy on gateway because an input outside it changed. An invalid configuration is
// returned before anything is written; a render that fails after the redeploy is queued is a
// reconcile.RenderFailedError, with the redeploy left to the worker. The new deployment is nil when the proxy isn't
// placed on gateway.
func (s *LLMProxyDeploymentService) Redeploy(
	ctx context.Context, proxy *gwmodels.LLMProxy, ouID string, gateway uuid.UUID, reason string,
) (*gwmodels.Deployment, error) {
	ref := proxyPlacement(proxy, proxy.Handle, ouID, gateway).ArtifactRef
	if _, err := s.kind.Render(ctx, ref); err != nil {
		return nil, err
	}
	if err := s.core.MarkStale(ctx, gwmodels.KindLLMProxy, ouID, proxy.UUID, []uuid.UUID{gateway}, reason); err != nil {
		return nil, err
	}
	return s.CurrentDeployment(ctx, proxy, ouID, gateway)
}

// RedeployEverywhere queues a re-render on every gateway the proxy is placed on and renders them inline. Failures
// are returned joined: a render failure is a reconcile.RenderFailedError, a DB write-back failure a plain error. A
// gateway that fails keeps what it was last sent and stays owed, and the worker retries it unless the render
// failed permanently.
func (s *LLMProxyDeploymentService) RedeployEverywhere(ctx context.Context, proxy *gwmodels.LLMProxy, ouID, reason string) error {
	return s.core.MarkStale(ctx, gwmodels.KindLLMProxy, ouID, proxy.UUID, nil, reason)
}

// proxyPlacement is the proxy's artifact on the gateway. handle is what the gateway stores the proxy under.
func proxyPlacement(proxy *gwmodels.LLMProxy, handle, ouID string, gatewayUUID uuid.UUID) gwmodels.Placement {
	return gwmodels.Placement{
		ArtifactRef: gwmodels.ArtifactRef{OUID: ouID, ArtifactUUID: proxy.UUID, Kind: gwmodels.KindLLMProxy, Handle: handle},
		GatewayUUID: gatewayUUID,
	}
}

func proxyVhost(proxy *gwmodels.LLMProxy) string {
	if proxy.Configuration.Vhost == nil {
		return ""
	}
	return *proxy.Configuration.Vhost
}

// UndeployLLMProxyDeployment undeploys a deployment
func (s *LLMProxyDeploymentService) UndeployLLMProxyDeployment(ctx context.Context, proxyID, deploymentID, gatewayID, ouID string) (*gwmodels.Deployment, error) {
	slog.Info("LLMProxyDeploymentService.UndeployLLMProxyDeployment: starting", "proxyID", proxyID,
		"deploymentID", deploymentID, "gatewayID", gatewayID, "ouID", ouID)

	// Get proxy
	slog.Info("LLMProxyDeploymentService.UndeployLLMProxyDeployment: getting proxy", "proxyID", proxyID, "ouID", ouID)
	proxy, err := s.proxyRepo.GetByIDCtx(ctx, proxyID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			slog.Warn("LLMProxyDeploymentService.UndeployLLMProxyDeployment: proxy not found", "proxyID", proxyID)
			return nil, gwerr.ErrLLMProxyNotFound
		}
		slog.Error("LLMProxyDeploymentService.UndeployLLMProxyDeployment: failed to get proxy", "proxyID", proxyID, "error", err)
		return nil, fmt.Errorf("failed to get proxy: %w", err)
	}
	if proxy == nil {
		slog.Warn("LLMProxyDeploymentService.UndeployLLMProxyDeployment: proxy not found", "proxyID", proxyID)
		return nil, gwerr.ErrLLMProxyNotFound
	}
	if err := s.requireEditable(ctx, ouID, proxy.UUID); err != nil {
		return nil, err
	}

	// Get deployment
	slog.Info("LLMProxyDeploymentService.UndeployLLMProxyDeployment: getting deployment", "proxyID", proxyID, "deploymentID", deploymentID)
	deployment, err := s.deploymentRepo.GetWithStateCtx(ctx, deploymentID, proxy.UUID.String(), ouID)
	if err != nil {
		slog.Error("LLMProxyDeploymentService.UndeployLLMProxyDeployment: failed to get deployment", "proxyID", proxyID, "deploymentID", deploymentID, "error", err)
		return nil, fmt.Errorf("failed to get deployment: %w", err)
	}
	if deployment == nil {
		slog.Warn("LLMProxyDeploymentService.UndeployLLMProxyDeployment: deployment not found", "proxyID", proxyID, "deploymentID", deploymentID)
		return nil, gwerr.ErrDeploymentNotFound
	}
	if deployment.GatewayUUID.String() != gatewayID {
		slog.Error("LLMProxyDeploymentService.UndeployLLMProxyDeployment: gateway ID mismatch", "proxyID", proxyID,
			"deploymentID", deploymentID, "expectedGatewayID", gatewayID, "actualGatewayID", deployment.GatewayUUID.String())
		return nil, gwerr.ErrGatewayIDMismatch
	}
	if deployment.Status == nil || *deployment.Status == gwmodels.DeploymentStatusArchived {
		slog.Warn("LLMProxyDeploymentService.UndeployLLMProxyDeployment: deployment not current", "proxyID", proxyID,
			"deploymentID", deploymentID, "status", deployment.Status)
		return nil, gwerr.ErrDeploymentNotActive
	}

	placement := proxyPlacement(proxy, proxyID, ouID, deployment.GatewayUUID)
	row, err := undeployAndRead(ctx, s.tx, s.core, s.deploymentRepo, placement)
	if errors.Is(err, gwerr.ErrDeploymentNotActive) {
		slog.Warn("LLMProxyDeploymentService.UndeployLLMProxyDeployment: deployment not active", "proxyID", proxyID,
			"deploymentID", deploymentID, "status", deployment.Status)
		return nil, err
	}
	if err != nil {
		slog.Error("LLMProxyDeploymentService.UndeployLLMProxyDeployment: failed to undeploy", "proxyID", proxyID, "deploymentID", deploymentID, "error", err)
		return nil, fmt.Errorf("failed to undeploy: %w", err)
	}

	deployment.SetStatusRow(row)
	deployment.UpdatedAt = &row.PerformedAt
	slog.Info("LLMProxyDeploymentService.UndeployLLMProxyDeployment: undeploy started", "proxyID", proxyID, "deploymentID", deploymentID)
	return deployment, nil
}

// RestoreLLMProxyDeployment restores a previous deployment
func (s *LLMProxyDeploymentService) RestoreLLMProxyDeployment(
	ctx context.Context, proxyID, deploymentID, gatewayID, ouID string,
) (*gwmodels.Deployment, error) {
	proxy, err := s.proxyByID(proxyID, ouID)
	if err != nil {
		return nil, err
	}
	if err := s.requireEditable(ctx, ouID, proxy.UUID); err != nil {
		return nil, err
	}

	deployment, err := getRestorableDeployment(s.deploymentRepo, deploymentID, proxy.UUID.String(), ouID)
	if err != nil {
		return nil, err
	}
	if deployment.GatewayUUID.String() != gatewayID {
		return nil, gwerr.ErrGatewayIDMismatch
	}

	// Once checked, the restore runs to the end whatever becomes of the request.
	ctx = context.WithoutCancel(ctx)
	placement := proxyPlacement(proxy, proxyID, ouID, deployment.GatewayUUID)
	current, err := s.deploymentRepo.GetStatusRecord(ctx, placement)
	if err != nil {
		return nil, fmt.Errorf("failed to get deployment status: %w", err)
	}
	if restoresItself(current, deployment.DeploymentID) {
		return nil, gwerr.ErrDeploymentAlreadyDeployed
	}

	row, err := restoreAndRead(ctx, s.tx, s.core, s.deploymentRepo, placement, deployment.DeploymentID)
	if err != nil {
		return nil, fmt.Errorf("failed to restore deployment: %w", err)
	}

	deployment.SetStatusRow(row)
	deployment.UpdatedAt = &row.PerformedAt
	return deployment, nil
}

// ValidatePlacement refuses a gateway list that cannot be applied, before anything changes: an invalid or unknown
// gateway, or two gateways of one environment in the final set. proxyHandle is empty for a proxy that does not exist
// yet. It returns the parsed, de-duplicated list.
func (s *LLMProxyDeploymentService) ValidatePlacement(
	ctx context.Context, proxyHandle, ouID string, gatewayIDs []string,
) ([]uuid.UUID, error) {
	want := make(map[uuid.UUID]bool, len(gatewayIDs))
	order := make([]uuid.UUID, 0, len(gatewayIDs))
	for _, id := range gatewayIDs {
		gatewayUUID, err := uuid.Parse(id)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid gateway UUID %q", httpx.ErrInvalidInput, id)
		}
		if !want[gatewayUUID] {
			want[gatewayUUID] = true
			order = append(order, gatewayUUID)
		}
	}

	var current []string
	if proxyHandle != "" {
		proxy, err := s.proxyByID(proxyHandle, ouID)
		if err != nil {
			return nil, err
		}
		if current, err = s.deploymentRepo.PlacedGateways(ctx, ouID, proxy.UUID); err != nil {
			return nil, fmt.Errorf("failed to list the gateways the proxy is placed on: %w", err)
		}
	}
	placed := make(map[uuid.UUID]bool, len(current))
	// The final set is what the environment rule judges: a gateway being replaced does not count against its successor.
	retained := make([]string, 0, len(current))
	for _, id := range current {
		if gatewayUUID, err := uuid.Parse(id); err == nil {
			placed[gatewayUUID] = true
			if want[gatewayUUID] {
				retained = append(retained, id)
			}
		}
	}

	for _, gatewayUUID := range order {
		if placed[gatewayUUID] {
			continue
		}
		gateway, err := normalizeGatewayLookup(s.gatewayRepo.GetByUUID(gatewayUUID.String()))
		if err != nil && !errors.Is(err, gwerr.ErrGatewayNotFound) {
			return nil, err
		}
		if gateway == nil || gateway.OUID != ouID {
			return nil, fmt.Errorf("%w: gateway %s not found", httpx.ErrInvalidInput, gatewayUUID)
		}
		if err := validateEgressPlacement(s.gatewayRepo, gateway, retained); err != nil {
			if errors.Is(err, errInvalidEgressGateway) || errors.Is(err, errPlacementFixed) {
				return nil, fmt.Errorf("%w: %w", httpx.ErrInvalidInput, err)
			}
			return nil, err
		}
		retained = append(retained, gatewayUUID.String())
	}
	// Gateways that are already placed were skipped above, so two of them in one environment (what a failed move can
	// leave behind) would pass. A request that names only one of them stays valid, which is how the placement is repaired.
	if err := s.refuseSharedEnvironment(order, placed); err != nil {
		return nil, err
	}
	return order, nil
}

// refuseSharedEnvironment refuses two of the already placed gateways in the final set that share an environment.
func (s *LLMProxyDeploymentService) refuseSharedEnvironment(final []uuid.UUID, placed map[uuid.UUID]bool) error {
	byEnvironment := make(map[uuid.UUID]uuid.UUID)
	for _, gatewayUUID := range final {
		if !placed[gatewayUUID] {
			continue
		}
		mappings, err := s.gatewayRepo.GetEnvironmentMappingsByGatewayID(gatewayUUID.String())
		if err != nil {
			return fmt.Errorf("failed to list environments for gateway %s: %w", gatewayUUID, err)
		}
		for _, m := range mappings {
			if other, clash := byEnvironment[m.EnvironmentUUID]; clash && other != gatewayUUID {
				return fmt.Errorf("%w: %w: gateways %q and %q belong to the same environment; a proxy is placed on one gateway per environment",
					httpx.ErrInvalidInput, errPlacementFixed,
					gatewayLabel(s.gatewayRepo, other.String()), gatewayLabel(s.gatewayRepo, gatewayUUID.String()))
			}
			byEnvironment[m.EnvironmentUUID] = gatewayUUID
		}
	}
	return nil
}

// SyncPlacement places the proxy on exactly gatewayIDs: it deploys to those it is not on and undeploys from the rest.
// The list is validated first, so an unusable one changes nothing. A gateway that then rejects the deploy or undeploy
// is reported in the results; the old placement is kept when any deploy failed, so a replacement cannot leave the
// proxy on no gateway.
func (s *LLMProxyDeploymentService) SyncPlacement(
	ctx context.Context, proxyID, ouID string, gatewayIDs []string,
) (deployed, undeployed []gwmodels.GatewayDeploymentResult, err error) {
	// The guard may clean up in its own transaction and decides what the placement below means, so it goes first.
	guarded, err := s.proxyByIDCtx(ctx, proxyID, ouID)
	if err != nil {
		return nil, nil, err
	}
	if err := s.requireEditable(ctx, ouID, guarded.UUID); err != nil {
		return nil, nil, err
	}
	defer s.lockPlacement(ouID, proxyID)()
	order, err := s.ValidatePlacement(ctx, proxyID, ouID, gatewayIDs)
	if err != nil {
		return nil, nil, err
	}
	proxy, err := s.proxyByID(proxyID, ouID)
	if err != nil {
		return nil, nil, err
	}
	current, err := s.deploymentRepo.PlacedGateways(ctx, ouID, proxy.UUID)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list the gateways the proxy is placed on: %w", err)
	}
	want := make(map[uuid.UUID]bool, len(order))
	for _, gatewayUUID := range order {
		want[gatewayUUID] = true
	}
	placed := make(map[uuid.UUID]bool, len(current))
	for _, id := range current {
		if gatewayUUID, err := uuid.Parse(id); err == nil {
			placed[gatewayUUID] = true
		}
	}

	deployFailed := false
	for _, gatewayUUID := range order {
		if placed[gatewayUUID] {
			continue
		}
		result := gwmodels.GatewayDeploymentResult{GatewayID: gatewayUUID.String(), Success: false, Error: "", Placed: false}
		err := s.tx(ctx, func(tx *gorm.DB) error {
			_, err := s.core.Deploy(ctx, tx, proxyPlacement(proxy, proxy.Handle, ouID, gatewayUUID))
			return err
		})
		if err != nil {
			logger.GetLogger(ctx).Error("LLMProxyDeploymentService.SyncPlacement: deploy failed", "ouID", ouID, "proxyID", proxyID, "gatewayID", gatewayUUID, "error", err)
			result.Error = placementDeployFailed
			deployFailed = true
		} else {
			result.Success, result.Placed = true, true
		}
		deployed = append(deployed, result)
	}
	if deployFailed {
		// The old placement stays, so a replacement cannot leave the proxy on no gateway. Say so for each gateway the
		// request meant to remove, or the caller sees only the failed deploy and thinks the removals happened.
		for _, id := range current {
			if gatewayUUID, err := uuid.Parse(id); err == nil && !want[gatewayUUID] {
				undeployed = append(undeployed, gwmodels.GatewayDeploymentResult{
					GatewayID: id, Success: false, Error: placementRemovalSkipped, Placed: true,
				})
			}
		}
		return deployed, undeployed, nil
	}

	for _, id := range current {
		gatewayUUID, err := uuid.Parse(id)
		if err != nil || want[gatewayUUID] {
			continue
		}
		result := gwmodels.GatewayDeploymentResult{GatewayID: id, Success: false, Error: "", Placed: false}
		err = s.tx(ctx, func(tx *gorm.DB) error {
			return s.core.Undeploy(ctx, tx, proxyPlacement(proxy, proxy.Handle, ouID, gatewayUUID))
		})
		if err != nil {
			logger.GetLogger(ctx).Error("LLMProxyDeploymentService.SyncPlacement: undeploy failed", "ouID", ouID, "proxyID", proxyID, "gatewayID", id, "error", err)
			result.Error = placementUndeployFailed
		} else {
			result.Success = true
		}
		undeployed = append(undeployed, result)
	}
	return deployed, undeployed, nil
}

// PlacedGateways returns the gateways the artifact (a provider or a proxy) is placed on, whatever their status.
func (s *LLMProxyDeploymentService) PlacedGateways(ctx context.Context, ouID string, artifactUUID uuid.UUID) ([]string, error) {
	return s.deploymentRepo.PlacedGateways(ctx, ouID, artifactUUID)
}

// PlacedGatewaysOfProxy returns the gateways the proxy is placed on, whatever their status.
func (s *LLMProxyDeploymentService) PlacedGatewaysOfProxy(ctx context.Context, proxyHandle, ouID string) ([]string, error) {
	proxy, err := s.proxyByID(proxyHandle, ouID)
	if err != nil {
		return nil, err
	}
	return s.deploymentRepo.PlacedGateways(ctx, ouID, proxy.UUID)
}

// UndeployEverywhere undeploys the proxy from every gateway it is placed on, whatever the placement's status, in one
// transaction. gwerr.ErrLLMProxyNotFound when the proxy is gone.
func (s *LLMProxyDeploymentService) UndeployEverywhere(ctx context.Context, proxyHandle, ouID string) error {
	proxy, err := s.proxyByID(proxyHandle, ouID)
	if err != nil {
		return err
	}
	return s.tx(ctx, func(tx *gorm.DB) error {
		gateways, err := s.deploymentRepo.WithTx(tx).PlacedGateways(ctx, ouID, proxy.UUID)
		if err != nil {
			return err
		}
		for _, gatewayID := range gateways {
			gatewayUUID, err := uuid.Parse(gatewayID)
			if err != nil {
				return fmt.Errorf("invalid gateway UUID %q: %w", gatewayID, err)
			}
			if err := s.core.Undeploy(ctx, tx, proxyPlacement(proxy, proxy.Handle, ouID, gatewayUUID)); err != nil {
				return fmt.Errorf("failed to undeploy from gateway %s: %w", gatewayID, err)
			}
		}
		return nil
	})
}

// RequireUserManaged refuses a proxy AMS created for an agent's LLM configuration or a monitor. The public routes
// call it; AMS's own lifecycle calls the service functions behind them directly. A missing proxy passes, so the
// caller reports it as it would anyway.
func (s *LLMProxyDeploymentService) RequireUserManaged(ctx context.Context, proxyHandle, ouID string) error {
	owned, err := s.proxyRepo.IsAgentOrMonitorProxy(ctx, proxyHandle, ouID)
	if err != nil {
		return fmt.Errorf("check LLM proxy ownership: %w", err)
	}
	if owned {
		return gwerr.ErrLLMProxyManagedByAMS
	}
	return nil
}

// proxyByID is the proxy with the id or handle; gwerr.ErrLLMProxyNotFound when there is none.
// proxyByIDCtx is proxyByID with the request context.
func (s *LLMProxyDeploymentService) proxyByIDCtx(ctx context.Context, proxyID, ouID string) (*gwmodels.LLMProxy, error) {
	proxy, err := s.proxyRepo.GetByIDCtx(ctx, proxyID, ouID)
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && proxy == nil) {
		return nil, gwerr.ErrLLMProxyNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get proxy: %w", err)
	}
	return proxy, nil
}

func (s *LLMProxyDeploymentService) proxyByID(proxyID, ouID string) (*gwmodels.LLMProxy, error) {
	proxy, err := s.proxyRepo.GetByID(proxyID, ouID)
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && proxy == nil) {
		return nil, gwerr.ErrLLMProxyNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get proxy: %w", err)
	}
	return proxy, nil
}

// GetLLMProxyDeployments retrieves all deployments for a proxy
func (s *LLMProxyDeploymentService) GetLLMProxyDeployments(proxyID, ouID string, gatewayID *string, status *string) ([]*gwmodels.Deployment, error) {
	// Get proxy
	proxy, err := s.proxyRepo.GetByID(proxyID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gwerr.ErrLLMProxyNotFound
		}
		return nil, fmt.Errorf("failed to get proxy: %w", err)
	}
	if proxy == nil {
		return nil, gwerr.ErrLLMProxyNotFound
	}

	if status != nil && !gwmodels.IsDeploymentStatusFilter(*status) {
		return nil, gwerr.ErrInvalidDeploymentStatus
	}

	// Get deployments
	deployments, err := s.deploymentRepo.GetDeploymentsWithState(proxy.UUID.String(), ouID, gatewayID, status, maxDeploymentsPerAPI)
	if err != nil {
		return nil, fmt.Errorf("failed to get deployments: %w", err)
	}

	return deployments, nil
}

// DeleteLLMProxyDeployment deletes a deployment
func (s *LLMProxyDeploymentService) DeleteLLMProxyDeployment(proxyID, deploymentID, ouID string) error {
	// Get proxy
	proxy, err := s.proxyRepo.GetByID(proxyID, ouID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return gwerr.ErrLLMProxyNotFound
		}
		return fmt.Errorf("failed to get proxy: %w", err)
	}
	if proxy == nil {
		return gwerr.ErrLLMProxyNotFound
	}

	// Get deployment
	deployment, err := s.deploymentRepo.GetWithState(deploymentID, proxy.UUID.String(), ouID)
	if err != nil {
		return fmt.Errorf("failed to get deployment: %w", err)
	}
	if deployment == nil {
		return gwerr.ErrDeploymentNotFound
	}
	// The gateway is to serve the current deployment, or may still hold it; deleting it would drop its status row
	// and orphan it there.
	if deployment.Current() {
		return gwerr.ErrDeploymentIsDeployed
	}

	// Delete deployment
	if err := s.deploymentRepo.Delete(deploymentID, proxy.UUID.String(), ouID); err != nil {
		return fmt.Errorf("failed to delete deployment: %w", err)
	}

	return nil
}

// generateLLMProxyDeploymentYAML generates deployment YAML for an LLM proxy
func (s *LLMProxyDeploymentService) generateLLMProxyDeploymentYAML(ctx context.Context, proxy *gwmodels.LLMProxy, ouID string) (string, error) {
	if proxy == nil {
		return "", errors.New("proxy is required")
	}
	if proxy.Configuration.Provider == "" {
		return "", httpx.ErrInvalidInput
	}

	// Get provider to validate it exists
	provider, err := s.providerRepo.GetByUUID(ctx, proxy.Configuration.Provider, ouID)
	if err != nil {
		return "", fmt.Errorf("failed to get provider: %w", err)
	}
	annotations, err := proxyAnnotations(ctx, s.projectName, ouID, proxy)
	if err != nil {
		return "", err
	}
	return renderLLMProxy(proxy, provider, annotations)
}

// Annotations naming an LLM proxy's project and, for an agent's hidden proxy, its agent, which the gateway's budget policy
// matches consumers by. Every LLM proxy with a project is stamped with its project's handle when it is rendered.
const (
	AnnotationProjectID = "gateway.api-platform.wso2.com/project-id"
	AnnotationAgentID   = "gateway.choreolabs.com/agent-id"
)

// ProjectNamer returns the handle of an organization's project, the name the gateway's budget policy matches
// project filters on.
type ProjectNamer func(ctx context.Context, orgID, projectID string) (string, error)

// NewProjectNamer names projects through the core.
func NewProjectNamer(core modkit.CoreAPI) ProjectNamer {
	return func(ctx context.Context, orgID, projectID string) (string, error) {
		p, err := core.GetProject(ctx, orgID, projectID)
		if err != nil {
			return "", err
		}
		return p.Name, nil
	}
}

// proxyAnnotations returns the annotations a proxy is rendered with: its own, plus the project-id of the proxy's
// project unless it already carries one (an agent's proxy names its project and agent). It returns a copy, never
// the stored map. A proxy without a project, or whose project no longer exists, is rendered without the stamp;
// any other lookup error is returned.
func proxyAnnotations(ctx context.Context, name ProjectNamer, orgID string, proxy *gwmodels.LLMProxy) (map[string]string, error) {
	own := proxy.Configuration.Annotations
	if proxy.ProjectUUID == uuid.Nil || name == nil || own[AnnotationProjectID] != "" {
		return own, nil
	}
	handle, err := name(ctx, orgID, proxy.ProjectUUID.String())
	if errors.Is(err, modkit.ErrNotFound) {
		slog.Warn("LLM proxy project not found; rendering the proxy without a project annotation",
			"proxy", proxy.Handle, "projectID", proxy.ProjectUUID)
		return own, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to resolve the project of LLM proxy %q: %w", proxy.Handle, err)
	}
	if handle == "" {
		return own, nil
	}
	out := make(map[string]string, len(own)+1)
	for k, v := range own {
		out[k] = v
	}
	out[AnnotationProjectID] = handle
	return out, nil
}

// renderLLMProxy renders an LLM proxy's deployment; annotations, when given, are set on
// its metadata.
func renderLLMProxy(proxy *gwmodels.LLMProxy, provider *gwmodels.LLMProvider, annotations map[string]string) (string, error) {
	if provider == nil {
		return "", gwerr.ErrLLMProviderNotFound
	}

	// Set default context if not provided
	contextValue := "/"
	if proxy.Configuration.Context != nil && *proxy.Configuration.Context != "" {
		contextValue = *proxy.Configuration.Context
	}

	vhostValue := ""
	if proxy.Configuration.Vhost != nil {
		vhostValue = *proxy.Configuration.Vhost
	}

	// Initialize policies slice
	policies := make([]gwmodels.LLMPolicy, 0, len(proxy.Configuration.Policies))

	// Transform security config to policy if enabled
	security := proxy.Configuration.Security
	if security != nil && isBoolTrue(security.Enabled) {
		if security.APIKey != nil && isBoolTrue(security.APIKey.Enabled) {
			key := strings.TrimSpace(security.APIKey.Key)
			if key == "" {
				return "", fmt.Errorf("invalid api key security configuration: key is required")
			}

			in := strings.ToLower(strings.TrimSpace(security.APIKey.In))
			if in != "header" && in != "query" {
				return "", fmt.Errorf("invalid api key security configuration: in must be 'header' or 'query', got %q", security.APIKey.In)
			}

			// Add API key auth as a policy
			addOrAppendPolicyPath(&policies, apiKeyAuthPolicyName, apiKeyAuthPolicyVersion, gwmodels.LLMPolicyPath{
				Path:    "/*",
				Methods: []string{"*"},
				Params: map[string]interface{}{
					"key": key,
					"in":  in,
				},
			})
		}
	}

	// Process and normalize policies
	for _, p := range proxy.Configuration.Policies {
		// Deep copy paths
		paths := make([]gwmodels.LLMPolicyPath, 0, len(p.Paths))
		for _, pp := range p.Paths {
			paths = append(paths, gwmodels.LLMPolicyPath{
				Path:    pp.Path,
				Methods: pp.Methods,
				Params:  pp.Params,
			})
		}
		// Add policy with normalized version
		policies = append(policies, gwmodels.LLMPolicy{
			Name:    p.Name,
			Version: normalizePolicyVersionToMajor(p.Version),
			Paths:   paths,
		})
	}

	additional, routingPolicy, err := renderLLMProxyRouting(proxy.Configuration, provider)
	if err != nil {
		return "", err
	}
	if routingPolicy != nil {
		policies = append(policies, *routingPolicy)
	}

	// Build provider reference
	providerRef := LLMProxyDeploymentProvider{
		ID: provider.Configuration.Handle,
	}

	// Add upstream auth if configured
	if proxy.Configuration.UpstreamAuth != nil {
		providerRef.Auth = proxy.Configuration.UpstreamAuth
	}

	// Build deployment YAML
	deploymentYAML := LLMProxyDeploymentYAML{
		ApiVersion: apiVersionLLMProxy,
		Kind:       kindLLMProxy,
		Metadata: DeploymentMetadata{
			Name:        proxy.Handle, // Use handle (artifact identifier) for metadata.name
			Annotations: annotations,
		},
		Spec: LLMProxyDeploymentSpec{
			DisplayName:         proxy.Configuration.Name,
			Version:             proxy.Configuration.Version,
			Context:             contextValue,
			VHost:               vhostValue,
			Provider:            providerRef,
			AdditionalProviders: additional,
			Resilience:          proxy.Configuration.Resilience,
			Policies:            policies,
		},
	}

	// Marshal to YAML
	yamlBytes, err := yaml.Marshal(deploymentYAML)
	if err != nil {
		return "", fmt.Errorf("failed to marshal to YAML: %w", err)
	}

	return string(yamlBytes), nil
}
