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

package gwmodels

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
)

// MCPProxy represents an MCP proxy entity.
type MCPProxy struct {
	UUID          uuid.UUID      `gorm:"column:id;primaryKey" json:"uuid"`
	OrgID         string         `gorm:"column:org_id" json:"-"`
	Description   string         `gorm:"column:description" json:"description,omitempty"`
	CreatedBy     string         `gorm:"column:created_by" json:"createdBy,omitempty"`
	Status        string         `gorm:"column:status" json:"status"`
	Configuration MCPProxyConfig `gorm:"column:configuration;serializer:json" json:"configuration"`
	// ProjectUUID and ProjectName are set together for a project-scoped proxy and
	// are both nil for an organization-level proxy.
	ProjectUUID *string `gorm:"column:project_id" json:"projectUuid,omitempty"`
	// ProjectName is read from the project; it isn't stored on the proxy.
	ProjectName *string `gorm:"-" json:"projectName,omitempty"`
	// MCPServerID is the core MCP server the proxy fronts; nil for a URL proxy, whose upstream is its
	// endpoint's, and for a proxy published from a project's agent.
	MCPServerID *string `gorm:"column:mcp_server_id" json:"mcpServerId,omitempty"`

	Artifact  *Artifact          `gorm:"foreignKey:UUID;references:UUID" json:"artifact,omitempty"`
	Endpoints []MCPProxyEndpoint `gorm:"foreignKey:MCPProxyUUID;references:UUID" json:"endpoints,omitempty"`

	OrganizationName string    `gorm:"-" json:"organizationName,omitempty"`
	ID               string    `gorm:"-" json:"id,omitempty"`
	Name             string    `gorm:"-" json:"name,omitempty"`
	Handle           string    `gorm:"-" json:"handle,omitempty"`
	Version          string    `gorm:"-" json:"version,omitempty"`
	CreatedAt        time.Time `gorm:"-" json:"createdAt,omitempty"`
	UpdatedAt        time.Time `gorm:"-" json:"updatedAt,omitempty"`
}

// TableName returns the table name for the MCPProxy model.
func (MCPProxy) TableName() string {
	return "mod_ai_gateway_mcp_proxies"
}

// loadingToDeleteKey marks a context whose MCP proxy loads are for a delete.
type loadingToDeleteKey struct{}

// LoadingToDelete marks ctx for loading an MCP proxy in order to delete it: a project
// proxy whose project is gone then loads without a project name instead of failing.
func LoadingToDelete(ctx context.Context) context.Context {
	return context.WithValue(ctx, loadingToDeleteKey{}, true)
}

// AfterFind reads the project name of a project-scoped proxy through the core. A
// proxy whose project is gone fails to load, unless it is loaded to be deleted.
func (p *MCPProxy) AfterFind(tx *gorm.DB) error {
	if p.ProjectUUID == nil || p.ProjectName != nil {
		return nil
	}
	ctx, core, err := coreOf(tx)
	if err != nil {
		return err
	}
	project, err := core.GetProject(ctx, p.OrgID, *p.ProjectUUID)
	if errors.Is(err, modkit.ErrNotFound) && ctx.Value(loadingToDeleteKey{}) != nil {
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading project %s of MCP proxy %s: %w", *p.ProjectUUID, p.UUID, err)
	}
	p.ProjectName = &project.Name
	return nil
}

// PublishedFromAgent reports whether the proxy was published from a project's agent (its
// Configuration.Source): such a proxy's upstream is the agent's in-cluster address, it is read only,
// and it is never placed on a self-hosted gateway.
func (p *MCPProxy) PublishedFromAgent() bool {
	return p != nil && p.Configuration.Source != nil
}

// FrontsURL reports whether the proxy fronts a public URL of its own rather than an MCP server.
func (p *MCPProxy) FrontsURL() bool {
	return p != nil && p.MCPServerID == nil && p.Configuration.Source == nil
}

