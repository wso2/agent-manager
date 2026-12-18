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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwutil"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwaudit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwperm"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/ssrf"
)

// The gateway's toolsets, as its MCP tools call them.
type DeploymentToolsetHandler interface {
	GetAgentDeployments(ctx context.Context, ouID string, projectName string, agentName string) ([]*gwmodels.DeploymentResponse, error)
}

type LLMProviderToolsetHandler interface {
	// GetLLMProvider reads a provider by handle or UUID.
	GetLLMProvider(ctx context.Context, ouID string, providerID string) (*gwmodels.LLMProvider, error)
	// ListLLMGuardrails lists the guardrail catalog of the provider's gateways,
	// or of the org's gateways when the provider is placed on none.
	ListLLMGuardrails(ctx context.Context, ouID string, providerID string) (*gwmodels.PolicyCatalogResponse, error)
	// AddLLMProviderToCatalog puts a provider back in the catalog.
	AddLLMProviderToCatalog(ctx context.Context, ouID string, providerID string) (*gwmodels.LLMProvider, error)
	// UpdateLLMProviderGuardrails reads the provider once, saves change(its guardrails) and redeploys it. An
	// error from change is returned as is, and nothing is saved.
	UpdateLLMProviderGuardrails(ctx context.Context, ouID string, providerID string, change func([]gwmodels.LLMPolicy) ([]gwmodels.LLMPolicy, error)) (*gwmodels.LLMProvider, []gwmodels.GatewayDeploymentResult, error)
	// DeployLLMProvider sets the gateways the provider is placed on, by handle, and redeploys it. allowChange is
	// called when the list differs from the current placement; its error is returned as is, and nothing is saved.
	DeployLLMProvider(ctx context.Context, ouID string, providerID string, gateways []string, allowChange func() error) (*LLMProviderPlacement, error)
	GetLLMProviderDeployments(ctx context.Context, ouID string, providerID string, gatewayID *string, status *string) ([]*gwmodels.Deployment, error)
	RestoreLLMProviderDeployment(ctx context.Context, ouID string, providerID string, deploymentID string, gatewayID string) (*gwmodels.Deployment, error)
	ListLLMProviderConsumers(ctx context.Context, ouID string, providerID string) ([]gwsvc.LLMProviderConsumer, error)
}

// LLMProviderPlacement is a provider after its gateways were set.
type LLMProviderPlacement struct {
	Provider      *gwmodels.LLMProvider
	Gateways      []string
	Deployments   []gwmodels.GatewayDeploymentResult
	Undeployments []gwmodels.GatewayDeploymentResult
}

type MCPProxyToolsetHandler interface {
	ListMCPProxies(ctx context.Context, ouID string, limit int, offset int) (*gwmodels.MCPProxyListResponse, error)
	GetMCPProxy(ctx context.Context, ouID string, proxyID string) (*gwmodels.MCPProxyDTO, error)
	ListMCPPolicies(ctx context.Context, ouID string, proxyID string) (*gwmodels.PolicyCatalogResponse, error)
	CreateMCPProxy(ctx context.Context, ouID string, req *gwmodels.MCPProxyDTO) (*gwmodels.MCPProxyDTO, error)
	// UpdateMCPProxy reads the proxy, applies change to it and saves it; an error from change is returned as is.
	UpdateMCPProxy(ctx context.Context, ouID string, proxyID string, change func(*gwmodels.MCPProxyDTO) error) (*gwmodels.MCPProxyDTO, error)
	DeleteMCPProxy(ctx context.Context, ouID string, proxyID string) error
	ListMCPProxyScopes(ctx context.Context, ouID string, proxyID string) (*gwmodels.MCPProxyScopesResult, error)
	ListMCPProxyIssuers(ctx context.Context, ouID string, proxyID string) ([]gwmodels.MCPProxyIssuerView, error)
	GetMCPProxyIssuer(ctx context.Context, ouID string, proxyID string, issuerID string) (*gwmodels.MCPProxyIssuerView, error)
}

