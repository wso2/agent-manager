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
  CreateLLMAPIKeyRequest,
  CreateLLMAPIKeyResponse,
  CreateLLMProviderAPIKeyPathParams,
  GetLLMProviderTemplatePathParams,
  ListAvailableLLMPoliciesPathParams,
  ListAPIKeysResponse,
  ListLLMDeploymentsPathParams,
  ListLLMProviderAPIKeysPathParams,
  ListLLMProviderConsumersPathParams,
  ListModelsOnlyLLMProvidersPathParams,
  LLMDeploymentListResponse,
  LLMDeploymentResponse,
  PolicyCatalogResponse,
  LLMProviderConsumerListResponse,
  LLMProviderGatewayConfig,
  LLMProviderGatewayConfigPathParams,
  LLMProviderModelsOnlyResponse,
  LLMProviderTemplateGatewayConfig,
  RestoreLLMDeploymentPathParams,
  RestoreLLMDeploymentQuery,
  RevokeLLMProviderAPIKeyPathParams,
  RotateLLMAPIKeyRequest,
  RotateLLMAPIKeyResponse,
  RotateLLMProviderAPIKeyPathParams,
} from "@agent-management-platform/types";
import {
  encodeRequired,
  httpDELETE,
  httpGET,
  httpPOST,
  httpPUT,
  SERVICE_BASE,
} from "../../shared/utils";

// The AI Gateway's parts of the core LLM providers and their templates.
const PROVIDERS = `${SERVICE_BASE}/llm-providers`;
const TEMPLATES = `${SERVICE_BASE}/llm-provider-templates`;

