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

export type PolicyCatalogSource = "hub" | "custom";
export type PolicyCatalogStatus = "installed" | "not_installed";
export type PolicyCatalogAvailabilityScope = "deployed" | "org_managed";

/** A gateway a catalog policy is not installed on. */
export interface PolicyCatalogGatewayRef {
  id: string;
  name: string;
}

export interface PolicyCatalogItem {
  name: string;
  version: string;
  displayName?: string;
  description?: string;
  source: PolicyCatalogSource;
  status: PolicyCatalogStatus;
  missingOn?: PolicyCatalogGatewayRef[];
  categories: string[];
  parameters?: Record<string, unknown>;
  systemParameters?: Record<string, unknown>;
}

export interface PolicyCatalogResponse {
  count: number;
  list: PolicyCatalogItem[];
  hubAvailable: boolean;
  availabilityScope: PolicyCatalogAvailabilityScope;
  /**
   * False when none of the checked gateways has reported its policies yet, so
   * installed / not_installed is not known.
   */
  availabilityKnown: boolean;
}
