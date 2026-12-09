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
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// redeployRequested is the reason recorded when a deploy names a gateway the artifact is already placed on.
const redeployRequested = "deploy requested"

// placementSummary is the artifact's state on gateway, as status.gateways reports it. A gateway with no status row
// for the artifact reads UNDEPLOYED.
func placementSummary(
	ctx context.Context, repo gwrepo.DeploymentRepository, ouID string, artifactUUID uuid.UUID, gateway *gwmodels.Gateway,
) (*gwmodels.DeploymentSummary, error) {
	rows, err := repo.StatusRecordsFor(ctx, ouID, []uuid.UUID{artifactUUID})
	if err != nil {
		return nil, fmt.Errorf("failed to read the placement on gateway %s: %w", gateway.Name, err)
	}
	summary := &gwmodels.DeploymentSummary{
		GatewayID:   gateway.UUID,
		GatewayName: gateway.Name,
		Status:      gwmodels.DeploymentStatusUndeployed,
		VHost:       gateway.Vhost,
	}
	for _, row := range rows {
		if row.GatewayUUID != gateway.UUID {
			continue
		}
		updatedAt := row.UpdatedAt
		summary.Status = gwmodels.UserStatusOf(row).Status
		summary.DeployedAt = &updatedAt
	}
	return summary, nil
}

// inPlacement reports whether gateway is among the placed gateway ids.
func inPlacement(placed []string, gateway uuid.UUID) bool {
	for _, id := range placed {
		if strings.EqualFold(id, gateway.String()) {
			return true
		}
	}
	return false
}

// withoutGateway is placed without gateway, never nil: an empty list undeploys everywhere.
func withoutGateway(placed []string, gateway uuid.UUID) []string {
	out := make([]string, 0, len(placed))
	for _, id := range placed {
		if !strings.EqualFold(id, gateway.String()) {
			out = append(out, id)
		}
	}
	return out
}

// ProviderDependents reports the LLM proxies that use a provider and are placed on a gateway.
type ProviderDependents interface {
	ProxiesPlacedWithProvider(ctx context.Context, ouID string, providerUUID, gatewayUUID uuid.UUID) ([]string, error)
}

// DeployToGateway places the provider on the gateway named by handle, as a PUT listing it in spec.gateways would. On a
// gateway the provider is already placed on, it renders the current configuration again. placed reports whether the
// gateway is a new placement.
func (s *LLMProviderDeploymentService) DeployToGateway(
	ctx context.Context, providerID, ouID, gatewayHandle string,
) (summary *gwmodels.DeploymentSummary, provider *gwmodels.LLMProvider, placed bool, err error) {
	provider, err = s.resolveProvider(providerID, ouID)
	if err != nil {
		return nil, nil, false, err
	}
	gateway, err := lookupGatewayHandle(s.gatewayRepo, ouID, gatewayHandle, "")
	if err != nil {
		return nil, provider, false, err
	}
	current, err := s.deploymentRepo.PlacedGateways(ctx, ouID, provider.UUID)
	if err != nil {
		return nil, provider, false, fmt.Errorf("failed to list the gateways the provider is placed on: %w", err)
	}
	req := &gwmodels.DeployAPIRequest{GatewayID: gateway.UUID.String()}
	if _, err := s.DeployLLMProvider(provider.UUID.String(), req, ouID); err != nil {
		// The cause stays wrapped, so a context clash or a refused placement is still reported as such.
		return nil, provider, false, fmt.Errorf("%w: %w", gwerr.ErrGatewayDeployFailed, err)
	}
	summary, err = placementSummary(ctx, s.deploymentRepo, ouID, provider.UUID, gateway)
	return summary, provider, !inPlacement(current, gateway.UUID), err
}

