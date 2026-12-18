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

// nonGuardrailPolicies are gateway policies that are not LLM guardrails: auth,
// CORS, rate limiting (managed separately), upstream auth, request
// transformation, model routing, cost tracking, MCP-only and mediation
// policies. The gateways report them alongside the guardrails; this is the one
// list that keeps them out of ListAvailableLLMPolicies, which the console's
// guardrail pickers and the MCP guardrail tools both read.
var nonGuardrailPolicies = map[string]bool{
	"api-key-auth":             true,
	"basic-auth":               true,
	"jwt-auth":                 true,
	"cors":                     true,
	"advanced-ratelimit":       true,
	"basic-ratelimit":          true,
	"token-based-ratelimit":    true,
	"llm-cost-based-ratelimit": true,
	"llm-cost":                 true,
	"mcp-acl-list":             true,
	"mcp-auth":                 true,
	"mcp-authz":                true,
	"mcp-rewrite":              true,
	"mcp-ratelimit":            true,
	"respond":                  true,
	"redirect":                 true,
	"semantic-tool-filtering":  true,
	"analytics-header-filter":  true,
	"backend-jwt":              true,
	"dynamic-endpoint":         true,
	"host-rewrite":             true,
	"json-xml-mediator":        true,
	"log-message":              true,
	"remove-headers":           true,
	"request-rewrite":          true,
	"set-headers":              true,
	"subscription-validation":  true,
	// MCP subscription-plan rate limiting, as subscription-validation.
	"subscription-tool-ratelimit": true,
	// Auth to the upstream, request transformation and routing.
	"aws-authentication":                 true,
	"oauth2-generator":                   true,
	"opaque-token-auth":                  true,
	"interceptor-service":                true,
	"openai-to-anthropic-transformer":    true,
	"openai-to-azure-openai-transformer": true,
	"openai-to-bedrock-transformer":      true,
	"openai-to-gemini-transformer":       true,
	"openai-to-mistral-transformer":      true,
	"llm-header-router":                  true,
	"model-round-robin":                  true,
	"model-weighted-round-robin":         true,
	"typesafe-jev-model-routing":         true,
	// Cost tracking, as llm-cost.
	"azure-llm-cost": true,
	// MCP-only.
	"mcp-spec-validation":                       true,
	"typesafe-jev-mcp-tool-intent-verification": true,
	"typesafe-jev-mcp-tool-result-screening":    true,
	"typesafe-jev-tool-filtering":               true,
}

// modelRateLimitPolicies are the rate limits a Model takes as Model policies. They are not guardrails, so the
// guardrail catalog leaves them out; the Model's policy catalog has them.
var modelRateLimitPolicies = map[string]bool{
	"token-based-ratelimit": true,
	"basic-ratelimit":       true,
}

// modelRoutingPolicies are the Model routers the gateways ship. The routing catalog lists them even when the hub is
// unreachable or files them under another category; any other routing policy is listed by its Routing category.
// builtInRouterVersion is the only major version a Model names the Model
// routers by; the core refuses the others.
const builtInRouterVersion = "v1"

var modelRoutingPolicies = map[string]bool{
	"model-round-robin":          true,
	"model-weighted-round-robin": true,
}

// IsModelPolicy reports whether a gateway policy is one a Model takes: a guardrail or a Model rate limit.
func IsModelPolicy(name string) bool {
	return modelRateLimitPolicies[name] || IsGuardrailPolicy(name)
}

// IsGuardrailPolicy reports whether a gateway policy is an LLM guardrail, one
// a provider or an agent's LLM configuration can apply, rather than an auth,
// rate-limit, routing or MCP policy the gateways also report.
func IsGuardrailPolicy(name string) bool {
	return !nonGuardrailPolicies[name]
}
