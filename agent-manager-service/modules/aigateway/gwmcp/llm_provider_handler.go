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
package gwmcp

import (
	"context"
	"errors"
	"fmt"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
)

type LLMProviderHandler struct {
	providerSvc   *gwsvc.LLMProviderService
	deploymentSvc *gwsvc.LLMProviderDeploymentService
	gatewaySvc    *gwsvc.PlatformGatewayService
}

func NewLLMProviderHandler(
	providerSvc *gwsvc.LLMProviderService,
	deploymentSvc *gwsvc.LLMProviderDeploymentService,
	gatewaySvc *gwsvc.PlatformGatewayService,
) *LLMProviderHandler {
	return &LLMProviderHandler{providerSvc: providerSvc, deploymentSvc: deploymentSvc, gatewaySvc: gatewaySvc}
}

// AddLLMProviderToCatalog puts the provider back in the catalog, the console's
// catalog toggle, resolving the handle or UUID to the UUID the toggle keys on.
// A provider already in the catalog is returned as it is.
func (h *LLMProviderHandler) AddLLMProviderToCatalog(ctx context.Context, ouID string, providerID string) (*gwmodels.LLMProvider, error) {
	provider, err := h.providerSvc.Get(ctx, providerID, ouID)
	if err != nil {
		return nil, err
	}
	if provider.InCatalog {
		return provider, nil
	}
	return h.providerSvc.UpdateCatalogStatus(ctx, provider.UUID.String(), ouID, true)
}

// GatewayEnvironmentIDs returns the UUIDs of the environments each gateway
// serves, in one query for all of them.
func (h *LLMProviderHandler) GatewayEnvironmentIDs(ctx context.Context, gatewayIDs []string) (map[string][]string, error) {
	mappings, err := h.gatewaySvc.GetGatewayEnvironmentMappingsBulk(gatewayIDs)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]string, len(mappings))
	for gatewayID, gatewayMappings := range mappings {
		for _, m := range gatewayMappings {
			out[gatewayID] = append(out[gatewayID], m.EnvironmentUUID.String())
		}
	}
	return out, nil
}

func (h *LLMProviderHandler) ListLLMProviders(ctx context.Context, ouID string, limit int, offset int) ([]*gwmodels.LLMProvider, int, error) {
	return h.providerSvc.List(ctx, ouID, limit, offset)
}

func (h *LLMProviderHandler) ListLLMGuardrails(ctx context.Context, ouID string, providerID string) (*gwmodels.LLMPolicyAvailabilityResponse, error) {
	return h.providerSvc.ListAvailableLLMPolicies(ctx, ouID, providerID)
}

// GetLLMProvider returns the provider and its gateway deployments, the two
// reads the console's provider page makes.
func (h *LLMProviderHandler) GetLLMProvider(ctx context.Context, ouID string, providerID string) (*gwmodels.LLMProvider, []*gwmodels.Deployment, error) {
	provider, err := h.providerSvc.Get(ctx, providerID, ouID)
	if err != nil {
		return nil, nil, err
	}
	deployments, err := h.deploymentSvc.GetLLMProviderDeployments(ctx, providerID, ouID, nil, nil)
	if err != nil {
		return nil, nil, err
	}
	return provider, deployments, nil
}

// UpdateLLMProviderGuardrails sets the provider's guardrails to change(its
// current ones) and redeploys it to every gateway it is currently deployed to,
// which is what makes the change reach live traffic. This is the console's
// guardrail save: it sends the provider back with its current gateway list, and
// UpdateAndSync redeploys to each gateway already in that list.
//
// The provider is read once, so the guardrails change is computed from the same
// record that is saved, and the stored provider is saved back as read: the
// upstream credential stays the encrypted reference it already is and nothing
// else changes. An error from change is returned as is, before anything is saved.
func (h *LLMProviderHandler) UpdateLLMProviderGuardrails(
	ctx context.Context, ouID string, providerID string,
	change func([]gwmodels.LLMPolicy) ([]gwmodels.LLMPolicy, error),
) (*gwmodels.LLMProvider, []gwmodels.GatewayDeploymentResult, error) {
	provider, err := h.providerSvc.Get(ctx, providerID, ouID)
	if err != nil {
		return nil, nil, err
	}
	if provider == nil {
		return nil, nil, errors.New("provider service returned an empty provider")
	}
	guardrails, err := change(provider.Configuration.Policies)
	if err != nil {
		return nil, nil, err
	}
	provider.Configuration.Policies = guardrails
	// Get resolves a handle or a UUID, but the update path keys on the UUID
	// alone, so use the one the lookup resolved to from here on.
	providerID = provider.UUID.String()

	// The gateways the provider is placed on, read the way UpdateAndSync reads
	// them: it undeploys every placed gateway missing from the list, so sending
	// this list back unchanged redeploys to each and undeploys none, including a
	// gateway still mid-rollout. With nothing placed it just saves the provider.
	gateways, err := h.providerSvc.GetProviderGatewayMapping(ctx, provider.UUID, ouID, h.deploymentSvc)
	if err != nil {
		return nil, nil, err
	}
	resp, err := h.providerSvc.UpdateAndSync(ctx, providerID, ouID, provider, gateways, h.deploymentSvc)
	if errors.Is(err, gwsvc.ErrAllGatewayDeploymentsFailed) {
		// The guardrails were saved before the redeploys failed: say so, rather than read as a save that failed.
		return nil, nil, fmt.Errorf("guardrails saved, but redeploying to every gateway failed, so the gateways "+
			"the provider is deployed to still enforce the previous guardrails: %w", err)
	}
	if err != nil {
		return nil, nil, err
	}
	return resp.Provider, resp.Deployments, nil
}
