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

import { vi } from "vitest";
import { httpDELETE, httpGET, httpPOST, httpPUT } from "../../shared/utils";
import { describeHttpCases, getToken, type HttpMocks } from "../../test-utils/http-cases";
import {
  createModelEndpointAPIKey,
  getModelEndpointGatewayConfig,
  getModelGatewayConfig,
  listModelEndpointAPIKeys,
  revokeModelEndpointAPIKey,
  rotateModelEndpointAPIKey,
  updateModelEndpointGatewayConfig,
  updateModelGatewayConfig,
} from "./model-gateway";

vi.mock("../../shared/utils", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../shared/utils")>()),
  httpGET: vi.fn(),
  httpPOST: vi.fn(),
  httpPUT: vi.fn(),
  httpDELETE: vi.fn(),
}));

const mocks = {
  GET: vi.mocked(httpGET),
  POST: vi.mocked(httpPOST),
  PUT: vi.mocked(httpPUT),
  DELETE: vi.mocked(httpDELETE),
} as unknown as HttpMocks;

const MODELS = "/api/v1/models";
const ENDPOINTS = "/api/v1/model-endpoints";
const model = { orgName: "acme", modelId: "chat/standard" };
const endpoint = { orgName: "acme", endpointId: "partners" };
const key = { ...endpoint, keyName: "ci key" };
const placement = { policies: [], faultPolicies: [], gateways: ["edge"] };

describeHttpCases("Model gateway API", mocks, [
  {
    name: "getModelGatewayConfig",
    call: () => getModelGatewayConfig(model, getToken),
    method: "GET",
    url: `${MODELS}/chat%2Fstandard/gateway-config`,
    checksOk: false,
  },
  {
    name: "updateModelGatewayConfig leaves the read-only fields out",
    call: () =>
      updateModelGatewayConfig(model, { ...placement, deployments: [], warnings: ["w"] }, getToken),
    method: "PUT",
    url: `${MODELS}/chat%2Fstandard/gateway-config`,
    body: placement,
    checksOk: false,
  },
]);

describeHttpCases("Model endpoint gateway API", mocks, [
  {
    name: "getModelEndpointGatewayConfig",
    call: () => getModelEndpointGatewayConfig(endpoint, getToken),
    method: "GET",
    url: `${ENDPOINTS}/partners/gateway-config`,
    checksOk: false,
  },
  {
    name: "updateModelEndpointGatewayConfig leaves the read-only fields out",
    call: () =>
      updateModelEndpointGatewayConfig(
        endpoint,
        { security: { enabled: true }, baseUrls: [], deployments: [], warnings: [] },
        getToken,
      ),
    method: "PUT",
    url: `${ENDPOINTS}/partners/gateway-config`,
    body: { security: { enabled: true } },
    checksOk: false,
  },
  {
    name: "listModelEndpointAPIKeys",
    call: () => listModelEndpointAPIKeys(endpoint, getToken),
    method: "GET",
    url: `${ENDPOINTS}/partners/api-keys`,
    checksOk: false,
  },
  {
    name: "createModelEndpointAPIKey",
    call: () => createModelEndpointAPIKey(endpoint, { displayName: "CI" }, getToken),
    method: "POST",
    url: `${ENDPOINTS}/partners/api-keys`,
    body: { displayName: "CI" },
    checksOk: false,
  },
  {
    name: "rotateModelEndpointAPIKey",
    call: () => rotateModelEndpointAPIKey(key, {}, getToken),
    method: "PUT",
    url: `${ENDPOINTS}/partners/api-keys/ci%20key`,
    body: {},
    checksOk: false,
  },
  {
    name: "revokeModelEndpointAPIKey",
    call: () => revokeModelEndpointAPIKey(key, getToken),
    method: "DELETE",
    url: `${ENDPOINTS}/partners/api-keys/ci%20key`,
    returnsBody: false,
    checksOk: false,
  },
]);
