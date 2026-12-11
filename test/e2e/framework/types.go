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

package framework

import (
	"encoding/json"
	"time"
)

// ---------------------------------------------------------------------------
// Error
// ---------------------------------------------------------------------------

// ErrorResponse matches the standard API error envelope.
type ErrorResponse struct {
	Message string `json:"message"`
	Code    string `json:"code"`
	Reason  string `json:"reason,omitempty"`
}

// ---------------------------------------------------------------------------
// Organization
// ---------------------------------------------------------------------------

type OrganizationResponse struct {
	Name        string    `json:"name"`
	DisplayName string    `json:"displayName"`
	Description string    `json:"description"`
	Namespace   string    `json:"namespace"`
	CreatedAt   time.Time `json:"createdAt"`
}

type OrganizationListItem struct {
	Name string `json:"name"`
}

type OrganizationListResponse struct {
	Organizations []OrganizationListItem `json:"organizations"`
	Total         int                    `json:"total"`
	Limit         int                    `json:"limit"`
	Offset        int                    `json:"offset"`
}

// ---------------------------------------------------------------------------
// Project
// ---------------------------------------------------------------------------
// Agent
// ---------------------------------------------------------------------------

type Repository struct {
	URL     string `json:"url"`
	Branch  string `json:"branch"`
	AppPath string `json:"appPath,omitempty"`
}

type AgentKindRef struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type Provisioning struct {
	Type       string        `json:"type"`
	Repository *Repository   `json:"repository,omitempty"`
	AgentKind  *AgentKindRef `json:"agentKind,omitempty"`
}

type AgentType struct {
	Type    string `json:"type"`
	SubType string `json:"subType,omitempty"`
}

type EnvironmentVariable struct {
	Key         string `json:"key"`
	Value       string `json:"value,omitempty"`
	IsSensitive bool   `json:"isSensitive,omitempty"`
	SecretRef   string `json:"secretRef,omitempty"`
}

type InputInterfaceSchema struct {
	Path string `json:"path"`
}

type InputInterface struct {
	Type     string                `json:"type"`
	Port     int                   `json:"port,omitempty"`
	BasePath string                `json:"basePath,omitempty"`
	Schema   *InputInterfaceSchema `json:"schema,omitempty"`
}

type BuildpackConfig struct {
	Language        string `json:"language"`
	LanguageVersion string `json:"languageVersion,omitempty"`
	RunCommand      string `json:"runCommand,omitempty"`
}

type DockerConfig struct {
	DockerfilePath string `json:"dockerfilePath"`
}

type BuildConfig struct {
	Type      string           `json:"type"`
	Buildpack *BuildpackConfig `json:"buildpack,omitempty"`
	Docker    *DockerConfig    `json:"docker,omitempty"`
}

type RuntimeConfigs struct {
	Env             []EnvironmentVariable `json:"env,omitempty"`
	Language        string                `json:"language,omitempty"`
	LanguageVersion string                `json:"languageVersion,omitempty"`
	RunCommand      string                `json:"runCommand,omitempty"`
}

type AuthInfo struct {
	Type  string  `json:"type"`
	In    string  `json:"in"`
	Name  string  `json:"name"`
	Value *string `json:"value,omitempty"`
}

type EnvironmentVariableConfig struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

type CreateAgentRequest struct {
	Name           string          `json:"name"`
	DisplayName    string          `json:"displayName"`
	Description    string          `json:"description,omitempty"`
	Provisioning   Provisioning    `json:"provisioning"`
	AgentType      AgentType       `json:"agentType"`
	Build          *BuildConfig    `json:"build,omitempty"`
	RuntimeConfigs *RuntimeConfigs `json:"runtimeConfigs,omitempty"`
	InputInterface *InputInterface `json:"inputInterface,omitempty"`
}

type UpdateAgentRequest struct {
	DisplayName string `json:"displayName"`
	Description string `json:"description"`
}

// AgentDocumentAPIVersion is the apiVersion of every resource document.
const AgentDocumentAPIVersion = "ai-control-plane.choreolabs.com/v1"

// AgentDocument is an agent as the API reads and writes it.
type AgentDocument struct {
	APIVersion string        `json:"apiVersion"`
	Kind       string        `json:"kind"`
	Metadata   AgentMetadata `json:"metadata"`
	Spec       AgentSpec     `json:"spec"`
	Status     *AgentStatus  `json:"status,omitempty"`
}

// AnnotationProjectID is the annotation that names the project a project-scoped document lives in.
const AnnotationProjectID = "ai-control-plane.choreolabs.com/project-id"

// AnnotationAgent is the annotation that names the agent an agent-scoped document (AgentModelConfig,
// AgentMcpConfig) belongs to. Its value is the agent's handle, and it must match the agent in the request path.
const AnnotationAgent = "ai-control-plane.choreolabs.com/agent"

// projectAnnotations returns the annotations that place a document in project.
func projectAnnotations(project string) map[string]string {
	return map[string]string{AnnotationProjectID: project}
}

// agentAnnotations returns the annotations that place a document in project under agent.
func agentAnnotations(project, agent string) map[string]string {
	return map[string]string{AnnotationProjectID: project, AnnotationAgent: agent}
}

// Project is the project the agent document lives in.
func (m AgentMetadata) Project() string { return m.Annotations[AnnotationProjectID] }

type AgentMetadata struct {
	Name              string            `json:"name"`
	Annotations       map[string]string `json:"annotations,omitempty"`
	UID               string            `json:"uid,omitempty"`
	CreationTimestamp *time.Time        `json:"creationTimestamp,omitempty"`
}

type AgentSpec struct {
	DisplayName  string            `json:"displayName"`
	Description  string            `json:"description,omitempty"`
	Provisioning Provisioning      `json:"provisioning"`
	AgentType    AgentType         `json:"agentType"`
	Labels       map[string]string `json:"labels,omitempty"`
}

