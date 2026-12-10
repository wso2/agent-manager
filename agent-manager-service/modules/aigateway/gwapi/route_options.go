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
	"time"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwaudit"
)

// routeOptions are what the gateway's public routes record and emit besides
// their permission, keyed by their pattern relative to /m/ai-gateway: the
// audit action of every route the trail records, and the webhook event of the
// routes that raise one. A route not listed records under its permission (a
// change) or not at all (a read). Routes that mint, rotate or revoke
// credentials, or change what a gateway trusts, are fail-closed: their effect
// lands outside the database, so they refuse to run unrecorded. The routes a
// deployment's control plane drives on a tenant's behalf allow an org
// override.
var routeOptions = map[string][]modkit.RouteOption{
	"GET /gateways":                                          {modkit.AllowOrgOverride()},
	"POST /gateways":                                         {modkit.Audit("gateway:create"), modkit.EmitsWithoutData(gwaudit.GatewayCreated)},
	"PUT /gateways/{gatewayID}":                              {modkit.Audit("gateway:update"), modkit.Emits(gwaudit.GatewayUpdated)},
	"DELETE /gateways/{gatewayID}":                           {modkit.Audit("gateway:delete"), modkit.Emits(gwaudit.GatewayDeleted), modkit.AuditFailClosed()},
	"GET /gateways/{gatewayID}/tokens":                       {modkit.Audit("gateway_token:list")},
	"POST /gateways/{gatewayID}/tokens":                      {modkit.Audit("gateway_token:rotate"), modkit.AuditFailClosed()},
	"DELETE /gateways/{gatewayID}/tokens/{tokenID}":          {modkit.Audit("gateway_token:revoke"), modkit.AuditFailClosed()},
	"GET /gateways/{gatewayID}/identity-providers":           {modkit.Audit("gateway:list_identity_providers")},
	"PUT /gateways/{gatewayID}/identity-providers/{name}":    {modkit.Audit("gateway:set_identity_provider"), modkit.AuditFailClosed(), modkit.AllowOrgOverride()},
	"DELETE /gateways/{gatewayID}/identity-providers/{name}": {modkit.Audit("gateway:remove_identity_provider"), modkit.AuditFailClosed()},

	// Document routes keep v1's audit actions and webhook events, so reports don't split across the migration.
	"POST /llm-providers":                {modkit.Audit("llm_provider:create"), modkit.Emits(gwaudit.LLMProviderCreated)},
	"PUT /llm-providers/{providerId}":    {modkit.Audit("llm_provider:update"), modkit.Emits(gwaudit.LLMProviderUpdated)},
	"DELETE /llm-providers/{providerId}": {modkit.Audit("llm_provider:delete"), modkit.Emits(gwaudit.LLMProviderDeleted)},

	"POST /models":                                            {modkit.Audit("model:create"), modkit.Emits(gwaudit.ModelCreated)},
	"PUT /models/{modelId}":                                   {modkit.Audit("model:update"), modkit.Emits(gwaudit.ModelUpdated)},
	"DELETE /models/{modelId}":                                {modkit.Audit("model:delete"), modkit.Emits(gwaudit.ModelDeleted)},
	"POST /model-endpoints":                                   {modkit.Audit("model_endpoint:create"), modkit.Emits(gwaudit.ModelEndpointCreated)},
	"PUT /model-endpoints/{endpointId}":                       {modkit.Audit("model_endpoint:update"), modkit.Emits(gwaudit.ModelEndpointUpdated)},
	"DELETE /model-endpoints/{endpointId}":                    {modkit.Audit("model_endpoint:delete"), modkit.Emits(gwaudit.ModelEndpointDeleted)},
	"GET /model-endpoints/{endpointId}/api-keys":              {modkit.Audit("api_key:list")},
	"POST /model-endpoints/{endpointId}/api-keys":             {modkit.Audit("api_key:create"), modkit.AuditFailClosed()},
	"PUT /model-endpoints/{endpointId}/api-keys/{keyName}":    {modkit.Audit("api_key:rotate"), modkit.AuditFailClosed()},
	"DELETE /model-endpoints/{endpointId}/api-keys/{keyName}": {modkit.Audit("api_key:revoke"), modkit.AuditFailClosed()},

	"POST /mcp-proxies":                                  {modkit.Audit("mcp_server:create"), modkit.Emits(gwaudit.MCPServerCreated)},
	"PUT /mcp-proxies/{proxyId}":                         {modkit.Audit("mcp_server:update"), modkit.Emits(gwaudit.MCPServerUpdated)},
	"DELETE /mcp-proxies/{proxyId}":                      {modkit.Audit("mcp_server:delete"), modkit.Emits(gwaudit.MCPServerDeleted)},
	"POST /mcp-proxies/fetch-server-info":                {modkit.Audit("mcp_server:fetch_server_info")},
	"POST /mcp-proxies/{proxyId}/scopes":                 {modkit.Audit("scope:create")},
	"PUT /mcp-proxies/{proxyId}/scopes/{scopeAction}":    {modkit.Audit("scope:update")},
	"DELETE /mcp-proxies/{proxyId}/scopes/{scopeAction}": {modkit.Audit("scope:delete")},

	"DELETE /agent-identities/groups/{groupID}":                              {modkit.Audit("agent_identity:delete")},
	"DELETE /agent-identities/roles/{roleID}":                                {modkit.Audit("agent_identity:delete")},
	"DELETE /llm-provider-templates/{templateId}":                            {modkit.Audit("llm_provider_template:delete")},
	"DELETE /llm-providers/{providerId}/api-keys/{keyName}":                  {modkit.Audit("api_key:revoke"), modkit.AuditFailClosed()},
	"DELETE /agents/{agentName}/a2a-proxy":                                   {modkit.Audit("agent:remove_a2a_proxy"), modkit.AuditFailClosed()},
	"DELETE /agents/{agentName}/agent-card/source":                           {modkit.Audit("agent:remove_card_source"), modkit.AuditFailClosed()},
	"DELETE /agents/{agentName}/api-keys/{keyName}":                          {modkit.Audit("api_key:revoke"), modkit.Emits(gwaudit.AgentAPIKeyRevoked), modkit.AuditFailClosed()},
	"DELETE /agents/{agentName}/mcp-configs/{configId}":                      {modkit.Audit("agent_config:delete")},
	"DELETE /agents/{agentName}/mcp-configs/{configId}/api-keys/{keyName}":   {modkit.Audit("api_key:revoke"), modkit.AuditFailClosed()},
	"DELETE /agents/{agentName}/model-configs/{configId}":                    {modkit.Audit("agent_config:delete")},
	"DELETE /agents/{agentName}/model-configs/{configId}/api-keys/{keyName}": {modkit.Audit("api_key:revoke"), modkit.AuditFailClosed()},
	"DELETE /llm-proxies/{proxyId}/api-keys/{keyName}":                       {modkit.Audit("api_key:revoke"), modkit.AuditFailClosed()},
	"DELETE /llm-proxies/{proxyId}":                                          {modkit.Audit("llm_proxy:delete")},
	"GET /llm-providers/{providerId}/api-keys":                               {modkit.Audit("api_key:list")},
	"GET /agents/{agentName}/api-keys":                                       {modkit.Audit("api_key:list")},
	"GET /agents/{agentName}/mcp-configs/{configId}/api-keys":                {modkit.Audit("api_key:list")},
	"GET /agents/{agentName}/model-configs/{configId}/api-keys":              {modkit.Audit("api_key:list")},
	"GET /llm-proxies/{proxyId}/api-keys":                                    {modkit.Audit("api_key:list")},
	"GET /platform/gateways/failure-summary":                                 {modkit.Audit("gateway:read"), modkit.AuditCoalesce(syncWindow)},
	"POST /agent-identities/groups":                                          {modkit.Audit("agent_identity:create")},
	"POST /agent-identities/groups/{groupID}/members/add":                    {modkit.Audit("agent_identity:add_group_member")},
	"POST /agent-identities/groups/{groupID}/members/remove":                 {modkit.Audit("agent_identity:remove_group_member")},
	"POST /agent-identities/roles":                                           {modkit.Audit("agent_identity:create")},
	"POST /agent-identities/roles/{roleID}/assignments/add":                  {modkit.Audit("agent_identity:assign_role")},
	"POST /agent-identities/roles/{roleID}/assignments/remove":               {modkit.Audit("agent_identity:unassign_role")},
	"POST /llm-provider-templates":                                           {modkit.Audit("llm_provider_template:create")},
	"POST /llm-providers/{providerId}/api-keys":                              {modkit.Audit("api_key:create"), modkit.AuditFailClosed()},
	"POST /llm-providers/{providerId}/deployments/restore":                   {modkit.Audit("llm_provider:restore")},
	"POST /agents/{agentName}/a2a-proxy/refresh":                             {modkit.Audit("agent:refresh_a2a_proxy")},
	"POST /agents/{agentName}/agent-card/refresh":                            {modkit.Audit("agent:refresh_card")},
	"POST /agents/{agentName}/api-keys":                                      {modkit.Audit("api_key:create"), modkit.EmitsWithoutData(gwaudit.AgentAPIKeyCreated), modkit.AuditFailClosed()},
	"POST /agents/{agentName}/api-keys/test":                                 {modkit.Audit("api_key:issue_test")},
	"POST /agents/{agentName}/mcp-configs":                                   {modkit.Audit("agent_config:update")},
	"POST /agents/{agentName}/mcp-configs/{configId}/api-keys":               {modkit.Audit("api_key:create"), modkit.AuditFailClosed()},
	"POST /agents/{agentName}/model-configs":                                 {modkit.Audit("agent_config:update")},
	"POST /agents/{agentName}/model-configs/{configId}/api-keys":             {modkit.Audit("api_key:create"), modkit.AuditFailClosed()},
	"POST /llm-proxies":                                                      {modkit.Audit("llm_proxy:create")},
	"POST /llm-proxies/{proxyId}/api-keys":                                   {modkit.Audit("api_key:create"), modkit.AuditFailClosed()},
	"POST /llm-proxies/{proxyId}/deployments/restore":                        {modkit.Audit("llm_proxy:restore")},
	"PUT /agent-identities/groups/{groupID}":                                 {modkit.Audit("agent_identity:update")},
	"PUT /agent-identities/roles/{roleID}":                                   {modkit.Audit("agent_identity:update")},
	"PUT /llm-provider-templates/{templateId}":                               {modkit.Audit("llm_provider_template:update")},
	"PUT /llm-providers/{providerId}/api-keys/{keyName}":                     {modkit.Audit("api_key:rotate"), modkit.AuditFailClosed()},
	"PUT /agents/{agentName}/deploy-settings":                                {modkit.Audit("agent:update_deploy_settings"), modkit.Emits(gwaudit.AgentConfigurationSet)},
	"PUT /agents/{agentName}/a2a-proxy":                                      {modkit.Audit("agent:set_a2a_proxy"), modkit.AuditFailClosed()},
	"PUT /agents/{agentName}/agent-card/source":                              {modkit.Audit("agent:set_card_source")},
	"PUT /agents/{agentName}/api-keys/{keyName}":                             {modkit.Audit("api_key:rotate"), modkit.EmitsWithoutData(gwaudit.AgentAPIKeyRotated), modkit.AuditFailClosed()},
	"PUT /agents/{agentName}/mcp-configs/{configId}":                         {modkit.Audit("agent_config:update")},
	"PUT /agents/{agentName}/mcp-configs/{configId}/api-keys/{keyName}":      {modkit.Audit("api_key:rotate"), modkit.AuditFailClosed()},
	"PUT /agents/{agentName}/model-configs/{configId}":                       {modkit.Audit("agent_config:update")},
	"PUT /agents/{agentName}/model-configs/{configId}/api-keys/{keyName}":    {modkit.Audit("api_key:rotate"), modkit.AuditFailClosed()},
	"PUT /llm-proxies/{proxyId}/api-keys/{keyName}":                          {modkit.Audit("api_key:rotate"), modkit.AuditFailClosed()},
	"PUT /llm-proxies/{proxyId}":                                             {modkit.Audit("llm_proxy:update")},
}

