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
import type { LLMProviderDocument, UpdateLLMProviderRequest } from "@agent-management-platform/types";
import { httpDELETE, httpGET, httpPOST, httpPUT } from "../../shared/utils";
import { describeHttpCases, type HttpMocks } from "../../test-utils/http-cases";
import {
  createLLMProvider,
  deleteLLMProvider,
  documentFromCreateRequest,
  documentFromUpdateRequest,
  getLLMProvider,
  listAllLLMProviders,
  listLLMProviders,
  providerFromDocument,
  releaseLLMProvider,
  providerListFromDocuments,
  updateLLMProvider,
} from "./llm-providers";

vi.mock("../../shared/utils", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../shared/utils")>()),
  httpGET: vi.fn(),
  httpPOST: vi.fn(),
  httpPUT: vi.fn(),
  httpDELETE: vi.fn(),
}));

const BASE = "/api/v1/llm-providers";
const getToken = async () => "jwt";
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });

const upstream = {
  main: {
    url: "https://api.openai.com/v1",
    auth: { type: "api-key" as const, header: "Authorization", value: "***REDACTED***" },
  },
};

const doc: LLMProviderDocument = {
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "LlmProvider",
  metadata: {
    name: "openai-prod",
    uid: "3f2c1a9e-0000-4000-8000-000000000001",
    creationTimestamp: "2026-11-01T10:00:00Z",
  },
  spec: {
    displayName: "OpenAI Prod",
    template: "openai",
    upstream,
    description: "primary",
    openapi: "https://example.com/openapi.yaml",
    modelProviders: [{ id: "openai", models: [{ id: "gpt-4o" }] }],
  },
  status: { updateTimestamp: "2026-11-02T10:00:00Z", createdBy: "admin" },
};

beforeEach(() => {
  vi.mocked(httpGET).mockReset().mockImplementation(async () => json(doc));
  vi.mocked(httpPOST).mockReset().mockImplementation(async () => json(doc, 201));
  vi.mocked(httpPUT).mockReset().mockImplementation(async () => json(doc));
  const noContent = () => new Response(null, { status: 204 });
  vi.mocked(httpDELETE).mockReset().mockImplementation(async () => noContent());
});

describe("LLM provider API", () => {
  it("lists from the collection, with no org in the path", async () => {
    const page = { list: [doc], pagination: { total: 1, limit: 20, offset: 0 } };
    vi.mocked(httpGET).mockImplementation(async () => json(page));
    await listLLMProviders({ orgName: "acme" }, { limit: 20, offset: 0 }, getToken);
    expect(httpGET).toHaveBeenCalledWith(BASE, {
      token: "jwt",
      searchParams: { limit: "20", offset: "0" },
    });
  });

  it("gets, updates and deletes by provider id", async () => {
    const params = { orgName: "acme", providerId: "openai-prod" };
    await getLLMProvider(params, getToken);
    expect(httpGET).toHaveBeenCalledWith(`${BASE}/openai-prod`, { token: "jwt" });

    const body = documentFromUpdateRequest("openai-prod", { name: "OpenAI" });
    await updateLLMProvider(params, body, getToken);
    expect(httpPUT).toHaveBeenCalledWith(`${BASE}/openai-prod`, body, { token: "jwt" });

    await expect(deleteLLMProvider(params, getToken)).resolves.toBeUndefined();
    expect(httpDELETE).toHaveBeenCalledWith(`${BASE}/openai-prod`, { token: "jwt" });
  });

  it("creates by posting a document", async () => {
    const body = documentFromCreateRequest({
      id: "openai-prod", name: "OpenAI Prod", template: "openai", upstream,
    });
    await createLLMProvider({ orgName: "acme" }, body, getToken);
    expect(httpPOST).toHaveBeenCalledWith(BASE, body, { token: "jwt" });
  });

  it("throws the server's error body on a failure", async () => {
    vi.mocked(httpGET).mockImplementation(async () => json({ message: "LLM provider not found" }, 404));
    await expect(getLLMProvider({ orgName: "acme", providerId: "x" }, getToken)).rejects.toEqual({
      message: "LLM provider not found",
    });
  });
});