// UndeployFromGatewayHandle takes the provider off the gateway named by handle, as a PUT leaving it out of
// spec.gateways would. It refuses while an LLM proxy that uses the provider is placed on that gateway.
func (s *LLMProviderDeploymentService) UndeployFromGatewayHandle(
	ctx context.Context, providerID, ouID, gatewayHandle string, dependents ProviderDependents,
) (*gwmodels.DeploymentSummary, *gwmodels.LLMProvider, error) {
	provider, err := s.resolveProvider(providerID, ouID)
	if err != nil {
		return nil, nil, err
	}
	gateway, err := lookupGatewayHandle(s.gatewayRepo, ouID, gatewayHandle, "")
	if err != nil {
		return nil, provider, err
	}
	current, err := s.deploymentRepo.PlacedGateways(ctx, ouID, provider.UUID)
	if err != nil {
		return nil, provider, fmt.Errorf("failed to list the gateways the provider is placed on: %w", err)
	}
	if !inPlacement(current, gateway.UUID) {
		return nil, provider, fmt.Errorf("%w: the LLM provider is not placed on gateway %q", gwerr.ErrNotPlaced, gateway.Name)
	}
	users, err := dependents.ProxiesPlacedWithProvider(ctx, ouID, provider.UUID, gateway.UUID)
	if err != nil {
		return nil, provider, err
	}
	if len(users) > 0 {
		return nil, provider, fmt.Errorf("%w: LLM proxies %s are deployed on gateway %q; undeploy them first",
			gwerr.ErrProviderInUse, strings.Join(users, ", "), gateway.Name)
	}
	if err := s.UndeployFromGateway(ctx, provider, ouID, gateway.UUID.String()); err != nil {
		return nil, provider, fmt.Errorf("%w: %w", gwerr.ErrGatewayDeployFailed, err)
	}
	summary, err := placementSummary(ctx, s.deploymentRepo, ouID, provider.UUID, gateway)
	return summary, provider, err
}

// ProxiesPlacedWithProvider lists the handles of the LLM proxies that use the provider and are placed on the gateway,
// agents' and monitors' proxies included.
func (s *LLMProxyDeploymentService) ProxiesPlacedWithProvider(
	ctx context.Context, ouID string, providerUUID, gatewayUUID uuid.UUID,
) ([]string, error) {
	count, err := s.proxyRepo.CountByProvider(ouID, providerUUID.String())
	if err != nil {
		return nil, fmt.Errorf("failed to count the provider's LLM proxies: %w", err)
	}
	if count == 0 {
		return nil, nil
	}
	proxies, err := s.proxyRepo.ListByProvider(ouID, providerUUID.String(), count, 0)
	if err != nil {
		return nil, fmt.Errorf("failed to list the provider's LLM proxies: %w", err)
	}
	var users []string
	for _, proxy := range proxies {
		placed, err := s.deploymentRepo.PlacedGateways(ctx, ouID, proxy.UUID)
		if err != nil {
			return nil, fmt.Errorf("failed to list the gateways LLM proxy %s is placed on: %w", proxy.Handle, err)
		}
		if inPlacement(placed, gatewayUUID) {
			users = append(users, proxy.Handle)
		}
	}
	return users, nil
}

// DeployToGateway places a user-managed proxy on the gateway named by handle, as a PUT listing it in spec.gateways
// would. On a gateway the proxy is already placed on, it renders the current configuration again. The proxy's
// provider must be placed on the gateway. placed reports whether the gateway is a new placement.
func (s *LLMProxyDeploymentService) DeployToGateway(
	ctx context.Context, proxyID, ouID, gatewayHandle string,
) (summary *gwmodels.DeploymentSummary, proxy *gwmodels.LLMProxy, placed bool, err error) {
	proxy, gateway, err := s.userManagedProxyAndGateway(ctx, proxyID, ouID, gatewayHandle)
	if err != nil {
		return nil, proxy, false, err
	}
	defer s.lockPlacement(ouID, proxy.Handle)()
	current, err := s.deploymentRepo.PlacedGateways(ctx, ouID, proxy.UUID)
	if err != nil {
		return nil, proxy, false, fmt.Errorf("failed to list the gateways the proxy is placed on: %w", err)
	}
	if inPlacement(current, gateway.UUID) {
		if _, err := s.Redeploy(ctx, proxy, ouID, gateway.UUID, redeployRequested); err != nil {
			return nil, proxy, false, fmt.Errorf("%w: %w", gwerr.ErrGatewayDeployFailed, err)
		}
		summary, err = placementSummary(ctx, s.deploymentRepo, ouID, proxy.UUID, gateway)
		return summary, proxy, false, err
	}
	providerGateways, err := s.deploymentRepo.PlacedGateways(ctx, ouID, proxy.ProviderUUID)
	if err != nil {
		return nil, proxy, false, fmt.Errorf("failed to list the gateways the provider is placed on: %w", err)
	}
	if !inPlacement(providerGateways, gateway.UUID) {
		return nil, proxy, false, fmt.Errorf("%w: deploy the LLM provider to gateway %q first",
			gwerr.ErrProviderNotDeployed, gateway.Name)
	}
	deployed, _, err := s.syncPlacementLocked(ctx, proxy.Handle, ouID, append(current, gateway.UUID.String()))
	if err != nil {
		return nil, proxy, false, err
	}
	for _, result := range deployed {
		if !result.Success {
			return nil, proxy, false, fmt.Errorf("%w: gateway %q: %s", gwerr.ErrGatewayDeployFailed, gateway.Name, result.Error)
		}
	}
	summary, err = placementSummary(ctx, s.deploymentRepo, ouID, proxy.UUID, gateway)
	return summary, proxy, true, err
}

