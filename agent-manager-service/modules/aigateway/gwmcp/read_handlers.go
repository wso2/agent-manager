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

	"github.com/google/uuid"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwconv"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/apiv2"
)

// The handlers below call the service methods the module's REST controllers call, with the same arguments.

// GatewayHandler reads the organization's gateways; tokens are never read.
type GatewayHandler struct {
	gatewaySvc *gwsvc.PlatformGatewayService
}

func NewGatewayHandler(gatewaySvc *gwsvc.PlatformGatewayService) *GatewayHandler {
	return &GatewayHandler{gatewaySvc: gatewaySvc}
}

func (h *GatewayHandler) ListGateways(_ context.Context, ouID string, filters *gwsvc.GatewayListFilters, limit, offset int) (*gwsvc.GatewayListResponse, error) {
	return h.gatewaySvc.ListGateways(&ouID, filters, limit, offset)
}

func (h *GatewayHandler) GetGateway(_ context.Context, ouID string, gatewayID string) (*gwsvc.GatewayResponse, error) {
	return h.gatewaySvc.GetGateway(gatewayID, ouID)
}

func (h *GatewayHandler) GetGatewayStatus(ctx context.Context, ouID string, gatewayID *string) (*gwsvc.GatewayStatusListResponse, error) {
	return h.gatewaySvc.GetGatewayStatus(ctx, ouID, gatewayID)
}

// OrgReader resolves the organization's handle: rt.Core() is one.
type OrgReader interface {
	GetOrg(ctx context.Context, orgID string) (modkit.Org, error)
}

// CostHandler serves the cost, budget and pricing tools.
type CostHandler struct {
	costs   gwsvc.CostService
	budgets gwsvc.BudgetService
	pricing gwsvc.PricingService
	orgs    OrgReader
}

func NewCostHandler(costs gwsvc.CostService, budgets gwsvc.BudgetService, pricing gwsvc.PricingService, orgs OrgReader) *CostHandler {
	return &CostHandler{costs: costs, budgets: budgets, pricing: pricing, orgs: orgs}
}

func (h *CostHandler) Costs(ctx context.Context, ouID, groupBy string, filters []string) (*apiv2.CostReport, error) {
	org, err := h.orgs.GetOrg(ctx, ouID)
	if err != nil {
		return nil, err
	}
	return h.costs.Costs(ctx, ouID, org.Handle, groupBy, filters)
}

func (h *CostHandler) ListBudgets(ctx context.Context, ouID string, filters, labels []string, search, status string, limit, offset int32) (*apiv2.BudgetListResponse, error) {
	return h.budgets.List(ctx, ouID, filters, labels, search, status, limit, offset)
}

func (h *CostHandler) GetBudget(ctx context.Context, ouID, name string) (*apiv2.Budget, error) {
	return h.budgets.Get(ctx, ouID, name)
}

func (h *CostHandler) BudgetUsage(ctx context.Context, ouID, name string, limit, offset int32) (*apiv2.BudgetUsageListResponse, error) {
	return h.budgets.Usage(ctx, ouID, name, limit, offset)
}

// CreateBudget records the token subject as the creator, as the REST create does.
func (h *CostHandler) CreateBudget(ctx context.Context, ouID string, budget apiv2.Budget) (*apiv2.Budget, error) {
	return h.budgets.Create(ctx, ouID, modkit.PrincipalFrom(ctx).User, budget)
}

func (h *CostHandler) UpdateBudget(ctx context.Context, ouID, name string, budget apiv2.Budget) (*apiv2.Budget, error) {
	return h.budgets.Update(ctx, ouID, name, budget)
}

func (h *CostHandler) DeleteBudget(ctx context.Context, ouID, name string) error {
	return h.budgets.Delete(ctx, ouID, name)
}

func (h *CostHandler) ModelPrices(ctx context.Context, ouID string, q gwsvc.PricingQuery) (*apiv2.ModelPriceList, error) {
	return h.pricing.Catalog(ctx, ouID, q)
}

// AgentGatewaySettings is the agent service the settings tools use: *gwsvc.AgentGatewayService is one.
type AgentGatewaySettings interface {
	AgentConfigurations(ctx context.Context, ouID, projectName, agentName, environment string) (*gwmodels.AgentConfig, error)
	UpdateAgentDeploySettings(ctx context.Context, ouID, projectName, agentName, envName string, req *apiv2.UpdateAgentDeploySettingsRequest) error
}

