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
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/reconcile"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// ModelDeploymentService deploys Models and model endpoints to an environment's egress gateway.
type ModelDeploymentService struct {
	repo           gwrepo.ModelRepository
	deploymentRepo gwrepo.DeploymentRepository
	gatewayRepo    gwrepo.GatewayRepository
	tx             TxRunner
	core           *reconcile.Core
	// targetKeys, when set, issues the credentials of targets on secured provider routes before a deploy.
	targetKeys *ModelTargetKeys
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

// placementError makes a gateway-selection failure a 409 that names its cause.
func placementError(err error) error {
	if errors.Is(err, errNoGatewayForEnvironment) || errors.Is(err, errNoEgressGatewayForEnvironment) ||
		errors.Is(err, errAmbiguousEgressGateway) || errors.Is(err, errInvalidEgressGateway) ||
		errors.Is(err, errPlacementFixed) {
		return fmt.Errorf("%w: %w", httpx.ErrConflict, err)
	}
	return err
}

// target picks the environment's egress gateway for an artifact, keeping it on the gateway it is already placed on.
func (s *ModelDeploymentService) target(ctx context.Context, ouID string, artifact uuid.UUID, envID string, gatewayID *string) (*gwmodels.Gateway, error) {
	env, err := uuid.Parse(envID)
	if err != nil {
		return nil, invalid("environmentId must be a UUID")
	}
	placed, err := s.deploymentRepo.PlacedGateways(ctx, ouID, artifact)
	if err != nil {
		return nil, fmt.Errorf("failed to list placed gateways: %w", err)
	}
	gateway, err := resolveEgressGatewayForArtifact(s.gatewayRepo, ouID, env, placed, gatewayID)
	if err != nil {
		return nil, placementError(err)
	}
	if gateway.OUID != ouID {
		return nil, gwerr.ErrGatewayNotFound
	}
	return gateway, nil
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

// DeployModel deploys a Model's current configuration to an environment's egress gateway. Its providers and
// endpoints must be on that gateway; Models-only providers are deployed with it.
func (s *ModelDeploymentService) DeployModel(ctx context.Context, ouID string, modelID uuid.UUID, envID string, gatewayID *string) (*gwmodels.Deployment, error) {
	m, err := s.repo.GetModel(ctx, ouID, modelID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, gwerr.ErrModelNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get model: %w", err)
	}
	gateway, err := s.target(ctx, ouID, m.UUID, envID, gatewayID)
	if err != nil {
		return nil, err
	}
	gw := gateway.UUID.String()
	for _, handle := range m.Configuration.Endpoints {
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
			return nil, fmt.Errorf("%w: endpoint %s is not deployed on gateway %s; deploy it to this environment first",
				gwerr.ErrModelNotOnGateway, handle, gateway.Name)
		}
	}
	providers, err := s.repo.Providers(ctx, ouID, modelProviderIDs(m))
	if err != nil {
		return nil, err
	}
	var missing, closed []string
	for _, id := range modelProviderIDs(m) {
		p := providers[id]
		if p.RouteClosed {
			closed = append(closed, p.Handle)
		}
		if p.Exposure == gwmodels.LLMProviderExposureNone {
			continue // deployed with the Model below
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

	if s.targetKeys != nil {
		if err := s.targetKeys.Ensure(ctx, ouID, m); err != nil {
			return nil, err
		}
	}
	var applied *reconcile.Applied
	err = s.tx(ctx, func(tx *gorm.DB) error {
		if err := deployModelsOnlyProviders(ctx, tx, s.core, s.deploymentRepo, ouID, providers, gateway.UUID); err != nil {
			return err
		}
		applied, err = s.core.Deploy(ctx, tx, modelPlacement(m, ouID, gateway.UUID))
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("failed to deploy model: %w", err)
	}
	return applied.Deployment, nil
}

// DeployModelEndpoint deploys an endpoint to an environment's egress gateway.
func (s *ModelDeploymentService) DeployModelEndpoint(ctx context.Context, ouID, endpointID, envID string, gatewayID *string) (*gwmodels.Deployment, error) {
	if endpointID == gwmodels.DefaultModelEndpointHandle {
		return nil, gwerr.ErrModelEndpointReserved
	}
	e, err := s.getEndpoint(ctx, ouID, endpointID)
	if err != nil {
		return nil, err
	}
	gateway, err := s.target(ctx, ouID, e.UUID, envID, gatewayID)
	if err != nil {
		return nil, err
	}
	var applied *reconcile.Applied
	err = s.tx(ctx, func(tx *gorm.DB) error {
		applied, err = s.core.Deploy(ctx, tx, endpointPlacement(e, ouID, gateway.UUID))
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("failed to deploy model endpoint: %w", err)
	}
	return applied.Deployment, nil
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

// undeploy undeploys the artifact's current deployment on a gateway.
func (s *ModelDeploymentService) undeploy(ctx context.Context, p gwmodels.Placement, deploymentID, gatewayID string) (*gwmodels.Deployment, error) {
	deployment, err := s.deploymentRepo.GetWithState(deploymentID, p.ArtifactUUID.String(), p.OUID)
	if err != nil {
		return nil, fmt.Errorf("failed to get deployment: %w", err)
	}
	if deployment == nil {
		return nil, gwerr.ErrDeploymentNotFound
	}
	if deployment.GatewayUUID.String() != gatewayID {
		return nil, gwerr.ErrGatewayIDMismatch
	}
	if deployment.Status == nil || *deployment.Status == gwmodels.DeploymentStatusArchived {
		return nil, gwerr.ErrDeploymentNotActive
	}
	p.GatewayUUID = deployment.GatewayUUID
	row, err := undeployAndRead(ctx, s.tx, s.core, s.deploymentRepo, p)
	if err != nil {
		return nil, err
	}
	deployment.SetStatusRow(row)
	deployment.UpdatedAt = &row.PerformedAt
	return deployment, nil
}

// UndeployModel undeploys a Model's deployment on a gateway.
func (s *ModelDeploymentService) UndeployModel(ctx context.Context, ouID string, modelID uuid.UUID, deploymentID, gatewayID string) (*gwmodels.Deployment, error) {
	m, err := s.repo.GetModel(ctx, ouID, modelID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, gwerr.ErrModelNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get model: %w", err)
	}
	return s.undeploy(ctx, modelPlacement(m, ouID, uuid.Nil), deploymentID, gatewayID)
}

// UndeployModelEndpoint undeploys an endpoint from a gateway, refusing while a Model deployed there names it.
func (s *ModelDeploymentService) UndeployModelEndpoint(ctx context.Context, ouID, endpointID, deploymentID, gatewayID string) (*gwmodels.Deployment, error) {
	e, err := s.getEndpoint(ctx, ouID, endpointID)
	if err != nil {
		return nil, err
	}
	users, _, err := s.repo.ListModels(ctx, ouID, gwmodels.ModelListFilter{Endpoint: e.Configuration.Handle}, 10000, 0)
	if err != nil {
		return nil, err
	}
	var onGateway []string
	for _, m := range users {
		ok, err := s.placedOn(ctx, ouID, m.UUID, gatewayID)
		if err != nil {
			return nil, err
		}
		if ok {
			onGateway = append(onGateway, m.Configuration.Handle)
		}
	}
	if len(onGateway) > 0 {
		return nil, fmt.Errorf("%w: %s are deployed on this gateway", gwerr.ErrModelEndpointInUse, strings.Join(onGateway, ", "))
	}
	return s.undeploy(ctx, endpointPlacement(e, ouID, uuid.Nil), deploymentID, gatewayID)
}

// ListDeployments lists an artifact's deployments; environmentID keeps those on the environment's gateways.
func (s *ModelDeploymentService) ListDeployments(
	ctx context.Context, ouID string, artifact uuid.UUID, environmentID, gatewayID, status *string,
) ([]*gwmodels.Deployment, error) {
	if status != nil && !gwmodels.IsDeploymentStatusFilter(*status) {
		return nil, gwerr.ErrInvalidDeploymentStatus
	}
	deployments, err := s.deploymentRepo.GetDeploymentsWithState(artifact.String(), ouID, gatewayID, status, maxDeploymentsPerAPI)
	if err != nil {
		return nil, fmt.Errorf("failed to get deployments: %w", err)
	}
	if environmentID == nil {
		return deployments, nil
	}
	mappings, err := s.gatewayRepo.GetEnvironmentMappingsByEnvironmentID(*environmentID)
	if err != nil {
		return nil, fmt.Errorf("failed to read the environment's gateways: %w", err)
	}
	inEnv := map[uuid.UUID]bool{}
	for _, m := range mappings {
		inEnv[m.GatewayUUID] = true
	}
	kept := deployments[:0]
	for _, d := range deployments {
		if inEnv[d.GatewayUUID] {
			kept = append(kept, d)
		}
	}
	return kept, nil
}

// ModelID resolves a Model the caller may see.
func (s *ModelDeploymentService) ModelID(ctx context.Context, ouID string, modelID uuid.UUID) (uuid.UUID, error) {
	if _, err := s.repo.GetModel(ctx, ouID, modelID); errors.Is(err, gorm.ErrRecordNotFound) {
		return uuid.Nil, gwerr.ErrModelNotFound
	} else if err != nil {
		return uuid.Nil, fmt.Errorf("failed to get model: %w", err)
	}
	return modelID, nil
}

// EndpointID resolves an endpoint the caller may see to its UUID.
func (s *ModelDeploymentService) EndpointID(ctx context.Context, ouID, endpointID string) (uuid.UUID, error) {
	if endpointID == gwmodels.DefaultModelEndpointHandle {
		return uuid.Nil, gwerr.ErrModelEndpointReserved
	}
	e, err := s.getEndpoint(ctx, ouID, endpointID)
	if err != nil {
		return uuid.Nil, err
	}
	return e.UUID, nil
}

// ModelAPIKeyService manages the keys that call one Model, on every endpoint that serves it.
type ModelAPIKeyService struct {
	repo        gwrepo.ModelRepository
	apiKeyRepo  gwrepo.APIKeyRepository
	broadcaster apiKeyBroadcaster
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
	return &gwmodels.ListAPIKeysResponse{Keys: gwmodels.ToUserManagedAPIKeyInfos(stored)}, nil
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
	return s.broadcaster.broadcastCreate(ctx, ouID, modelID.String(), modelID.String(), req)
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
