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
import { renderHook, waitFor, type RenderedHook } from "../../test-utils/render-hook";

const ui = vi.hoisted(() => ({ pushSnackBar: vi.fn(), getToken: async () => "tok" }));
const apis = vi.hoisted(() => ({ listAllCatalogItems: vi.fn(), getCatalogAgent: vi.fn() }));

vi.mock("@agent-management-platform/views", () => ({
  useSnackBar: () => ({ pushSnackBar: ui.pushSnackBar }),
}));
vi.mock("@agent-management-platform/auth", () => ({
  useAuthHooks: () => ({ getToken: ui.getToken, isAuthenticated: true, logout: vi.fn() }),
}));
vi.mock("./telemetry", () => ({
  ConsoleAction: {}, markSessionExpired: vi.fn(), useTrack: () => ({ track: vi.fn() }),
}));
vi.mock("../apis/catalog-items", () => apis);

import { useGetCatalogAgent, useListAllCatalogItems } from "./catalog-items";

let rendered: RenderedHook<unknown> | undefined;
afterEach(() => {
  rendered?.unmount();
  rendered = undefined;
  vi.resetAllMocks();
});

describe("useListAllCatalogItems", () => {
  it("lists the whole catalog under its key", async () => {
    const data = { count: 1, list: [{ name: "a" }] };
    apis.listAllCatalogItems.mockResolvedValue(data);
    const hook = await renderHook(() => useListAllCatalogItems({ orgName: "o" }));
    rendered = hook as RenderedHook<unknown>;
    await waitFor(() => hook.result.current.data !== undefined);
    expect(apis.listAllCatalogItems).toHaveBeenCalledWith({ orgName: "o" }, ui.getToken);
    expect(hook.client.getQueryData(["catalog-items", { orgName: "o" }, "all"])).toEqual(data);
  });

  it("stays idle without an org", async () => {
    const hook = await renderHook(() => useListAllCatalogItems({ orgName: "" }));
    rendered = hook as RenderedHook<unknown>;
    expect(hook.result.current.fetchStatus).toBe("idle");
    expect(apis.listAllCatalogItems).not.toHaveBeenCalled();
  });
});

describe("useGetCatalogAgent", () => {
  const params = { orgName: "o", projName: "p", agentName: "a" };

  it("gets the agent under a key in the catalog's prefix", async () => {
    apis.getCatalogAgent.mockResolvedValue({ name: "a" });
    const hook = await renderHook(() => useGetCatalogAgent(params));
    rendered = hook as RenderedHook<unknown>;
    await waitFor(() => hook.result.current.data !== undefined);
    expect(apis.getCatalogAgent).toHaveBeenCalledWith(params, ui.getToken);
    expect(hook.client.getQueryData(["catalog-items", "agent", params])).toEqual({ name: "a" });
  });

  it.each([
    ["without a project", { ...params, projName: "" }],
    ["without an agent", { ...params, agentName: "" }],
  ])("stays idle %s", async (_name, p) => {
    const hook = await renderHook(() => useGetCatalogAgent(p));
    rendered = hook as RenderedHook<unknown>;
    expect(hook.result.current.fetchStatus).toBe("idle");
    expect(apis.getCatalogAgent).not.toHaveBeenCalled();
  });
});