type AgentConfigToolsetHandler interface {
	CreateAgentConfig(ctx context.Context, ouID string, projectName string, agentName string, req gwmodels.CreateAgentModelConfigRequest) (*gwmodels.AgentModelConfigResponse, error)
	// ProviderEnvironments lists the environments where the agent can use the LLM provider.
	ProviderEnvironments(ctx context.Context, ouID string, projectName string, agentName string, providerHandle string) ([]string, error)
	// RevokeConfigAPIKeys revokes the API keys of an external agent's configuration in one environment.
	RevokeConfigAPIKeys(ctx context.Context, ouID, projectName, agentName, configType, configID, envName string) error
	// ListAgentConfigs reads every configuration of configType on one page in full.
	ListAgentConfigs(ctx context.Context, ouID, projectName, agentName, configType string, limit, offset int) ([]*gwmodels.AgentModelConfigResponse, gwmodels.PaginationInfo, error)
	// GetAgentConfig reads a configuration; one of the other type is not found.
	GetAgentConfig(ctx context.Context, ouID, projectName, agentName, configType, configID string) (*gwmodels.AgentModelConfigResponse, error)
	UpdateAgentConfig(ctx context.Context, ouID, projectName, agentName, configID string, req gwmodels.UpdateAgentModelConfigRequest) (*gwmodels.AgentModelConfigResponse, error)
	// DeleteAgentConfig deletes a configuration of configType, revoking its keys and undeploying its proxies.
	DeleteAgentConfig(ctx context.Context, ouID, projectName, agentName, configType, configID string) error
}

type GatewayToolsetHandler interface {
	ListGateways(ctx context.Context, ouID string, filters *gwsvc.GatewayListFilters, limit, offset int) (*gwsvc.GatewayListResponse, error)
	GetGateway(ctx context.Context, ouID string, gatewayID string) (*gwsvc.GatewayResponse, error)
	GetGatewayStatus(ctx context.Context, ouID string, gatewayID *string) (*gwsvc.GatewayStatusListResponse, error)
}

// CostToolsetHandler reads costs and model prices and manages budgets.
type CostToolsetHandler interface {
	Costs(ctx context.Context, ouID, groupBy string, filters []string) (*apiv1.CostReport, error)
	ListBudgets(ctx context.Context, ouID string, filters, labels []string, search, status string, limit, offset int32) (*apiv1.BudgetListResponse, error)
	GetBudget(ctx context.Context, ouID, name string) (*apiv1.Budget, error)
	BudgetUsage(ctx context.Context, ouID, name string, limit, offset int32) (*apiv1.BudgetUsageListResponse, error)
	CreateBudget(ctx context.Context, ouID string, budget apiv1.Budget) (*apiv1.Budget, error)
	UpdateBudget(ctx context.Context, ouID, name string, budget apiv1.Budget) (*apiv1.Budget, error)
	DeleteBudget(ctx context.Context, ouID, name string) error
	ModelPrices(ctx context.Context, ouID string, q gwsvc.PricingQuery) (*apiv1.ModelPriceList, error)
}

// AgentSettingsToolsetHandler reads and changes an agent's gateway settings and A2A card in the default environment.
type AgentSettingsToolsetHandler interface {
	AgentConfigurations(ctx context.Context, ouID, projectName, agentName string) (*apiv1.AgentConfigurationResponse, error)
	UpdateAgentDeploySettings(ctx context.Context, ouID, projectName, agentName string, req *apiv1.UpdateAgentDeploySettingsRequest) error
	GetAgentCard(ctx context.Context, ouID, projectName, agentName string) (*gwmodels.A2AAgentCard, error)
	RefreshAgentCard(ctx context.Context, ouID, projectName, agentName string) error
}

// LLMProxyToolsetHandler reads a project's LLM proxies.
type LLMProxyToolsetHandler interface {
	ListLLMProxies(ctx context.Context, ouID, projectName string, limit, offset int) ([]LLMProxyView, int, error)
	GetLLMProxy(ctx context.Context, ouID, projectName, proxyID string) (*LLMProxyView, error)
	GetLLMProxyDeployments(ctx context.Context, ouID, projectName, proxyID string, gatewayID, status *string) ([]*gwmodels.Deployment, error)
}

// LLMProxyView is an LLM proxy with its provider and gateways by handle.
type LLMProxyView struct {
	Proxy    *gwmodels.LLMProxy
	Provider string
	Gateways []string
}