// MCPProxyMapping represents an agent-scoped MCP proxy mapping deployment.
type MCPProxyMapping struct {
	UUID               uuid.UUID      `gorm:"column:id;primaryKey" json:"uuid"`
	OrgID              string         `gorm:"column:org_id" json:"-"`
	SourceMCPProxyUUID uuid.UUID      `gorm:"column:source_mcp_proxy_id" json:"sourceMcpProxyUuid"`
	Description        string         `gorm:"column:description" json:"description,omitempty"`
	Status             string         `gorm:"column:status" json:"status"`
	Configuration      MCPProxyConfig `gorm:"column:configuration;serializer:json" json:"configuration"`

	Artifact       *Artifact `gorm:"foreignKey:UUID;references:UUID" json:"artifact,omitempty"`
	SourceMCPProxy *MCPProxy `gorm:"foreignKey:SourceMCPProxyUUID;references:UUID" json:"sourceMcpProxy,omitempty"`
}

// TableName returns the table name for the MCPProxyMapping model.
func (MCPProxyMapping) TableName() string {
	return "mod_ai_gateway_mcp_proxy_mappings"
}

// MCPProxyConfig represents the MCP proxy configuration stored in JSON.
//
// The config carries two shapes. On the parent org-level MCPProxy it holds shared
// metadata only (Name/Version/Context/Vhost) — per-endpoint gateway settings live on
// the endpoint rows (MCPProxyEndpoint.Configuration). An (endpoint, environment)
// artifact or an agent-scoped MCPProxyMapping populates the flat root-level fields
// (flattened from the bound endpoint's config). The deployment YAML builder reads
// only the flat root-level fields. A proxy that fronts an MCP server has no Upstream:
// the gateway's pull adds the server's.
type MCPProxyConfig struct {
	Name       string          `json:"name,omitempty"`
	Version    string          `json:"version,omitempty"`
	Context    *string         `json:"context,omitempty"`
	Vhost      *string         `json:"vhost,omitempty"`
	Upstream   UpstreamConfig  `json:"upstream,omitempty"`
	Resilience *Resilience     `json:"resilience,omitempty"`
	Policies   []MCPPolicy     `json:"policies,omitempty"`
	Security   *SecurityConfig `json:"security,omitempty"`
	// Source records the Integration Platform component endpoint a project-scoped
	// proxy was published from. Nil for organization-level proxies.
	Source *MCPProxySource `json:"source,omitempty"`
	// SubscriptionPlans lists the handles of the subscription plans the proxy offers. Empty: it offers none.
	SubscriptionPlans []string `json:"subscriptionPlans,omitempty"`
	// SpecVersions, Tools, Prompts and Resources are a URL proxy's upstream's, as last fetched from it; empty
	// for a proxy that fronts an MCP server, whose are the server's. A per-environment artifact carries
	// SpecVersions only.
	SpecVersions []string        `json:"specVersions,omitempty"`
	Tools        json.RawMessage `json:"tools,omitempty"`
	Prompts      json.RawMessage `json:"prompts,omitempty"`
	Resources    json.RawMessage `json:"resources,omitempty"`
}

// MCPProxySource identifies the component endpoint an MCP proxy was published from.
type MCPProxySource struct {
	ComponentName string `json:"componentName"`
	EndpointName  string `json:"endpointName"`
}

// MCPProxyEndpoint is the deployable proxy definition. One endpoint can be deployed
// to 1..N environments through MCPProxyEndpointEnvironment. Within a parent proxy an
// endpoint handle is unique (uq_mcp_endpoint_handle) and an environment maps to at
// most one endpoint (uq_proxy_env_single on the join table).
type MCPProxyEndpoint struct {
	UUID          uuid.UUID         `gorm:"column:id;primaryKey" json:"uuid"`
	OrgID         string            `gorm:"column:org_id" json:"-"`
	MCPProxyUUID  uuid.UUID         `gorm:"column:mcp_proxy_id" json:"mcpProxyUuid"`
	Handle        string            `gorm:"column:handle" json:"handle"`
	Name          string            `gorm:"column:name" json:"name,omitempty"`
	Status        string            `gorm:"column:status" json:"status"`
	Configuration MCPEndpointConfig `gorm:"column:configuration;serializer:json" json:"configuration"`
	CreatedAt     time.Time         `gorm:"column:created_at" json:"createdAt,omitempty"`
	UpdatedAt     time.Time         `gorm:"column:updated_at" json:"updatedAt,omitempty"`

	Environments []MCPProxyEndpointEnvironment `gorm:"foreignKey:EndpointUUID;references:UUID" json:"environments,omitempty"`
}

