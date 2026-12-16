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
  CreateModelEndpointAPIKeyPathParams,
  ListAPIKeysResponse,
  ListModelEndpointAPIKeysPathParams,
  ModelEndpointGatewayConfig,
  ModelEndpointPathParams,
  ModelGatewayConfig,
  ModelPathParams,
  RevokeModelEndpointAPIKeyPathParams,
  RotateLLMAPIKeyRequest,
  RotateLLMAPIKeyResponse,
  RotateModelEndpointAPIKeyPathParams,
} from "@agent-management-platform/types";
import {
  encodeRequired,
  httpDELETE,
  httpGET,
  httpPOST,
  httpPUT,
  SERVICE_BASE,
} from "../../shared/utils";

// The AI Gateway's parts of the core's Models and model endpoints: gateway settings, placement
// and an endpoint's API keys.
const MODELS = `${SERVICE_BASE}/models`;
const ENDPOINTS = `${SERVICE_BASE}/model-endpoints`;

export async function getModelGatewayConfig(
  params: ModelPathParams,
  getToken?: () => Promise<string>,
): Promise<ModelGatewayConfig> {
  const id = encodeRequired(params.modelId, "modelId");
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(`${MODELS}/${id}/gateway-config`, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

/**
 * Replaces the Model's gateway policies, so send them all. Leave `gateways` out to keep the
 * placement; [] undeploys everywhere.
 */
export async function updateModelGatewayConfig(
  params: ModelPathParams,
  body: ModelGatewayConfig,
  getToken?: () => Promise<string>,
): Promise<ModelGatewayConfig> {
  const id = encodeRequired(params.modelId, "modelId");
  const token = getToken ? await getToken() : undefined;
  // deployments and warnings are read only.
  const config: ModelGatewayConfig = { ...body };
  delete config.deployments;
  delete config.warnings;
  const res = await httpPUT(`${MODELS}/${id}/gateway-config`, config, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function getModelEndpointGatewayConfig(
  params: ModelEndpointPathParams,
  getToken?: () => Promise<string>,
): Promise<ModelEndpointGatewayConfig> {
  const id = encodeRequired(params.endpointId, "endpointId");
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(`${ENDPOINTS}/${id}/gateway-config`, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

/**
 * Replaces the endpoint's security, transformers and policies. Leave `transformers` out for the
 * defaults of its inbound format, and `gateways` out to keep the placement.
 */
export async function updateModelEndpointGatewayConfig(
  params: ModelEndpointPathParams,
  body: ModelEndpointGatewayConfig,
  getToken?: () => Promise<string>,
): Promise<ModelEndpointGatewayConfig> {
  const id = encodeRequired(params.endpointId, "endpointId");
  const token = getToken ? await getToken() : undefined;
  // deployments, baseUrls and warnings are read only.
  const config: ModelEndpointGatewayConfig = { ...body };
  delete config.deployments;
  delete config.baseUrls;
  delete config.warnings;
  const res = await httpPUT(`${ENDPOINTS}/${id}/gateway-config`, config, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

// Model endpoint API keys: clients authenticate at the endpoint they call.

export async function listModelEndpointAPIKeys(
  params: ListModelEndpointAPIKeysPathParams,
  getToken?: () => Promise<string>,
): Promise<ListAPIKeysResponse> {
  const id = encodeRequired(params.endpointId, "endpointId");
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(`${ENDPOINTS}/${id}/api-keys`, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function createModelEndpointAPIKey(
  params: CreateModelEndpointAPIKeyPathParams,
  body: CreateLLMAPIKeyRequest,
  getToken?: () => Promise<string>,
): Promise<CreateLLMAPIKeyResponse> {
  const id = encodeRequired(params.endpointId, "endpointId");
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(`${ENDPOINTS}/${id}/api-keys`, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function rotateModelEndpointAPIKey(
  params: RotateModelEndpointAPIKeyPathParams,
  body: RotateLLMAPIKeyRequest,
  getToken?: () => Promise<string>,
): Promise<RotateLLMAPIKeyResponse> {
  const id = encodeRequired(params.endpointId, "endpointId");
  const keyName = encodeRequired(params.keyName, "keyName");
  const token = getToken ? await getToken() : undefined;
  const res = await httpPUT(`${ENDPOINTS}/${id}/api-keys/${keyName}`, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function revokeModelEndpointAPIKey(
  params: RevokeModelEndpointAPIKeyPathParams,
  getToken?: () => Promise<string>,
): Promise<void> {
  const id = encodeRequired(params.endpointId, "endpointId");
  const keyName = encodeRequired(params.keyName, "keyName");
  const token = getToken ? await getToken() : undefined;
  const res = await httpDELETE(`${ENDPOINTS}/${id}/api-keys/${keyName}`, { token });
  if (!res.ok) throw await res.json();
}

// [agent-model-binding] Agents calling Models is held for the next cut. Uncomment to restore.
// // The agents bound to a Model (GET /models/{modelId}/consumers, served by the AI Gateway).
// export async function listModelConsumers(
//   params: ListModelConsumersPathParams,
//   getToken?: () => Promise<string>,
// ): Promise<ModelConsumerListResponse> {
//   const id = encodeRequired(params.modelId, "modelId");
//   const token = getToken ? await getToken() : undefined;
//   const res = await httpGET(`${MODELS}/${id}/consumers`, { token });
//   if (!res.ok) throw await res.json();
//   return res.json();
// }