// AgentSettingsHandler serves an agent's gateway settings and A2A card in the default environment, as the REST
// routes do.
type AgentSettingsHandler struct {
	agents AgentGatewaySettings
	cards  gwsvc.A2AAgentCardService
}

func NewAgentSettingsHandler(agents AgentGatewaySettings, cards gwsvc.A2AAgentCardService) *AgentSettingsHandler {
	return &AgentSettingsHandler{agents: agents, cards: cards}
}

// AgentConfigurations reads the settings; an agent with none stored gets the defaults, as over REST.
func (h *AgentSettingsHandler) AgentConfigurations(ctx context.Context, ouID, projectName, agentName string) (*apiv2.AgentConfigurationResponse, error) {
	env := gwmodels.DefaultEnvironmentName
	cfg, err := h.agents.AgentConfigurations(ctx, ouID, projectName, agentName, env)
	if errors.Is(err, gwrepo.ErrAgentConfigNotFound) {
		cfg, err = nil, nil
	}
	if err != nil {
		return nil, err
	}
	resp := &apiv2.AgentConfigurationResponse{ProjectName: projectName, AgentName: agentName, Environment: env}
	gwconv.PopulateAgentConfiguration(resp, cfg)
	return resp, nil
}

func (h *AgentSettingsHandler) UpdateAgentDeploySettings(ctx context.Context, ouID, projectName, agentName string, req *apiv2.UpdateAgentDeploySettingsRequest) error {
	modkit.EventEnvironment(ctx, gwmodels.DefaultEnvironmentName)
	return h.agents.UpdateAgentDeploySettings(ctx, ouID, projectName, agentName, gwmodels.DefaultEnvironmentName, req)
}

func (h *AgentSettingsHandler) GetAgentCard(ctx context.Context, ouID, projectName, agentName string) (*gwmodels.A2AAgentCard, error) {
	return h.cards.GetA2AAgentCard(ctx, ouID, projectName, agentName, gwmodels.DefaultEnvironmentName)
}

func (h *AgentSettingsHandler) RefreshAgentCard(ctx context.Context, ouID, projectName, agentName string) error {
	return h.cards.RefreshA2AAgentCard(ctx, ouID, projectName, agentName, gwmodels.DefaultEnvironmentName)
}

// LLMProxyHandler reads a project's LLM proxies, as the REST routes do with ?project=.
type LLMProxyHandler struct {
	core          modkit.CoreAPI
	proxySvc      *gwsvc.LLMProxyService
	providerSvc   *gwsvc.LLMProviderService
	deploymentSvc *gwsvc.LLMProxyDeploymentService
}

func NewLLMProxyHandler(core modkit.CoreAPI, proxySvc *gwsvc.LLMProxyService, providerSvc *gwsvc.LLMProviderService,
	deploymentSvc *gwsvc.LLMProxyDeploymentService,
) *LLMProxyHandler {
	return &LLMProxyHandler{core: core, proxySvc: proxySvc, providerSvc: providerSvc, deploymentSvc: deploymentSvc}
}

func (h *LLMProxyHandler) projectUUID(ctx context.Context, ouID, projectName string) (string, error) {
	project, err := gwsvc.LookupProject(ctx, h.core, ouID, projectName)
	if err != nil {
		return "", err
	}
	if project == nil {
		return "", gwerr.ErrProjectNotFound
	}
	return project.ID, nil
}

