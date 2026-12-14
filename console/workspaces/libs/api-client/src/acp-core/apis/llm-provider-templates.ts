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

import type {
  CreateLLMProviderTemplatePathParams,
  CreateLLMProviderTemplateRequest,
  DeleteLLMProviderTemplatePathParams,
  GetLLMProviderTemplatePathParams,
  LLMProviderTemplateDocument,
  LLMProviderTemplateDocumentList,
  LLMProviderTemplateListResponse,
  LLMProviderTemplateResponse,
  ListLLMProviderTemplatesPathParams,
  UpdateLLMProviderTemplatePathParams,
} from "@agent-management-platform/types";
import { encodeRequired, httpDELETE, httpGET, httpPOST, httpPUT, SERVICE_BASE } from "../../shared/utils";

const TEMPLATES = `${SERVICE_BASE}/llm-provider-templates`;
const API_VERSION = "ai-control-plane.choreolabs.com/v1";

interface PaginationQuery {
  limit?: number;
  offset?: number;
}

export async function listLLMProviderTemplates(
  _params: ListLLMProviderTemplatesPathParams,
  query?: PaginationQuery,
  getToken?: () => Promise<string>,
): Promise<LLMProviderTemplateDocumentList> {
  const token = getToken ? await getToken() : undefined;

  const searchParams: Record<string, string> = {};
  if (query?.limit !== undefined) {
    searchParams.limit = String(query.limit);
  }
  if (query?.offset !== undefined) {
    searchParams.offset = String(query.offset);
  }

  const res = await httpGET(TEMPLATES, {
    token,
    searchParams: Object.keys(searchParams).length ? searchParams : undefined,
  });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function createLLMProviderTemplate(
  _params: CreateLLMProviderTemplatePathParams,
  body: LLMProviderTemplateDocument,
  getToken?: () => Promise<string>,
): Promise<LLMProviderTemplateDocument> {
  const token = getToken ? await getToken() : undefined;

  const res = await httpPOST(TEMPLATES, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function getLLMProviderTemplate(
  params: GetLLMProviderTemplatePathParams,
  getToken?: () => Promise<string>,
): Promise<LLMProviderTemplateDocument> {
  const id = encodeRequired(params.templateId, "templateId");
  const token = getToken ? await getToken() : undefined;

  const res = await httpGET(`${TEMPLATES}/${id}`, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function updateLLMProviderTemplate(
  params: UpdateLLMProviderTemplatePathParams,
  body: LLMProviderTemplateDocument,
  getToken?: () => Promise<string>,
): Promise<LLMProviderTemplateDocument> {
  const id = encodeRequired(params.templateId, "templateId");
  const token = getToken ? await getToken() : undefined;

  const res = await httpPUT(`${TEMPLATES}/${id}`, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function deleteLLMProviderTemplate(
  params: DeleteLLMProviderTemplatePathParams,
  getToken?: () => Promise<string>,
): Promise<void> {
  const id = encodeRequired(params.templateId, "templateId");
  const token = getToken ? await getToken() : undefined;

  const res = await httpDELETE(`${TEMPLATES}/${id}`, { token });
  if (!res.ok) throw await res.json();
}

/** Ends a module's management of the template: it stays, as one users may change or delete. */
export async function releaseLLMProviderTemplate(
  params: DeleteLLMProviderTemplatePathParams,
  getToken?: () => Promise<string>,
): Promise<LLMProviderTemplateResponse> {
  const id = encodeRequired(params.templateId, "templateId");
  const token = getToken ? await getToken() : undefined;

  const res = await httpPOST(`${TEMPLATES}/${id}/release`, {}, { token });
  if (!res.ok) throw await res.json();
  return templateFromDocument((await res.json()) as LLMProviderTemplateDocument);
}

// The UI works on a flat template; these convert it to and from the document the API serves.

export function templateFromDocument(
  doc: LLMProviderTemplateDocument,
): LLMProviderTemplateResponse {
  const { metadata, spec } = doc;
  return {
    uuid: metadata.uid ?? "",
    id: metadata.name,
    name: spec.displayName,
    description: spec.description,
    metadata: spec.metadata,
    createdBy: doc.status?.createdBy,
    createdAt: metadata.creationTimestamp ?? "",
    updatedAt: doc.status?.updateTimestamp ?? "",
    managed: doc.status?.managed,
  };
}

export function templateListFromDocuments(
  list: LLMProviderTemplateDocumentList,
): LLMProviderTemplateListResponse {
  const templates = list.list.map(templateFromDocument);
  return {
    templates,
    total: list.pagination?.total ?? templates.length,
    limit: list.pagination?.limit ?? templates.length,
    offset: list.pagination?.offset ?? 0,
  };
}

export function templateDocumentFromRequest(
  body: CreateLLMProviderTemplateRequest,
): LLMProviderTemplateDocument {
  const { id, name, ...spec } = body;
  return {
    apiVersion: API_VERSION,
    kind: "LlmProviderTemplate",
    metadata: { name: id },
    spec: { ...spec, displayName: name },
  };
}
