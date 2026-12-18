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

import { type DocumentMetadata, type ListQuery, type OrgPathParams, type PaginationMeta } from "./common";

export interface EvaluatorConfigParam {
  key: string;
  type: string;
  description: string;
  required: boolean;
  default?: unknown;
  min?: number;
  max?: number;
  enumValues?: string[];
}

export type EvaluatorLevel = "trace" | "agent" | "llm";

export type CustomEvaluatorType = "code" | "llm_judge";

export interface EvaluatorResponse {
  id: string;
  identifier: string;
  displayName: string;
  description: string;
  version: string;
  provider: string;
  level: EvaluatorLevel;
  tags: string[];
  isBuiltin: boolean;
  configSchema: EvaluatorConfigParam[];
  // Custom evaluator fields (empty for built-in evaluators)
  type?: CustomEvaluatorType;
  source?: string;
}

export interface EvaluatorListResponse {
  evaluators: EvaluatorResponse[];
  total: number;
  limit: number;
  offset: number;
}

/** An evaluator as the API reads and writes it; name is its identifier. */
export interface EvaluatorDocument {
  apiVersion: "ai-control-plane.choreolabs.com/v1";
  kind: "Evaluator";
  metadata: DocumentMetadata;
  spec: EvaluatorSpec;
  status?: { builtin: boolean; provider: string; version: string };
}

/** What an evaluator checks; on update an optional field left out keeps its value. */
export interface EvaluatorSpec {
  displayName: string;
  description?: string;
  type: string;
  level: EvaluatorLevel;
  source: string;
  tags?: string[];
  configSchema?: EvaluatorConfigParam[];
}

export interface EvaluatorDocumentList {
  count: number;
  list: EvaluatorDocument[];
  pagination: PaginationMeta;
}

export interface EvaluatorListQuery extends ListQuery {
  tags?: string[];
  search?: string;
  provider?: string;
  source?: "all" | "builtin" | "custom";
}

export interface CreateCustomEvaluatorRequest {
  identifier?: string;
  displayName: string;
  description?: string;
  type: CustomEvaluatorType;
  level: EvaluatorLevel;
  source: string;
  configSchema?: EvaluatorConfigParam[];
  tags?: string[];
}

export interface UpdateCustomEvaluatorRequest {
  displayName?: string;
  description?: string;
  source?: string;
  configSchema?: EvaluatorConfigParam[];
  tags?: string[];
}

export interface CustomEvaluatorPathParams extends OrgPathParams {
  identifier: string | undefined;
}

export type ListEvaluatorsPathParams = OrgPathParams;

export interface GetEvaluatorPathParams extends OrgPathParams {
  evaluatorId: string | undefined;
}