describe("provider document conversion", () => {
  it("maps the rename and the metadata onto the flat provider", () => {
    expect(providerFromDocument(doc)).toEqual({
      uuid: "3f2c1a9e-0000-4000-8000-000000000001",
      id: "openai-prod",
      name: "OpenAI Prod",
      template: "openai",
      upstream,
      description: "primary",
      openapi: "https://example.com/openapi.yaml",
      modelProviders: doc.spec.modelProviders,
      createdBy: "admin",
      createdAt: "2026-11-01T10:00:00Z",
      updatedAt: "2026-11-02T10:00:00Z",
    });
  });

  it("reads list pagination, falling back to the page when the server omits it", () => {
    const paged = { list: [doc], pagination: { total: 7, limit: 1, offset: 3 } };
    expect(providerListFromDocuments(paged)).toMatchObject({ total: 7, limit: 1, offset: 3 });
    const unpaged = providerListFromDocuments({ list: [doc] });
    expect(unpaged).toMatchObject({ total: 1, limit: 1, offset: 0 });
  });

  it("builds a create document with the handle as metadata.name", () => {
    const d = documentFromCreateRequest({
      id: "openai-prod", name: "OpenAI Prod", template: "openai", upstream,
    });
    expect(d.apiVersion).toBe("ai-control-plane.choreolabs.com/v1");
    expect(d.kind).toBe("LlmProvider");
    expect(d.metadata).toEqual({ name: "openai-prod" });
    expect(d.spec.displayName).toBe("OpenAI Prod");
    expect(d.spec).not.toHaveProperty("id");
    expect(d.spec).not.toHaveProperty("name");
  });

  it("leaves the record fields out of an update", () => {
    // The edit pages spread the whole provider into the body.
    const body = { ...providerFromDocument(doc), name: "Renamed" } as UpdateLLMProviderRequest;
    const sent = JSON.parse(JSON.stringify(documentFromUpdateRequest("openai-prod", body)));
    expect(sent.metadata).toEqual({ name: "openai-prod" });
    expect(sent.spec.displayName).toBe("Renamed");
    for (const key of ["uuid", "id", "name", "status", "createdAt", "updatedAt", "createdBy"]) {
      expect(sent.spec, key).not.toHaveProperty(key);
    }
  });

  it("round-trips a fetched provider back to the same spec", () => {
    const sent = documentFromUpdateRequest("openai-prod", providerFromDocument(doc));
    expect(JSON.parse(JSON.stringify(sent.spec))).toEqual(JSON.parse(JSON.stringify(doc.spec)));
  });
});

const httpMocks = {
  GET: vi.mocked(httpGET),
  POST: vi.mocked(httpPOST),
  PUT: vi.mocked(httpPUT),
  DELETE: vi.mocked(httpDELETE),
} as unknown as HttpMocks;

describeHttpCases("LLM provider API cases", httpMocks, [
  {
    name: "releaseLLMProvider posts to the release route and returns the provider",
    call: () => releaseLLMProvider({ orgName: "acme corp", providerId: "p/1" }, getToken),
    method: "POST", url: `${BASE}/p%2F1/release`,
    response: doc, expected: providerFromDocument(doc),
  },
  {
    name: "listLLMProviders without paging",
    call: () => listLLMProviders({ orgName: "acme corp" }, undefined, getToken),
    method: "GET", url: BASE,
  },
]);

describe("listAllLLMProviders", () => {
  it("reads pages of 100 with increasing offsets and returns every provider", async () => {
    vi.mocked(httpGET).mockImplementation(async (_url, opts) => {
      const { limit, offset } = (opts as { searchParams: Record<string, string> }).searchParams;
      const n = Math.max(0, Math.min(Number(limit), 130 - Number(offset)));
      return json({
        list: Array.from({ length: n }, (_, i) => ({ ...doc, metadata: { name: `p${Number(offset) + i}` } })),
        pagination: { total: 130, limit: Number(limit), offset: Number(offset) },
      });
    });
    const all = await listAllLLMProviders({ orgName: "acme" }, getToken);
    expect(all.list).toHaveLength(130);
    expect(all.pagination).toEqual({ limit: 130, offset: 0, total: 130 });
    const searches = vi.mocked(httpGET).mock.calls
      .map(([, o]) => (o as { searchParams: unknown }).searchParams);
    expect(searches).toEqual([
      { limit: "100", offset: "0" }, { limit: "100", offset: "100" },
    ]);
  });
});
