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

package mcp

import (
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/auth"

	"github.com/wso2/agent-manager/agent-manager-service/mcp/handlers"
	"github.com/wso2/agent-manager/agent-manager-service/mcp/tools"
	"github.com/wso2/agent-manager/agent-manager-service/services"
)

// Dependencies holds the core services the MCP toolsets use.
type Dependencies struct {
	InfraResourceManager services.InfraResourceManager
	AgentManagerService  services.AgentManagerService
	EnvironmentService   services.EnvironmentService
	LLMProviderService   services.LLMProviderService
	MCPServerService     services.MCPServerService
	// LLMProviderTemplateService, if set, serves the LLM provider template tools.
	LLMProviderTemplateService services.LLMProviderTemplateService
	// SubscriptionPlanService, if set, serves the subscription plan tools.
	SubscriptionPlanService services.SubscriptionPlanService
	// EventsCleaner, if set, drops a deleted project's or agent's event subscriptions, as the REST routes do.
	EventsCleaner services.EventsCleaner
	// ModuleTools, if set, lists the active modules' tools.
	ModuleTools tools.ModuleToolSource
}

// RegisterRoute builds the MCP HTTP handler, wraps it with the standard middleware chain,
// and registers it on the given mux at /mcp. The core's toolsets (projects, agents,
// environments, LLM providers and MCP servers) are always registered, the LLM provider template tools when
// deps.LLMProviderTemplateService is set, and the subscription plan tools when deps.SubscriptionPlanService is set; the active
// modules add theirs, such as the AI Gateway's guardrail, MCP proxy, agent
// configuration and deployment tools.
func RegisterRoute(mux *http.ServeMux, deps Dependencies, authMiddleware func(http.Handler) http.Handler) {
	toolsets := &tools.Toolsets{
		ProjectToolset:     handlers.NewProjectHandler(deps.InfraResourceManager, deps.EventsCleaner),
		AgentToolset:       handlers.NewAgentHandler(deps.AgentManagerService, deps.EventsCleaner),
		EnvironmentToolset: handlers.NewEnvironmentHandler(deps.EnvironmentService),
		LLMProviderToolset: handlers.NewLLMProviderHandler(deps.LLMProviderService),
		MCPServerToolset:   handlers.NewMCPServerHandler(deps.MCPServerService),
		Modules:            deps.ModuleTools,
	}
	if deps.LLMProviderTemplateService != nil {
		toolsets.LLMProviderTemplateToolset = handlers.NewLLMProviderTemplateHandler(deps.LLMProviderTemplateService)
	}
	if deps.SubscriptionPlanService != nil {
		toolsets.SubscriptionPlanToolset = handlers.NewSubscriptionPlanHandler(deps.SubscriptionPlanService)
	}

	handler := NewHTTPServer(toolsets)
	// The SDK's bearer-token middleware runs INSIDE our auth middleware: our
	// middleware validates the JWT and puts claims on the request context
	// first, then claimsTokenVerifier (mcp/tokeninfo.go) reads those claims
	// to populate auth.TokenInfo for the SDK's per-request scope plumbing and
	// session-hijack guard.
	wrapped := authMiddleware(auth.RequireBearerToken(claimsTokenVerifier, nil)(handler))
	mux.Handle("/mcp", wrapped)
	mux.Handle("/mcp/", wrapped)
}
