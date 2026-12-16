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
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// LLMProviderAPIKeyService handles API key management for LLM providers
type LLMProviderAPIKeyService struct {
	providerRepo repositories.LLMProviderRepository
	apiKeyRepo   repositories.APIKeyRepository
	broadcaster  apiKeyBroadcaster
}

// NewLLMProviderAPIKeyService creates a new LLM provider API key service instance
func NewLLMProviderAPIKeyService(
	providerRepo repositories.LLMProviderRepository,
	gatewayRepo repositories.GatewayRepository,
	gatewayService *GatewayEventsService,
	apiKeyRepo repositories.APIKeyRepository,
) *LLMProviderAPIKeyService {
	return &LLMProviderAPIKeyService{
		providerRepo: providerRepo,
		apiKeyRepo:   apiKeyRepo,
		broadcaster: apiKeyBroadcaster{
			gatewayRepo:    gatewayRepo,
			gatewayService: gatewayService,
			apiKeyRepo:     apiKeyRepo,
		},
	}
}

// ListAPIKeys returns the masked, user-managed (permanent) API keys for an LLM provider.
// The plain key value is never returned — only the masked representation.
func (s *LLMProviderAPIKeyService) ListAPIKeys(
	ctx context.Context,
	orgID, providerID string,
) (*models.ListAPIKeysResponse, error) {
	provider, err := s.providerRepo.GetByUUID(providerID, orgID)
	if err != nil {
		return nil, fmt.Errorf("failed to get LLM provider: %w", err)
	}
	if provider == nil {
		return nil, utils.ErrLLMProviderNotFound
	}

	stored, err := s.apiKeyRepo.ListByArtifact(ctx, providerID)
	if err != nil {
		return nil, fmt.Errorf("failed to list API keys: %w", err)
	}

	return &models.ListAPIKeysResponse{Keys: models.ToUserManagedAPIKeyInfos(stored)}, nil
}

// ListOrgAPIKeys returns a page of the organization's LLM providers that take API keys, ordered by name,
// with their masked API keys. Keys are read for the page's providers only, so one page costs a bounded
// read whatever the organization holds.
func (s *LLMProviderAPIKeyService) ListOrgAPIKeys(ctx context.Context, orgID string, limit, offset int) (*models.ListLLMProviderAPIKeysResponse, error) {
	providers, total, err := s.providerRepo.ListTakingAPIKeys(ctx, orgID, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("failed to list LLM providers: %w", err)
	}
	ids := make([]uuid.UUID, 0, len(providers))
	for _, p := range providers {
		ids = append(ids, p.UUID)
	}
	stored, err := s.apiKeyRepo.ListByArtifacts(ctx, orgID, ids)
	if err != nil {
		return nil, fmt.Errorf("failed to list API keys: %w", err)
	}
	byProvider := make(map[uuid.UUID][]models.StoredAPIKey)
	for _, k := range stored {
		byProvider[k.ArtifactUUID] = append(byProvider[k.ArtifactUUID], k)
	}
	out := &models.ListLLMProviderAPIKeysResponse{Providers: []models.LLMProviderAPIKeys{}, Total: total, Limit: limit, Offset: offset}
	for _, p := range providers {
		out.Providers = append(out.Providers, models.LLMProviderAPIKeys{
			ProviderID:   p.UUID.String(),
			ProviderName: llmProviderName(p),
			Keys:         models.ToUserManagedAPIKeyInfos(byProvider[p.UUID]),
		})
	}
	return out, nil
}

// CreateAPIKey generates an API key for an LLM provider and broadcasts it to all gateways
func (s *LLMProviderAPIKeyService) CreateAPIKey(
	ctx context.Context,
	orgID, providerID string,
	req *models.CreateAPIKeyRequest,
) (*models.CreateAPIKeyResponse, error) {
	provider, err := s.providerRepo.GetByUUID(providerID, orgID)
	if err != nil {
		return nil, fmt.Errorf("failed to get LLM provider: %w", err)
	}
	if provider == nil {
		return nil, utils.ErrLLMProviderNotFound
	}

	attempt, err := beginAPIKeyAudit(ctx, audit.ActionAPIKeyCreate, apiKeyAuditTarget{
		OUID:      orgID,
		OwnerType: audit.APIKeyOwnerLLMProvider,
		OwnerID:   providerID,
		OwnerName: llmProviderName(provider),
		KeyName:   keyNameOf(req),
	})
	if err != nil {
		return nil, err
	}

	resp, err := s.broadcaster.broadcastCreate(ctx, orgID, providerID, providerID, req)
	attempt.Complete(ctx, err)
	return resp, err
}