// TableName returns the table name for the MCPProxyEndpoint model.
func (MCPProxyEndpoint) TableName() string {
	return "mod_ai_gateway_mcp_proxy_endpoints"
}

// BeforeCreate copies the proxy's organization.
func (e *MCPProxyEndpoint) BeforeCreate(tx *gorm.DB) (err error) {
	if e.OrgID == "" {
		e.OrgID, err = orgIDOf(tx, "mod_ai_gateway_mcp_proxies", e.MCPProxyUUID)
	}
	return err
}

// MCPProxyEndpointEnvironment maps one endpoint to one environment and holds the
// stable gateway artifact identity (ArtifactUUID) and deployment status for that
// (endpoint, environment) deployment. MCPProxyUUID is denormalized from the endpoint
// so the DB can enforce uq_proxy_env_single (one endpoint per environment per proxy).
type MCPProxyEndpointEnvironment struct {
	EndpointUUID    uuid.UUID `gorm:"column:endpoint_id;primaryKey" json:"endpointUuid"`
	EnvironmentUUID uuid.UUID `gorm:"column:environment_id;primaryKey" json:"environmentUuid"`
	OrgID           string    `gorm:"column:org_id" json:"-"`
	MCPProxyUUID    uuid.UUID `gorm:"column:mcp_proxy_id" json:"mcpProxyUuid"`
	ArtifactUUID    uuid.UUID `gorm:"column:artifact_id" json:"artifactUuid"`
	Status          string    `gorm:"column:status" json:"status"`
	CreatedAt       time.Time `gorm:"column:created_at" json:"createdAt,omitempty"`
	// RequestedGatewayUUID is the caller's explicit egress gateway choice for this
	// binding. Request-scoped only: placement is derived from deployment_status on read,
	// so there is nothing to persist. gorm:"-" keeps it out of every query.
	RequestedGatewayUUID *string `gorm:"-" json:"-"`
}

// TableName returns the table name for the MCPProxyEndpointEnvironment model.
func (MCPProxyEndpointEnvironment) TableName() string {
	return "mod_ai_gateway_mcp_proxy_endpoint_environments"
}

// BeforeCreate copies the proxy's organization.
func (e *MCPProxyEndpointEnvironment) BeforeCreate(tx *gorm.DB) (err error) {
	if e.CreatedAt.IsZero() {
		e.CreatedAt = time.Now().UTC().Truncate(time.Microsecond)
	}
	if e.OrgID == "" {
		e.OrgID, err = orgIDOf(tx, "mod_ai_gateway_mcp_proxies", e.MCPProxyUUID)
	}
	return err
}

// MCPEndpointConfig is the gateway settings stored on one endpoint's configuration
// JSON. The upstream, its credential, tools and MCP versions are the core MCP server's
// the proxy fronts; only a project proxy's binding keeps an Upstream, the address of
// its source component. The stable gateway artifact identity for a given (endpoint,
// environment) deployment is on the join row (MCPProxyEndpointEnvironment.ArtifactUUID).
// Agent MCP configurations do not deploy their own artifacts; they reference the
// endpoint's per-environment artifact.
type MCPEndpointConfig struct {
	Upstream   *UpstreamEndpoint `json:"upstream,omitempty"`
	Resilience *Resilience       `json:"resilience,omitempty"`
	Policies   []MCPPolicy       `json:"policies,omitempty"`
	Security   *SecurityConfig   `json:"security,omitempty"`
	// ReleaseBindingName is the source component's release binding a project proxy binding was resolved from,
	// when it was given one. Unset on org proxies.
	ReleaseBindingName string `json:"releaseBindingName,omitempty"`
}

