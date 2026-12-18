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
	"log/slog"
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsvc"
)

// MCPBindingReconciler binds agents to an MCP proxy's new environments: gwsvc.AgentConfigurationService is one.
type MCPBindingReconciler interface {
	ReconcileMCPBindingsForProxy(ctx context.Context, ouID, proxyID string) error
}

// mcpBindingReconcileTimeout bounds the background reconcile after an update, as the REST update's does.
const mcpBindingReconcileTimeout = 2 * time.Minute

type MCPProxyHandler struct {
	proxySvc   *gwsvc.MCPProxyService
	scopeSvc   gwsvc.MCPProxyScopeService
	issuerSvc  gwsvc.MCPProxyIssuerService
	reconciler MCPBindingReconciler
}

func NewMCPProxyHandler(
	proxySvc *gwsvc.MCPProxyService, scopeSvc gwsvc.MCPProxyScopeService, issuerSvc gwsvc.MCPProxyIssuerService,
	reconciler MCPBindingReconciler,
) *MCPProxyHandler {
	return &MCPProxyHandler{proxySvc: proxySvc, scopeSvc: scopeSvc, issuerSvc: issuerSvc, reconciler: reconciler}
}

func (h *MCPProxyHandler) ListMCPProxies(ctx context.Context, ouID string, limit int, offset int) (*gwmodels.MCPProxyListResponse, error) {
	return h.proxySvc.List(ctx, ouID, nil, false, limit, offset)
}

func (h *MCPProxyHandler) GetMCPProxy(ctx context.Context, ouID string, proxyID string) (*gwmodels.MCPProxyDTO, error) {
	return h.proxySvc.Get(ctx, ouID, proxyID)
}

// ListMCPPolicies lists the policies the proxy's gateways offer, or the organization's gateways' with no proxy.
func (h *MCPProxyHandler) ListMCPPolicies(ctx context.Context, ouID string, proxyID string) (*gwmodels.PolicyCatalogResponse, error) {
	return h.proxySvc.ListAvailableMCPPolicies(ctx, ouID, proxyID, "", "")
}

// CreateMCPProxy creates the proxy as the REST create does, which records "system" as its creator.
func (h *MCPProxyHandler) CreateMCPProxy(ctx context.Context, ouID string, req *gwmodels.MCPProxyDTO) (*gwmodels.MCPProxyDTO, error) {
	return h.proxySvc.Create(ctx, ouID, "system", req)
}

// UpdateMCPProxy saves the proxy as read with change applied, refusing as a conflict if the proxy changed after the
// read. The read carries no upstream credential, and an update that leaves it out keeps the stored one. Agents already promoted into an environment the update binds are then
// bound in the background, as after the REST update.
func (h *MCPProxyHandler) UpdateMCPProxy(
	ctx context.Context, ouID string, proxyID string, change func(*gwmodels.MCPProxyDTO) error,
) (*gwmodels.MCPProxyDTO, error) {
	current, err := h.proxySvc.Get(ctx, ouID, proxyID)
	if err != nil {
		return nil, err
	}
	req := mcpProxyUpdateOf(current)
	if err := change(req); err != nil {
		return nil, err
	}
	// The fields the change leaves alone come from this read: the update refuses if the proxy changed since, rather
	// than write those fields back over the newer ones. The check runs under the update's row lock.
	updateCtx := ctx
	if current.UpdatedAt != nil {
		updateCtx = gwsvc.ExpectMCPProxyRevision(ctx, *current.UpdatedAt)
	}
	resp, err := h.proxySvc.Update(updateCtx, ouID, proxyID, req)
	if err != nil {
		return nil, err
	}
	if h.reconciler != nil {
		reconcileCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mcpBindingReconcileTimeout)
		go func() {
			defer cancel()
			defer func() {
				if rec := recover(); rec != nil {
					slog.Error("update_mcp_proxy: MCP binding reconcile panicked", "proxyID", proxyID, "panic", rec)
				}
			}()
			if err := h.reconciler.ReconcileMCPBindingsForProxy(reconcileCtx, ouID, proxyID); err != nil {
				slog.Warn("update_mcp_proxy: failed to reconcile agent MCP bindings", "proxyID", proxyID, "error", err)
			}
		}()
	}
	return resp, nil
}

// mcpProxyUpdateOf is the update request that saves the proxy as it was read: the fields a read reports that an update
// does not take are left out, and the gateways and plans are left nil, which keeps them.
func mcpProxyUpdateOf(current *gwmodels.MCPProxyDTO) *gwmodels.MCPProxyDTO {
	req := &gwmodels.MCPProxyDTO{
		ID:          current.ID,
		Name:        current.Name,
		Version:     current.Version,
		Description: current.Description,
		Context:     current.Context,
		Vhost:       current.Vhost,
		InCatalog:   current.InCatalog,
		McpServer:   current.McpServer,
		Resilience:  current.Resilience,
		Policies:    current.Policies,
		Security:    current.Security,
		ProjectName: current.ProjectName,
	}
	if current.Upstream != nil {
		upstream := gwmodels.MCPProxyUpstream{URL: current.Upstream.URL}
		if current.Upstream.Auth != nil {
			// The type and header are kept; the value is left out, so the stored credential is kept.
			upstream.Auth = &gwmodels.MCPProxyUpstreamAuth{Type: current.Upstream.Auth.Type, Header: current.Upstream.Auth.Header}
		}
		req.Upstream = &upstream
	}
	return req
}

func (h *MCPProxyHandler) DeleteMCPProxy(ctx context.Context, ouID string, proxyID string) error {
	return h.proxySvc.Delete(ctx, ouID, proxyID)
}

func (h *MCPProxyHandler) ListMCPProxyScopes(ctx context.Context, ouID string, proxyID string) (*gwmodels.MCPProxyScopesResult, error) {
	return h.scopeSvc.List(ctx, ouID, proxyID)
}

func (h *MCPProxyHandler) ListMCPProxyIssuers(ctx context.Context, ouID string, proxyID string) ([]gwmodels.MCPProxyIssuerView, error) {
	return h.issuerSvc.List(ctx, ouID, proxyID)
}

func (h *MCPProxyHandler) GetMCPProxyIssuer(ctx context.Context, ouID string, proxyID string, issuerID string) (*gwmodels.MCPProxyIssuerView, error) {
	return h.issuerSvc.Get(ctx, ouID, proxyID, issuerID)
}