// UndeployFromGatewayHandle takes a user-managed proxy off the gateway named by handle, as a PUT leaving it out of
// spec.gateways would.
func (s *LLMProxyDeploymentService) UndeployFromGatewayHandle(
	ctx context.Context, proxyID, ouID, gatewayHandle string,
) (*gwmodels.DeploymentSummary, *gwmodels.LLMProxy, error) {
	proxy, gateway, err := s.userManagedProxyAndGateway(ctx, proxyID, ouID, gatewayHandle)
	if err != nil {
		return nil, proxy, err
	}
	defer s.lockPlacement(ouID, proxy.Handle)()
	current, err := s.deploymentRepo.PlacedGateways(ctx, ouID, proxy.UUID)
	if err != nil {
		return nil, proxy, fmt.Errorf("failed to list the gateways the proxy is placed on: %w", err)
	}
	if !inPlacement(current, gateway.UUID) {
		return nil, proxy, fmt.Errorf("%w: the LLM proxy is not placed on gateway %q", gwerr.ErrNotPlaced, gateway.Name)
	}
	_, undeployed, err := s.syncPlacementLocked(ctx, proxy.Handle, ouID, withoutGateway(current, gateway.UUID))
	if err != nil {
		return nil, proxy, err
	}
	for _, result := range undeployed {
		if !result.Success {
			return nil, proxy, fmt.Errorf("%w: gateway %q: %s", gwerr.ErrGatewayDeployFailed, gateway.Name, result.Error)
		}
	}
	summary, err := placementSummary(ctx, s.deploymentRepo, ouID, proxy.UUID, gateway)
	return summary, proxy, err
}

// userManagedProxyAndGateway loads the proxy and the gateway a deploy or undeploy names, refusing a proxy AMS
// manages for an agent or monitor.
func (s *LLMProxyDeploymentService) userManagedProxyAndGateway(
	ctx context.Context, proxyID, ouID, gatewayHandle string,
) (*gwmodels.LLMProxy, *gwmodels.Gateway, error) {
	proxy, err := s.proxyByID(proxyID, ouID)
	if err != nil {
		return nil, nil, err
	}
	if err := s.RequireUserManaged(ctx, proxy.Handle, ouID); err != nil {
		return proxy, nil, err
	}
	gateway, err := lookupGatewayHandle(s.gatewayRepo, ouID, gatewayHandle, "")
	if err != nil {
		return proxy, nil, err
	}
	return proxy, gateway, nil
}

// DeployEndpointToGateway places one endpoint of an org-level MCP proxy on the gateway named by handle, as a PUT adding
// the gateway to that endpoint's gateways would; the other endpoints keep their placement. endpointID may be empty
// when the proxy has one endpoint. On a gateway the endpoint is already placed on, the proxy is rendered again, as an
// unchanged PUT renders it. It returns the id of the endpoint deployed, and placed reports whether the gateway is a new
// placement.
func (s *MCPProxyService) DeployEndpointToGateway(
	ctx context.Context, orgUUID, proxyID, endpointID, gatewayHandle string,
) (summary *gwmodels.DeploymentSummary, proxy *gwmodels.MCPProxyDTO, endpoint string, placed bool, err error) {
	proxy, gateway, err := s.orgProxyAndGateway(ctx, orgUUID, proxyID, gatewayHandle)
	if err != nil {
		return nil, proxy, "", false, err
	}
	target, err := endpointToDeploy(proxy, endpointID)
	if err != nil {
		return nil, proxy, "", false, err
	}
	placed = !containsGatewayName(target.Gateways, gateway.Name)
	if placed {
		target.Gateways = append(target.Gateways, gateway.Name)
	}
	updated, err := s.Update(ctx, orgUUID, proxy.ID, placementRequest(proxy))
	if err != nil {
		return nil, proxy, target.ID, false, err
	}
	for _, p := range updated.Placement {
		if p.Endpoint == target.ID && p.GatewayID == gateway.UUID {
			found := p.DeploymentSummary
			return &found, updated, target.ID, placed, nil
		}
	}
	// The write is committed; a placement that could not be read back is reported as just requested.
	return &gwmodels.DeploymentSummary{
		GatewayID: gateway.UUID, GatewayName: gateway.Name, Status: gwmodels.DeploymentStatusPending, VHost: gateway.Vhost,
	}, updated, target.ID, placed, nil
}

