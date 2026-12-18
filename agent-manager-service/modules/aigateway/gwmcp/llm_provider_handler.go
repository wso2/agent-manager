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
	"strings"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwaudit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
)

type LLMProviderHandler struct {
	providerSvc   *gwsvc.LLMProviderService
	deploymentSvc *gwsvc.LLMProviderDeploymentService
}

func NewLLMProviderHandler(providerSvc *gwsvc.LLMProviderService, deploymentSvc *gwsvc.LLMProviderDeploymentService) *LLMProviderHandler {
	return &LLMProviderHandler{providerSvc: providerSvc, deploymentSvc: deploymentSvc}
}

// GetLLMProvider reads the provider by handle or UUID.
func (h *LLMProviderHandler) GetLLMProvider(ctx context.Context, ouID string, providerID string) (*gwmodels.LLMProvider, error) {
	return h.providerSvc.Get(ctx, providerID, ouID)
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

func (h *LLMProviderHandler) ListLLMGuardrails(ctx context.Context, ouID string, providerID string) (*gwmodels.PolicyCatalogResponse, error) {
	return h.providerSvc.ListAvailableLLMPolicies(ctx, ouID, providerID)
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
	// Before the placement read: a detach the guard learns of drops the import's placement.
	if err := h.providerSvc.RequireEditableLoaded(ctx, ouID, provider); err != nil {
		return nil, nil, err
	}

	// The gateways the provider is placed on, read the way UpdateAndSync reads
	// them: it undeploys every placed gateway missing from the list, so sending
	// this list back unchanged redeploys to each and undeploys none, including a
	// gateway still mid-rollout. With nothing placed it just saves the provider.
	gateways, err := h.providerSvc.GetProviderGatewayMapping(ctx, provider.UUID, ouID, h.deploymentSvc)
	if err != nil {
		return nil, nil, err
	}
	// The provider is saved back as read: the save refuses if its configuration changed since, rather than undo it.
	saveCtx := gwsvc.ExpectProviderRevision(ctx, provider.GatewayConfigUpdatedAt)
	resp, err := h.providerSvc.UpdateAndSync(saveCtx, providerID, ouID, provider, gateways, h.deploymentSvc)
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

// DeployLLMProvider sets the gateways the provider is placed on, the spec.gateways of the REST gateway-config PUT,
// and saves it through the same UpdateAndSync, which deploys to each listed gateway and undeploys from each one left
// out. Like UpdateLLMProviderGuardrails it saves the stored provider back as read, so the upstream credential stays
// the encrypted reference it is. allowChange is the PUT's deploy-permission check, made only when the list differs
// from the current placement.
func (h *LLMProviderHandler) DeployLLMProvider(
	ctx context.Context, ouID string, providerID string, gateways []string, allowChange func() error,
) (*LLMProviderPlacement, error) {
	provider, err := h.providerSvc.Get(ctx, providerID, ouID)
	if err != nil {
		return nil, err
	}
	if provider == nil {
		return nil, errors.New("provider service returned an empty provider")
	}
	modkit.AuditResource(ctx, "llm-provider", provider.UUID.String(), provider.Configuration.Handle)
	// Before any placement read: a detach the guard learns of drops the import's placement.
	if err := h.providerSvc.RequireEditableLoaded(ctx, ouID, provider); err != nil {
		return nil, err
	}
	requested, err := h.providerSvc.ResolveGatewayHandles(ouID, gateways)
	if err != nil {
		return nil, err
	}
	placed, err := h.providerSvc.GetProviderGatewayMapping(ctx, provider.UUID, ouID, h.deploymentSvc)
	if err != nil {
		return nil, err
	}
	if !sameGatewaySet(requested, placed) {
		if err := allowChange(); err != nil {
			return nil, err
		}
	}
	// The check above held for this placement: the save refuses if another call changed it since, rather than undeploy
	// a gateway the check did not see. The provider is saved back as read, so it also refuses if its configuration
	// changed since, rather than undo that change.
	saveCtx := gwsvc.ExpectProviderRevision(gwsvc.ExpectPlacement(ctx, placed), provider.GatewayConfigUpdatedAt)
	resp, err := h.providerSvc.UpdateAndSync(saveCtx, provider.UUID.String(), ouID, provider, requested, h.deploymentSvc)
	if err != nil {
		return nil, err
	}
	emitPlacementEvents(ctx, resp.Provider, resp.Deployments, resp.Undeployments)
	out := &LLMProviderPlacement{Provider: resp.Provider, Gateways: []string{}, Deployments: resp.Deployments, Undeployments: resp.Undeployments}
	placement, err := h.providerSvc.ProviderPlacement(ctx, ouID, []uuid.UUID{provider.UUID})
	if err != nil {
		return nil, err
	}
	for _, d := range placement[provider.UUID] {
		out.Gateways = append(out.Gateways, d.GatewayName)
	}
	return out, nil
}

// emitPlacementEvents raises the REST PUT's events: deployed for each gateway the provider was newly placed on,
// undeployed for each it was taken off.
func emitPlacementEvents(ctx context.Context, provider *gwmodels.LLMProvider, deployed, undeployed []gwmodels.GatewayDeploymentResult) {
	if provider == nil {
		return
	}
	data := func(gatewayID string) map[string]any {
		return map[string]any{"providerId": provider.UUID.String(), "gatewayId": gatewayID, "provider": provider.Configuration.Handle}
	}
	for _, r := range deployed {
		if r.Success && r.Placed {
			modkit.EmitAlso(ctx, gwaudit.LLMProviderDeployed, data(r.GatewayID))
		}
	}
	for _, r := range undeployed {
		if r.Success {
			modkit.EmitAlso(ctx, gwaudit.LLMProviderUndeployed, data(r.GatewayID))
		}
	}
}

// sameGatewaySet reports whether two gateway lists name the same gateways, in any order.
func sameGatewaySet(a, b []string) bool {
	set := make(map[string]bool, len(a))
	for _, g := range a {
		set[strings.ToLower(g)] = true
	}
	other := make(map[string]bool, len(b))
	for _, g := range b {
		g = strings.ToLower(g)
		if !set[g] {
			return false
		}
		other[g] = true
	}
	return len(set) == len(other)
}

func (h *LLMProviderHandler) GetLLMProviderDeployments(ctx context.Context, ouID string, providerID string, gatewayID *string, status *string) ([]*gwmodels.Deployment, error) {
	return h.deploymentSvc.GetLLMProviderDeployments(ctx, providerID, ouID, gatewayID, status)
}

func (h *LLMProviderHandler) RestoreLLMProviderDeployment(ctx context.Context, ouID string, providerID string, deploymentID string, gatewayID string) (*gwmodels.Deployment, error) {
	return h.deploymentSvc.RestoreLLMProviderDeployment(ctx, providerID, deploymentID, gatewayID, ouID)
}

func (h *LLMProviderHandler) ListLLMProviderConsumers(ctx context.Context, ouID string, providerID string) ([]gwsvc.LLMProviderConsumer, error) {
	return h.providerSvc.ListConsumers(ctx, providerID, ouID)
}
