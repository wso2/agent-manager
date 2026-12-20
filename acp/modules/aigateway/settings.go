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
package aigateway

import (
	"github.com/wso2/agent-manager/acp/modkit"
	"github.com/wso2/agent-manager/acp/modules/aigateway/gwconfig"
)

// settings documents what the module reads with Runtime.Config, and what
// "acp init ai-gateway" reads for the registration token it writes.
var settings = []modkit.Setting{
	{Key: "DEFAULT_GATEWAY_NAME", Description: "Registers a gateway with this name at startup, in the core's default organization (default.org_ou_id), so a bundled gateway connects with no manual step; empty registers none."},
	{Key: "DEFAULT_GATEWAY_DISPLAY_NAME", Default: "Default AI Gateway", Description: "The registered gateway's display name."},
	{Key: "DEFAULT_GATEWAY_VHOST", Description: "The registered gateway's virtual host, the URL agents reach it at."},
	{Key: "DEFAULT_GATEWAY_TYPE", Default: "BOTH", Description: "What the registered gateway handles: INGRESS, EGRESS or BOTH."},
	{Key: "DEFAULT_GATEWAY_TOKEN", Description: "The registered gateway's registration token; generated and kept by acp init when unset.", Secret: true},
	{Key: "DEFAULT_GATEWAY_TOKEN_FILE", Description: "A file holding the registration token, read when DEFAULT_GATEWAY_TOKEN is unset."},
	{Key: "DEFAULT_GATEWAY_KEY_FILE", Description: "Where the registered gateway's gateway key, which the observability module signs, is written as an OTEL_EXPORTER_OTLP_TRACES_HEADERS line; empty writes none, as does the observability module being off."},
	{Key: "DEFAULT_GATEWAY_SECRET_DELIVERY", Default: "reference", Description: "The gateway fetches credentials into its encrypted secret store by default. Setting inline embeds plaintext credentials in artifacts."},
	{Key: "POLICY_HUB_BASE_URL", Default: gwconfig.DefaultPolicyHubBaseURL, Description: "The public policy hub's policies endpoint, merged into the LLM guardrail and MCP policy pickers; none disables it."},
	{Key: "A2A_CARD_FETCH_DIAL_ADDR", Description: "host:port every A2A agent card fetch dials instead of the card URL's host."},
	{Key: "A2A_ALLOW_PRIVATE_CARD_URLS", Default: "false", Description: "Let an external agent's A2A card URL resolve to a private or loopback address (an agent on an internal network); link-local (cloud metadata), unspecified, multicast and broadcast addresses stay refused. Off, a card URL must reach a public address."},
	{Key: "MANIFEST_CACHE_BACKEND", Default: "memory", Description: "Where deployment manifests are cached: memory or redis."},
	{Key: "MANIFEST_CACHE_REDIS_HOST", Description: "Redis host for the manifest cache."},
	{Key: "MANIFEST_CACHE_REDIS_PORT", Default: "6379", Description: "Redis port for the manifest cache."},
	{Key: "MANIFEST_CACHE_REDIS_PASSWORD", Description: "Redis password for the manifest cache.", Secret: true},
	{Key: "MANIFEST_CACHE_REDIS_DB", Default: "0", Description: "Redis database number for the manifest cache."},
	{Key: "MANIFEST_CACHE_REDIS_TLS_ENABLED", Default: "false", Description: "Connect to Redis over TLS."},
	{Key: "WEBSOCKET_MAX_CONNECTIONS", Default: "1000", Description: "Most gateway connections the control plane accepts.", Advanced: true},
	{Key: "WEBSOCKET_CONNECTION_TIMEOUT", Default: "30", Description: "Seconds a gateway connection may stay silent before it is dropped.", Advanced: true},
	{Key: "WEBSOCKET_RATE_LIMIT_PER_MIN", Default: "10", Description: "Connection attempts one gateway may make per minute.", Advanced: true},
	{Key: "DEPLOYMENT_TIMEOUT_SWEEP_INTERVAL_SECONDS", Default: "60", Description: "How often deployments that never completed are looked for.", Advanced: true},
	{Key: "DEPLOYMENT_TIMEOUT_SECONDS", Default: "300", Description: "How long a deployment may stay in progress before it is marked failed.", Advanced: true},
	{Key: "RECONCILE_RENDER_INTERVAL_SECONDS", Default: "5", Description: "How often due renders are claimed; a save also starts one.", Advanced: true},
	{Key: "RECONCILE_PLACE_INTERVAL_SECONDS", Default: "600", Description: "How often the fleet-wide placement pass runs.", Advanced: true},
	{Key: "RECONCILE_DRIFT_INTERVAL_SECONDS", Default: "300", Description: "How often deployed artifacts are checked for drift.", Advanced: true},
	{Key: "RECONCILE_RENDER_LEASE_SECONDS", Default: "120", Description: "How long a claimed render is held before another replica may claim it.", Advanced: true},
	{Key: "RECONCILE_RENDER_ATTEMPT_BUDGET", Default: "30", Description: "Failed renders that give up a deploy; waiting for an input never counts.", Advanced: true},
	{Key: "FAILURE_THRESHOLD_SECONDS", Default: "300", Description: "A gateway disconnected for longer than this counts as failed.", Advanced: true},
	{Key: "FAILURE_MAX_AGE_SECONDS", Default: "604800", Description: "A gateway disconnected for longer than this no longer counts as failed.", Advanced: true},
	{Key: "FAILURE_PERCENTAGE_THRESHOLD", Default: "10", Description: "Percentage of failed gateways at which the fleet is reported unhealthy.", Advanced: true},
	{Key: "AGENT_CORS_ALLOWED_ORIGIN", Default: "*", Description: "CORS origins an agent's gateway route allows unless its settings say otherwise."},
	{Key: "AGENT_CORS_ALLOWED_METHODS", Default: "GET,POST,PUT,DELETE,PATCH,OPTIONS", Description: "CORS methods an agent's gateway route allows."},
	{Key: "AGENT_CORS_ALLOWED_HEADERS", Default: "authorization,Content-Type,Origin,X-API-Key", Description: "CORS headers an agent's gateway route allows."},
	{Key: "AGENT_CORS_ALLOW_CREDENTIALS", Default: "false", Description: "Whether an agent's gateway route allows credentials."},
	{Key: "COST_MANAGEMENT_ENABLED", Default: "true", Description: "Whether cost management is on: budgets, AI costs and the price catalog. Off, the console hides their pages, their REST APIs answer 404 and gateways' usage and cost reports are ignored. Gateways keep enforcing the budgets they already have from the control plane; those can be changed or deleted only when it is on again."},
	{Key: "BUDGET_USAGE_FLUSH_SECONDS", Default: "5", Description: "How often gateways' budget usage and AI cost totals are written to the database."},
}
