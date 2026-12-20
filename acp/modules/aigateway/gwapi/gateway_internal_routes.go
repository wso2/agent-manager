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

package gwapi

import (
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwctl"
)

// RegisterGatewayInternalRoutes registers all gateway internal API routes.
//
// These use api-key authentication (checked inside each handler) rather than
// JWT, so the registrar applies no authz here. It is still the registrar and
// not a bare mux, because that is what puts these routes in the audit ledger
// and under the same coverage test as the public API — the bulk-sync endpoints
// below hand real key material to a gateway.
func RegisterGatewayInternalRoutes(rr InternalRouter, ctrl gwctl.GatewayInternalController) {
	// API key bulk-sync endpoints (must be registered before {id} catch-all routes)
	rr.HandleFuncWithValidation("GET /llm-providers/api-keys", ctrl.GetLLMProviderAPIKeys)
	rr.HandleFuncWithValidation("GET /model-endpoints/api-keys", ctrl.GetModelEndpointAPIKeys)
	rr.HandleFuncWithValidation("GET /llm-proxies/api-keys", ctrl.GetLLMProxyAPIKeys)
	rr.HandleFuncWithValidation("GET /apis/api-keys", ctrl.GetAPIKeys)
	rr.HandleFuncWithValidation("GET /agents/api-keys", ctrl.GetAgentAPIKeys)

	// REST agent endpoint. The gateway fetches this after an api.deployed event and expects a ZIP containing the
	// RestApi YAML.
	rr.HandleFuncWithValidation("GET /apis/{apiId}", ctrl.GetAPI)
	// The subscriptions to an MCP proxy, which the gateway syncs on connect.
	rr.HandleFuncWithValidation("GET /apis/{apiId}/subscriptions", ctrl.GetAPISubscriptions)

	// Subscription plans endpoint
	rr.HandleFuncWithValidation("GET /subscription-plans", ctrl.GetSubscriptionPlans)
	// Budgets endpoint: the gateway lists the budgets it enforces.
	rr.HandleFuncWithValidation("GET /budgets", ctrl.GetBudgets)

	// Startup sync: the gateway lists what it should hold, fetches what it is
	// missing, and checks which artifacts it would delete still exist.
	rr.HandleFuncWithValidation("GET /deployments", ctrl.GetDeployments)
	rr.HandleFuncWithValidation("POST /deployments/fetch-batch", ctrl.FetchDeploymentBatch)
	rr.HandleFuncWithValidation("POST /artifacts/exists", ctrl.CheckArtifactsExist)

	// The gateway pushes the artifacts it created itself, as a zip.
	rr.HandleFuncWithValidation("POST /artifacts/import-gateway-artifacts", ctrl.ImportGatewayArtifacts)

	// AI applications endpoint (bulk-sync for per-consumer rate limiting)
	rr.HandleFuncWithValidation("GET /applications", ctrl.GetApplications)

	// Gateway manifest endpoint
	rr.HandleFuncWithValidation("POST /gateways/{gatewayId}/manifest", ctrl.PushGatewayManifest)

	// Gateway model price file: after it connects, the gateway sends the prices its cost policy uses.
	rr.HandleFuncWithValidation("POST /gateways/{gatewayId}/pricing", ctrl.PushPricing)
	// Secret endpoints. A gateway that takes secrets by reference fetches the values its artifacts' {{ secret }}
	// placeholders name; both hand plaintext credentials to the gateway.
	rr.HandleFuncWithValidation("GET /secrets", ctrl.GetSecrets)
	rr.HandleFuncWithValidation("GET /secrets/{handle}/value", ctrl.GetSecretValue)

	// LLM Provider endpoints
	rr.HandleFuncWithValidation("GET /llm-providers/{providerId}", ctrl.GetLLMProvider)
	// An organization's own LLM provider template, which the gateway fetches on an llmprovidertemplate.created or
	// .updated event and on its full sync.
	rr.HandleFuncWithValidation("GET /llm-provider-templates/{templateHandle}", ctrl.GetLLMProviderTemplate)

	// LLM Proxy endpoints
	rr.HandleFuncWithValidation("GET /llm-proxies/{proxyId}", ctrl.GetLLMProxy)

	// The Model kinds: the gateway fetches each after its deployed event, as a ZIP of its YAML.
	rr.HandleFuncWithValidation("GET /models/{modelId}", ctrl.GetModel)
	rr.HandleFuncWithValidation("GET /model-endpoints/{endpointId}", ctrl.GetModelEndpoint)

	// MCP Proxy endpoints
	rr.HandleFuncWithValidation("GET /mcp-proxies/{proxyId}", ctrl.GetMCPProxy)

	// A2A Agent endpoints. The gateway fetches this after an agent.deployed
	// event and expects a ZIP containing the Agent YAML.
	rr.HandleFuncWithValidation("GET /agents/{agentId}", ctrl.GetAgent)
}
