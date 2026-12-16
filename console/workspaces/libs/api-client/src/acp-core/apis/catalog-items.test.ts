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

const http = vi.hoisted(() => ({ httpGET: vi.fn() }));
vi.mock("../../shared/utils", async (importOriginal) => ({
  ...(await importOriginal<typeof Utils>()),
  ...http,
}));

import { getCatalogAgent, listAllCatalogItems, listCatalogItems } from "./catalog-items";

const getToken = async () => "tok";
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
const item = (name: string) => ({ kind: "agent", name });

afterEach(() => vi.resetAllMocks());

describe("listCatalogItems", () => {
  it("sends every filter, repeating label", async () => {
    const body = { count: 1, list: [item("a")], pagination: { limit: 10, offset: 0, total: 1 } };
    http.httpGET.mockResolvedValue(json(body));
    await expect(
      listCatalogItems(
        { orgName: "o" },
        { project: "p1", label: ["team:x", "env:y"], limit: 10, offset: 0 },
        getToken,
      ),
    ).resolves.toEqual(body);
    expect(http.httpGET).toHaveBeenCalledWith("/api/v1/catalog-items", {
      token: "tok",
      searchParams: [
        ["project", "p1"],
        ["label", "team:x"],
        ["label", "env:y"],
        ["limit", "10"],
        ["offset", "0"],
      ],
    });
  });

  it("sends no search params without a query", async () => {
    http.httpGET.mockResolvedValue(json({ count: 0, list: [] }));
    await listCatalogItems({ orgName: "o" });
    expect(http.httpGET).toHaveBeenCalledWith("/api/v1/catalog-items", {
      token: undefined,
      searchParams: undefined,
    });
  });

  it("throws the server's error body on a non-OK response", async () => {
    http.httpGET.mockResolvedValue(json({ code: "FORBIDDEN" }, 403));
    await expect(listCatalogItems({ orgName: "o" })).rejects.toEqual({ code: "FORBIDDEN" });
  });
});

describe("listAllCatalogItems", () => {
  it("reads every page, so an item past the first page is listed", async () => {
    const first = Array.from({ length: 500 }, (_, i) => item(`a${i}`));
    http.httpGET
      .mockResolvedValueOnce(json({ count: 500, list: first, pagination: { total: 501 } }))
      .mockResolvedValueOnce(json({ count: 1, list: [item("last")], pagination: { total: 501 } }));
    const all = await listAllCatalogItems({ orgName: "o" }, getToken);
    expect(all.count).toBe(501);
    expect(all.list[all.list.length - 1]).toEqual(item("last"));
    expect(http.httpGET).toHaveBeenLastCalledWith("/api/v1/catalog-items", {
      token: "tok",
      searchParams: [["limit", "500"], ["offset", "500"]],
    });
  });

  it("stops on an empty page even if the total says more", async () => {
    http.httpGET.mockResolvedValue(json({ count: 0, list: [], pagination: { total: 9 } }));
    await expect(listAllCatalogItems({ orgName: "o" })).resolves.toMatchObject({
      count: 0,
      list: [],
    });
    expect(http.httpGET).toHaveBeenCalledTimes(1);
  });
});

describe("getCatalogAgent", () => {
  it("gets the agent with its project as a query param", async () => {
    http.httpGET.mockResolvedValue(json(item("my agent")));
    await getCatalogAgent({ orgName: "o", projName: "p1", agentName: "my agent" }, getToken);
    expect(http.httpGET).toHaveBeenCalledWith("/api/v1/catalog-items/agents/my%20agent", {
      token: "tok",
      searchParams: { project: "p1" },
    });
  });

  it("refuses without a project", async () => {
    await expect(getCatalogAgent({ orgName: "o", projName: "", agentName: "a" })).rejects.toThrow(
      "projName",
    );
    expect(http.httpGET).not.toHaveBeenCalled();
  });

  it("throws the server's error body on a non-OK response", async () => {
    http.httpGET.mockResolvedValue(json({ code: "NOT_FOUND" }, 404));
    await expect(
      getCatalogAgent({ orgName: "o", projName: "p", agentName: "a" }),
    ).rejects.toEqual({ code: "NOT_FOUND" });
  });
});