// UndeployFromGateway takes an org-level MCP proxy off the gateway named by handle, as a PUT leaving the gateway out of
// the gateways of the endpoint placed there would; the other endpoints keep their placement. A gateway carries at most
// one endpoint of a proxy, so the gateway names the endpoint, whose id is returned. The endpoint's artifact is removed
// from the gateway after the change is saved, so the gateway reads UNDEPLOYING.
func (s *MCPProxyService) UndeployFromGateway(
	ctx context.Context, orgUUID, proxyID, gatewayHandle string,
) (*gwmodels.DeploymentSummary, *gwmodels.MCPProxyDTO, string, error) {
	proxy, gateway, err := s.orgProxyAndGateway(ctx, orgUUID, proxyID, gatewayHandle)
	if err != nil {
		return nil, proxy, "", err
	}
	var target *gwmodels.MCPProxyEndpointDTO
	for i := range proxy.Endpoints {
		if containsGatewayName(proxy.Endpoints[i].Gateways, gateway.Name) {
			target = &proxy.Endpoints[i]
			break
		}
	}
	if target == nil {
		return nil, proxy, "", fmt.Errorf("%w: MCP proxy %q is not placed on gateway %q",
			gwerr.ErrNotPlaced, proxy.ID, gateway.Name)
	}
	remaining := make([]string, 0, len(target.Gateways))
	for _, name := range target.Gateways {
		if name != gateway.Name {
			remaining = append(remaining, name)
		}
	}
	target.Gateways = remaining
	updated, err := s.Update(ctx, orgUUID, proxy.ID, placementRequest(proxy))
	if err != nil {
		return nil, proxy, target.ID, err
	}
	return &gwmodels.DeploymentSummary{
		GatewayID: gateway.UUID, GatewayName: gateway.Name, Status: gwmodels.DeploymentStatusUndeploying, VHost: gateway.Vhost,
	}, updated, target.ID, nil
}

// orgProxyAndGateway loads an org-level MCP proxy as a PUT body would carry it, and the gateway a deploy or undeploy
// names. A project proxy is refused.
func (s *MCPProxyService) orgProxyAndGateway(
	ctx context.Context, orgUUID, proxyID, gatewayHandle string,
) (*gwmodels.MCPProxyDTO, *gwmodels.Gateway, error) {
	proxy, err := s.Get(ctx, orgUUID, proxyID)
	if err != nil {
		return nil, nil, err
	}
	if proxy.ProjectName != nil {
		return proxy, nil, gwerr.ErrMCPProxyProjectOwned
	}
	gateway, err := lookupGatewayHandle(s.gatewayRepo, orgUUID, gatewayHandle, "")
	if err != nil {
		return proxy, nil, err
	}
	return proxy, gateway, nil
}

// endpointToDeploy is the endpoint a deploy names, or the proxy's only endpoint when it names none. A proxy with more
// than one endpoint needs the endpoint named.
func endpointToDeploy(proxy *gwmodels.MCPProxyDTO, endpointID string) (*gwmodels.MCPProxyEndpointDTO, error) {
	id := strings.TrimSpace(endpointID)
	if id == "" {
		if len(proxy.Endpoints) == 1 {
			return &proxy.Endpoints[0], nil
		}
		ids := make([]string, 0, len(proxy.Endpoints))
		for _, endpoint := range proxy.Endpoints {
			ids = append(ids, endpoint.ID)
		}
		return nil, fmt.Errorf("%w: MCP proxy %q has %d endpoints; name the endpoint to deploy (one of %s)",
			httpx.ErrInvalidInput, proxy.ID, len(proxy.Endpoints), strings.Join(ids, ", "))
	}
	for i := range proxy.Endpoints {
		if strings.TrimSpace(proxy.Endpoints[i].ID) == id {
			return &proxy.Endpoints[i], nil
		}
	}
	return nil, fmt.Errorf("%w: MCP proxy %q has no endpoint %q", httpx.ErrInvalidInput, proxy.ID, id)
}

// placementRequest turns a proxy read back by Get into the body of an update: each endpoint names its gateways
// (never nil, so an endpoint left on none is undeployed rather than kept), and the read-only placement is dropped.
func placementRequest(proxy *gwmodels.MCPProxyDTO) *gwmodels.MCPProxyDTO {
	req := *proxy
	req.Placement, req.Gateways = nil, nil
	req.Endpoints = make([]gwmodels.MCPProxyEndpointDTO, len(proxy.Endpoints))
	for i, endpoint := range proxy.Endpoints {
		endpoint.Environments = nil
		if endpoint.Gateways == nil {
			endpoint.Gateways = []string{}
		}
		req.Endpoints[i] = endpoint
	}
	return &req
}

// containsGatewayName reports whether name is among the gateway handles.
func containsGatewayName(handles []string, name string) bool {
	for _, handle := range handles {
		if handle == name {
			return true
		}
	}
	return false
}
