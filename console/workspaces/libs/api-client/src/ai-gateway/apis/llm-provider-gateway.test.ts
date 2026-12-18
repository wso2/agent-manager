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

import { beforeEach, describe, expect, it, vi } from "vitest";
import { httpDELETE, httpGET, httpPOST, httpPUT } from "../../shared/utils";
import { describeHttpCases, type HttpMocks } from "../../test-utils/http-cases";
import {
  createLLMProviderAPIKey,
  getLLMProviderGatewayConfig,
  listModelsOnlyLLMProviders,
  getLLMProviderTemplateGatewayConfig,
  listAvailableLLMPolicies,
  listLLMDeployments,
  listLLMProviderAPIKeys,
  listLLMProviderConsumers,
  restoreLLMDeployment,
  revokeLLMProviderAPIKey,
  rotateLLMProviderAPIKey,
  updateLLMProviderGatewayConfig,
  updateLLMProviderTemplateGatewayConfig,
} from "./llm-provider-gateway";

vi.mock("../../shared/utils", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../shared/utils")>()),
  httpGET: vi.fn(),
  httpPOST: vi.fn(),
  httpPUT: vi.fn(),
  httpDELETE: vi.fn(),
}));

const getToken = async () => "jwt";
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
const httpMocks = {
  GET: vi.mocked(httpGET),
  POST: vi.mocked(httpPOST),
  PUT: vi.mocked(httpPUT),
  DELETE: vi.mocked(httpDELETE),
} as unknown as HttpMocks;

beforeEach(() => {
  vi.mocked(httpGET)
    .mockReset()
    .mockImplementation(async () => json({}));
  vi.mocked(httpPOST)
    .mockReset()
    .mockImplementation(async () => json({}, 201));
  vi.mocked(httpPUT)
    .mockReset()
    .mockImplementation(async () => json({}));
  const noContent = () => new Response(null, { status: 204 });
  vi.mocked(httpDELETE)
    .mockReset()
    .mockImplementation(async () => noContent());
});

const BASE = "/api/v1/llm-providers";
const PROV = `${BASE}/open%2Fai`;
const TEMPLATES = "/api/v1/llm-provider-templates";
const org = { orgName: "acme corp" };
const prov = { ...org, providerId: "open/ai" };

describeHttpCases("LLM provider gateway config API", httpMocks, [
  {
    name: "getLLMProviderGatewayConfig",
    call: () => getLLMProviderGatewayConfig(prov, getToken),
    method: "GET",
    url: `${PROV}/gateway-config`,
  },
  {
    name: "listModelsOnlyLLMProviders",
    call: () => listModelsOnlyLLMProviders(org, getToken),
    method: "GET",
    url: `${BASE}/models-only/handles`,
    checksOk: false,
  },
  {
    name: "updateLLMProviderGatewayConfig",
    call: () => updateLLMProviderGatewayConfig(prov, { context: "/ai", gateways: [] }, getToken),
    method: "PUT",
    url: `${PROV}/gateway-config`,
    body: { context: "/ai", gateways: [] },
  },
  {
    name: "getLLMProviderTemplateGatewayConfig",
    call: () => getLLMProviderTemplateGatewayConfig({ ...org, templateId: "t/1" }, getToken),
    method: "GET",
    url: `${TEMPLATES}/t%2F1/gateway-config`,
  },
  {
    name: "updateLLMProviderTemplateGatewayConfig",
    call: () => updateLLMProviderTemplateGatewayConfig({ ...org, templateId: "t/1" }, {}, getToken),
    method: "PUT",
    url: `${TEMPLATES}/t%2F1/gateway-config`,
    body: {},
  },
]);

describe("updateLLMProviderGatewayConfig", () => {
  it("never sends the read-only warnings back", async () => {
    await updateLLMProviderGatewayConfig(prov, { context: "/ai", warnings: ["edge"] }, getToken);
    expect(httpPUT).toHaveBeenCalledWith(
      `${PROV}/gateway-config`,
      { context: "/ai" },
      { token: "jwt" },
    );
  });

  it("keeps an absent gateways list apart from an empty one", async () => {
    await updateLLMProviderGatewayConfig(prov, { context: "/ai" }, getToken);
    expect(vi.mocked(httpPUT).mock.calls[0][1]).not.toHaveProperty("gateways");
  });
});

describeHttpCases("LLM policy availability API", httpMocks, [
  {
    name: "listAvailableLLMPolicies scoped to a provider",
    call: () => listAvailableLLMPolicies(org, { providerId: "openai" }, getToken),
    method: "GET",
    url: `${BASE}/policies`,
    searchParams: { providerId: "openai" },
    checksOk: false,
  },
  {
    name: "listAvailableLLMPolicies for the whole org",
    call: () => listAvailableLLMPolicies(org, undefined, getToken),
    method: "GET",
    url: `${BASE}/policies`,
    checksOk: false,
  },  {
    name: "listAvailableLLMPolicies for Models, rate limits included",
    call: () => listAvailableLLMPolicies(org, { for: "model" }, getToken),
    method: "GET",
    url: `${BASE}/policies`,
    searchParams: { for: "model" },
    checksOk: false,
  },
]);

describeHttpCases("LLM deployment API", httpMocks, [
  {
    name: "listLLMDeployments filtered",
    call: () => listLLMDeployments(prov, { gatewayId: "gw", status: "DEPLOYED" }, getToken),
    method: "GET",
    url: `${PROV}/deployments`,
    searchParams: { gatewayId: "gw", status: "DEPLOYED" },
  },
  {
    name: "listLLMDeployments unfiltered",
    call: () => listLLMDeployments(prov, undefined, getToken),
    method: "GET",
    url: `${PROV}/deployments`,
  },
  {
    name: "restoreLLMDeployment",
    call: () => restoreLLMDeployment(prov, { deploymentId: "d1", gatewayId: "gw" }, getToken),
    method: "POST",
    url: `${PROV}/deployments/restore`,
    body: {},
    searchParams: { deploymentId: "d1", gatewayId: "gw" },
  },
  {
    name: "listLLMProviderConsumers",
    call: () => listLLMProviderConsumers(prov, getToken),
    method: "GET",
    url: `${PROV}/consumers`,
  },
]);

describeHttpCases("LLM API key API", httpMocks, [
  {
    name: "listLLMProviderAPIKeys",
    call: () => listLLMProviderAPIKeys(prov, getToken),
    method: "GET",
    url: `${PROV}/api-keys`,
  },
  {
    name: "createLLMProviderAPIKey",
    call: () => createLLMProviderAPIKey(prov, { name: "k" } as never, getToken),
    method: "POST",
    url: `${PROV}/api-keys`,
    body: { name: "k" },
  },
  {
    name: "rotateLLMProviderAPIKey",
    call: () => rotateLLMProviderAPIKey({ ...prov, keyName: "k 1" }, {} as never, getToken),
    method: "PUT",
    url: `${PROV}/api-keys/k%201`,
    body: {},
  },
  {
    name: "revokeLLMProviderAPIKey",
    call: () => revokeLLMProviderAPIKey({ ...prov, keyName: "k 1" }, getToken),
    method: "DELETE",
    url: `${PROV}/api-keys/k%201`,
    returnsBody: false,
  },
]);