type AgentStatus struct {
	State string `json:"state,omitempty"`
}

type AgentListResponse struct {
	Count      int             `json:"count"`
	List       []AgentDocument `json:"list"`
	Pagination struct {
		Limit  int `json:"limit"`
		Offset int `json:"offset"`
		Total  int `json:"total"`
	} `json:"pagination"`
}

// Document wraps the request in the Agent document the API takes for the given project.
func (r CreateAgentRequest) Document(project string) AgentDocument {
	return AgentDocument{
		APIVersion: AgentDocumentAPIVersion,
		Kind:       "Agent",
		Metadata:   AgentMetadata{Name: r.Name, Annotations: projectAnnotations(project)},
		Spec: AgentSpec{
			DisplayName:  r.DisplayName,
			Description:  r.Description,
			Provisioning: r.Provisioning,
			AgentType:    r.AgentType,
		},
	}
}

type AgentIdentityEnvironmentView struct {
	EnvironmentName  string `json:"environmentName"`
	ProvisioningType string `json:"provisioningType"`
	Status           string `json:"status"`
	AgentID          string `json:"agentId,omitempty"`
	ClientID         string `json:"clientId,omitempty"`
	LastError        string `json:"lastError,omitempty"`
	RequestedBy      string `json:"requestedBy,omitempty"`
}

type AgentIdentityActionRequest struct {
	Environment string `json:"environment"`
}

type AgentRegenerateSecretResponse struct {
	EnvironmentName        string `json:"environmentName"`
	ProvisioningType       string `json:"provisioningType"`
	ClientID               string `json:"clientId"`
	ClientSecret           string `json:"clientSecret"`
	Status                 string `json:"status"`
	WorkloadRefreshWarning string `json:"workloadRefreshWarning,omitempty"`
}

type AgentRevokeSecretResponse struct {
	EnvironmentName        string `json:"environmentName"`
	ClientID               string `json:"clientId"`
	Status                 string `json:"status"`
	WorkloadRefreshWarning string `json:"workloadRefreshWarning,omitempty"`
}

// ---------------------------------------------------------------------------
// Agent Catalog / Kinds
// ---------------------------------------------------------------------------

// KindConfigSchemaEntry defines a single runtime configuration parameter
// exposed by a published agent kind.
type KindConfigSchemaEntry struct {
	Name         string  `json:"name"`
	IsSecret     bool    `json:"isSecret"`
	IsMandatory  bool    `json:"isMandatory"`
	DefaultValue *string `json:"defaultValue"`
}

type PublishKindRequest struct {
	KindName        string                  `json:"kindName"`
	KindDisplayName string                  `json:"kindDisplayName"`
	KindDescription string                  `json:"kindDescription,omitempty"`
	Version         string                  `json:"version"`
	BuildName       string                  `json:"buildName"`
	ConfigSchema    []KindConfigSchemaEntry `json:"configSchema,omitempty"`
}

type PublishKindResponse struct {
	KindName    string `json:"kindName"`
	Version     string `json:"version"`
	Description string `json:"description,omitempty"`
}

type TokenRequest struct {
	ExpiresIn string `json:"expires_in,omitempty"`
}

type TokenResponse struct {
	Token     string `json:"token"`
	ExpiresAt int64  `json:"expires_at"`
	IssuedAt  int64  `json:"issued_at"`
	TokenType string `json:"token_type"`
}

// ---------------------------------------------------------------------------

// ProjectDocument is a project as the API reads and writes it.
type ProjectDocument struct {
	APIVersion string          `json:"apiVersion"`
	Kind       string          `json:"kind"`
	Metadata   ProjectMetadata `json:"metadata"`
	Spec       ProjectSpec     `json:"spec"`
}

type ProjectMetadata struct {
	Name              string     `json:"name"`
	UID               string     `json:"uid,omitempty"`
	CreationTimestamp *time.Time `json:"creationTimestamp,omitempty"`
}

type ProjectSpec struct {
	DisplayName string  `json:"displayName"`
	Description *string `json:"description,omitempty"`
}

type ProjectListResponse struct {
	Count      int               `json:"count"`
	List       []ProjectDocument `json:"list"`
	Pagination struct {
		Limit  int `json:"limit"`
		Offset int `json:"offset"`
		Total  int `json:"total"`
	} `json:"pagination"`
}

// ---------------------------------------------------------------------------
// Environment
// ---------------------------------------------------------------------------

type EnvironmentResponse struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	DataplaneRef string    `json:"dataplaneRef"`
	DisplayName  string    `json:"displayName"`
	IsProduction bool      `json:"isProduction"`
	DnsPrefix    string    `json:"dnsPrefix"`
	CreatedAt    time.Time `json:"createdAt"`
}

// EnvironmentListResponse is a JSON array of Environment objects.
// The API returns a bare array, not an envelope.
type EnvironmentListResponse []EnvironmentResponse

type ThunderInstanceResponse struct {
	EnvName      string `json:"envName"`
	DisplayName  string `json:"displayName"`
	IsProduction bool   `json:"isProduction"`
	IssuerURL    string `json:"issuerUrl"`
	TokenURL     string `json:"tokenUrl"`
	JWKSURL      string `json:"jwksUrl"`
	Namespace    string `json:"namespace"`
}

type ThunderInstanceListResponse struct {
	ThunderInstances []ThunderInstanceResponse `json:"thunderInstances"`
}

// ---------------------------------------------------------------------------
// Gateway
// ---------------------------------------------------------------------------

type CreateGatewayRequest struct {
	Name           string   `json:"name"`
	DisplayName    string   `json:"displayName"`
	GatewayType    string   `json:"gatewayType"`
	Vhost          string   `json:"vhost"`
	RuntimeUrl     string   `json:"runtimeUrl,omitempty"`
	Region         string   `json:"region,omitempty"`
	IsCritical     *bool    `json:"isCritical,omitempty"`
	EnvironmentIds []string `json:"environmentIds,omitempty"`
}

