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

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// resolveMCPEndpointGateways turns each endpoint's requested gateways into the (environment, gateway)
// bindings the service stores. A caller names gateways only; the environment is the one the gateway
// belongs to, so the stored rows, uq_proxy_env_single and agent resolution are what they were.
//
// Everything is checked before anything is written: each endpoint lists at least one gateway (an
// update may list none, which keeps the endpoint undeployed when unplacedAllowed), every
// gateway exists in the organization, can carry egress traffic and belongs to exactly one environment,
// no gateway is listed twice across the proxy, and no two listed gateways share an environment.
func (s *MCPProxyService) resolveMCPEndpointGateways(orgUUID string, endpoints []gwmodels.MCPProxyEndpointDTO, unplacedAllowed bool) error {
	ownerOfGateway := map[string]string{}
	gatewayOfEnv := map[string]string{}
	for i := range endpoints {
		endpoint := &endpoints[i]
		handle := strings.TrimSpace(endpoint.ID)
		if len(endpoint.Environments) > 0 {
			return fmt.Errorf("%w: endpoint %q: environments are not accepted; list the endpoint's gateways instead",
				httpx.ErrInvalidInput, handle)
		}
		if len(endpoint.Gateways) == 0 && !unplacedAllowed {
			return fmt.Errorf("%w: endpoint %q must list at least one gateway", httpx.ErrInvalidInput, handle)
		}
		bindings := make([]gwmodels.MCPEndpointEnvironmentDTO, 0, len(endpoint.Gateways))
		for _, raw := range endpoint.Gateways {
			// spec.endpoints[].gateways names gateways by handle; the lookup is scoped to the organization.
			gateway, err := lookupGatewayHandle(s.gatewayRepo, orgUUID, raw, fmt.Sprintf("endpoint %q: ", handle))
			if err != nil {
				return err
			}
			gatewayID := gateway.UUID.String()
			if owner, seen := ownerOfGateway[gatewayID]; seen {
				if owner == handle {
					return fmt.Errorf("%w: endpoint %q lists gateway %q more than once", httpx.ErrInvalidInput, handle, gateway.Name)
				}
				return fmt.Errorf("%w: gateway %q is listed by endpoints %q and %q; a gateway carries one endpoint of a proxy",
					httpx.ErrInvalidInput, gateway.Name, owner, handle)
			}
			ownerOfGateway[gatewayID] = handle

			if !gateway.IsEgressCapable() {
				return fmt.Errorf("%w: endpoint %q: gateway %q is designated for ingress only",
					httpx.ErrInvalidInput, handle, gateway.Name)
			}

			mappings, err := s.gatewayRepo.GetEnvironmentMappingsByGatewayID(gatewayID)
			if err != nil {
				return fmt.Errorf("failed to list environments for gateway %s: %w", gatewayID, err)
			}
			switch len(mappings) {
			case 0:
				return fmt.Errorf("%w: endpoint %q: gateway %q is not assigned to an environment",
					httpx.ErrInvalidInput, handle, gateway.Name)
			case 1:
			default:
				return fmt.Errorf("%w: endpoint %q: gateway %q serves more than one environment; an MCP proxy needs a gateway of one environment",
					httpx.ErrInvalidInput, handle, gateway.Name)
			}
			envID := mappings[0].EnvironmentUUID.String()
			if other, clash := gatewayOfEnv[envID]; clash {
				return fmt.Errorf("%w: gateways %q and %q belong to the same environment; an MCP proxy is placed on one gateway per environment",
					httpx.ErrInvalidInput, other, gateway.Name)
			}
			gatewayOfEnv[envID] = gateway.Name

			pinned := gatewayID
			bindings = append(bindings, gwmodels.MCPEndpointEnvironmentDTO{EnvironmentUUID: envID, GatewayID: &pinned})
		}
		endpoint.Environments = bindings
	}
	return nil
}

