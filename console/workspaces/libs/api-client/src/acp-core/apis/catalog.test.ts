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

import { afterEach, describe, expect, it, vi } from "vitest";
import type * as Utils from "../../shared/utils";

const http = vi.hoisted(() => ({
  httpGET: vi.fn(),
  httpPOST: vi.fn(),
  httpPUT: vi.fn(),
  httpDELETE: vi.fn(),
}));
vi.mock("../../shared/utils", async (importOriginal) => ({
  ...(await importOriginal<typeof Utils>()),
  ...http,
}));

import { listAllCatalogLLMProviders, listCatalogLLMProviders } from "./catalog";

const getToken = async () => "tok";
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });

afterEach(() => vi.resetAllMocks());

describe("listCatalogLLMProviders", () => {
  it("asks the AI Gateway catalog for LLM providers with every filter given", async () => {
    http.httpGET.mockResolvedValue(json({ count: 1, list: [{ id: "p1" }], pagination: { limit: 10, offset: 5, total: 7 } }));

    await expect(
      listCatalogLLMProviders(
        { orgName: "my org" },
        { limit: 10, offset: 0, environmentId: "env-1", gatewayHosting: "self-hosted" } as never,
        getToken,
      ),
    ).resolves.toEqual({ entries: [{ id: "p1" }], total: 7, limit: 10, offset: 5 });

    expect(http.httpGET).toHaveBeenCalledWith("/api/v1/catalog", {
      token: "tok",
      searchParams: {
        kind: "LlmProvider",
        limit: "10",
        offset: "0",
        environmentId: "env-1",
        gatewayHosting: "self-hosted",
      },
    });
  });

  it("sends only the kind without filters", async () => {
    http.httpGET.mockResolvedValue(json({}));
    await listCatalogLLMProviders({ orgName: "o" });
    expect(http.httpGET).toHaveBeenCalledWith("/api/v1/catalog", {
      token: undefined,
      searchParams: { kind: "LlmProvider" },
    });
  });

  it("throws the server's error body on a non-OK response", async () => {
    http.httpGET.mockResolvedValue(json({ code: "FORBIDDEN" }, 403));
    await expect(listCatalogLLMProviders({ orgName: "o" })).rejects.toEqual({ code: "FORBIDDEN" });
  });
});

describe("listAllCatalogLLMProviders", () => {
  it("reads every page, so a provider past the first page is listed", async () => {
    const entries = Array.from({ length: 150 }, (_, i) => ({ id: `p${i}` }));
    type Init = { searchParams: Record<string, string> };
    http.httpGET.mockImplementation(async (_url: string, init: Init) => {
      const limit = Number(init.searchParams.limit);
      const offset = Number(init.searchParams.offset);
      return json({
        list: entries.slice(offset, offset + limit),
        pagination: { limit, offset, total: entries.length },
      });
    });

    const all = await listAllCatalogLLMProviders({ orgName: "o" }, { environmentId: "env-1" }, getToken);

    expect(all.entries).toHaveLength(150);
    expect(all.entries[149]).toEqual({ id: "p149" });
    expect(all.total).toBe(150);
    expect(http.httpGET).toHaveBeenCalledTimes(2);
    expect(http.httpGET).toHaveBeenLastCalledWith("/api/v1/catalog", {
      token: "tok",
      searchParams: { kind: "LlmProvider", limit: "100", offset: "100", environmentId: "env-1" },
    });
  });
});