type CatalogToolsetHandler interface {
	ListCatalog(ctx context.Context, ouID, kind string, limit, offset int) ([]gwmodels.CatalogEntry, int64, error)
	ListCatalogLLMProviders(ctx context.Context, filters *gwmodels.CatalogListFilters) ([]gwmodels.CatalogLLMProviderEntry, int64, error)
}

// A2AProxyToolsetHandler reads a project's A2A proxies in the default environment.
type A2AProxyToolsetHandler interface {
	ListA2AProxies(ctx context.Context, ouID, projectName string, limit, offset int) ([]gwmodels.A2AProxyStatus, int, error)
	GetA2AProxy(ctx context.Context, ouID, projectName, agentName string) (*gwmodels.A2AProxyStatus, error)
}

// CoreReader is what the tools read from the core: rt.Core() is one.
type CoreReader interface {
	ListEnvironments(ctx context.Context, orgID string) ([]modkit.Environment, error)
	GetAgentByName(ctx context.Context, orgID, projectName, name string) (modkit.Agent, error)
}

// Registrar adds a tool to the core's MCP server: modkit.Runtime is one.
type Registrar interface {
	MCPTool(tool modkit.MCPTool, perm string, h modkit.MCPToolHandler, opts ...modkit.RouteOption)
}

// Tools are the gateway's MCP tools. A nil toolset leaves its tools out.
type Tools struct {
	Deployments  DeploymentToolsetHandler
	LLMProviders LLMProviderToolsetHandler
	MCPProxies   MCPProxyToolsetHandler
	AgentConfigs AgentConfigToolsetHandler
	Gateways     GatewayToolsetHandler
	// Costs is nil when cost management is off, as the cost routes then answer 404.
	Costs         CostToolsetHandler
	AgentSettings AgentSettingsToolsetHandler
	LLMProxies    LLMProxyToolsetHandler
	Catalog       CatalogToolsetHandler
	A2AProxies    A2AProxyToolsetHandler
	Core          CoreReader
	// Can reports whether the caller holds a permission: rt.Can.
	Can func(ctx context.Context, perm string) bool
}

// Register adds the tools to reg.
func (t *Tools) Register(reg Registrar) {
	if t.Deployments != nil {
		t.registerDeploymentTools(reg)
	}
	if t.LLMProviders != nil {
		t.registerLLMProviderTools(reg)
		t.registerLLMProviderDeployTools(reg)
	}
	if t.MCPProxies != nil {
		t.registerMCPProxyTools(reg)
		t.registerMCPProxyManageTools(reg)
	}
	if t.AgentConfigs != nil {
		t.registerAgentConfigTools(reg)
		t.registerAgentConfigManageTools(reg)
	}
	if t.Gateways != nil {
		t.registerGatewayTools(reg)
	}
	if t.Costs != nil {
		t.registerCostTools(reg)
	}
	if t.AgentSettings != nil {
		t.registerAgentSettingsTools(reg)
	}
	if t.LLMProxies != nil {
		t.registerLLMProxyTools(reg)
	}
	if t.Catalog != nil {
		t.registerCatalogTools(reg)
	}
	if t.A2AProxies != nil {
		t.registerA2AProxyTools(reg)
	}
}

// toolDef is a tool as it is declared here, with its schema as a map.
type toolDef struct {
	Name        string
	Description string
	InputSchema map[string]any
	// Destructive marks a tool that deletes or detaches something, or can undeploy it.
	Destructive bool
}

// addTool registers a typed tool. Arguments are decoded strictly, so a
// misspelled property is refused rather than dropped and defaulted. Every
// error the handler returns is shown to the caller, as the tool's own
// messages tell the model how to correct the call. A tool whose action is a
// read, or empty as for a REST read that names none, is not audited; any other
// is recorded under its action.
func addTool[T any](reg Registrar, def toolDef, action gwaudit.Action, h func(ctx context.Context, in T) (any, error), perm string) {
	schema, err := json.Marshal(def.InputSchema)
	if err != nil {
		panic(fmt.Sprintf("mcp tool %s: %v", def.Name, err))
	}
	read := action == "" || isRead(action)
	tool := modkit.MCPTool{Name: def.Name, Description: def.Description, InputSchema: schema, ReadOnly: read, Destructive: def.Destructive}
	var opts []modkit.RouteOption
	if !read {
		opts = append(opts, modkit.Audit(short(action)))
	}
	reg.MCPTool(tool, short(perm), func(ctx context.Context, args json.RawMessage) (any, error) {
		var in T
		dec := json.NewDecoder(bytes.NewReader(args))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			return nil, &modkit.Error{Message: fmt.Sprintf("%s: invalid arguments: %v", def.Name, err)}
		}
		out, err := h(ctx, in)
		if err != nil {
			return nil, &modkit.Error{Message: err.Error()}
		}
		return out, nil
	}, opts...)
}