// reportMCPPlacement fills in where each of the proxy's endpoints is placed: the gateways on each
// endpoint (spec.endpoints[].gateways), each (endpoint, environment) binding's status, and the
// per-gateway placement the document reports in status.gateways. A gateway that no longer exists is
// skipped. Deployments are keyed by each binding's own artifact UUID; the proxy's and endpoint's
// UUIDs are never deployed.
//
// A failed read returns the error and leaves the placement unset, so a caller never reports "placed
// nowhere" when the answer is "could not read it".
func (s *MCPProxyService) reportMCPPlacement(ctx context.Context, orgUUID string, proxy *gwmodels.MCPProxy, dto *gwmodels.MCPProxyDTO) error {
	if dto == nil || proxy == nil || s.deploymentRepo == nil {
		return nil
	}

	type binding struct {
		endpoint int
		env      int
	}
	bindingOf := map[uuid.UUID]binding{}
	artifacts := []uuid.UUID{}
	for i := range proxy.Endpoints {
		if i >= len(dto.Endpoints) {
			break
		}
		byEnv := map[string]uuid.UUID{}
		for _, ee := range proxy.Endpoints[i].Environments {
			byEnv[ee.EnvironmentUUID.String()] = ee.ArtifactUUID
		}
		for j := range dto.Endpoints[i].Environments {
			dto.Endpoints[i].Environments[j].DeploymentStatus = gwmodels.MCPDeploymentStatusUndeployed
			artifactUUID := byEnv[dto.Endpoints[i].Environments[j].EnvironmentUUID]
			if artifactUUID == uuid.Nil {
				continue
			}
			bindingOf[artifactUUID] = binding{endpoint: i, env: j}
			artifacts = append(artifacts, artifactUUID)
		}
	}

	placement := []gwmodels.MCPGatewayPlacement{}
	gateways := []string{}
	if len(artifacts) == 0 {
		dto.Placement, dto.Gateways = placement, gateways
		return nil
	}

	rows, err := s.deploymentRepo.StatusRecordsFor(ctx, orgUUID, artifacts)
	if err != nil {
		return fmt.Errorf("failed to read the placement of MCP proxy %s: %w", proxy.UUID, err)
	}
	known, err := s.gatewayRepo.GetByOrganizationID(ctx, orgUUID)
	if err != nil {
		return fmt.Errorf("failed to read the organization's gateways for MCP proxy %s: %w", proxy.UUID, err)
	}
	byGateway := make(map[uuid.UUID]*gwmodels.Gateway, len(known))
	for _, g := range known {
		byGateway[g.UUID] = g
	}

	rowsByArtifact := map[uuid.UUID][]gwmodels.DeploymentStatusRecord{}
	for _, row := range rows {
		rowsByArtifact[row.ArtifactUUID] = append(rowsByArtifact[row.ArtifactUUID], row)
	}
	for _, artifactUUID := range artifacts {
		at := bindingOf[artifactUUID]
		endpointDTO := &dto.Endpoints[at.endpoint]
		envBinding := &endpointDTO.Environments[at.env]
		row := gwmodels.ShownStatusRecord(rowsByArtifact[artifactUUID])
		if row == nil {
			continue
		}
		shown := gwmodels.UserStatusOf(*row)
		envBinding.DeploymentStatus = gwmodels.MCPDeploymentStatusOf(shown)
		if row.StatusDesired != gwmodels.DeploymentStatusDeployed {
			continue
		}
		// One gateway per (artifact, environment) is the invariant, so the placed row names the binding's gateway.
		gatewayID := row.GatewayUUID.String()
		envBinding.GatewayID = &gatewayID
		// An import is the exception: every gateway of the environment that created it runs it, so each is reported.
		for _, placed := range deployedRows(rowsByArtifact[artifactUUID]) {
			gateway, ok := byGateway[placed.GatewayUUID]
			if !ok {
				continue
			}
			// spec.endpoints[].gateways reads back as handles, the form a document writes.
			endpointDTO.Gateways = append(endpointDTO.Gateways, gateway.Name)
			gateways = append(gateways, gateway.Name)
			placement = append(placement, mcpPlacementOf(placed, gateway, gwmodels.UserStatusOf(placed).Status, endpointDTO.ID))
		}
	}
	dto.Placement, dto.Gateways = placement, gateways
	return nil
}

// mcpPlacementOf is one placed binding as status.gateways reports it.
func mcpPlacementOf(row gwmodels.DeploymentStatusRecord, gateway *gwmodels.Gateway, status gwmodels.DeploymentStatus, endpoint string) gwmodels.MCPGatewayPlacement {
	updatedAt := row.UpdatedAt
	return gwmodels.MCPGatewayPlacement{
		Endpoint: endpoint,
		DeploymentSummary: gwmodels.DeploymentSummary{
			GatewayID:   row.GatewayUUID,
			GatewayName: gateway.Name,
			Status:      status,
			DeployedAt:  &updatedAt,
			VHost:       gateway.Vhost,
		},
	}
}