// RevokeAPIKey broadcasts an API key revocation event to all gateways for this organization.
func (s *LLMProviderAPIKeyService) RevokeAPIKey(
	ctx context.Context,
	orgID, providerID, keyName string,
) error {
	provider, err := s.providerRepo.GetByUUID(providerID, orgID)
	if err != nil {
		return fmt.Errorf("failed to get LLM provider: %w", err)
	}
	if provider == nil {
		return utils.ErrLLMProviderNotFound
	}

	attempt, err := beginAPIKeyAudit(ctx, audit.ActionAPIKeyRevoke, apiKeyAuditTarget{
		OUID:      orgID,
		OwnerType: audit.APIKeyOwnerLLMProvider,
		OwnerID:   providerID,
		OwnerName: llmProviderName(provider),
		KeyName:   keyName,
	})
	if err != nil {
		return err
	}

	err = s.broadcaster.broadcastRevoke(ctx, orgID, providerID, providerID, keyName)
	attempt.Complete(ctx, err)
	return err
}

// RevokeAllUserManagedKeys revokes every user-managed API key for an LLM provider and
// broadcasts the revocations to all gateways. Used when API key security is disabled.
func (s *LLMProviderAPIKeyService) RevokeAllUserManagedKeys(
	ctx context.Context,
	orgID, providerID string,
) error {
	provider, err := s.providerRepo.GetByUUID(providerID, orgID)
	if err != nil {
		return fmt.Errorf("failed to get LLM provider: %w", err)
	}
	if provider == nil {
		return utils.ErrLLMProviderNotFound
	}

	// A bulk revocation, triggered when API-key security is turned off. Recorded
	// as one event naming the provider rather than one per key: the operation
	// the operator performed was "disable key security on this provider".
	attempt, err := beginAPIKeyAudit(ctx, audit.ActionAPIKeyRevoke, apiKeyAuditTarget{
		OUID:      orgID,
		OwnerType: audit.APIKeyOwnerLLMProvider,
		OwnerID:   providerID,
		OwnerName: llmProviderName(provider),
		KeyName:   "*",
	})
	if err != nil {
		return err
	}

	err = s.broadcaster.broadcastRevokeUserManaged(ctx, orgID, providerID, providerID)
	attempt.Complete(ctx, err)
	return err
}

// RotateAPIKey generates a new API key value and broadcasts the update to all gateways.
// Returns the new API key (shown once) and its identifier.
func (s *LLMProviderAPIKeyService) RotateAPIKey(
	ctx context.Context,
	orgID, providerID, keyName string,
	req *models.RotateAPIKeyRequest,
) (*models.CreateAPIKeyResponse, error) {
	provider, err := s.providerRepo.GetByUUID(providerID, orgID)
	if err != nil {
		return nil, fmt.Errorf("failed to get LLM provider: %w", err)
	}
	if provider == nil {
		return nil, utils.ErrLLMProviderNotFound
	}

	attempt, err := beginAPIKeyAudit(ctx, audit.ActionAPIKeyRotate, apiKeyAuditTarget{
		OUID:      orgID,
		OwnerType: audit.APIKeyOwnerLLMProvider,
		OwnerID:   providerID,
		OwnerName: llmProviderName(provider),
		KeyName:   keyName,
	})
	if err != nil {
		return nil, err
	}

	resp, err := s.broadcaster.broadcastRotate(ctx, orgID, providerID, providerID, keyName, req)
	attempt.Complete(ctx, err)
	return resp, err
}

// llmProviderName returns the provider's display name for an audit record.
// The Artifact relation carries the name and is preloaded by the repository,
// but it is nil-guarded here so a missing join degrades the record rather than
// panicking on the credential path.
func llmProviderName(provider *models.LLMProvider) string {
	if provider == nil || provider.Artifact == nil {
		return ""
	}
	return provider.Artifact.Name
}
