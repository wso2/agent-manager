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

// Package mcpcatalogv1 is the "mcp.catalog/v1" capability: describing an
// organization's MCP proxies as they are served, so another module can list
// them somewhere else, such as an API portal.
package mcpcatalogv1

import (
	"context"
	"errors"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

// ID is the capability of the module that owns MCP proxies.
var ID = modkit.Cap[Catalog]("mcp.catalog/v1")

// ProxyDeleted is the event the provider declares and publishes, in the transaction
// that deletes an MCP proxy, so a module that keeps records about proxies (the AI
// Hub's listings) removes them.
var ProxyDeleted = modkit.ContractTopic[ProxyDeletion]("ai-gateway.mcp_proxy_deleted")

// ProxyDeletion is what ProxyDeleted carries.
type ProxyDeletion struct {
	OrgID   string `json:"orgId"`
	ProxyID string `json:"proxyId"`
}

// Errors Describe returns, matched with errors.Is.
var (
	// ErrNotFound means the organization has no MCP proxy with that handle.
	ErrNotFound = errors.New("MCP proxy not found")
	// ErrProjectOwned means the proxy belongs to a project, not to the organization.
	ErrProjectOwned = errors.New("MCP proxy belongs to a project")
	// ErrNotDeployed means the proxy is not deployed to a gateway, so it has no URL.
	// Describe returns it with the proxy, its URL left empty.
	ErrNotDeployed = errors.New("MCP proxy is not deployed to a gateway")
)

// Proxy is an organization MCP proxy as it is served.
type Proxy struct {
	// ID is the proxy's id; it stays the same when the proxy is renamed.
	ID          string
	Handle      string
	Name        string
	Version     string
	Description string
	// URL is the public URL the gateway serves the proxy on.
	URL string
	// Tools, Resources and Prompts are those of the MCP server the proxy fronts, as
	// the core keeps them, whether or not the proxy is deployed.
	Tools     []map[string]any
	Resources []map[string]any
	Prompts   []map[string]any
	// SubscriptionPlans are the handles of the subscription plans the proxy offers
	// (its Plans tab). Empty: it offers none.
	SubscriptionPlans []string
}

// Catalog describes organization MCP proxies.
type Catalog interface {
	// Describe returns the organization MCP proxy with the handle.
	Describe(ctx context.Context, orgID, handle string) (*Proxy, error)
}
