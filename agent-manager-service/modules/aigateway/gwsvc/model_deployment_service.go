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
	"slices"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// invalidModel is a 400 for a Model or model endpoint gateway config.
func invalidModel(format string, args ...interface{}) error {
	return fmt.Errorf("%w: %s", httpx.ErrInvalidInput, fmt.Sprintf(format, args...))
}

func modelPlacement(m *gwmodels.Model, ouID string, gateway uuid.UUID) gwmodels.Placement {
	return gwmodels.Placement{
		ArtifactRef: gwmodels.ArtifactRef{OUID: ouID, ArtifactUUID: m.UUID, Kind: gwmodels.KindModel, Handle: m.Handle()},
		GatewayUUID: gateway,
	}
}

func endpointPlacement(e *gwmodels.ModelEndpoint, ouID string, gateway uuid.UUID) gwmodels.Placement {
	return gwmodels.Placement{
		ArtifactRef: gwmodels.ArtifactRef{OUID: ouID, ArtifactUUID: e.UUID, Kind: gwmodels.KindModelEndpoint, Handle: e.Handle()},
		GatewayUUID: gateway,
	}
}

// ModelDeploymentService places Models and model endpoints on egress gateways.
type ModelDeploymentService struct {
	repo           *gwrepo.ModelRepo
	deploymentRepo gwrepo.DeploymentRepository
	gatewayRepo    gwrepo.GatewayRepository
	tx             TxRunner
	core           *reconcile.Core
	// targetKeys, when set, issues the credentials of targets on secured provider routes before a deploy.
	targetKeys *ModelTargetKeys
	// boundOn reports the agent configurations that reach a Model on a gateway; nil when there are none to check.
	boundOn func(ctx context.Context, ouID string, modelID uuid.UUID, gatewayID string) ([]gwerr.BoundAgentUse, error)
}

// NewModelDeploymentService creates the Model deployment service.
func NewModelDeploymentService(
	repo *gwrepo.ModelRepo, deploymentRepo gwrepo.DeploymentRepository, gatewayRepo gwrepo.GatewayRepository,
	tx TxRunner, core *reconcile.Core,
) *ModelDeploymentService {
	return &ModelDeploymentService{repo: repo, deploymentRepo: deploymentRepo, gatewayRepo: gatewayRepo, tx: tx, core: core}
}

// SetTargetKeys sets the keeper of the Models' provider credentials.
func (s *ModelDeploymentService) SetTargetKeys(k *ModelTargetKeys) { s.targetKeys = k }

// SetBindingCheck sets the lookup of the agents bound to a Model on a gateway.
func (s *ModelDeploymentService) SetBindingCheck(fn func(ctx context.Context, ouID string, modelID uuid.UUID, gatewayID string) ([]gwerr.BoundAgentUse, error)) {
	s.boundOn = fn
}

// gatewayLabel is a gateway's name for a message, or its id when it can't be read.
func (s *ModelDeploymentService) gatewayLabel(id string) string {
	if g, err := s.gatewayRepo.GetByUUID(id); err == nil && g != nil && g.Name != "" {
		return g.Name
	}
	return id
}

// refuseBoundRemoval refuses taking a Model off gateways that agents reach it on: their binding, URL and key are tied
// to that gateway. It runs before anything changes.
func (s *ModelDeploymentService) refuseBoundRemoval(ctx context.Context, ouID string, modelID uuid.UUID, current []string, gateways []*gwmodels.Gateway) error {
	if s.boundOn == nil {
		return nil
	}
	keep := map[string]bool{}
	for _, g := range gateways {
		keep[g.UUID.String()] = true
	}
	for _, id := range current {
		if keep[id] {
			continue
		}
		agents, err := s.boundOn(ctx, ouID, modelID, id)
		if err != nil {
			return err
		}
		if len(agents) > 0 {
			change := "taking it off gateway " + s.gatewayLabel(id)
			if len(gateways) == 0 {
				change = "undeploying it from gateway " + s.gatewayLabel(id)
			}
			return &gwerr.BoundAgentsError{Err: gwerr.ErrModelInUse, Change: change, Uses: agents, NoForce: true}
		}
	}
	return nil
}

// PlacementResult is how placing an artifact on one gateway went.
type PlacementResult struct {
	GatewayID string
	// Placed is true when the gateway was newly added, false when the artifact was already there and was
	// redeployed, or was removed.
	Placed  bool
	Removed bool
	Err     error
}