// short is a gateway permission or audit action without the module prefix,
// as the Runtime takes it; a core permission is kept as is.
func short[S ~string](s S) string {
	return strings.TrimPrefix(string(s), gwperm.Namespace+":")
}

// auditAction is one of the module's audit actions, by the name gwaudit lists it under.
func auditAction(name string) gwaudit.Action {
	return gwaudit.Action(gwperm.Namespace + ":" + name)
}

func isRead[S ~string](action S) bool {
	name := short(action)
	for _, a := range gwaudit.Actions {
		if a.Name == name {
			return a.Class == "read"
		}
	}
	return false
}

// resolvePagination applies the standard limit/offset defaults and bounds.
func resolvePagination(limitPtr *int, offsetPtr *int) (int, int, error) {
	limit := gwutil.DefaultLimit
	if limitPtr != nil {
		limit = *limitPtr
	}
	if limit < gwutil.MinLimit || limit > gwutil.MaxLimit {
		return 0, 0, fmt.Errorf("limit must be between %d and %d", gwutil.MinLimit, gwutil.MaxLimit)
	}
	offset := gwutil.DefaultOffset
	if offsetPtr != nil {
		offset = *offsetPtr
	}
	// Services take the offset as an int32 and add the limit to it.
	if offset < gwutil.MinOffset || offset > math.MaxInt32 {
		return 0, 0, fmt.Errorf("offset must be between %d and %d", gwutil.MinOffset, math.MaxInt32)
	}
	return limit, offset, nil
}