func (h *LLMProxyHandler) ListLLMProxies(ctx context.Context, ouID, projectName string, limit, offset int) ([]LLMProxyView, int, error) {
	projectUUID, err := h.projectUUID(ctx, ouID, projectName)
	if err != nil {
		return nil, 0, err
	}
	proxies, total, err := h.proxySvc.List(ouID, &projectUUID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	views, err := h.views(ctx, ouID, proxies)
	if err != nil {
		return nil, 0, err
	}
	return views, total, nil
}

// GetLLMProxy reads a proxy of the project; one in another project is not found.
func (h *LLMProxyHandler) GetLLMProxy(ctx context.Context, ouID, projectName, proxyID string) (*LLMProxyView, error) {
	proxy, err := h.proxyInProject(ctx, ouID, projectName, proxyID)
	if err != nil {
		return nil, err
	}
	views, err := h.views(ctx, ouID, []*gwmodels.LLMProxy{proxy})
	if err != nil {
		return nil, err
	}
	return &views[0], nil
}

func (h *LLMProxyHandler) GetLLMProxyDeployments(ctx context.Context, ouID, projectName, proxyID string, gatewayID, status *string) ([]*gwmodels.Deployment, error) {
	if _, err := h.proxyInProject(ctx, ouID, projectName, proxyID); err != nil {
		return nil, err
	}
	return h.deploymentSvc.GetLLMProxyDeployments(proxyID, ouID, gatewayID, status)
}

func (h *LLMProxyHandler) proxyInProject(ctx context.Context, ouID, projectName, proxyID string) (*gwmodels.LLMProxy, error) {
	projectUUID, err := h.projectUUID(ctx, ouID, projectName)
	if err != nil {
		return nil, err
	}
	proxy, err := h.proxySvc.Get(proxyID, ouID)
	if err != nil {
		return nil, err
	}
	if proxy == nil || proxy.ProjectUUID.String() != projectUUID {
		return nil, gwerr.ErrLLMProxyNotFound
	}
	return proxy, nil
}

// views names each proxy's provider and gateways by handle, as the REST documents do.
func (h *LLMProxyHandler) views(ctx context.Context, ouID string, proxies []*gwmodels.LLMProxy) ([]LLMProxyView, error) {
	ids := make([]uuid.UUID, 0, len(proxies))
	for _, p := range proxies {
		ids = append(ids, p.UUID)
	}
	placement, err := h.providerSvc.ProviderPlacement(ctx, ouID, ids)
	if err != nil {
		return nil, err
	}
	handles := map[uuid.UUID]string{}
	views := make([]LLMProxyView, 0, len(proxies))
	for _, p := range proxies {
		handle, ok := handles[p.ProviderUUID]
		if !ok {
			handle = p.ProviderUUID.String()
			provider, err := h.providerSvc.Get(ctx, p.ProviderUUID.String(), ouID)
			switch {
			case err == nil:
				handle = provider.Configuration.Handle
			case !errors.Is(err, gwerr.ErrLLMProviderNotFound):
				return nil, fmt.Errorf("reading the provider of LLM proxy %q: %w", p.Handle, err)
			}
			handles[p.ProviderUUID] = handle
		}
		view := LLMProxyView{Proxy: p, Provider: handle, Gateways: []string{}}
		for _, d := range placement[p.UUID] {
			view.Gateways = append(view.Gateways, d.GatewayName)
		}
		views = append(views, view)
	}
	return views, nil
}

// CatalogHandler lists the organization's catalog.
type CatalogHandler struct {
	catalog gwsvc.CatalogService
}

func NewCatalogHandler(catalog gwsvc.CatalogService) *CatalogHandler {
	return &CatalogHandler{catalog: catalog}
}

func (h *CatalogHandler) ListCatalog(ctx context.Context, ouID, kind string, limit, offset int) ([]gwmodels.CatalogEntry, int64, error) {
	return h.catalog.ListCatalog(ctx, ouID, kind, limit, offset)
}

func (h *CatalogHandler) ListCatalogLLMProviders(ctx context.Context, filters *gwmodels.CatalogListFilters) ([]gwmodels.CatalogLLMProviderEntry, int64, error) {
	return h.catalog.ListLLMProviders(ctx, filters)
}

// A2AProxyHandler reads a project's A2A proxies in the default environment.
type A2AProxyHandler struct {
	proxies gwsvc.A2AProxyService
}

func NewA2AProxyHandler(proxies gwsvc.A2AProxyService) *A2AProxyHandler {
	return &A2AProxyHandler{proxies: proxies}
}

func (h *A2AProxyHandler) ListA2AProxies(ctx context.Context, ouID, projectName string, limit, offset int) ([]gwmodels.A2AProxyStatus, int, error) {
	return h.proxies.ListA2AProxies(ctx, ouID, projectName, gwmodels.DefaultEnvironmentName, limit, offset)
}

func (h *A2AProxyHandler) GetA2AProxy(ctx context.Context, ouID, projectName, agentName string) (*gwmodels.A2AProxyStatus, error) {
	return h.proxies.GetA2AProxy(ctx, ouID, projectName, agentName, gwmodels.DefaultEnvironmentName)
}