// MCP proxy per-environment deployment status values reported on read.
const (
	MCPDeploymentStatusDeploying   = "Deploying"
	MCPDeploymentStatusDeployed    = "Deployed"
	MCPDeploymentStatusUndeploying = "Undeploying"
	MCPDeploymentStatusUndeployed  = "Undeployed"
	MCPDeploymentStatusFailed      = "Failed"
)

// MCPDeploymentStatusOf is the MCP API's word for the status a user is shown. MCP keeps its own vocabulary.
func MCPDeploymentStatusOf(status UserStatus) string {
	switch status.Status {
	case DeploymentStatusPending, DeploymentStatusDeploying:
		return MCPDeploymentStatusDeploying
	case DeploymentStatusDeployed:
		return MCPDeploymentStatusDeployed
	case DeploymentStatusUndeploying:
		return MCPDeploymentStatusUndeploying
	case DeploymentStatusFailed:
		return MCPDeploymentStatusFailed
	default:
		return MCPDeploymentStatusUndeployed
	}
}

// MCPPolicy represents a policy attached to an MCP proxy.
type MCPPolicy struct {
	Name               string                 `json:"name" yaml:"name"`
	Version            string                 `json:"version" yaml:"version"`
	DisplayName        string                 `json:"displayName,omitempty" yaml:"displayName,omitempty"`
	ExecutionCondition *string                `json:"executionCondition,omitempty" yaml:"executionCondition,omitempty"`
	Params             map[string]interface{} `json:"params,omitempty" yaml:"params,omitempty"`
}

// MCPProxyDTO is the request/response body for an MCP proxy. Its gateway settings (Resilience,
// Policies, Security, Gateways) are one internal endpoint's: the service keeps one endpoint per proxy,
// in Endpoints, and the body never shows it.
type MCPProxyDTO struct {
	Context     *string    `json:"context,omitempty"`
	CreatedAt   *time.Time `json:"createdAt,omitempty"`
	CreatedBy   *string    `json:"createdBy,omitempty"`
	Description *string    `json:"description,omitempty"`
	// Gateways are the gateways the proxy is placed on, by handle. On update, nil keeps the placement and an
	// empty list undeploys the proxy everywhere.
	Gateways  []string `json:"gateways,omitempty"`
	ID        string   `json:"id"`
	InCatalog bool     `json:"inCatalog"`
	// McpServer is the handle of the core MCP server the proxy fronts; nil for a URL proxy.
	McpServer *string `json:"mcpServer,omitempty"`
	// Upstream is the public URL a URL proxy fronts, with how to authenticate to it; nil for a proxy that
	// fronts an MCP server.
	Upstream   *MCPProxyUpstream `json:"upstream,omitempty"`
	Resilience *Resilience       `json:"resilience,omitempty"`
	Policies   *[]MCPPolicy      `json:"policies,omitempty"`
	Security   *SecurityConfig   `json:"security,omitempty"`
	Name       string            `json:"name"`
	UpdatedAt  *time.Time        `json:"updatedAt,omitempty"`
	Version    string            `json:"version"`
	Vhost      *string           `json:"vhost,omitempty"`
	// SubscriptionPlans are the handles of the plans the proxy offers. On update, leaving it out keeps
	// the stored list and an empty list offers none.
	SubscriptionPlans *[]string `json:"subscriptionPlans,omitempty"`
	// McpSpecVersions, Tools, Prompts and Resources are a URL proxy's upstream's, read only.
	McpSpecVersions []string        `json:"mcpSpecVersions,omitempty"`
	Tools           json.RawMessage `json:"tools,omitempty"`
	Prompts         json.RawMessage `json:"prompts,omitempty"`
	Resources       json.RawMessage `json:"resources,omitempty"`
	// ProjectName is the project the proxy lives in, the document's project-id annotation; nil for an org
	// proxy.
	ProjectName *string `json:"-"`
	// Endpoints is the proxy's one internal endpoint, built from the gateway settings above.
	Endpoints []MCPProxyEndpointDTO `json:"-"`
	// Placement is where the proxy is deployed, one entry per gateway; the document reports it in
	// status.gateways. nil means not read.
	Placement []MCPGatewayPlacement `json:"-"`
	// Import is the mark of a proxy a gateway created and still manages; nil for any other proxy. The document
	// reports it as status.managed.
	Import *ImportedArtifact `json:"-"`
}