// GatewayDocument is a Gateway resource document; only the fields the suites read are declared.
type GatewayDocument struct {
	Metadata struct {
		Name string `json:"name"`
		UID  string `json:"uid"`
	} `json:"metadata"`
	Spec struct {
		DisplayName string `json:"displayName"`
		Hosting     string `json:"hosting"`
		Type        string `json:"type"`
	} `json:"spec"`
	Status struct {
		State string `json:"state"`
	} `json:"status"`
}

type GatewayListResponse struct {
	Count int               `json:"count"`
	List  []GatewayDocument `json:"list"`
}

// ---------------------------------------------------------------------------
// Deployment Pipeline
// ---------------------------------------------------------------------------

type DeploymentPipelineResponse struct {
	Name        string    `json:"name"`
	DisplayName string    `json:"displayName"`
	Description string    `json:"description"`
	OrgName     string    `json:"orgName"`
	CreatedAt   time.Time `json:"createdAt"`
}

type DeploymentPipelineListResponse struct {
	DeploymentPipelines []DeploymentPipelineResponse `json:"deploymentPipelines"`
	Total               int                          `json:"total"`
	Limit               int                          `json:"limit"`
	Offset              int                          `json:"offset"`
}

// ---------------------------------------------------------------------------
// LLM Common Types
// ---------------------------------------------------------------------------

type UpstreamAuth struct {
	Type   string  `json:"type"`
	Header *string `json:"header,omitempty"`
	Value  *string `json:"value,omitempty"`
}

type UpstreamEndpoint struct {
	URL  *string       `json:"url,omitempty"`
	Ref  *string       `json:"ref,omitempty"`
	Auth *UpstreamAuth `json:"auth,omitempty"`
}

type UpstreamConfig struct {
	Main    *UpstreamEndpoint `json:"main,omitempty"`
	Sandbox *UpstreamEndpoint `json:"sandbox,omitempty"`
}

type LLMPolicyPath struct {
	Path    string         `json:"path"`
	Methods []string       `json:"methods"`
	Params  map[string]any `json:"params,omitempty"`
}

type LLMPolicy struct {
	Name    string          `json:"name"`
	Version string          `json:"version"`
	Paths   []LLMPolicyPath `json:"paths"`
}

// ---------------------------------------------------------------------------
// LLM Provider Template
// ---------------------------------------------------------------------------

type LLMProviderTemplateMetadataAuth struct {
	Type        string `json:"type"`
	Header      string `json:"header"`
	ValuePrefix string `json:"valuePrefix,omitempty"`
}

type LLMProviderTemplateMetadata struct {
	EndpointURL string                           `json:"endpointUrl,omitempty"`
	Auth        *LLMProviderTemplateMetadataAuth `json:"auth,omitempty"`
}

// LLMProviderTemplateSpec is the spec of an LlmProviderTemplate document.
type LLMProviderTemplateSpec struct {
	DisplayName string                       `json:"displayName"`
	Description string                       `json:"description,omitempty"`
	Metadata    *LLMProviderTemplateMetadata `json:"metadata,omitempty"`
}

// LLMProviderTemplateDocument is an LLM provider template as a document.
type LLMProviderTemplateDocument struct {
	APIVersion string                  `json:"apiVersion"`
	Kind       string                  `json:"kind"`
	Metadata   DocumentMetadata        `json:"metadata"`
	Spec       LLMProviderTemplateSpec `json:"spec"`
}

// LLMProviderTemplateList is the list envelope of templates.
type LLMProviderTemplateList struct {
	Count int                           `json:"count"`
	List  []LLMProviderTemplateDocument `json:"list"`
}

// ---------------------------------------------------------------------------
// LLM Provider
// ---------------------------------------------------------------------------

type SecurityAPIKey struct {
	Enabled bool   `json:"enabled"`
	Key     string `json:"key"`
	In      string `json:"in"`
}

type SecurityIdentity struct {
	Enabled bool `json:"enabled"`
}

type SecurityConfig struct {
	Enabled  bool              `json:"enabled"`
	APIKey   *SecurityAPIKey   `json:"apiKey,omitempty"`
	Identity *SecurityIdentity `json:"identity,omitempty"`
}

type LLMAccessControl struct {
	Mode       string   `json:"mode"`
	Exceptions []string `json:"exceptions,omitempty"`
}

// LLMProviderAPIVersion and LLMProviderKind identify an LLM provider document.
const (
	LLMProviderAPIVersion = "ai-control-plane.choreolabs.com/v1"
	LLMProviderKind       = "LlmProvider"
)

type DocumentMetadata struct {
	Name              string     `json:"name"`
	UID               string     `json:"uid,omitempty"`
	CreationTimestamp *time.Time `json:"creationTimestamp,omitempty"`
}

// LLMProviderSpec is a core LLM provider: what it is and where its upstream is. How gateways serve it is its
// gateway config (LLMProviderGatewayConfig).
type LLMProviderSpec struct {
	DisplayName string         `json:"displayName"`
	Description *string        `json:"description,omitempty"`
	Template    string         `json:"template"`
	Upstream    UpstreamConfig `json:"upstream"`
}

// LLMProviderGatewayConfig is the AI Gateway's settings of a provider. A PUT replaces the whole config, so a change
// starts from the config a GET returns.
type LLMProviderGatewayConfig struct {
	Context       string            `json:"context,omitempty"`
	Vhost         *string           `json:"vhost,omitempty"`
	Resilience    map[string]any    `json:"resilience,omitempty"`
	AccessControl *LLMAccessControl `json:"accessControl,omitempty"`
	RateLimiting  map[string]any    `json:"rateLimiting,omitempty"`
	Policies      []LLMPolicy       `json:"policies,omitempty"`
	Security      *SecurityConfig   `json:"security,omitempty"`
	InCatalog     *bool             `json:"inCatalog,omitempty"`
	// Gateways is the placement: nil keeps it on a PUT, an empty list undeploys everywhere.
	Gateways []string `json:"gateways,omitzero"`
	Warnings []string `json:"warnings,omitempty"`
}

