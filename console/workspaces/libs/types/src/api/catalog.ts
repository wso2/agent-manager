/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs LLC licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import type { GatewayHosting } from "./gateways";

export interface CatalogDeploymentSummary {
  gatewayId: string;
  gatewayName: string;
  environmentName?: string;
  status: string;
  deployedAt?: string;
  vhost?: string;
}

export interface CatalogSecuritySummary {
  enabled?: boolean;
  apiKeyEnabled?: boolean;
  apiKeyIn?: string;
}

export interface RateLimitEntry {
  limit: number;
  resetDuration: number;
  resetUnit: string;
}

export interface CatalogRateLimitingScope {
  globalEnabled: boolean;
  resourceWiseEnabled: boolean;
  request?: RateLimitEntry;
  token?: RateLimitEntry;
  cost?: RateLimitEntry;
}

export interface CatalogRateLimitingSummary {
  providerLevel?: CatalogRateLimitingScope;
  consumerLevel?: CatalogRateLimitingScope;
}

export interface CatalogLLMProviderEntry {
  uuid: string;
  handle: string;
  name: string;
  version: string;
  kind: string;
  inCatalog: boolean;
  status: string;
  template: string;
  createdAt: string;
  security?: CatalogSecuritySummary;
  rateLimiting?: CatalogRateLimitingSummary;
  policies?: string[];
  deployments?: CatalogDeploymentSummary[];
}

/** Wire list envelope of GET /catalog. */
export interface CatalogLLMProviderListWire {
  count?: number;
  list: CatalogLLMProviderEntry[];
  pagination?: { limit?: number; offset?: number; total?: number };
}

export interface ListCatalogLLMProvidersResponse {
  entries: CatalogLLMProviderEntry[];
  total: number;
  limit: number;
  offset: number;
}

export interface ListCatalogLLMProvidersParams {
  orgName: string | undefined;
}

export interface ListCatalogLLMProvidersQuery {
  kind?: "LlmProvider";
  limit?: number;
  offset?: number;
  environmentId?: string;
  /** With environmentId, count only deployments on gateways with this hosting. */
  gatewayHosting?: GatewayHosting;
}
