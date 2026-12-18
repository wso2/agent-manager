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
)

// routeOptions are what the gateway's public routes record besides their
// permission, keyed by their pattern relative to /api/v1: the audit action of
// every route the trail records. The webhook event a route raises is declared
// on its operation in the API spec (x-amp-event). A route not listed records under its permission (a
// change) or not at all (a read). Routes that mint, rotate or revoke
// credentials are fail-closed: their effect
// lands outside the database, so they refuse to run unrecorded. The routes a
// deployment's control plane drives on a tenant's behalf allow an org
// override.
var routeOptions = map[string][]modkit.RouteOption{
	"GET /gateways":                                     {modkit.AllowOrgOverride()},
	"POST /gateways":                                    {modkit.Audit("gateway:create")},
	"PUT /gateways/{gatewayID}":                         {modkit.Audit("gateway:update")},
	"DELETE /gateways/{gatewayID}":                      {modkit.Audit("gateway:delete"), modkit.AuditFailClosed()},
	"GET /gateways/{gatewayID}/tokens":                  {modkit.Audit("gateway_token:list")},
	"POST /gateways/{gatewayID}/tokens":                 {modkit.Audit("gateway_token:rotate"), modkit.AuditFailClosed()},
	"DELETE /gateways/{gatewayID}/tokens/{tokenID}":     {modkit.Audit("gateway_token:revoke"), modkit.AuditFailClosed()},
	"GET /gateways/{gatewayID}/gateway-keys":            {modkit.Audit("gateway_key:list")},
	"POST /gateways/{gatewayID}/gateway-keys":           {modkit.Audit("gateway_key:create"), modkit.AuditFailClosed()},
	"DELETE /gateways/{gatewayID}/gateway-keys/{keyID}": {modkit.Audit("gateway_key:cancel"), modkit.AuditFailClosed()},

	// A template's gateway settings are a part of a core resource the gateway keeps.
	"PUT /llm-provider-templates/{templateId}/gateway-config": {modkit.Audit("llm_provider_gateway:update_template")},
	"PUT /llm-providers/{providerId}/gateway-config":          {modkit.Audit("llm_provider_gateway:update")},
	"PUT /models/{modelId}/gateway-config":                    {modkit.Audit("model_gateway:update")},
	"PUT /model-endpoints/{endpointId}/gateway-config":        {modkit.Audit("model_gateway:update_endpoint")},

	"GET /model-endpoints/{endpointId}/api-keys":              {modkit.Audit("api_key:list")},
	"POST /model-endpoints/{endpointId}/api-keys":             {modkit.Audit("api_key:create"), modkit.AuditFailClosed()},
	"PUT /model-endpoints/{endpointId}/api-keys/{keyName}":    {modkit.Audit("api_key:rotate"), modkit.AuditFailClosed()},
	"DELETE /model-endpoints/{endpointId}/api-keys/{keyName}": {modkit.Audit("api_key:revoke"), modkit.AuditFailClosed()},

	"POST /mcp-proxies":                                  {modkit.Audit("mcp_proxy:create")},
	"PUT /mcp-proxies/{proxyId}":                         {modkit.Audit("mcp_proxy:update")},
	"DELETE /mcp-proxies/{proxyId}":                      {modkit.Audit("mcp_proxy:delete")},
	"POST /mcp-proxies/{proxyId}/scopes":                 {modkit.Audit("scope:create")},
	"PUT /mcp-proxies/{proxyId}/scopes/{scopeAction}":    {modkit.Audit("scope:update")},
	"DELETE /mcp-proxies/{proxyId}/scopes/{scopeAction}": {modkit.Audit("scope:delete")},
	"POST /mcp-proxies/{proxyId}/issuers":                {modkit.Audit("mcp_proxy_issuer:create"), modkit.AuditFailClosed()},
	"PUT /mcp-proxies/{proxyId}/issuers/{issuerId}":      {modkit.Audit("mcp_proxy_issuer:update"), modkit.AuditFailClosed()},
	"DELETE /mcp-proxies/{proxyId}/issuers/{issuerId}":   {modkit.Audit("mcp_proxy_issuer:delete"), modkit.AuditFailClosed()},

	// They set, replace or clear the upstream credential the gateway sends, so they are fail-closed.
	"POST /a2a-proxies":                     {modkit.Audit("a2a_proxy:create"), modkit.AuditFailClosed()},
	"PUT /a2a-proxies/{proxyName}":          {modkit.Audit("a2a_proxy:update"), modkit.AuditFailClosed()},
	"DELETE /a2a-proxies/{proxyName}":       {modkit.Audit("a2a_proxy:delete"), modkit.AuditFailClosed()},
	"POST /a2a-proxies/{proxyName}/refresh": {modkit.Audit("a2a_proxy:refresh")},

	"DELETE /agent-identities/groups/{groupID}":                              {modkit.Audit("agent_identity:delete")},
	"DELETE /agent-identities/roles/{roleID}":                                {modkit.Audit("agent_identity:delete")},
	"DELETE /llm-providers/{providerId}/api-keys/{keyName}":                  {modkit.Audit("api_key:revoke"), modkit.AuditFailClosed()},
	"DELETE /agents/{agentName}/agent-card/source":                           {modkit.Audit("agent:remove_card_source"), modkit.AuditFailClosed()},
	"DELETE /agents/{agentName}/api-keys/{keyName}":                          {modkit.Audit("api_key:revoke"), modkit.AuditFailClosed()},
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
	"POST /llm-providers/{providerId}/api-keys":                              {modkit.Audit("api_key:create"), modkit.AuditFailClosed()},
	"POST /llm-providers/{providerId}/deployments/restore":                   {modkit.Audit("llm_provider_gateway:restore")},
	"POST /agents/{agentName}/agent-card/refresh":                            {modkit.Audit("agent:refresh_card")},
	"POST /agents/{agentName}/api-keys":                                      {modkit.Audit("api_key:create"), modkit.AuditFailClosed()},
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
	"PUT /llm-providers/{providerId}/api-keys/{keyName}":                     {modkit.Audit("api_key:rotate"), modkit.AuditFailClosed()},
	"PUT /agents/{agentName}/deploy-settings":                                {modkit.Audit("agent:update_deploy_settings")},
	"PUT /agents/{agentName}/agent-card/source":                              {modkit.Audit("agent:set_card_source")},
	"PUT /agents/{agentName}/api-keys/{keyName}":                             {modkit.Audit("api_key:rotate"), modkit.AuditFailClosed()},
	"PUT /agents/{agentName}/mcp-configs/{configId}":                         {modkit.Audit("agent_config:update")},
	"PUT /agents/{agentName}/mcp-configs/{configId}/api-keys/{keyName}":      {modkit.Audit("api_key:rotate"), modkit.AuditFailClosed()},
	"PUT /agents/{agentName}/model-configs/{configId}":                       {modkit.Audit("agent_config:update")},
	"PUT /agents/{agentName}/model-configs/{configId}/api-keys/{keyName}":    {modkit.Audit("api_key:rotate"), modkit.AuditFailClosed()},
	"PUT /llm-proxies/{proxyId}/api-keys/{keyName}":                          {modkit.Audit("api_key:rotate"), modkit.AuditFailClosed()},
	"PUT /llm-proxies/{proxyId}":                                             {modkit.Audit("llm_proxy:update")},
	"POST /budgets/import":                                                   {modkit.Audit("budget:import")},
	"PUT /budgets/{budgetName}":                                              {modkit.Audit("budget:update")},
	"POST /budgets":                                                          {modkit.Audit("budget:create")},
	"DELETE /budgets/{budgetName}":                                           {modkit.Audit("budget:delete")},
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
	"GET /model-endpoints/api-keys":            {modkit.Audit("api_key:sync"), modkit.AuditCoalesce(syncWindow)},
	"GET /llm-proxies/api-keys":                {modkit.Audit("api_key:sync"), modkit.AuditCoalesce(syncWindow)},
	"GET /apis/api-keys":                       {modkit.Audit("api_key:sync"), modkit.AuditCoalesce(syncWindow)},
	"POST /deployments/fetch-batch":            {modkit.Audit("deployment:sync")},
	"POST /artifacts/exists":                   {modkit.Audit("artifact:check_exists")},
	"POST /artifacts/import-gateway-artifacts": {modkit.Audit("artifact:import")},
	"POST /gateways/{gatewayId}/manifest":      {modkit.Audit("gateway:push_manifest")},
	"POST /gateways/{gatewayId}/pricing":       {modkit.Audit("gateway:push_pricing")},
	"GET /secrets":                             {modkit.Audit("secret:sync")},
	"GET /secrets/{handle}/value":              {modkit.Audit("secret:read")},
}