type LLMProviderDocument struct {
	APIVersion string           `json:"apiVersion"`
	Kind       string           `json:"kind"`
	Metadata   DocumentMetadata `json:"metadata"`
	Spec       LLMProviderSpec  `json:"spec"`
}

// ---------------------------------------------------------------------------
// LLM Proxy
// ---------------------------------------------------------------------------

// LLMProxyKind identifies an LLM proxy document.
const LLMProxyKind = "LlmProxy"

type LLMProxyMetadata struct {
	Name        string            `json:"name"`
	Annotations map[string]string `json:"annotations,omitempty"`
	UID         string            `json:"uid,omitempty"`
}

// Project is the project the proxy document lives in.
func (m LLMProxyMetadata) Project() string { return m.Annotations[AnnotationProjectID] }

type LLMProxySpec struct {
	Provider    string      `json:"provider"`
	Version     string      `json:"version"`
	Context     string      `json:"context,omitempty"`
	Description *string     `json:"description,omitempty"`
	Policies    []LLMPolicy `json:"policies,omitempty"`
	// Gateways is the placement: nil keeps it on a PUT, an empty list undeploys everywhere.
	Gateways []string `json:"gateways,omitzero"` // omitzero keeps an empty, non-nil list: it undeploys everywhere
}

// LLMProxyDocument is an LLM proxy as the API reads and writes it.
type LLMProxyDocument struct {
	APIVersion string           `json:"apiVersion"`
	Kind       string           `json:"kind"`
	Metadata   LLMProxyMetadata `json:"metadata"`
	Spec       LLMProxySpec     `json:"spec"`
	Status     *struct {
		Gateways []Obj `json:"gateways,omitempty"`
	} `json:"status,omitempty"`
}

// NewLLMProxyDocument returns a proxy document in project over the provider handle.
func NewLLMProxyDocument(project, name, provider string, gateways ...string) LLMProxyDocument {
	return LLMProxyDocument{
		APIVersion: LLMProviderAPIVersion, Kind: LLMProxyKind,
		Metadata: LLMProxyMetadata{Name: name, Annotations: projectAnnotations(project)},
		Spec:     LLMProxySpec{Provider: provider, Version: "v1.0", Context: "/" + name, Gateways: gateways},
	}
}

type LLMProxyListResponse struct {
	List  []LLMProxyDocument `json:"list"`
	Count int                `json:"count"`
}

// ---------------------------------------------------------------------------
// MCP Proxy
// ---------------------------------------------------------------------------

// MCPPolicy is a policy attached to an MCP proxy. Unlike LLMPolicy it carries a
// flat params map rather than per-path entries.
type MCPPolicy struct {
	Name               string         `json:"name"`
	Version            string         `json:"version"`
	DisplayName        string         `json:"displayName,omitempty"`
	ExecutionCondition *string        `json:"executionCondition,omitempty"`
	Params             map[string]any `json:"params,omitempty"`
}

// MCPGatewayPlacement is one gateway an MCP proxy endpoint is placed on, as the document's
// status reports it.
type MCPGatewayPlacement struct {
	GatewayID   string `json:"gatewayId"`
	GatewayName string `json:"gatewayName,omitempty"`
	Status      string `json:"status"`
	Endpoint    string `json:"endpoint,omitempty"`
	Vhost       string `json:"vhost,omitempty"`
}

// MCPProxyStatus is the server-reported state of an MCP proxy: where each endpoint is placed.
type MCPProxyStatus struct {
	CreatedBy string                `json:"createdBy,omitempty"`
	Gateways  []MCPGatewayPlacement `json:"gateways,omitempty"`
}

// MCPProxyEndpoint is one deployable endpoint of an MCP proxy: the gateway settings (policies, security) its MCP
// server is served with on the gateways it lists; the server derives each gateway's environment. ID is unique within
// the parent proxy, and a gateway carries one endpoint of a proxy.
type MCPProxyEndpoint struct {
	ID       string          `json:"id"`
	Name     string          `json:"name,omitempty"`
	Policies []MCPPolicy     `json:"policies,omitempty"`
	Security *SecurityConfig `json:"security,omitempty"`
	Gateways []string        `json:"gateways,omitempty"`
}

// MCPProxyAPIVersion, MCPProxyKind and MCPProxyScopeKind identify MCP proxy documents.
const (
	MCPProxyAPIVersion = "ai-control-plane.choreolabs.com/v1"
	MCPProxyKind       = "McpProxy"
	MCPProxyScopeKind  = "McpProxyScope"
)

// MCPProxySpec is the desired state of an MCP proxy. It fronts a core MCP server (McpServer), which gives it its
// upstream and tools; the gateway settings live on each endpoint, and where each endpoint is placed is reported in
// the document's status.
type MCPProxySpec struct {
	DisplayName string  `json:"displayName"`
	Description *string `json:"description,omitempty"`
	Version     string  `json:"version"`
	Context     *string `json:"context,omitempty"`
	Vhost       *string `json:"vhost,omitempty"`
	McpServer   string  `json:"mcpServer,omitempty"`
	InCatalog   bool    `json:"inCatalog,omitempty"`
	// Endpoints are the deployable endpoint definitions. Each endpoint is deployed to the
	// gateways listed in its Gateways block on create/update.
	Endpoints   []MCPProxyEndpoint `json:"endpoints,omitempty"`
	ProjectName *string            `json:"projectName,omitempty"`
	// SubscriptionPlans are the handles of the plans the proxy offers (needs the ai-hub module).
	SubscriptionPlans []string `json:"subscriptionPlans,omitempty"`
}

