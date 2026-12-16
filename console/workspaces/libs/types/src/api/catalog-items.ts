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

import type { AgentExternalIdentity } from './agents';
import type { OrgPathParams } from './common';

// The organization's catalog (GET /api/v1/catalog-items): its agents across
// every project, for organization admins. Only agents are in it for now.

/** What a catalog item is. */
export type CatalogItemKind = 'agent';

export interface CatalogProjectRef {
  /** The project's handle. */
  name: string;
  displayName: string;
}

/** The user who created an item. */
export interface CatalogCreatedBy {
  /** The user's subject. */
  id: string;
  /** The user's name, when it could be resolved. */
  displayName?: string;
}

export interface CatalogItem {
  kind: CatalogItemKind;
  /** The item's handle. */
  name: string;
  displayName: string;
  description?: string;
  project: CatalogProjectRef;
  labels?: Record<string, string>;
  createdBy?: CatalogCreatedBy;
  createdAt: string;
  updatedAt: string;
}

/** An agent's catalog entry. */
export interface CatalogAgent extends CatalogItem {
  /** The identity the agent carries from a trusted identity provider, if any. */
  identity?: AgentExternalIdentity | null;
}

export interface CatalogItemListResponse {
  count: number;
  list: CatalogItem[];
  pagination: { limit?: number; offset?: number; total?: number };
}

export type ListCatalogItemsPathParams = OrgPathParams;

export interface ListCatalogItemsQuery {
  /** A project's handle: only its items. */
  project?: string;
  /** `key:value` selectors; repeat for AND semantics. */
  label?: string[];
  limit?: number;
  offset?: number;
}

export interface GetCatalogAgentPathParams extends OrgPathParams {
  projName: string | undefined;
  agentName: string | undefined;
}