// MCPProxyUpstream is the URL a URL proxy fronts. On a write, Auth.Value carries a new credential; a read
// never returns it.
type MCPProxyUpstream struct {
	URL  string                `json:"url"`
	Auth *MCPProxyUpstreamAuth `json:"auth,omitempty"`
}

// MCPProxyUpstreamAuth is how a URL proxy authenticates to its upstream.
type MCPProxyUpstreamAuth struct {
	Type   string  `json:"type"`
	Header *string `json:"header,omitempty"`
	Value  *string `json:"value,omitempty"`
}

// MCPGatewayPlacement is one gateway an MCP proxy is placed on, with its state there.
type MCPGatewayPlacement struct {
	DeploymentSummary
}

// MCPProxyEndpointDTO is one endpoint in an MCP proxy request/response body. On write,
// Gateways names the gateways the endpoint is deployed to; the service resolves each to its
// environment and fills Environments, the stored shape. On read, Gateways lists the gateways
// the endpoint is placed on and Environments reports each (endpoint, environment) binding.
type MCPProxyEndpointDTO struct {
	ID           string                      `json:"id"`
	Name         string                      `json:"name,omitempty"`
	Resilience   *Resilience                 `json:"resilience,omitempty"`
	Policies     *[]MCPPolicy                `json:"policies,omitempty"`
	Security     *SecurityConfig             `json:"security,omitempty"`
	Gateways     []string                    `json:"gateways,omitempty"`
	Environments []MCPEndpointEnvironmentDTO `json:"environments,omitempty"`
}

// MCPEndpointEnvironmentDTO is one endpoint→environment binding. EnvironmentUUID is
// the target environment; DeploymentStatus is response-only (Deployed/Undeployed).
// GatewayID is the caller's explicit egress gateway choice on write (optional: inferred
// when the environment has exactly one egress gateway, required when it has more than
// one; placement is fixed once deployed) and is echoed back on read as the gateway the
// binding is actually deployed to.
type MCPEndpointEnvironmentDTO struct {
	EnvironmentUUID  string  `json:"environmentUuid"`
	DeploymentStatus string  `json:"deploymentStatus,omitempty"`
	GatewayID        *string `json:"gatewayId,omitempty"`
}

// MCPPolicyAvailabilityResponse lists MCP policies reported by active gateways.
type MCPPolicyAvailabilityResponse struct {
	Count int32                    `json:"count"`
	List  []MCPPolicyAvailableItem `json:"list"`
}

// MCPPolicyAvailableItem identifies one gateway-installed policy version.
type MCPPolicyAvailableItem struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// MCPProxyListItem is the list representation for an MCP proxy.
type MCPProxyListItem struct {
	Context     *string    `json:"context,omitempty"`
	CreatedAt   *time.Time `json:"createdAt,omitempty"`
	CreatedBy   *string    `json:"createdBy,omitempty"`
	Description *string    `json:"description,omitempty"`
	ID          *string    `json:"id,omitempty"`
	McpServer   *string    `json:"mcpServer,omitempty"`
	Name        *string    `json:"name,omitempty"`
	ProjectName *string    `json:"-"`
	Status      *string    `json:"status,omitempty"`
	UpdatedAt   *time.Time `json:"updatedAt,omitempty"`
	Version     *string    `json:"version,omitempty"`
	// Import is the mark of a proxy a gateway created and still manages; nil for any other proxy.
	Import *ImportedArtifact `json:"-"`
	// Placement is where an imported proxy is deployed; nil for any other proxy (not read).
	Placement []MCPGatewayPlacement `json:"-"`
}

// MCPProxyListResponse is the response body for listing MCP proxies.
type MCPProxyListResponse struct {
	Count      int                `json:"count"`
	List       []MCPProxyListItem `json:"list"`
	Pagination PaginationInfo     `json:"pagination"`
}
