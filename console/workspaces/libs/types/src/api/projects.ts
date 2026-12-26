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

import { type DocumentMetadata, type ListQuery } from './common';

export interface ProjectSpec {
  displayName: string;
  description?: string;
}

export interface ProjectDocument {
  apiVersion: string;
  kind: 'Project';
  metadata: DocumentMetadata;
  spec: ProjectSpec;
}

export interface ProjectDocumentList {
  count?: number;
  list: ProjectDocument[];
  pagination?: { limit?: number; offset?: number; total?: number };
}

/** The create input a Project document is built from. */
export type CreateProjectInput = ProjectSpec & { name: string };

// Path/Query helpers; orgName only keys the cache, the token decides the org.
export type ListProjectsPathParams = { orgName: string | undefined };
export type CreateProjectPathParams = { orgName: string | undefined };
export type GetProjectPathParams = { orgName: string | undefined; projName: string | undefined };
export type ListProjectsQuery = ListQuery & { search?: string };
export type DeleteProjectPathParams = { orgName: string | undefined; projName: string | undefined };
export type UpdateProjectPathParams = { orgName: string | undefined; projName: string | undefined };