// placementGateway resolves a gateway that may host an egress artifact.
func (s *ModelDeploymentService) placementGateway(ref string) (*gwmodels.Gateway, error) {
	if _, err := uuid.Parse(ref); err != nil {
		return nil, invalidModel("gateways: %q is not a gateway UUID", ref)
	}
	gateway, err := s.gatewayRepo.GetByUUID(ref)
	if err != nil || gateway == nil {
		return nil, fmt.Errorf("%w: %s", gwerr.ErrGatewayNotFound, ref)
	}
	return gateway, nil
}

// checkGateways validates a requested placement before anything changes: every gateway must exist in the org and
// be egress-capable, and the artifact keeps one gateway per environment. As for LLM providers, the gateway is fixed
// while the artifact is placed in that environment: current (where it is placed now) counts, so moving it to
// another gateway of the same environment takes an undeploy first.
func (s *ModelDeploymentService) checkGateways(ouID string, requested, current []string) ([]*gwmodels.Gateway, error) {
	out := make([]*gwmodels.Gateway, 0, len(requested))
	seen := map[string]bool{}
	accepted := append([]string{}, current...)
	for _, ref := range requested {
		if seen[ref] {
			continue
		}
		seen[ref] = true
		gateway, err := s.placementGateway(ref)
		if err != nil {
			return nil, err
		}
		if gateway.OUID != ouID {
			return nil, fmt.Errorf("%w: %s", gwerr.ErrGatewayNotFound, ref)
		}
		if err := validateEgressPlacement(s.gatewayRepo, gateway, accepted); err != nil {
			if held := s.sameEnvironmentGateway(gateway, current); held != "" {
				err = refinedError{kind: errPlacementFixed, msg: fmt.Sprintf(
					"already deployed on gateway %s, in the same environment as gateway %s; "+
						"undeploy it from %s first, then deploy it to %s", held, gateway.Name, held, gateway.Name)}
			}
			return nil, placementError(err)
		}
		if !slices.Contains(accepted, gateway.UUID.String()) {
			accepted = append(accepted, gateway.UUID.String())
		}
		out = append(out, gateway)
	}
	return out, nil
}

// sameEnvironmentGateway is the name of the gateway in current, other than gateway, that shares an environment with
// it; empty when none does or the mappings can't be read (the caller then reports the plain error).
func (s *ModelDeploymentService) sameEnvironmentGateway(gateway *gwmodels.Gateway, current []string) string {
	target, err := s.gatewayRepo.GetEnvironmentMappingsByGatewayID(gateway.UUID.String())
	if err != nil {
		return ""
	}
	envs := make(map[uuid.UUID]bool, len(target))
	for _, m := range target {
		envs[m.EnvironmentUUID] = true
	}
	for _, id := range current {
		if id == gateway.UUID.String() {
			continue
		}
		mappings, err := s.gatewayRepo.GetEnvironmentMappingsByGatewayID(id)
		if err != nil {
			continue
		}
		for _, m := range mappings {
			if envs[m.EnvironmentUUID] {
				return s.gatewayLabel(id)
			}
		}
	}
	return ""
}

// placementError makes a gateway-selection failure a 409 that names its cause.
func placementError(err error) error {
	if errors.Is(err, errInvalidEgressGateway) || errors.Is(err, errPlacementFixed) {
		return fmt.Errorf("%w: %w", httpx.ErrConflict, err)
	}
	return err
}

func (s *ModelDeploymentService) placedOn(ctx context.Context, ouID string, artifact uuid.UUID, gateway string) (bool, error) {
	gateways, err := s.deploymentRepo.PlacedGateways(ctx, ouID, artifact)
	if err != nil {
		return false, fmt.Errorf("failed to list placed gateways: %w", err)
	}
	return slices.Contains(gateways, gateway), nil
}

// PlacedGateways are the gateways the artifact is placed on.
func (s *ModelDeploymentService) PlacedGateways(ctx context.Context, ouID string, artifact uuid.UUID) ([]string, error) {
	return s.deploymentRepo.PlacedGateways(ctx, ouID, artifact)
}

