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

package gwsvc

import (
	"context"
	"errors"
	"fmt"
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

// ModelDeploymentService places Models and model endpoints on egress gateways.
type ModelDeploymentService struct {
	repo           gwrepo.ModelRepository
	deploymentRepo gwrepo.DeploymentRepository
	gatewayRepo    gwrepo.GatewayRepository
	tx             TxRunner
	core           *reconcile.Core
	// targetKeys, when set, issues the credentials of targets on secured provider routes before a deploy.
	targetKeys *ModelTargetKeys
	// boundOn reports the agent configurations that reach a Model on a gateway; nil when there are none to check.
	boundOn func(ctx context.Context, ouID string, modelID uuid.UUID, gatewayID string) ([]gwerr.BoundAgentUse, error)
}

// SetBindingCheck sets the lookup of the agents bound to a Model on a gateway.
func (s *ModelDeploymentService) SetBindingCheck(fn func(ctx context.Context, ouID string, modelID uuid.UUID, gatewayID string) ([]gwerr.BoundAgentUse, error)) {
	s.boundOn = fn
}

// gatewayLabel is a gateway's name for a message, or its id when it can't be read.
func (s *ModelDeploymentService) gatewayLabel(id string) string {
	if s.gatewayRepo != nil {
		if g, err := s.gatewayRepo.GetByUUID(id); err == nil && g != nil && g.Name != "" {
			return g.Name
		}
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

// NewModelDeploymentService creates the Model deployment service.
func NewModelDeploymentService(
	repo gwrepo.ModelRepository,
	deploymentRepo gwrepo.DeploymentRepository,
	gatewayRepo gwrepo.GatewayRepository,
	tx TxRunner,
	core *reconcile.Core,
) *ModelDeploymentService {
	return &ModelDeploymentService{repo: repo, deploymentRepo: deploymentRepo, gatewayRepo: gatewayRepo, tx: tx, core: core}
}

// SetTargetKeys sets the keeper of the Models' provider credentials.
func (s *ModelDeploymentService) SetTargetKeys(k *ModelTargetKeys) { s.targetKeys = k }

// PlacementResult is how placing an artifact on one gateway went.
type PlacementResult struct {
	GatewayID string
	// Placed is true when the gateway was newly added, false when the artifact was already there and was
	// redeployed, or was removed.
	Placed  bool
	Removed bool
	Err     error
}

// placementGateway resolves a gateway the org owns that may host an egress artifact.
func (s *ModelDeploymentService) placementGateway(ref string) (*gwmodels.Gateway, error) {
	if _, err := uuid.Parse(ref); err != nil {
		return nil, invalid("gateways: %q is not a gateway UUID", ref)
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

// sameEnvironmentGateway is the handle of the gateway in current, other than gateway, that shares an environment
// with it; empty when none does or the mappings can't be read (the caller then reports the plain error).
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
	for _, g := range gateways {
		if g == gateway {
			return true, nil
		}
	}
	return false, nil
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
	if m.Imported() {
		return nil, s.refuseImportPlacement(ctx, ouID, m.UUID, requested)
	}
	current, err := s.deploymentRepo.PlacedGateways(ctx, ouID, m.UUID)
	if err != nil {
		return nil, fmt.Errorf("failed to list placed gateways: %w", err)
	}
	gateways, err := s.checkGateways(ouID, requested, current)
	if err != nil {
		return nil, err
	}
	if err := s.refuseBoundRemoval(ctx, ouID, m.UUID, current, gateways); err != nil {
		return nil, err
	}
	return s.place(ctx, current, gateways,
		func(g *gwmodels.Gateway) error { return s.deployModelOn(ctx, ouID, m, g) },
		func(g uuid.UUID) error { return s.undeployFrom(ctx, modelPlacement(m, ouID, g)) })
}

// PlaceModelEndpoint puts an endpoint on exactly the requested gateways. Removing it from a gateway is refused while
// a Model placed there is served on it.
func (s *ModelDeploymentService) PlaceModelEndpoint(ctx context.Context, ouID, endpointID string, requested []string) ([]PlacementResult, error) {
	if endpointID == gwmodels.DefaultModelEndpointHandle {
		return nil, gwerr.ErrModelEndpointReserved
	}
	e, err := s.getEndpoint(ctx, ouID, endpointID)
	if err != nil {
		return nil, err
	}
	if e.Reserved() {
		return nil, gwerr.ErrModelEndpointReserved
	}
	if e.Imported() {
		return nil, s.refuseImportPlacement(ctx, ouID, e.UUID, requested)
	}
	current, err := s.deploymentRepo.PlacedGateways(ctx, ouID, e.UUID)
	if err != nil {
		return nil, fmt.Errorf("failed to list placed gateways: %w", err)
	}
	gateways, err := s.checkGateways(ouID, requested, current)
	if err != nil {
		return nil, err
	}
	return s.place(ctx, current, gateways,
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

// refuseImportPlacement is ErrArtifactReadOnly unless requested names exactly the gateways that run the import: its
// placement is the gateway's, so a list that moves it is refused and one that echoes it changes nothing.
func (s *ModelDeploymentService) refuseImportPlacement(ctx context.Context, ouID string, id uuid.UUID, requested []string) error {
	placed, err := importPlacedGateways(ctx, s.deploymentRepo, ouID, id)
	if err != nil {
		return err
	}
	if !sameGateways(requested, placed) {
		return gwerr.ErrArtifactReadOnly
	}
	return nil
}

// place runs the deploys and undeploys of a placement change. A caller error (4xx) on every requested gateway is
// returned as the call's error; otherwise per-gateway failures are reported in the results.
func (s *ModelDeploymentService) place(
	ctx context.Context, current []string, gateways []*gwmodels.Gateway,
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
	for _, id := range current {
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

// CheckModelPlacement checks, without changing anything, that a Model with these endpoints and target providers
// could be placed on the requested gateways: every gateway must be valid, and at least one must already have the
// Model's endpoints and routed providers. An update runs it before saving, so a refused placement saves nothing.
func (s *ModelDeploymentService) CheckModelPlacement(
	ctx context.Context, ouID string, endpoints []string, providerIDs []uuid.UUID, requested []string,
) error {
	// Where the Model is placed now is CheckModelRemoval's to weigh, on an update.
	gateways, err := s.checkGateways(ouID, requested, nil)
	if err != nil || len(gateways) == 0 {
		return err
	}
	var firstErr error
	for _, g := range gateways {
		if _, err := s.prerequisites(ctx, ouID, endpoints, providerIDs, g); err == nil {
			return nil
		} else if firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// CheckModelEndpointPlacement checks, without changing anything, that an endpoint could be placed on the requested
// gateways: each must be valid, and a gateway of an environment it is placed in can't be swapped for another. An
// update runs it before saving, so a refused placement saves nothing.
func (s *ModelDeploymentService) CheckModelEndpointPlacement(
	ctx context.Context, ouID string, endpointID uuid.UUID, requested []string,
) error {
	current, err := s.deploymentRepo.PlacedGateways(ctx, ouID, endpointID)
	if err != nil {
		return fmt.Errorf("failed to list placed gateways: %w", err)
	}
	_, err = s.checkGateways(ouID, requested, current)
	return err
}

// CheckModelRemoval refuses, without changing anything, a placement that would take a Model off a gateway agents
// reach it on. An update runs it before saving.
func (s *ModelDeploymentService) CheckModelRemoval(ctx context.Context, ouID string, modelID uuid.UUID, requested []string) error {
	current, err := s.deploymentRepo.PlacedGateways(ctx, ouID, modelID)
	if err != nil {
		return fmt.Errorf("failed to list placed gateways: %w", err)
	}
	gateways, err := s.checkGateways(ouID, requested, current)
	if err != nil {
		return err
	}
	return s.refuseBoundRemoval(ctx, ouID, modelID, current, gateways)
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
			return nil, fmt.Errorf("%w: endpoint %s is not deployed on gateway %s; add the gateway to its spec.gateways first",
				gwerr.ErrModelNotOnGateway, handle, gateway.Name)
		}
	}
	providers, err := s.repo.Providers(ctx, ouID, providerIDs)
	if err != nil {
		return nil, err
	}
	var missing, closed []string
	for _, id := range providerIDs {
		p := providers[id]
		if p.RouteClosed {
			closed = append(closed, p.Handle)
		}
		if p.Exposure == gwmodels.LLMProviderExposureNone {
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
	if len(missing) > 0 {
		return nil, fmt.Errorf("%w: providers %s are not deployed on gateway %s; deploy them first",
			gwerr.ErrModelNotOnGateway, strings.Join(missing, ", "), gateway.Name)
	}
	return providers, nil
}

// deployModelOn deploys a Model's current configuration to a gateway. Its endpoints and routed providers must be on
// that gateway; Models-only providers are deployed with it.
func (s *ModelDeploymentService) deployModelOn(ctx context.Context, ouID string, m *gwmodels.Model, gateway *gwmodels.Gateway) error {
	providers, err := s.prerequisites(ctx, ouID, m.Configuration.Endpoints, modelProviderIDs(m), gateway)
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
	users, _, err := s.repo.ListModels(ctx, ouID, gwmodels.ModelListFilter{Endpoint: e.Configuration.Handle}, 10000, 0)
	if err != nil {
		return err
	}
	var onGateway []gwerr.EndpointModel
	for _, m := range users {
		ok, err := s.placedOn(ctx, ouID, m.UUID, gatewayID)
		if err != nil {
			return err
		}
		if ok {
			onGateway = append(onGateway, gwerr.EndpointModel{Model: m.Configuration.Handle})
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

func (s *ModelDeploymentService) getEndpoint(ctx context.Context, ouID, endpointID string) (*gwmodels.ModelEndpoint, error) {
	var (
		e   *gwmodels.ModelEndpoint
		err error
	)
	if id, parseErr := uuid.Parse(endpointID); parseErr == nil {
		e, err = s.repo.GetEndpoint(ctx, ouID, id)
	} else {
		e, err = s.repo.GetEndpointByHandle(ctx, ouID, endpointID)
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, gwerr.ErrModelEndpointNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get model endpoint: %w", err)
	}
	return e, nil
}