// listMCPPlacement reports, per proxy, the gateways its bindings are placed on, reading the page's status rows
// in one query. Every proxy gets an entry, empty when it is placed nowhere.
func (s *MCPProxyService) listMCPPlacement(
	ctx context.Context, orgUUID string, proxies []*gwmodels.MCPProxy,
) (map[uuid.UUID][]gwmodels.MCPGatewayPlacement, error) {
	out := make(map[uuid.UUID][]gwmodels.MCPGatewayPlacement, len(proxies))
	if s.deploymentRepo == nil || s.gatewayRepo == nil {
		return out, nil
	}
	type binding struct {
		proxy    uuid.UUID
		endpoint string
	}
	bindingOf := map[uuid.UUID]binding{}
	artifacts := []uuid.UUID{}
	for _, proxy := range proxies {
		out[proxy.UUID] = []gwmodels.MCPGatewayPlacement{}
		for i := range proxy.Endpoints {
			for _, ee := range proxy.Endpoints[i].Environments {
				if ee.ArtifactUUID == uuid.Nil {
					continue
				}
				bindingOf[ee.ArtifactUUID] = binding{proxy: proxy.UUID, endpoint: proxy.Endpoints[i].Handle}
				artifacts = append(artifacts, ee.ArtifactUUID)
			}
		}
	}
	if len(artifacts) == 0 {
		return out, nil
	}

	rows, err := s.deploymentRepo.StatusRecordsFor(ctx, orgUUID, artifacts)
	if err != nil {
		return nil, fmt.Errorf("failed to read the placement of the MCP proxies: %w", err)
	}
	known, err := s.gatewayRepo.GetByOrganizationID(ctx, orgUUID)
	if err != nil {
		return nil, fmt.Errorf("failed to read the organization's gateways: %w", err)
	}
	byGateway := make(map[uuid.UUID]*gwmodels.Gateway, len(known))
	for _, g := range known {
		byGateway[g.UUID] = g
	}
	rowsByArtifact := map[uuid.UUID][]gwmodels.DeploymentStatusRecord{}
	for _, row := range rows {
		rowsByArtifact[row.ArtifactUUID] = append(rowsByArtifact[row.ArtifactUUID], row)
	}
	for _, artifactUUID := range artifacts {
		at := bindingOf[artifactUUID]
		for _, placed := range deployedRows(rowsByArtifact[artifactUUID]) {
			gateway, ok := byGateway[placed.GatewayUUID]
			if !ok {
				continue
			}
			out[at.proxy] = append(out[at.proxy], mcpPlacementOf(placed, gateway, gwmodels.UserStatusOf(placed).Status, at.endpoint))
		}
	}
	return out, nil
}

// deployedRows are the rows meant to be deployed.
func deployedRows(rows []gwmodels.DeploymentStatusRecord) []gwmodels.DeploymentStatusRecord {
	var out []gwmodels.DeploymentStatusRecord
	for _, row := range rows {
		if row.StatusDesired == gwmodels.DeploymentStatusDeployed {
			out = append(out, row)
		}
	}
	return out
}

// reportWrittenMCPPlacement reports the placement of a proxy the request has just saved. The write
// is committed, so a failed read does not fail it: each endpoint reports the gateways the request
// named, and the placement is left out of status rather than reported as empty.
func (s *MCPProxyService) reportWrittenMCPPlacement(ctx context.Context, orgUUID string, proxy *gwmodels.MCPProxy,
	dto *gwmodels.MCPProxyDTO, requested []gwmodels.MCPProxyEndpointDTO,
) {
	err := s.reportMCPPlacement(ctx, orgUUID, proxy, dto)
	if err == nil || dto == nil {
		return
	}
	s.logger.Warn("Saved an MCP proxy but could not read its placement", "proxyID", proxy.UUID, "ouID", orgUUID, "error", err)
	gatewaysOf := make(map[string][]string, len(requested))
	for _, endpoint := range requested {
		gatewaysOf[strings.TrimSpace(endpoint.ID)] = endpoint.Gateways
	}
	dto.Placement, dto.Gateways = nil, nil
	for i := range dto.Endpoints {
		dto.Endpoints[i].Gateways = append([]string(nil), gatewaysOf[strings.TrimSpace(dto.Endpoints[i].ID)]...)
		dto.Gateways = append(dto.Gateways, dto.Endpoints[i].Gateways...)
	}
}
