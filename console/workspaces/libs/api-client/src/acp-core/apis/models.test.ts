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
import { modelErrorFromError } from "../../shared/model-errors";
import { describeHttpCases, getToken, type HttpMocks } from "../../test-utils/http-cases";
import {
  createModel,
  deleteModel,
  detachModel,
  forceSearchParams,
  getModel,
  listAllModels,
  listModels,
  modelDocument,
  updateModel,
} from "./models";
import {
  createModelEndpoint,
  deleteModelEndpoint,
  getModelEndpoint,
  listAllModelEndpoints,
  listModelEndpoints,
  modelEndpointDocument,
  updateModelEndpoint,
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

const MODELS = "/api/v1/models";
const ENDPOINTS = "/api/v1/model-endpoints";
const org = { orgName: "acme" };
const model = { orgName: "acme", modelId: "chat/standard" };
const endpoint = { orgName: "acme", endpointId: "partners" };

const spec: ModelSpec = {
  displayName: "Chat Standard",
  version: "v1.0",
  modelName: "chat-standard",
  targets: [{ provider: "openai-prod", name: "gpt-4o-mini" }],
};
const doc = modelDocument("chat-standard", spec);
const endpointDoc = modelEndpointDocument("partners", {
  displayName: "Partners",
  version: "v1.0",
  context: "/partners/v1",
});

describeHttpCases("Model API", mocks, [
  {
    name: "listModels with no filters",
    call: () => listModels(org, undefined, getToken),
    method: "GET",
    url: MODELS,
  },
  {
    name: "listModels with filters",
    call: () =>
      listModels(
        org,
        { limit: 50, offset: 0, provider: "openai-prod", endpoint: "openai" },
        getToken,
      ),
    method: "GET",
    url: MODELS,
    searchParams: { limit: "50", offset: "0", provider: "openai-prod", endpoint: "openai" },
  },
  {
    name: "getModel",
    call: () => getModel(model, getToken),
    method: "GET",
    url: `${MODELS}/chat%2Fstandard`,
  },
  {
    name: "createModel",
    call: () => createModel(org, doc, getToken),
    method: "POST",
    url: MODELS,
    body: doc,
  },
  {
    name: "updateModel",
    call: () => updateModel(model, doc, undefined, getToken),
    method: "PUT",
    url: `${MODELS}/chat%2Fstandard`,
    body: doc,
  },
  {
    name: "updateModel with force",
    call: () => updateModel(model, doc, { force: true }, getToken),
    method: "PUT",
    url: `${MODELS}/chat%2Fstandard`,
    body: doc,
    searchParams: { force: "true" },
  },
  {
    name: "deleteModel",
    call: () => deleteModel(model, getToken),
    method: "DELETE",
    url: `${MODELS}/chat%2Fstandard`,
    returnsBody: false,
  },
  {
    name: "detachModel",
    call: () => detachModel(model, getToken),
    method: "POST",
    url: `${MODELS}/chat%2Fstandard/detach`,
    body: {},
  },
]);

describeHttpCases("Model endpoint API", mocks, [
  {
    name: "listModelEndpoints",
    call: () => listModelEndpoints(org, { limit: 100 }, getToken),
    method: "GET",
    url: ENDPOINTS,
    searchParams: { limit: "100" },
  },
  {
    name: "getModelEndpoint",
    call: () => getModelEndpoint(endpoint, getToken),
    method: "GET",
    url: `${ENDPOINTS}/partners`,
  },
  {
    name: "createModelEndpoint",
    call: () => createModelEndpoint(org, endpointDoc, getToken),
    method: "POST",
    url: ENDPOINTS,
    body: endpointDoc,
  },
  {
    name: "updateModelEndpoint",
    call: () => updateModelEndpoint(endpoint, endpointDoc, undefined, getToken),
    method: "PUT",
    url: `${ENDPOINTS}/partners`,
    body: endpointDoc,
  },
  {
    name: "deleteModelEndpoint",
    call: () => deleteModelEndpoint(endpoint, getToken),
    method: "DELETE",
    url: `${ENDPOINTS}/partners`,
    returnsBody: false,
  },
]);

describe("listing every page", () => {
  // A page of n items out of total, as the list routes answer.
  const page = (n: number, total: number) => ({
    ok: true,
    json: async () => ({
      count: n,
      list: Array.from({ length: n }, (_, i) => ({ metadata: { name: `m${i}` } })),
      pagination: { total },
    }),
  });

  it("reads Models 100 at a time, keeping the filters, until the total", async () => {
    vi.mocked(httpGET).mockReset();
    vi.mocked(httpGET)
      .mockResolvedValueOnce(page(100, 150) as never)
      .mockResolvedValueOnce(page(50, 150) as never);
    const all = await listAllModels(org, { provider: "openai-prod" }, getToken);

    expect(all.list).toHaveLength(150);
    expect(all.count).toBe(150);
    const searches = vi.mocked(httpGET).mock.calls.map(([, options]) => options?.searchParams);
    expect(searches).toEqual([
      expect.objectContaining({ provider: "openai-prod", limit: "100", offset: "0" }),
      expect.objectContaining({ provider: "openai-prod", limit: "100", offset: "100" }),
    ]);
  });

  it("reads model endpoints 100 at a time", async () => {
    vi.mocked(httpGET).mockReset();
    vi.mocked(httpGET)
      .mockResolvedValueOnce(page(100, 101) as never)
      .mockResolvedValueOnce(page(1, 101) as never);
    const all = await listAllModelEndpoints(org, getToken);

    expect(all.list).toHaveLength(101);
    expect(vi.mocked(httpGET).mock.calls[1][1]?.searchParams).toEqual({ limit: "100", offset: "100" });
  });
});

describe("Model documents", () => {
  it("wraps specs in the document envelope", () => {
    expect(doc).toEqual({
      apiVersion: "ai-control-plane.choreolabs.com/v1",
      kind: "Model",
      metadata: { name: "chat-standard" },
      spec,
    });
    expect(endpointDoc.kind).toBe("ModelEndpoint");
  });

  it("sends force only when asked", () => {
    expect(forceSearchParams()).toBeUndefined();
    expect(forceSearchParams({ force: false })).toBeUndefined();
    expect(forceSearchParams({ force: true })).toEqual({ force: "true" });
  });

  it("refuses a missing model or endpoint id before any request", async () => {
    mocks.GET.mockReset();
    await expect(getModel({ orgName: "acme", modelId: "" }, getToken)).rejects.toThrow("modelId");
    await expect(
      getModelEndpoint({ orgName: "acme", endpointId: undefined }, getToken),
    ).rejects.toThrow("endpointId");
    expect(mocks.GET).not.toHaveBeenCalled();
  });
});

describe("modelErrorFromError", () => {
  const refusal = { message: "Locked", code: "MANAGED_FIELD_LOCKED" };

  it("reads the body the write helpers attach to their Error", () => {
    const error = Object.assign(new Error("Locked"), { status: 409, body: refusal });
    expect(modelErrorFromError(error)).toEqual(refusal);
  });

  it("accepts a parsed body thrown as-is", () => {
    expect(modelErrorFromError(refusal)?.code).toBe("MANAGED_FIELD_LOCKED");
  });

  it("returns nothing without a code", () => {
    expect(modelErrorFromError(undefined)).toBeUndefined();
    expect(modelErrorFromError("boom")).toBeUndefined();
    expect(
      modelErrorFromError(Object.assign(new Error("HTTP error! status: 500"), { status: 500 })),
    ).toBeUndefined();
  });
});
