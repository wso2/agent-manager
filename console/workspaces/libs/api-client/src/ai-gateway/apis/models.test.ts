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

import { describe, expect, it, vi } from "vitest";
import type { ModelSpec } from "@agent-management-platform/types";
import { httpDELETE, httpGET, httpPOST, httpPUT } from "../../shared/utils";
import { describeHttpCases, getToken, type HttpMocks } from "../../test-utils/http-cases";
import {
  createModel,
  deleteModel,
  forceSearchParams,
  getModel,
  listModelConsumers,
  listModels,
  modelDocument,
  modelErrorFromError,
  updateModel,
} from "./models";
import {
  createModelEndpoint,
  deleteModelEndpoint,
  getModelEndpoint,
  listModelEndpoints,
  modelEndpointDocument,
  updateModelEndpoint,
  createModelEndpointAPIKey,
  listModelEndpointAPIKeys,
  revokeModelEndpointAPIKey,
  rotateModelEndpointAPIKey,
} from "./model-endpoints";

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

const MODELS = "/m/ai-gateway/models";
const ENDPOINTS = "/m/ai-gateway/model-endpoints";
const org = { orgName: "acme" };
const model = { orgName: "acme", modelId: "chat/standard" };
const endpoint = { orgName: "acme", endpointId: "partners" };
const key = { ...endpoint, keyName: "ci key" };

const spec: ModelSpec = {
  displayName: "Chat Standard",
  version: "v1.0",
  modelName: "chat-standard",
  targets: [{ provider: "openai-prod", name: "gpt-4o-mini" }],
};
const doc = modelDocument("chat-standard", spec);
const endpointDoc = modelEndpointDocument("partners", {
  displayName: "Partners", version: "v1.0", context: "/partners/v1",
});

describeHttpCases("Model API", mocks, [
  { name: "listModels with no filters", call: () => listModels(org, undefined, getToken), method: "GET", url: MODELS },
  {
    name: "listModels with filters",
    call: () => listModels(org, {
      limit: 50, offset: 0, provider: "openai-prod", endpoint: "openai", gateway: "gw-1", deployed: true,
    }, getToken),
    method: "GET", url: MODELS,
    searchParams: {
      limit: "50", offset: "0", provider: "openai-prod", endpoint: "openai", gateway: "gw-1", deployed: "true",
    },
  },
  {
    name: "listModels sends deployed=false",
    call: () => listModels(org, { deployed: false }, getToken),
    method: "GET", url: MODELS, searchParams: { deployed: "false" },
  },
  { name: "getModel", call: () => getModel(model, getToken), method: "GET", url: `${MODELS}/chat%2Fstandard` },
  { name: "createModel", call: () => createModel(org, doc, getToken), method: "POST", url: MODELS, body: doc },
  {
    name: "updateModel",
    call: () => updateModel(model, doc, undefined, getToken),
    method: "PUT", url: `${MODELS}/chat%2Fstandard`, body: doc,
  },
  {
    name: "updateModel with force",
    call: () => updateModel(model, doc, { force: true }, getToken),
    method: "PUT", url: `${MODELS}/chat%2Fstandard`, body: doc, searchParams: { force: "true" },
  },
  {
    name: "deleteModel", call: () => deleteModel(model, getToken),
    method: "DELETE", url: `${MODELS}/chat%2Fstandard`, returnsBody: false,
  },
  {
    name: "listModelConsumers", call: () => listModelConsumers(model, getToken),
    method: "GET", url: `${MODELS}/chat%2Fstandard/consumers`,
  },
]);

describeHttpCases("Model endpoint API", mocks, [
  {
    name: "listModelEndpoints", call: () => listModelEndpoints(org, { limit: 100 }, getToken),
    method: "GET", url: ENDPOINTS, searchParams: { limit: "100" },
  },
  { name: "getModelEndpoint", call: () => getModelEndpoint(endpoint, getToken), method: "GET", url: `${ENDPOINTS}/partners` },
  {
    name: "createModelEndpoint", call: () => createModelEndpoint(org, endpointDoc, getToken),
    method: "POST", url: ENDPOINTS, body: endpointDoc,
  },
  {
    name: "updateModelEndpoint with force",
    call: () => updateModelEndpoint(endpoint, endpointDoc, { force: true }, getToken),
    method: "PUT", url: `${ENDPOINTS}/partners`, body: endpointDoc, searchParams: { force: "true" },
  },
  {
    name: "deleteModelEndpoint", call: () => deleteModelEndpoint(endpoint, getToken),
    method: "DELETE", url: `${ENDPOINTS}/partners`, returnsBody: false,
  },
  {
    name: "listModelEndpointAPIKeys", call: () => listModelEndpointAPIKeys(endpoint, getToken),
    method: "GET", url: `${ENDPOINTS}/partners/api-keys`,
  },
  {
    name: "createModelEndpointAPIKey",
    call: () => createModelEndpointAPIKey(endpoint, { displayName: "CI" }, getToken),
    method: "POST", url: `${ENDPOINTS}/partners/api-keys`, body: { displayName: "CI" },
  },
  {
    name: "rotateModelEndpointAPIKey", call: () => rotateModelEndpointAPIKey(key, {}, getToken),
    method: "PUT", url: `${ENDPOINTS}/partners/api-keys/ci%20key`, body: {},
  },
  {
    name: "revokeModelEndpointAPIKey", call: () => revokeModelEndpointAPIKey(key, getToken),
    method: "DELETE", url: `${ENDPOINTS}/partners/api-keys/ci%20key`, returnsBody: false,
  },
]);

describe("Model documents", () => {
  it("wraps specs in the document envelope", () => {
    expect(doc).toEqual({
      apiVersion: "ai-control-plane.choreolabs.com/v1", kind: "Model", metadata: { name: "chat-standard" }, spec,
    });
    expect(endpointDoc.kind).toBe("ModelEndpoint");
    expect(endpointDoc.apiVersion).toBe("ai-control-plane.choreolabs.com/v1");
  });

  it("sends force only when asked", () => {
    expect(forceSearchParams()).toBeUndefined();
    expect(forceSearchParams({ force: false })).toBeUndefined();
    expect(forceSearchParams({ force: true })).toEqual({ force: "true" });
  });

  it("refuses a missing model or endpoint id before any request", async () => {
    mocks.GET.mockReset();
    await expect(getModel({ orgName: "acme", modelId: "" }, getToken)).rejects.toThrow("modelId");
    await expect(getModelEndpoint({ orgName: "acme", endpointId: undefined }, getToken)).rejects.toThrow("endpointId");
    expect(mocks.GET).not.toHaveBeenCalled();
  });
});

describe("modelErrorFromError", () => {
  const refusal = {
    message: "In use",
    code: "MODEL_IN_USE",
    additionalData: {
      affectedBindings: [
        { agentName: "bot", projectName: "p", configurationName: "chat", model: "chat-standard", endpoint: "openai" },
      ],
    },
  };

  it("reads the body the write helpers attach to their Error", () => {
    const error = Object.assign(new Error("In use"), { status: 409, body: refusal });
    expect(modelErrorFromError(error)).toEqual(refusal);
  });

  it("accepts a parsed body thrown as-is", () => {
    expect(modelErrorFromError(refusal)?.additionalData?.affectedBindings).toHaveLength(1);
  });

  it("returns nothing without a code", () => {
    expect(modelErrorFromError(undefined)).toBeUndefined();
    expect(modelErrorFromError("boom")).toBeUndefined();
    expect(modelErrorFromError(Object.assign(new Error("HTTP error! status: 500"), { status: 500 }))).toBeUndefined();
  });
});
