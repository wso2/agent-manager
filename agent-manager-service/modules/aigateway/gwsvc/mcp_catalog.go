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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/mcpcatalogv1"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

// MCPCatalog provides mcp.catalog/v1: it describes an organization MCP proxy
// as it is served, for modules that list it elsewhere (an API portal).
type MCPCatalog struct{ proxies *MCPProxyService }

// NewMCPCatalog creates the catalog over the MCP proxy service.
func NewMCPCatalog(proxies *MCPProxyService) *MCPCatalog { return &MCPCatalog{proxies: proxies} }

var _ mcpcatalogv1.Catalog = (*MCPCatalog)(nil)

// Describe returns the organization MCP proxy with the handle. A proxy that is
// not deployed is returned with mcpcatalogv1.ErrNotDeployed and no URL, so it can
// still be listed.
func (c *MCPCatalog) Describe(ctx context.Context, orgID, handle string) (*mcpcatalogv1.Proxy, error) {
	s := c.proxies
	if s == nil {
		return nil, errors.New("MCP proxies are not available")
	}
	handle = strings.TrimSpace(handle)
	if handle == "" {
		return nil, mcpcatalogv1.ErrNotFound
	}
	proxy, err := s.repo.GetByHandle(ctx, handle, orgID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, gwerr.ErrMCPProxyNotFound) {
			return nil, mcpcatalogv1.ErrNotFound
		}
		return nil, fmt.Errorf("failed to get MCP proxy: %w", err)
	}
	if proxy.ProjectUUID != nil {
		return nil, mcpcatalogv1.ErrProjectOwned
	}
	// Built from the proxy just read, as Get would, so its details, tools and
	// placement all come from the same read.
	dto := convertModelMCPProxyToSpec(proxy)
	if dto == nil {
		return nil, mcpcatalogv1.ErrNotFound
	}
	if err := s.reportMCPPlacement(ctx, orgID, proxy, dto); err != nil {
		return nil, err
	}
	out := &mcpcatalogv1.Proxy{
		ID:          proxy.UUID.String(),
		Handle:      handle,
		Name:        dto.Name,
		Version:     dto.Version,
		Description: valueOrEmpty(dto.Description),
		// The plans it offers, as stored: they are offered on every endpoint.
		SubscriptionPlans: append([]string(nil), proxy.Configuration.SubscriptionPlans...),
	}
	if err := c.describeServer(ctx, orgID, proxy, out); err != nil {
		return nil, err
	}
	// Lite has one environment per organization, so the first deployed
	// binding is the one served.
	for i := range dto.Endpoints {
		endpoint := &dto.Endpoints[i]
		for j := range endpoint.Environments {
			binding := &endpoint.Environments[j]
			if binding.DeploymentStatus != gwmodels.MCPDeploymentStatusDeployed || binding.GatewayID == nil {
				continue
			}
			gateway, err := s.gatewayRepo.GetByUUID(*binding.GatewayID)
			if err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					continue
				}
				return nil, fmt.Errorf("failed to get the MCP proxy's gateway: %w", err)
			}
			// A deployment never points at another organization's gateway; check anyway.
			if gateway.OUID != orgID || strings.TrimSpace(gateway.Vhost) == "" {
				continue
			}
			out.URL = buildMCPProxyURL(gateway, proxy.Configuration)
			return out, nil
		}
	}
	return out, mcpcatalogv1.ErrNotDeployed
}

// describeServer fills in the tools, resources and prompts of the core MCP server the
// proxy fronts: a proxy keeps none of its own.
func (c *MCPCatalog) describeServer(ctx context.Context, orgID string, proxy *gwmodels.MCPProxy, out *mcpcatalogv1.Proxy) error {
	if proxy.MCPServerID == nil {
		return nil
	}
	server, err := c.proxies.coreAPI.GetMCPServerByID(ctx, orgID, *proxy.MCPServerID)
	if err != nil {
		return fmt.Errorf("failed to read the MCP server of MCP proxy %s: %w", proxy.UUID, err)
	}
	for _, list := range []struct {
		name string
		raw  json.RawMessage
		out  *[]map[string]any
	}{{"tools", server.Tools, &out.Tools}, {"resources", server.Resources, &out.Resources}, {"prompts", server.Prompts, &out.Prompts}} {
		if len(list.raw) == 0 {
			continue
		}
		// Numbers stay as written: as float64, a large one in a tool's schema would change.
		dec := json.NewDecoder(bytes.NewReader(list.raw))
		dec.UseNumber()
		if err := dec.Decode(list.out); err != nil {
			return fmt.Errorf("failed to read the %s of MCP server %s: %w", list.name, server.ID, err)
		}
	}
	return nil
}
