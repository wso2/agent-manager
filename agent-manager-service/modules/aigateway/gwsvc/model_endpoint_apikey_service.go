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

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwaudit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"
)

// ModelEndpointAPIKeyService manages the keys clients call a model endpoint with. A client authenticates at the
// endpoint it calls, so a key calls every Model that endpoint serves.
type ModelEndpointAPIKeyService struct {
	repo        *gwrepo.ModelRepo
	apiKeyRepo  gwrepo.APIKeyRepository
	broadcaster apiKeyBroadcaster
	// bindings lists the organization's agent model bindings, to name the configuration that owns an agent key.
	bindings func(ctx context.Context, ouID string) ([]ModelBindingUse, error)
}

// NewModelEndpointAPIKeyService creates the model endpoint API key service.
func NewModelEndpointAPIKeyService(
	repo *gwrepo.ModelRepo,
	gatewayRepo gwrepo.GatewayRepository,
	gatewayService *GatewayEventsService,
	apiKeyRepo gwrepo.APIKeyRepository,
) *ModelEndpointAPIKeyService {
	return &ModelEndpointAPIKeyService{
		repo: repo, apiKeyRepo: apiKeyRepo,
		broadcaster: apiKeyBroadcaster{gatewayRepo: gatewayRepo, gatewayService: gatewayService, apiKeyRepo: apiKeyRepo},
	}
}

// SetBindingLookup sets how key listings find the agent model configuration that owns each agent key.
func (s *ModelEndpointAPIKeyService) SetBindingLookup(fn func(ctx context.Context, ouID string) ([]ModelBindingUse, error)) {
	s.bindings = fn
}

// endpoint loads an endpoint by UUID or handle, as the LLM provider key routes take either. The built-in endpoint
// holds keys once a gateway has pushed it: AMP then holds its artifact, and a key issued on it reaches every gateway
// that runs it.
func (s *ModelEndpointAPIKeyService) endpoint(ctx context.Context, ouID, ref string) (*gwmodels.ModelEndpoint, error) {
	var (
		e   *gwmodels.ModelEndpoint
		err error
	)
	if id, parseErr := uuid.Parse(ref); parseErr == nil {
		e, err = s.repo.GetEndpoint(ctx, ouID, id)
	} else {
		e, err = s.repo.GetEndpointByHandle(ctx, ouID, ref)
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, gwerr.ErrModelEndpointNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get model endpoint: %w", err)
	}
	if e.Reserved() && !e.HasGatewayConfig() {
		return nil, gwerr.ErrModelEndpointNotImported
	}
	return e, nil
}

func (s *ModelEndpointAPIKeyService) annotate(ctx context.Context, e *gwmodels.ModelEndpoint, keyName string) {
	annotateAPIKey(ctx, apiKeyAuditTarget{
		OwnerType: gwaudit.APIKeyOwnerModelEndpoint, OwnerID: e.UUID.String(), OwnerName: e.Handle(),
		KeyName: keyName,
	})
}

// refuseAgentManaged refuses to change a key AMP issued to an agent's model configuration through the endpoint's
// own key routes: the configuration rotates, revokes and reissues it, and deleting the configuration revokes it. A
// key that doesn't exist is not refused here; the operation reports it.
func (s *ModelEndpointAPIKeyService) refuseAgentManaged(e *gwmodels.ModelEndpoint, keyName string) error {
	if keyName == "" {
		return nil
	}
	k, err := s.apiKeyRepo.GetByArtifactAndName(e.UUID.String(), keyName)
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

// ListAPIKeys returns the endpoint's keys, masked, naming the agent configuration that owns each agent key.
func (s *ModelEndpointAPIKeyService) ListAPIKeys(ctx context.Context, ouID, endpointRef string) (*gwmodels.ListAPIKeysResponse, error) {
	e, err := s.endpoint(ctx, ouID, endpointRef)
	if err != nil {
		return nil, err
	}
	stored, err := s.apiKeyRepo.ListByArtifact(ctx, e.UUID.String())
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
			if u.Endpoint == e.Handle() && u.KeyName != "" {
				owner[u.KeyName] = &gwmodels.APIKeyManagedBy{AgentName: u.AgentID, ConfigurationName: u.Config, ProjectName: u.Project}
			}
		}
		for i := range keys {
			keys[i].ManagedBy = owner[keys[i].Name]
		}
	}
	return &gwmodels.ListAPIKeysResponse{Keys: keys}, nil
}

// CreateUserAPIKey is a create through the endpoint's key routes: it can't replace an agent-managed key by its name.
func (s *ModelEndpointAPIKeyService) CreateUserAPIKey(ctx context.Context, ouID, endpointRef string, req *gwmodels.CreateAPIKeyRequest) (*gwmodels.CreateAPIKeyResponse, error) {
	e, err := s.endpoint(ctx, ouID, endpointRef)
	if err != nil {
		return nil, err
	}
	if err := s.refuseAgentManaged(e, createdKeyName(req)); err != nil {
		return nil, err
	}
	return s.create(ctx, ouID, e, req)
}

