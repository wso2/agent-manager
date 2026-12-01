/**
 * Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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

import { type ListQuery, type PaginationMeta } from './common';

// Responses
export interface OrganizationResponse {
  name: string;
  displayName: string;
  description: string;
  createdAt?: string; // ISO date-time; the API does not record when an organization was created
  handle?: string; // org handle for console URLs; omitted when the backend can't tell
}

export type OrganizationListItem = Pick<
  OrganizationResponse,
  'name' | 'displayName' | 'createdAt' | 'handle'
>;

export interface OrganizationListResponse extends PaginationMeta {
  organizations: OrganizationListItem[];
}

// Path/Query helpers
export type ListOrganizationsQuery = ListQuery;
export type GetOrganizationPathParams = { orgName: string | undefined };