// syncWindow bounds how often a polled route is recorded per caller. Gateways
// poll the bulk key-sync routes on a timer, and monitors poll the fleet
// failure summary; one record per caller per window still says who read what
// and when it started.
const syncWindow = 5 * time.Minute

// internalRouteOptions are the audit actions of the controller-facing routes
// below /api/internal/v1. Reads not listed are not recorded.
var internalRouteOptions = map[string][]modkit.RouteOption{
	"GET /llm-providers/api-keys":              {modkit.Audit("api_key:sync"), modkit.AuditCoalesce(syncWindow)},
	"GET /llm-proxies/api-keys":                {modkit.Audit("api_key:sync"), modkit.AuditCoalesce(syncWindow)},
	"GET /model-endpoints/api-keys":            {modkit.Audit("api_key:sync"), modkit.AuditCoalesce(syncWindow)},
	"GET /apis/api-keys":                       {modkit.Audit("api_key:sync"), modkit.AuditCoalesce(syncWindow)},
	"POST /deployments/fetch-batch":            {modkit.Audit("deployment:sync")},
	"POST /artifacts/exists":                   {modkit.Audit("artifact:check_exists")},
	"POST /artifacts/import-gateway-artifacts": {modkit.Audit("artifact:import")},
	"POST /gateways/{gatewayId}/manifest":      {modkit.Audit("gateway:push_manifest")},
}