type MCPProxyDocument struct {
	APIVersion string           `json:"apiVersion"`
	Kind       string           `json:"kind"`
	Metadata   DocumentMetadata `json:"metadata"`
	Spec       MCPProxySpec     `json:"spec"`
	Status     *MCPProxyStatus  `json:"status,omitempty"`
}

// MCPProxyListResponse is the collection payload. List rows are sparsely populated: they
// carry the shared metadata but no endpoints.
type MCPProxyListResponse struct {
	Count int                `json:"count"`
	List  []MCPProxyDocument `json:"list"`
}

// MCPProxyScopeSpec is a scope's desired state. The action naming it is Metadata.Name, not a
// spec field, because renaming a scope means deleting and recreating it.
//
// On update the server reads an absent key as "keep the stored value", so the write fields
// must be able to say "absent" and "empty" apart: Description is a pointer (nil omits the
// key, &"" clears it) and Tools carries no omitempty (nil marshals to null, which the server
// also reads as absent, and []string{} to [], which unbinds every tool).
type MCPProxyScopeSpec struct {
	Scope       string   `json:"scope,omitempty"`
	Description *string  `json:"description,omitempty"`
	Tools       []string `json:"tools"`
}

type MCPProxyScopeDocument struct {
	APIVersion string            `json:"apiVersion"`
	Kind       string            `json:"kind"`
	Metadata   DocumentMetadata  `json:"metadata"`
	Spec       MCPProxyScopeSpec `json:"spec"`
}

type MCPProxyScopeListResponse struct {
	Count int                     `json:"count"`
	List  []MCPProxyScopeDocument `json:"list"`
}

type AgentIdentityRoleRequest struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Scopes      []string `json:"scopes,omitempty"`
}

type AgentIdentityRoleResponse struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type AgentIdentityAssignment struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

type AgentIdentityAssignmentsRequest struct {
	Assignments []AgentIdentityAssignment `json:"assignments"`
}

type AgentIdentityRoleAssignmentsResponse struct {
	Agents []AgentIdentityAssignment `json:"agents"`
}

type AgentIdentityAgent struct {
	AgentName      string `json:"agentName"`
	ProjectName    string `json:"projectName"`
	Status         string `json:"status"`
	ThunderAgentID string `json:"thunderAgentId,omitempty"`
}

type AgentIdentityAgentListResponse struct {
	Agents []AgentIdentityAgent `json:"agents"`
}

type SecurityRuntimeProbeResponse struct {
	NonRoot                    bool   `json:"non_root"`
	RootFilesystemReadOnly     bool   `json:"root_filesystem_read_only"`
	TmpWritable                bool   `json:"tmp_writable"`
	ServiceAccountTokenPresent bool   `json:"service_account_token_present"`
	EffectiveCapabilitiesDrop  bool   `json:"effective_capabilities_dropped"`
	NoNewPrivileges            bool   `json:"no_new_privileges"`
	NoNewPrivilegesEvidence    string `json:"no_new_privileges_evidence"`
	SeccompEnabled             bool   `json:"seccomp_enabled"`
	SyscallConfined            bool   `json:"syscall_confined"`
	SyscallConfinementEvidence string `json:"syscall_confinement_evidence"`
}

type SecurityNetworkProbeResponse struct {
	Target     string `json:"target"`
	Outcome    string `json:"outcome"`
	Evidence   string `json:"evidence"`
	HTTPStatus *int   `json:"http_status"`
}

type SecurityIdentityProbeResponse struct {
	Configured      bool     `json:"configured"`
	TokenMinted     bool     `json:"token_minted"`
	StatusCode      *int     `json:"status_code"`
	RequestedScopes []string `json:"requested_scopes"`
	GrantedScopes   []string `json:"granted_scopes"`
	OAuthError      string   `json:"oauth_error"`
}

type SecurityMCPProbeResponse struct {
	Tool           string `json:"tool"`
	Phase          string `json:"phase"`
	TokenMinted    bool   `json:"token_minted"`
	HTTPStatus     *int   `json:"http_status"`
	Authorized     bool   `json:"authorized"`
	ResultReceived bool   `json:"result_received"`
	Error          string `json:"error"`
}

// ---------------------------------------------------------------------------
// MCP Server
// ---------------------------------------------------------------------------

// MCPServerKind identifies a core MCP server document.
const MCPServerKind = "McpServer"

// MCPServerUpstream is where an MCP server is reached, and the credential the gateway sends it.
type MCPServerUpstream struct {
	URL  string        `json:"url"`
	Auth *UpstreamAuth `json:"auth,omitempty"`
}

// MCPServerSpec is a core MCP server: its upstream and what it offers, as fetch-server-info reports it.
type MCPServerSpec struct {
	DisplayName     string            `json:"displayName"`
	Description     *string           `json:"description,omitempty"`
	Upstream        MCPServerUpstream `json:"upstream"`
	MCPSpecVersions []string          `json:"mcpSpecVersions,omitempty"`
	Tools           []map[string]any  `json:"tools,omitempty"`
	Prompts         []map[string]any  `json:"prompts,omitempty"`
	Resources       []map[string]any  `json:"resources,omitempty"`
	ServerInfo      map[string]any    `json:"serverInfo,omitempty"`
}

type MCPServerDocument struct {
	APIVersion string           `json:"apiVersion"`
	Kind       string           `json:"kind"`
	Metadata   DocumentMetadata `json:"metadata"`
	Spec       MCPServerSpec    `json:"spec"`
}

// MCPServerInfoFetchRequest is the body for /mcp-servers/fetch-server-info.
type MCPServerInfoFetchRequest struct {
	URL  string        `json:"url"`
	Auth *UpstreamAuth `json:"auth,omitempty"`
}