// PlaceModel puts a Model on exactly the requested gateways: it deploys to each of them (a redeploy where it is
// already placed) and undeploys from the rest. The request is checked as a whole first, so a bad gateway changes
// nothing. Prerequisite failures on one gateway (a provider or endpoint missing there, a closed provider route)
// are returned for that gateway and stop the whole call when no gateway could be placed.
func (s *ModelDeploymentService) PlaceModel(ctx context.Context, ouID string, modelID uuid.UUID, requested []string) ([]PlacementResult, error) {
	m, err := s.repo.GetModel(ctx, ouID, modelID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, gwerr.ErrModelNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get model: %w", err)
	}
	current, err := s.deploymentRepo.PlacedGateways(ctx, ouID, m.UUID)
	if err != nil {
		return nil, fmt.Errorf("failed to list placed gateways: %w", err)
	}
	gateways, err := s.checkGateways(ouID, requested, current)
	if err != nil {
		return nil, err
	}
	if len(gateways) > 0 && !m.HasGatewayConfig() {
		return nil, invalidModel("save the Model's gateway config before deploying it")
	}
	if err := s.refuseBoundRemoval(ctx, ouID, m.UUID, current, gateways); err != nil {
		return nil, err
	}
	retry, err := s.failedRemovals(ctx, ouID, m.UUID)
	if err != nil {
		return nil, err
	}
	results, err := s.place(ctx, current, retry, gateways,
		func(g *gwmodels.Gateway) error { return s.deployModelOn(ctx, ouID, m, g) },
		func(g uuid.UUID) error { return s.undeployFrom(ctx, modelPlacement(m, ouID, g)) })
	if slices.ContainsFunc(results, func(r PlacementResult) bool { return r.Removed && r.Err == nil }) {
		// The Model's removal is committed; a Models-only provider left behind is taken off with the next settle.
		if serr := s.SettleModelsOnlyProviders(ctx, ouID, m.ProviderIDs()); serr != nil {
			slog.Warn("Failed to take Models-only providers off the gateways the Model left",
				"model", m.Handle(), "error", serr)
		}
	}
	return results, err
}

// PlaceModelEndpoint puts an endpoint on exactly the requested gateways. Removing it from a gateway is refused while
// a Model placed there is served on it.
func (s *ModelDeploymentService) PlaceModelEndpoint(ctx context.Context, ouID string, e *gwmodels.ModelEndpoint, requested []string) ([]PlacementResult, error) {
	if e.Reserved() {
		return nil, gwerr.ErrModelEndpointReserved
	}
	current, err := s.deploymentRepo.PlacedGateways(ctx, ouID, e.UUID)
	if err != nil {
		return nil, fmt.Errorf("failed to list placed gateways: %w", err)
	}
	gateways, err := s.checkGateways(ouID, requested, current)
	if err != nil {
		return nil, err
	}
	if len(gateways) > 0 && !e.HasGatewayConfig() {
		return nil, invalidModel("save the model endpoint's gateway config before deploying it")
	}
	retry, err := s.failedRemovals(ctx, ouID, e.UUID)
	if err != nil {
		return nil, err
	}
	return s.place(ctx, current, retry, gateways,
		func(g *gwmodels.Gateway) error {
			return s.tx(ctx, func(tx *gorm.DB) error {
				_, err := s.core.Deploy(ctx, tx, endpointPlacement(e, ouID, g.UUID))
				return err
			})
		},
		func(g uuid.UUID) error {
			if err := s.endpointFreeOn(ctx, ouID, e, g.String()); err != nil {
				return err
			}
			return s.undeployFrom(ctx, endpointPlacement(e, ouID, g))
		})
}

// failedRemovals are the gateways that refused the artifact's last undeploy: a placement that leaves them out sends
// the undeploy again.
func (s *ModelDeploymentService) failedRemovals(ctx context.Context, ouID string, artifact uuid.UUID) ([]string, error) {
	records, err := s.deploymentRepo.StatusRecords(ctx, ouID, artifact)
	if err != nil {
		return nil, fmt.Errorf("failed to read the placement: %w", err)
	}
	var out []string
	for _, r := range records {
		if r.StatusDesired == gwmodels.DeploymentStatusUndeployed && r.Status == gwmodels.DeploymentStatusFailed {
			out = append(out, r.GatewayUUID.String())
		}
	}
	return out, nil
}

