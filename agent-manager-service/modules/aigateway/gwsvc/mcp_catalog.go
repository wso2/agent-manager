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
	// Built from the proxy just read, as Get would, so its details and placement
	// all come from the same read.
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
	// AMP 2.x has one environment per organization, so the first deployed
	// binding is the one served. Its gateway comes from the placement just read,
	// which reads only the organization's own gateways.
	for _, placed := range dto.Placement {
		if placed.Status != gwmodels.DeploymentStatusDeployed || strings.TrimSpace(placed.VHost) == "" {
			continue
		}
		out.URL = buildMCPProxyURL(&gwmodels.Gateway{Vhost: placed.VHost}, proxy.Configuration)
		return out, nil
	}
	return out, mcpcatalogv1.ErrNotDeployed
}
