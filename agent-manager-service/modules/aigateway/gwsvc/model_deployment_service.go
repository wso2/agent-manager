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
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwaudit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"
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
// be egress-capable, and the artifact keeps one gateway per environment (the same rule LLM providers follow).
func (s *ModelDeploymentService) checkGateways(ouID string, requested []string) ([]*gwmodels.Gateway, error) {
	out := make([]*gwmodels.Gateway, 0, len(requested))
	seen := map[string]bool{}
	var accepted []string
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
			return nil, placementError(err)
		}
		accepted = append(accepted, gateway.UUID.String())
		out = append(out, gateway)
	}
	return out, nil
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
	gateways, err := s.checkGateways(ouID, requested)
	if err != nil {
		return nil, err
	}
	current, err := s.deploymentRepo.PlacedGateways(ctx, ouID, m.UUID)
	if err != nil {
		return nil, fmt.Errorf("failed to list placed gateways: %w", err)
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
	gateways, err := s.checkGateways(ouID, requested)
	if err != nil {
		return nil, err
	}
	current, err := s.deploymentRepo.PlacedGateways(ctx, ouID, e.UUID)
	if err != nil {
		return nil, fmt.Errorf("failed to list placed gateways: %w", err)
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
	gateways, err := s.checkGateways(ouID, requested)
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

// CheckModelRemoval refuses, without changing anything, a placement that would take a Model off a gateway agents
// reach it on. An update runs it before saving.
func (s *ModelDeploymentService) CheckModelRemoval(ctx context.Context, ouID string, modelID uuid.UUID, requested []string) error {
	gateways, err := s.checkGateways(ouID, requested)
	if err != nil {
		return err
	}
	current, err := s.deploymentRepo.PlacedGateways(ctx, ouID, modelID)
	if err != nil {
		return fmt.Errorf("failed to list placed gateways: %w", err)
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

// ModelAPIKeyService manages the keys that call one Model, on every endpoint that serves it.
type ModelAPIKeyService struct {
	repo        gwrepo.ModelRepository
	apiKeyRepo  gwrepo.APIKeyRepository
	broadcaster apiKeyBroadcaster
	// bindings lists the organization's agent model bindings, to name the configuration that owns an agent key.
	bindings func(ctx context.Context, ouID string) ([]ModelBindingUse, error)
}

// SetBindingLookup sets how key listings find the agent model configuration that owns each agent key.
func (s *ModelAPIKeyService) SetBindingLookup(fn func(ctx context.Context, ouID string) ([]ModelBindingUse, error)) {
	s.bindings = fn
}

// refuseAgentManaged refuses to change a key AMP issued to an agent's model configuration through the Model's own
// key routes: the configuration rotates, revokes and reissues it (its key routes), and deleting the configuration
// revokes it. A key that doesn't exist is not refused here; the operation reports it.
func (s *ModelAPIKeyService) refuseAgentManaged(modelID uuid.UUID, keyName string) error {
	if keyName == "" {
		return nil
	}
	k, err := s.apiKeyRepo.GetByArtifactAndName(modelID.String(), keyName)
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		return nil
	case err != nil:
		return fmt.Errorf("failed to look up API key %s: %w", keyName, err)
	case k.Purpose == gwmodels.APIKeyPurposeConsoleManaged:
		return fmt.Errorf("%w: %s; rotate, revoke or reissue it from that agent's model configuration", gwerr.ErrModelKeyAgentManaged, keyName)
	}
	return nil
}

// CreateUserAPIKey is a create through the Model's key routes: it can't replace an agent-managed key by its name.
func (s *ModelAPIKeyService) CreateUserAPIKey(ctx context.Context, ouID string, modelID uuid.UUID, req *gwmodels.CreateAPIKeyRequest) (*gwmodels.CreateAPIKeyResponse, error) {
	if err := s.refuseAgentManaged(modelID, createdKeyName(req)); err != nil {
		return nil, err
	}
	return s.CreateAPIKey(ctx, ouID, modelID, req)
}

// RotateUserAPIKey is a rotate through the Model's key routes: agent-managed keys are refused.
func (s *ModelAPIKeyService) RotateUserAPIKey(ctx context.Context, ouID string, modelID uuid.UUID, keyName string, req *gwmodels.RotateAPIKeyRequest) (*gwmodels.CreateAPIKeyResponse, error) {
	if err := s.refuseAgentManaged(modelID, keyName); err != nil {
		return nil, err
	}
	return s.RotateAPIKey(ctx, ouID, modelID, keyName, req)
}

// RevokeUserAPIKey is a revoke through the Model's key routes: agent-managed keys are refused.
func (s *ModelAPIKeyService) RevokeUserAPIKey(ctx context.Context, ouID string, modelID uuid.UUID, keyName string) error {
	if err := s.refuseAgentManaged(modelID, keyName); err != nil {
		return err
	}
	return s.RevokeAPIKey(ctx, ouID, modelID, keyName)
}

// NewModelAPIKeyService creates the Model API key service.
func NewModelAPIKeyService(
	repo gwrepo.ModelRepository,
	gatewayRepo gwrepo.GatewayRepository,
	gatewayService *GatewayEventsService,
	apiKeyRepo gwrepo.APIKeyRepository,
) *ModelAPIKeyService {
	return &ModelAPIKeyService{
		repo: repo, apiKeyRepo: apiKeyRepo,
		broadcaster: apiKeyBroadcaster{gatewayRepo: gatewayRepo, gatewayService: gatewayService, apiKeyRepo: apiKeyRepo},
	}
}

func (s *ModelAPIKeyService) model(ctx context.Context, ouID string, modelID uuid.UUID) (*gwmodels.Model, error) {
	m, err := s.repo.GetModel(ctx, ouID, modelID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, gwerr.ErrModelNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get model: %w", err)
	}
	return m, nil
}

func (s *ModelAPIKeyService) annotate(ctx context.Context, m *gwmodels.Model, keyName string) {
	annotateAPIKey(ctx, apiKeyAuditTarget{
		OwnerType: gwaudit.APIKeyOwnerModel, OwnerID: m.UUID.String(), OwnerName: m.Configuration.Name, KeyName: keyName,
	})
}

// checkable refuses a key for a Model none of whose endpoints checks API keys: it would authenticate nothing.
func (s *ModelAPIKeyService) checkable(ctx context.Context, ouID string, m *gwmodels.Model) error {
	for _, handle := range m.Configuration.Endpoints {
		if handle == gwmodels.DefaultModelEndpointHandle {
			return nil
		}
		e, err := s.repo.GetEndpointByHandle(ctx, ouID, handle)
		if err != nil {
			continue
		}
		if e.Configuration.Security.Enabled {
			return nil
		}
	}
	return gwerr.ErrModelKeyUncheckable
}

// ListAPIKeys returns the Model's user-managed keys, masked.
func (s *ModelAPIKeyService) ListAPIKeys(ctx context.Context, ouID string, modelID uuid.UUID) (*gwmodels.ListAPIKeysResponse, error) {
	if _, err := s.model(ctx, ouID, modelID); err != nil {
		return nil, err
	}
	stored, err := s.apiKeyRepo.ListByArtifact(ctx, modelID.String())
	if err != nil {
		return nil, fmt.Errorf("failed to list API keys: %w", err)
	}
	keys := gwmodels.ToModelAPIKeyInfos(stored)
	if s.bindings != nil {
		uses, err := s.bindings(ctx, ouID)
		if err != nil {
			return nil, err
		}
		owner := map[string]*gwmodels.APIKeyManagedBy{}
		for _, u := range uses {
			if u.ModelID == modelID && u.KeyName != "" {
				owner[u.KeyName] = &gwmodels.APIKeyManagedBy{AgentName: u.AgentID, ConfigurationName: u.Config}
			}
		}
		for i := range keys {
			keys[i].ManagedBy = owner[keys[i].Name]
		}
	}
	return &gwmodels.ListAPIKeysResponse{Keys: keys}, nil
}

// CreateAPIKey creates a Model key and sends it to the gateways.
func (s *ModelAPIKeyService) CreateAPIKey(ctx context.Context, ouID string, modelID uuid.UUID, req *gwmodels.CreateAPIKeyRequest) (*gwmodels.CreateAPIKeyResponse, error) {
	m, err := s.model(ctx, ouID, modelID)
	if err != nil {
		return nil, err
	}
	if err := s.checkable(ctx, ouID, m); err != nil {
		return nil, err
	}
	s.annotate(ctx, m, keyNameOf(req))
	// A key with this name already exists: replace its value as a rotate does. The gateways apply the
	// apikey.updated by name; an apikey.created would be refused there, as the name is taken by the stored key,
	// leaving the gateway on the old value while amp-api reports the new one.
	if name := createdKeyName(req); name != "" {
		_, err := s.apiKeyRepo.GetByArtifactAndName(modelID.String(), name)
		switch {
		case err == nil:
			rotate := &gwmodels.RotateAPIKeyRequest{ExpiresAt: req.ExpiresAt}
			if req.DisplayName != "" {
				displayName := req.DisplayName
				rotate.DisplayName = &displayName
			}
			return s.broadcaster.broadcastRotate(ctx, ouID, modelID.String(), modelID.String(), name, rotate)
		case !errors.Is(err, gorm.ErrRecordNotFound):
			return nil, fmt.Errorf("failed to look up API key %s: %w", name, err)
		}
	}
	return s.broadcaster.broadcastCreate(ctx, ouID, modelID.String(), modelID.String(), req)
}

// createdKeyName is the name a create gives the key: the requested one, else one generated from the display name,
// as the create itself does. Empty when none can be made; the create then reports it.
func createdKeyName(req *gwmodels.CreateAPIKeyRequest) string {
	if req == nil {
		return ""
	}
	if req.Name != "" {
		return req.Name
	}
	name, err := gwutil.GenerateHandle(req.DisplayName)
	if err != nil {
		return ""
	}
	return name
}

// RotateAPIKey gives a Model key a new value and sends it to the gateways.
func (s *ModelAPIKeyService) RotateAPIKey(ctx context.Context, ouID string, modelID uuid.UUID, keyName string, req *gwmodels.RotateAPIKeyRequest) (*gwmodels.CreateAPIKeyResponse, error) {
	m, err := s.model(ctx, ouID, modelID)
	if err != nil {
		return nil, err
	}
	s.annotate(ctx, m, keyName)
	return s.broadcaster.broadcastRotate(ctx, ouID, modelID.String(), modelID.String(), keyName, req)
}

// RevokeAPIKey revokes a Model key on the gateways.
func (s *ModelAPIKeyService) RevokeAPIKey(ctx context.Context, ouID string, modelID uuid.UUID, keyName string) error {
	m, err := s.model(ctx, ouID, modelID)
	if err != nil {
		return err
	}
	s.annotate(ctx, m, keyName)
	return s.broadcaster.broadcastRevoke(ctx, ouID, modelID.String(), modelID.String(), keyName)
}