// place runs the deploys and undeploys of a placement change: it undeploys from the current gateways it leaves, and
// from the retry gateways whose last undeploy failed. A caller error (4xx) on every requested gateway is returned
// as the call's error; otherwise per-gateway failures are reported in the results.
func (s *ModelDeploymentService) place(
	ctx context.Context, current, retry []string, gateways []*gwmodels.Gateway,
	deploy func(*gwmodels.Gateway) error, undeploy func(uuid.UUID) error,
) ([]PlacementResult, error) {
	wanted := map[string]bool{}
	was := map[string]bool{}
	for _, g := range current {
		was[g] = true
	}
	var results []PlacementResult
	var firstErr error
	failed := 0
	for _, g := range gateways {
		id := g.UUID.String()
		wanted[id] = true
		err := deploy(g)
		results = append(results, PlacementResult{GatewayID: id, Placed: !was[id], Err: err})
		if err != nil {
			failed++
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	if len(gateways) > 0 && failed == len(gateways) {
		return results, firstErr
	}
	leaving := slices.Clone(current)
	for _, id := range retry {
		if !was[id] {
			leaving = append(leaving, id)
		}
	}
	for _, id := range leaving {
		if wanted[id] {
			continue
		}
		gid, err := uuid.Parse(id)
		if err != nil {
			continue
		}
		err = undeploy(gid)
		results = append(results, PlacementResult{GatewayID: id, Removed: true, Err: err})
		if err != nil && len(gateways) == 0 && firstErr == nil {
			firstErr = err
		}
	}
	if len(gateways) == 0 && firstErr != nil {
		return results, firstErr
	}
	return results, nil
}

// CheckModelOnGateways checks, without changing anything, that a Model with these endpoints and target providers
// can still be served where it is placed: on each of those gateways, its endpoints and routed providers must be
// there and no routed provider's route may be closed. The core asks before it saves a Model change.
func (s *ModelDeploymentService) CheckModelOnGateways(ctx context.Context, ouID string, modelID uuid.UUID, endpoints []string, providerIDs []uuid.UUID) error {
	current, err := s.deploymentRepo.PlacedGateways(ctx, ouID, modelID)
	if err != nil {
		return fmt.Errorf("failed to list placed gateways: %w", err)
	}
	for _, id := range current {
		g, err := s.gatewayRepo.GetByUUID(id)
		if err != nil || g == nil {
			continue
		}
		if _, err := s.prerequisites(ctx, ouID, endpoints, providerIDs, g); err != nil {
			return err
		}
	}
	return nil
}

// prerequisites checks that a Model's endpoints and routed providers are on the gateway and that no routed
// provider's route lets nothing through. It returns the providers, for the deploy.
func (s *ModelDeploymentService) prerequisites(
	ctx context.Context, ouID string, endpoints []string, providerIDs []uuid.UUID, gateway *gwmodels.Gateway,
) (map[uuid.UUID]gwmodels.ModelProviderRef, error) {
	gw := gateway.UUID.String()
	for _, handle := range endpoints {
		if handle == gwmodels.DefaultModelEndpointHandle {
			continue
		}
		e, err := s.repo.GetEndpointByHandle(ctx, ouID, handle)
		if err != nil {
			return nil, fmt.Errorf("failed to get endpoint %s: %w", handle, err)
		}
		ok, err := s.placedOn(ctx, ouID, e.UUID, gw)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("%w: endpoint %s is not deployed on gateway %s; deploy it there first",
				gwerr.ErrModelNotOnGateway, handle, gateway.Name)
		}
	}
	providers, err := s.repo.Providers(ctx, ouID, providerIDs)
	if err != nil {
		return nil, err
	}
	var missing, closed, unconfigured []string
	for _, id := range providerIDs {
		p, ok := providers[id]
		if !ok {
			missing = append(missing, id.String())
			continue
		}
		if p.RouteClosed {
			closed = append(closed, p.Handle)
		}
		if p.Exposure == gwmodels.LLMProviderExposureNone {
			if !p.Deployable {
				unconfigured = append(unconfigured, p.Handle)
			}
			continue // deployed with the Model
		}
		ok, err := s.placedOn(ctx, ouID, id, gw)
		if err != nil {
			return nil, err
		}
		if !ok {
			missing = append(missing, p.Handle)
		}
	}
	if len(closed) > 0 {
		return nil, fmt.Errorf("%w: providers %s deny every path (accessControl deny_all with no exceptions); "+
			"allow the paths the Model calls, such as POST /chat/completions, or make them Models-only (exposure none)",
			gwerr.ErrModelProviderRouteClosed, strings.Join(closed, ", "))
	}
	if len(unconfigured) > 0 {
		return nil, fmt.Errorf("%w: Models-only providers %s have no gateway config; save it first",
			gwerr.ErrModelNotOnGateway, strings.Join(unconfigured, ", "))
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("%w: providers %s are not deployed on gateway %s; deploy them first",
			gwerr.ErrModelNotOnGateway, strings.Join(missing, ", "), gateway.Name)
	}
	return providers, nil
}

// prerequisitesOnAny refuses with the first gateway's error when none of the gateways has what the Model needs. No
// gateways, or one that has it, is no error.
func (s *ModelDeploymentService) prerequisitesOnAny(
	ctx context.Context, ouID string, endpoints []string, providerIDs []uuid.UUID, gateways []*gwmodels.Gateway,
) error {
	var first error
	for _, g := range gateways {
		_, err := s.prerequisites(ctx, ouID, endpoints, providerIDs, g)
		if err == nil {
			return nil
		}
		if first == nil {
			first = err
		}
	}
	return first
}

// endpointFreeOnLeaving refuses a placement that takes the endpoint off a gateway where a Model is served on it.
func (s *ModelDeploymentService) endpointFreeOnLeaving(
	ctx context.Context, ouID string, e *gwmodels.ModelEndpoint, current []string, chosen []*gwmodels.Gateway,
) error {
	kept := make(map[string]bool, len(chosen))
	for _, g := range chosen {
		kept[g.UUID.String()] = true
	}
	for _, id := range current {
		if kept[id] {
			continue
		}
		if err := s.endpointFreeOn(ctx, ouID, e, id); err != nil {
			return err
		}
	}
	return nil
}

// deployModelOn deploys a Model's current configuration to a gateway. Its endpoints and routed providers must be on
// that gateway; Models-only providers are deployed with it.
func (s *ModelDeploymentService) deployModelOn(ctx context.Context, ouID string, m *gwmodels.Model, gateway *gwmodels.Gateway) error {
	providers, err := s.prerequisites(ctx, ouID, m.Endpoints(), m.ProviderIDs(), gateway)
	if err != nil {
		return err
	}
	if s.targetKeys != nil {
		if err := s.targetKeys.Ensure(ctx, ouID, m); err != nil {
			return err
		}
	}
	err = s.tx(ctx, func(tx *gorm.DB) error {
		if err := deployModelsOnlyProviders(ctx, tx, s.core, s.deploymentRepo, ouID, providers, gateway.UUID); err != nil {
			return err
		}
		_, err := s.core.Deploy(ctx, tx, modelPlacement(m, ouID, gateway.UUID))
		return err
	})
	if err != nil {
		return fmt.Errorf("failed to deploy model: %w", err)
	}
	return nil
}

// endpointFreeOn refuses while a Model placed on the gateway is served on the endpoint.
func (s *ModelDeploymentService) endpointFreeOn(ctx context.Context, ouID string, e *gwmodels.ModelEndpoint, gatewayID string) error {
	all, err := s.repo.ListModels(ctx, ouID)
	if err != nil {
		return err
	}
	var onGateway []gwerr.EndpointModel
	for _, m := range all {
		if !slices.Contains(m.Endpoints(), e.Handle()) {
			continue
		}
		ok, err := s.placedOn(ctx, ouID, m.UUID, gatewayID)
		if err != nil {
			return err
		}
		if ok {
			onGateway = append(onGateway, gwerr.EndpointModel{Model: m.Handle()})
		}
	}
	if len(onGateway) > 0 {
		return &gwerr.EndpointModelsError{
			Err:    gwerr.ErrModelEndpointInUse,
			Detail: "these Models are deployed with it on this gateway; undeploy them or move them first:", Models: onGateway,
		}
	}
	return nil
}

// undeployFrom undeploys the artifact from one gateway.
func (s *ModelDeploymentService) undeployFrom(ctx context.Context, p gwmodels.Placement) error {
	_, err := undeployAndRead(ctx, s.tx, s.core, s.deploymentRepo, p)
	if errors.Is(err, gwerr.ErrDeploymentNotActive) {
		return nil
	}
	return err
}