// MCPServerInfoFetchResponse is what an MCP server reports about itself.
type MCPServerInfoFetchResponse struct {
	ServerInfo        map[string]any   `json:"serverInfo,omitempty"`
	Tools             []map[string]any `json:"tools,omitempty"`
	Prompts           []map[string]any `json:"prompts,omitempty"`
	Resources         []map[string]any `json:"resources,omitempty"`
	SupportedVersions []string         `json:"supportedVersions,omitempty"`
}

// ---------------------------------------------------------------------------
// LLM API Key
// ---------------------------------------------------------------------------

type CreateLLMAPIKeyRequest struct {
	Name        *string `json:"name,omitempty"`
	DisplayName *string `json:"displayName,omitempty"`
	ExpiresAt   *string `json:"expiresAt,omitempty"`
}

type CreateLLMAPIKeyResponse struct {
	Status  string  `json:"status"`
	Message string  `json:"message"`
	KeyID   *string `json:"keyId,omitempty"`
	ApiKey  *string `json:"apiKey,omitempty"`
}

// ---------------------------------------------------------------------------
// Agent API Key
// ---------------------------------------------------------------------------

type CreateAgentAPIKeyRequest struct {
	DisplayName string `json:"displayName"`
	ExpiresAt   string `json:"expiresAt"`
}

type CreateAgentAPIKeyResponse struct {
	Status  string `json:"status"`
	Message string `json:"message"`
	KeyID   string `json:"keyId"`
	ApiKey  string `json:"apiKey"`
}

// ---------------------------------------------------------------------------
// Agent Configuration (env vars, resource configs)
// ---------------------------------------------------------------------------

// AgentGatewayConfiguration mirrors the AI Gateway's agent configuration read.
type AgentGatewayConfiguration struct {
	ProjectName          string `json:"projectName"`
	AgentName            string `json:"agentName"`
	Environment          string `json:"environment"`
	EnableApiKeySecurity bool   `json:"enableApiKeySecurity"`
}

type ResourceRequests struct {
	CPU    string `json:"cpu"`
	Memory string `json:"memory"`
}

type ResourceLimits struct {
	CPU    string `json:"cpu"`
	Memory string `json:"memory"`
}

type ResourceConfig struct {
	Requests ResourceRequests `json:"requests"`
	Limits   ResourceLimits   `json:"limits"`
}

type AutoScalingConfig struct {
	Enabled     bool `json:"enabled"`
	MinReplicas int  `json:"minReplicas,omitempty"`
	MaxReplicas int  `json:"maxReplicas,omitempty"`
}

type UpdateAgentResourceConfigsRequest struct {
	Replicas    int               `json:"replicas"`
	Resources   ResourceConfig    `json:"resources"`
	AutoScaling AutoScalingConfig `json:"autoScaling"`
}

type AgentResourceConfigsResponse struct {
	Replicas    int               `json:"replicas"`
	Resources   ResourceConfig    `json:"resources"`
	AutoScaling AutoScalingConfig `json:"autoScaling"`
}

// ---------------------------------------------------------------------------
// Agent Model Configuration
// ---------------------------------------------------------------------------

// AgentConfigDocument is an agent's model configuration (kind AgentModelConfig) or MCP configuration (kind AgentMcpConfig).
type AgentConfigDocument struct {
	APIVersion string             `json:"apiVersion"`
	Kind       string             `json:"kind"`
	Metadata   AgentMetadata      `json:"metadata"`
	Spec       AgentConfigSpec    `json:"spec"`
	Status     *AgentConfigStatus `json:"status,omitempty"`
}

type AgentConfigSpec struct {
	Description          string                      `json:"description,omitempty"`
	ProviderName         string                      `json:"providerName,omitempty"`
	ProxyName            string                      `json:"proxyName,omitempty"`
	Configuration        map[string]any              `json:"configuration,omitempty"`
	EnvironmentVariables []EnvironmentVariableConfig `json:"environmentVariables,omitempty"`
}

type AgentConfigStatus struct {
	URL              string      `json:"url,omitempty"`
	AuthInfo         *AuthInfo   `json:"authInfo,omitempty"`
	ProxyUuid        string      `json:"proxyUuid,omitempty"`
	ProxyName        string      `json:"proxyName,omitempty"`
	ProviderUuid     string      `json:"providerUuid,omitempty"`
	ProviderPolicies []LLMPolicy `json:"providerPolicies,omitempty"`
}

type AgentConfigListResponse struct {
	Count int                   `json:"count"`
	List  []AgentConfigDocument `json:"list"`
}

// NewModelConfigDocument returns a model configuration binding agent to an LLM provider.
func NewModelConfigDocument(project, agent, name, provider string) AgentConfigDocument {
	return AgentConfigDocument{
		APIVersion: AgentDocumentAPIVersion, Kind: "AgentModelConfig",
		Metadata: AgentMetadata{Name: name, Annotations: agentAnnotations(project, agent)},
		Spec:     AgentConfigSpec{ProviderName: provider},
	}
}

// NewMCPConfigDocument returns an MCP configuration binding agent to an MCP proxy.
func NewMCPConfigDocument(project, agent, name, proxy string) AgentConfigDocument {
	return AgentConfigDocument{
		APIVersion: AgentDocumentAPIVersion, Kind: "AgentMcpConfig",
		Metadata: AgentMetadata{Name: name, Annotations: agentAnnotations(project, agent)},
		Spec:     AgentConfigSpec{ProxyName: proxy},
	}
}

// ---------------------------------------------------------------------------
// Traces (agent-manager-observer)
// ---------------------------------------------------------------------------