// RotateUserAPIKey is a rotate through the endpoint's key routes: agent-managed keys are refused.
func (s *ModelEndpointAPIKeyService) RotateUserAPIKey(ctx context.Context, ouID, endpointRef, keyName string, req *gwmodels.RotateAPIKeyRequest) (*gwmodels.CreateAPIKeyResponse, error) {
	e, err := s.endpoint(ctx, ouID, endpointRef)
	if err != nil {
		return nil, err
	}
	if err := s.refuseAgentManaged(e, keyName); err != nil {
		return nil, err
	}
	return s.rotate(ctx, ouID, e, keyName, req)
}

// RevokeUserAPIKey is a revoke through the endpoint's key routes: agent-managed keys are refused.
func (s *ModelEndpointAPIKeyService) RevokeUserAPIKey(ctx context.Context, ouID, endpointRef, keyName string) error {
	e, err := s.endpoint(ctx, ouID, endpointRef)
	if err != nil {
		return err
	}
	if err := s.refuseAgentManaged(e, keyName); err != nil {
		return err
	}
	return s.revoke(ctx, ouID, e, keyName)
}

// CreateAPIKey creates a key on the endpoint and sends it to the gateways; agent configurations issue theirs here.
func (s *ModelEndpointAPIKeyService) CreateAPIKey(ctx context.Context, ouID, endpointRef string, req *gwmodels.CreateAPIKeyRequest) (*gwmodels.CreateAPIKeyResponse, error) {
	e, err := s.endpoint(ctx, ouID, endpointRef)
	if err != nil {
		return nil, err
	}
	return s.create(ctx, ouID, e, req)
}

// RotateAPIKey gives an endpoint key a new value and sends it to the gateways.
func (s *ModelEndpointAPIKeyService) RotateAPIKey(ctx context.Context, ouID, endpointRef, keyName string, req *gwmodels.RotateAPIKeyRequest) (*gwmodels.CreateAPIKeyResponse, error) {
	e, err := s.endpoint(ctx, ouID, endpointRef)
	if err != nil {
		return nil, err
	}
	return s.rotate(ctx, ouID, e, keyName, req)
}

// RevokeAPIKey revokes an endpoint key on the gateways.
func (s *ModelEndpointAPIKeyService) RevokeAPIKey(ctx context.Context, ouID, endpointRef, keyName string) error {
	e, err := s.endpoint(ctx, ouID, endpointRef)
	if err != nil {
		return err
	}
	return s.revoke(ctx, ouID, e, keyName)
}

func (s *ModelEndpointAPIKeyService) create(ctx context.Context, ouID string, e *gwmodels.ModelEndpoint, req *gwmodels.CreateAPIKeyRequest) (*gwmodels.CreateAPIKeyResponse, error) {
	// A key on an endpoint that doesn't check keys would authenticate nothing.
	if e.Gateway == nil || !e.Gateway.Security.Enabled {
		return nil, gwerr.ErrEndpointKeyUncheckable
	}
	s.annotate(ctx, e, keyNameOf(req))
	id := e.UUID.String()
	// A key with this name already exists: replace its value as a rotate does. The gateways apply the
	// apikey.updated by name; an apikey.created would be refused there, as the name is taken by the stored key,
	// leaving the gateway on the old value while amp-api reports the new one.
	if name := createdKeyName(req); name != "" {
		_, err := s.apiKeyRepo.GetByArtifactAndName(id, name)
		switch {
		case err == nil:
			rotate := &gwmodels.RotateAPIKeyRequest{ExpiresAt: req.ExpiresAt}
			if req.DisplayName != "" {
				displayName := req.DisplayName
				rotate.DisplayName = &displayName
			}
			return s.broadcaster.broadcastRotate(ctx, ouID, id, id, name, rotate)
		case !errors.Is(err, gorm.ErrRecordNotFound):
			return nil, fmt.Errorf("failed to look up API key %s: %w", name, err)
		}
	}
	return s.broadcaster.broadcastCreate(ctx, ouID, id, id, req)
}

func (s *ModelEndpointAPIKeyService) rotate(ctx context.Context, ouID string, e *gwmodels.ModelEndpoint, keyName string, req *gwmodels.RotateAPIKeyRequest) (*gwmodels.CreateAPIKeyResponse, error) {
	s.annotate(ctx, e, keyName)
	id := e.UUID.String()
	return s.broadcaster.broadcastRotate(ctx, ouID, id, id, keyName, req)
}

func (s *ModelEndpointAPIKeyService) revoke(ctx context.Context, ouID string, e *gwmodels.ModelEndpoint, keyName string) error {
	s.annotate(ctx, e, keyName)
	id := e.UUID.String()
	return s.broadcaster.broadcastRevoke(ctx, ouID, id, id, keyName)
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

// ModelBindingUse is one environment binding of an agent model configuration: the Model and endpoint it calls.
type ModelBindingUse struct {
	ModelID uuid.UUID
	// Model is the Model's name (handle).
	Model    string
	Endpoint string
	AgentID  string
	Project  string
	Config   string
	KeyName  string
}

// boundAgentUse is the binding as a refusal lists it.
func (u ModelBindingUse) boundAgentUse() gwerr.BoundAgentUse {
	return gwerr.BoundAgentUse{AgentName: u.AgentID, ProjectName: u.Project, ConfigurationName: u.Config, Model: u.Model, Endpoint: u.Endpoint}
}