export async function getLLMProviderGatewayConfig(
  params: LLMProviderGatewayConfigPathParams,
  getToken?: () => Promise<string>,
): Promise<LLMProviderGatewayConfig> {
  const id = encodeRequired(params.providerId, "providerId");
  const token = getToken ? await getToken() : undefined;

  const res = await httpGET(`${PROVIDERS}/${id}/gateway-config`, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

/** The handles of the organization's Models-only providers, which have no route of their own. */
export async function listModelsOnlyLLMProviders(
  _params: ListModelsOnlyLLMProvidersPathParams,
  getToken?: () => Promise<string>,
): Promise<LLMProviderModelsOnlyResponse> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(`${PROVIDERS}/models-only/handles`, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

/**
 * Replaces the provider's gateway settings: a setting the body leaves out returns to its
 * default. Leave `gateways` out to keep the placement; [] undeploys everywhere.
 */
export async function updateLLMProviderGatewayConfig(
  params: LLMProviderGatewayConfigPathParams,
  body: LLMProviderGatewayConfig,
  getToken?: () => Promise<string>,
): Promise<LLMProviderGatewayConfig> {
  const id = encodeRequired(params.providerId, "providerId");
  const token = getToken ? await getToken() : undefined;

  // warnings is read only.
  const config: LLMProviderGatewayConfig = { ...body };
  delete config.warnings;
  const res = await httpPUT(`${PROVIDERS}/${id}/gateway-config`, config, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function getLLMProviderTemplateGatewayConfig(
  params: GetLLMProviderTemplatePathParams,
  getToken?: () => Promise<string>,
): Promise<LLMProviderTemplateGatewayConfig> {
  const id = encodeRequired(params.templateId, "templateId");
  const token = getToken ? await getToken() : undefined;

  const res = await httpGET(`${TEMPLATES}/${id}/gateway-config`, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function updateLLMProviderTemplateGatewayConfig(
  params: GetLLMProviderTemplatePathParams,
  body: LLMProviderTemplateGatewayConfig,
  getToken?: () => Promise<string>,
): Promise<LLMProviderTemplateGatewayConfig> {
  const id = encodeRequired(params.templateId, "templateId");
  const token = getToken ? await getToken() : undefined;

  const res = await httpPUT(`${TEMPLATES}/${id}/gateway-config`, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function listAvailableLLMPolicies(
  _params: ListAvailableLLMPoliciesPathParams,
  // for: "model" lists the policies a Model takes, its rate limits included; "routing" the
  // policies a Model routes its requests with.
  query?: { providerId?: string; for?: "model" | "routing" },
  getToken?: () => Promise<string>,
): Promise<PolicyCatalogResponse> {
  const token = getToken ? await getToken() : undefined;

  const searchParams: Record<string, string> = {};
  if (query?.providerId) {
    searchParams.providerId = query.providerId;
  }
  if (query?.for) {
    searchParams.for = query.for;
  }

  // httpGET already throws on a non-OK response, so no !res.ok branch is needed.
  const res = await httpGET(`${PROVIDERS}/policies`, {
    token,
    searchParams: Object.keys(searchParams).length ? searchParams : undefined,
  });
  return res.json();
}

export async function listLLMDeployments(
  params: ListLLMDeploymentsPathParams,
  query?: { gatewayId?: string; status?: string },
  getToken?: () => Promise<string>,
): Promise<LLMDeploymentListResponse> {
  const id = encodeRequired(params.providerId, "providerId");
  const token = getToken ? await getToken() : undefined;

  const searchParams: Record<string, string> = {};
  if (query?.gatewayId !== undefined) {
    searchParams.gatewayId = query.gatewayId;
  }
  if (query?.status !== undefined) {
    searchParams.status = query.status;
  }

  const res = await httpGET(`${PROVIDERS}/${id}/deployments`, {
    token,
    searchParams: Object.keys(searchParams).length ? searchParams : undefined,
  });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function restoreLLMDeployment(
  params: RestoreLLMDeploymentPathParams,
  query: RestoreLLMDeploymentQuery,
  getToken?: () => Promise<string>,
): Promise<LLMDeploymentResponse> {
  const id = encodeRequired(params.providerId, "providerId");
  const token = getToken ? await getToken() : undefined;

  const searchParams: Record<string, string> = {
    deploymentId: query.deploymentId,
    gatewayId: query.gatewayId,
  };

  const res = await httpPOST(`${PROVIDERS}/${id}/deployments/restore`, {}, { token, searchParams });
  if (!res.ok) throw await res.json();
  return res.json();
}

// -----------------------------------------------------------------------------
// LLM API keys — provider
// -----------------------------------------------------------------------------

export async function listLLMProviderAPIKeys(
  params: ListLLMProviderAPIKeysPathParams,
  getToken?: () => Promise<string>,
): Promise<ListAPIKeysResponse> {
  const id = encodeRequired(params.providerId, "providerId");
  const token = getToken ? await getToken() : undefined;

  const res = await httpGET(`${PROVIDERS}/${id}/api-keys`, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function createLLMProviderAPIKey(
  params: CreateLLMProviderAPIKeyPathParams,
  body: CreateLLMAPIKeyRequest,
  getToken?: () => Promise<string>,
): Promise<CreateLLMAPIKeyResponse> {
  const id = encodeRequired(params.providerId, "providerId");
  const token = getToken ? await getToken() : undefined;

  const res = await httpPOST(`${PROVIDERS}/${id}/api-keys`, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function rotateLLMProviderAPIKey(
  params: RotateLLMProviderAPIKeyPathParams,
  body: RotateLLMAPIKeyRequest,
  getToken?: () => Promise<string>,
): Promise<RotateLLMAPIKeyResponse> {
  const id = encodeRequired(params.providerId, "providerId");
  const keyName = encodeRequired(params.keyName, "keyName");
  const token = getToken ? await getToken() : undefined;

  const res = await httpPUT(`${PROVIDERS}/${id}/api-keys/${keyName}`, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function revokeLLMProviderAPIKey(
  params: RevokeLLMProviderAPIKeyPathParams,
  getToken?: () => Promise<string>,
): Promise<void> {
  const id = encodeRequired(params.providerId, "providerId");
  const keyName = encodeRequired(params.keyName, "keyName");
  const token = getToken ? await getToken() : undefined;

  const res = await httpDELETE(`${PROVIDERS}/${id}/api-keys/${keyName}`, { token });
  if (!res.ok) throw await res.json();
}

export async function listLLMProviderConsumers(
  params: ListLLMProviderConsumersPathParams,
  getToken?: () => Promise<string>,
): Promise<LLMProviderConsumerListResponse> {
  const id = encodeRequired(params.providerId, "providerId");
  const token = getToken ? await getToken() : undefined;

  const res = await httpGET(`${PROVIDERS}/${id}/consumers`, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}