type TraceOverview struct {
	TraceID   string    `json:"traceId"`
	RootSpan  string    `json:"rootSpanName,omitempty"`
	StartTime time.Time `json:"startTime"`
	Duration  int64     `json:"duration,omitempty"`
	SpanCount int       `json:"spanCount,omitempty"`
}

type TraceOverviewListResponse struct {
	Traces []TraceOverview `json:"traces"`
	Total  int             `json:"total,omitempty"`
}

type SpanSummary struct {
	SpanID    string    `json:"spanId"`
	SpanName  string    `json:"spanName"`
	StartTime time.Time `json:"startTime"`
	Duration  int64     `json:"duration,omitempty"`
}

type SpanSummaryListResponse struct {
	Spans []SpanSummary `json:"spans"`
}

// ---------------------------------------------------------------------------
// Builds
// ---------------------------------------------------------------------------

type BuildOverview struct {
	BuildName string     `json:"buildName"`
	Status    *string    `json:"status,omitempty"`
	ImageID   *string    `json:"imageId,omitempty"`
	StartedAt time.Time  `json:"startedAt"`
	EndedAt   *time.Time `json:"endedAt,omitempty"`
}

type BuildsListResponse struct {
	Builds []BuildOverview `json:"builds"`
	Total  int32           `json:"total"`
	Limit  int32           `json:"limit"`
	Offset int32           `json:"offset"`
}

type LogEntry struct {
	Timestamp time.Time `json:"timestamp"`
	Log       string    `json:"log"`
	LogLevel  string    `json:"logLevel"`
}

type LogsResponse struct {
	Logs       []LogEntry `json:"logs"`
	TotalCount int32      `json:"totalCount"`
	TookMs     float32    `json:"tookMs"`
}