// createSchema builds an object schema that refuses properties it does not
// declare, as the strict decoding in addTool does.
func createSchema(properties map[string]any, required []string) map[string]any {
	schema := map[string]any{
		"type":                 "object",
		"properties":           properties,
		"additionalProperties": false,
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func stringProperty(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

func intProperty(description string) map[string]any {
	return map[string]any{"type": "integer", "description": description}
}

func arrayProperty(description string, itemSchema map[string]any) map[string]any {
	return map[string]any{"type": "array", "description": description, "items": itemSchema}
}

// wrapToolError turns the errors a model can act on into a message saying
// what to call next.
func wrapToolError(toolName string, err error) error {
	if err == nil {
		return nil
	}
	var budgetErr *gwsvc.BudgetError
	switch {
	case errors.Is(err, ssrf.ErrInvalidURL):
		return invalidURLError(toolName)
	case errors.Is(err, gwerr.ErrOrganizationNotFound):
		return fmt.Errorf("%s: the organization on your token was not found. Re-authenticate and try again", toolName)
	case errors.Is(err, gwerr.ErrProjectNotFound):
		return fmt.Errorf("%s: invalid project name. Call list_projects to see valid projects", toolName)
	case errors.Is(err, gwerr.ErrAgentNotFound), errors.Is(err, modkit.ErrNotFound):
		return fmt.Errorf("%s: invalid agent name. Call list_agents or list_project_agent_pairs to see valid agents", toolName)
	case errors.Is(err, gwerr.ErrEnvironmentNotFound):
		return fmt.Errorf("%s: invalid environment name. Call list_environments to see valid environments", toolName)
	case errors.Is(err, gwerr.ErrLLMProviderNotFound):
		return fmt.Errorf("%s: LLM provider not found. Call list_llm_providers to see valid providers", toolName)
	case errors.Is(err, gwerr.ErrMCPProxyNotFound):
		return fmt.Errorf("%s: MCP proxy not found. Call list_mcp_proxies to see valid proxies", toolName)
	case errors.Is(err, gwerr.ErrAgentConfigAlreadyExists):
		return fmt.Errorf("%s: the agent already has a configuration with this name. Pass a different config_name", toolName)
	case errors.Is(err, gwerr.ErrAgentConfigNotFound):
		return fmt.Errorf("%s: configuration not found. Call list_agent_llm_configs or list_agent_mcp_configs for valid config_id values", toolName)
	case errors.Is(err, gwerr.ErrGatewayNotFound):
		return fmt.Errorf("%s: gateway not found. Call list_gateways to see valid gateways", toolName)
	case errors.Is(err, gwerr.ErrDeploymentNotFound):
		return fmt.Errorf("%s: deployment not found. Call get_llm_provider_deployments to see valid deployments", toolName)
	case errors.Is(err, gwerr.ErrDeploymentAlreadyDeployed):
		return fmt.Errorf("%s: the gateway is already deploying or serving that deployment; nothing to restore", toolName)
	case errors.Is(err, gwerr.ErrGatewayIDMismatch):
		return fmt.Errorf("%s: the deployment is bound to a different gateway. Pass the gateway_id get_llm_provider_deployments shows for it", toolName)
	case errors.Is(err, gwerr.ErrInvalidDeploymentStatus):
		return fmt.Errorf("%s: invalid status filter", toolName)
	case errors.Is(err, gwerr.ErrLLMProxyNotFound):
		return fmt.Errorf("%s: LLM proxy not found. Call list_llm_proxies to see the project's proxies", toolName)
	case errors.Is(err, gwerr.ErrMCPProxyIssuerNotFound):
		return fmt.Errorf("%s: issuer not found. Call list_mcp_proxy_issuers to see the proxy's issuers", toolName)
	case errors.Is(err, gwerr.ErrBudgetNotFound):
		return fmt.Errorf("%s: budget not found. Call list_budgets to see valid budgets", toolName)
	case errors.Is(err, gwerr.ErrAgentCardNotFound):
		return fmt.Errorf("%s: the agent has no stored agent card yet. Call refresh_agent_card, or check the agent is an A2A agent", toolName)
	case errors.Is(err, gwerr.ErrAgentNotDeployedInEnvironment):
		return fmt.Errorf("%s: the agent is not deployed in the default environment. Deploy it first", toolName)
	case errors.Is(err, gwerr.ErrEnvironmentNotProxied):
		return fmt.Errorf("%s: %w. Call list_a2a_proxies to see the project's A2A proxies", toolName, err)
	case errors.Is(err, gwsvc.ErrAllGatewayDeploymentsFailed):
		slog.Error("MCP tool deployment failed", "tool", toolName, "error", err)
		return fmt.Errorf("%s: the change was saved, but deploying to every gateway failed. Call get_gateway_status to check the gateways, then retry", toolName)
	case errors.Is(err, httpx.ErrNotImplemented):
		return fmt.Errorf("%s: not supported for this agent: %w", toolName, err)
	case errors.As(err, &budgetErr) && budgetErr.Field != "":
		return fmt.Errorf("%s: %s (field %s)", toolName, budgetErr.Message, budgetErr.Field)
	case errors.Is(err, httpx.ErrNotFound):
		msg := strings.ToLower(err.Error())
		switch {
		case strings.Contains(msg, "namespace not found") || strings.Contains(msg, "organization not found"):
			return fmt.Errorf("%s: the organization on your token was not found. Re-authenticate and try again", toolName)
		case strings.Contains(msg, "project not found"):
			return fmt.Errorf("%s: invalid project name. Call list_projects to see valid projects", toolName)
		case strings.Contains(msg, "agent not found") || strings.Contains(msg, "component not found"):
			return fmt.Errorf("%s: invalid agent name. Call list_agents or list_project_agent_pairs to see valid agents", toolName)
		}
	}
	if !isClientError(err) {
		return internalToolError(toolName, err)
	}
	return fmt.Errorf("%s: %w", toolName, err)
}

// invalidURLError reports a URL the SSRF guard refused without quoting it or the cause, which can carry the URL and
// any credential in it.
func invalidURLError(toolName string) error {
	return fmt.Errorf("%s: the URL is not a publicly reachable http(s) URL: it is malformed, or its host resolves to a "+
		"private, loopback or link-local address: %w", toolName, ssrf.ErrInvalidURL)
}