type BuildStep struct {
	Type    string `json:"type"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

type BuildDetailsResponse struct {
	BuildName       string      `json:"buildName"`
	Status          *string     `json:"status,omitempty"`
	ImageID         *string     `json:"imageId,omitempty"`
	Percent         *float32    `json:"percent,omitempty"`
	Steps           []BuildStep `json:"steps,omitempty"`
	DurationSeconds *int32      `json:"durationSeconds,omitempty"`
	StartedAt       time.Time   `json:"startedAt"`
	EndedAt         *time.Time  `json:"endedAt,omitempty"`
}

// ---------------------------------------------------------------------------
// Deployments
// ---------------------------------------------------------------------------

type DeployAgentRequest struct {
	ImageID                   string                `json:"imageId"`
	Env                       []EnvironmentVariable `json:"env,omitempty"`
	EnableAutoInstrumentation *bool                 `json:"enableAutoInstrumentation,omitempty"`
}

type DeployAgentResponse struct {
	AgentName   string `json:"agentName"`
	ProjectName string `json:"projectName"`
	ImageID     string `json:"imageId"`
	Environment string `json:"environment"`
}

type DeploymentEndpoint struct {
	Name       string `json:"name"`
	URL        string `json:"url"`
	Visibility string `json:"visibility"`
}

type DeploymentDetailsResponse struct {
	ImageID                string               `json:"imageId"`
	Status                 string               `json:"status"`
	LastDeployed           time.Time            `json:"lastDeployed"`
	Endpoints              []DeploymentEndpoint `json:"endpoints"`
	EnvironmentDisplayName *string              `json:"environmentDisplayName,omitempty"`
}

// ---------------------------------------------------------------------------
// Endpoints
// ---------------------------------------------------------------------------

type EndpointSchema struct {
	Content string `json:"content"`
}

type EndpointConfiguration struct {
	URL          string          `json:"url"`
	EndpointName string          `json:"endpointName"`
	Visibility   string          `json:"visibility"`
	Schema       *EndpointSchema `json:"schema,omitempty"`
}

// ---------------------------------------------------------------------------
// Agent Chat Invocation
// ---------------------------------------------------------------------------

type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type AgentChatRequest struct {
	Messages []ChatMessage `json:"messages"`
}

// ---------------------------------------------------------------------------
// Metrics
// ---------------------------------------------------------------------------

type MetricDataPoint struct {
	Time  string  `json:"time"`
	Value float64 `json:"value"`
}

type MetricsResponse struct {
	CPUUsage       []MetricDataPoint `json:"cpuUsage"`
	CPURequests    []MetricDataPoint `json:"cpuRequests"`
	CPULimits      []MetricDataPoint `json:"cpuLimits"`
	Memory         []MetricDataPoint `json:"memory"`
	MemoryRequests []MetricDataPoint `json:"memoryRequests"`
	MemoryLimits   []MetricDataPoint `json:"memoryLimits"`
}

// --- Deployment pipeline & promotion ---

// TargetEnvironmentRef references a target environment within a promotion path.
type TargetEnvironmentRef struct {
	Name string `json:"name"`
}

// PromotionPath defines a source environment and the environments it can promote to.
type PromotionPath struct {
	SourceEnvironmentRef  string                 `json:"sourceEnvironmentRef"`
	TargetEnvironmentRefs []TargetEnvironmentRef `json:"targetEnvironmentRefs"`
}

// CreateDeploymentPipelineRequest is the body for creating an org deployment pipeline.
type CreateDeploymentPipelineRequest struct {
	DisplayName    string          `json:"displayName"`
	Description    *string         `json:"description,omitempty"`
	ProjectName    *string         `json:"projectName,omitempty"`
	PromotionPaths []PromotionPath `json:"promotionPaths"`
}

// PromoteAgentRequest is the body for promoting an agent from one environment to another.
type PromoteAgentRequest struct {
	SourceEnvironment         string                `json:"sourceEnvironment"`
	TargetEnvironment         string                `json:"targetEnvironment"`
	UseConfigFromSourceEnv    *bool                 `json:"useConfigFromSourceEnv,omitempty"`
	Env                       []EnvironmentVariable `json:"env,omitempty"`
	EnableAutoInstrumentation *bool                 `json:"enableAutoInstrumentation,omitempty"`
}

// PromoteAgentResponse is the 202 body returned by the promote endpoint.
type PromoteAgentResponse struct {
	AgentName         string `json:"agentName"`
	ProjectName       string `json:"projectName"`
	SourceEnvironment string `json:"sourceEnvironment"`
	TargetEnvironment string `json:"targetEnvironment"`
}

// --- Subscription plans (AI Hub module, /api/v1/subscription-plans) ---

// PlanLimit is one window of a built-in condition: count per timeAmount timeUnit.
type PlanLimit struct {
	Count      int64  `json:"count"`
	TimeAmount int    `json:"timeAmount,omitempty"`
	TimeUnit   string `json:"timeUnit"`
}

// PlanConditionParams are a built-in condition's settings.
type PlanConditionParams struct {
	Limits   []PlanLimit `json:"limits,omitempty"`
	OnExceed string      `json:"onExceed,omitempty"`
}

// PlanCondition is one condition of a subscription plan.
type PlanCondition struct {
	ID     string              `json:"id,omitempty"`
	Type   string              `json:"type"`
	Params PlanConditionParams `json:"params"`
}

// PlanAPIVersion and PlanKind are the envelope of a subscription plan document.
const (
	PlanAPIVersion = "ai-control-plane.choreolabs.com/v1"
	PlanKind       = "SubscriptionPlan"
)

// SubscriptionPlanRequest creates (POST) or updates (PUT) a subscription plan. It is sent as a document: ID is
// metadata.name (on PUT, the plan's handle), the rest is spec. Omitted spec fields are kept on update.
type SubscriptionPlanRequest struct {
	ID          string
	DisplayName string
	Description *string
	Status      string
	Conditions  []PlanCondition
	Pricing     map[string]any
}

// MarshalJSON sends the request as a plan document.
func (r SubscriptionPlanRequest) MarshalJSON() ([]byte, error) {
	type spec struct {
		DisplayName string          `json:"displayName,omitempty"`
		Description *string         `json:"description,omitempty"`
		Status      string          `json:"status,omitempty"`
		Conditions  []PlanCondition `json:"conditions,omitempty"`
		Pricing     map[string]any  `json:"pricing,omitempty"`
	}
	return json.Marshal(map[string]any{
		"apiVersion": PlanAPIVersion, "kind": PlanKind,
		"metadata": map[string]any{"name": r.ID},
		"spec": spec{
			DisplayName: r.DisplayName, Description: r.Description, Status: r.Status,
			Conditions: r.Conditions, Pricing: r.Pricing,
		},
	})
}

// SubscriptionPlanResponse is a subscription plan document as the API returns it, read flat: ID is
// metadata.name, Usage is status.usage.
type SubscriptionPlanResponse struct {
	APIVersion  string
	Kind        string
	ID          string
	UID         string
	DisplayName string
	Description string
	Status      string
	Conditions  []PlanCondition
	// Usage is what offers or uses the plan; the plan read returns it, the list doesn't.
	Usage     *SubscriptionPlanUsage
	CreatedAt string
	UpdatedAt string
	// Origin is where the plan was made (metadata.origin).
	Origin string
	// Deprecated is status.deprecated: the plan is read only, kept for its subscriptions.
	Deprecated bool
}

// UnmarshalJSON reads a plan document.
func (p *SubscriptionPlanResponse) UnmarshalJSON(b []byte) error {
	var doc struct {
		APIVersion string `json:"apiVersion"`
		Kind       string `json:"kind"`
		Metadata   struct {
			Name              string `json:"name"`
			UID               string `json:"uid"`
			CreationTimestamp string `json:"creationTimestamp"`
			Origin            string `json:"origin"`
		} `json:"metadata"`
		Spec struct {
			DisplayName string          `json:"displayName"`
			Description string          `json:"description"`
			Status      string          `json:"status"`
			Conditions  []PlanCondition `json:"conditions"`
		} `json:"spec"`
		Status *struct {
			UpdateTimestamp string                 `json:"updateTimestamp"`
			Usage           *SubscriptionPlanUsage `json:"usage"`
			Deprecated      bool                   `json:"deprecated"`
		} `json:"status"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return err
	}
	*p = SubscriptionPlanResponse{
		APIVersion: doc.APIVersion, Kind: doc.Kind, ID: doc.Metadata.Name, UID: doc.Metadata.UID,
		DisplayName: doc.Spec.DisplayName, Description: doc.Spec.Description, Status: doc.Spec.Status,
		Conditions: doc.Spec.Conditions, CreatedAt: doc.Metadata.CreationTimestamp,
		Origin: doc.Metadata.Origin,
	}
	if doc.Status != nil {
		p.UpdatedAt = doc.Status.UpdateTimestamp
		p.Usage, p.Deprecated = doc.Status.Usage, doc.Status.Deprecated
	}
	return nil
}

// SubscriptionPlanUsage is what offers or uses a plan. A plan in use (one with subscriptions) keeps its name,
// conditions and expiry; an offer alone doesn't lock it.
type SubscriptionPlanUsage struct {
	InUse         bool `json:"inUse"`
	MCPProxies    int  `json:"mcpProxies"`
	Subscriptions int  `json:"subscriptions"`
}

// SubscriptionPlanListResponse is a page of subscription plans.
type SubscriptionPlanListResponse struct {
	List       []SubscriptionPlanResponse `json:"list"`
	Count      int                        `json:"count"`
	Pagination struct {
		Total  int `json:"total"`
		Offset int `json:"offset"`
		Limit  int `json:"limit"`
	} `json:"pagination"`
}

// APIErrorResponse is the plans API's error body.
type APIErrorResponse struct {
	Status  string `json:"status"`
	Code    string `json:"code"`
	Message string `json:"message"`
}
