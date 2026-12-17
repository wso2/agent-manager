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

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const modules = vi.hoisted(() => ({ installed: new Set(["ai-gateway"]) }));
vi.mock("@agent-management-platform/views", () => ({
  useSnackBar: () => ({ pushSnackBar: vi.fn() }),
  useIsUIModuleInstalled: (id: string) => modules.installed.has(id),
}));
vi.mock("@agent-management-platform/auth", () => ({
  useAuthHooks: () => ({ getToken: async () => "t", isAuthenticated: true, logout: vi.fn() }),
}));
vi.mock("../../acp-core/hooks/telemetry", () => ({
  ConsoleAction: {}, markSessionExpired: vi.fn(), useTrack: () => ({ track: vi.fn() }),
}));
vi.mock("../apis/mcp-proxies", () => ({ listAvailableMCPPolicies: vi.fn() }));

import type { UseQueryResult } from "@tanstack/react-query";
import { listAvailableMCPPolicies } from "../apis/mcp-proxies";
import { cleanupHooks, flush, renderHook } from "../../test-utils/query-hooks";
import { useMCPPoliciesCatalog, type MCPPoliciesCatalogResponse } from "./mcp-policies";

const mockList = vi.mocked(listAvailableMCPPolicies);

beforeEach(() => {
  mockList.mockReset();
  mockList.mockResolvedValue({
    count: 0, list: [], hubAvailable: true, availabilityScope: "deployed", availabilityKnown: true,
  });
});

afterEach(() => {
  cleanupHooks();
  modules.installed.add("ai-gateway");
});

async function settle<T>(use: () => T) {
  const { result, qc } = await renderHook(use);
  await flush();
  return { query: result.current as unknown as UseQueryResult, qc };
}

describe("useMCPPoliciesCatalog", () => {
  it("sends the endpoint and environment with the proxy id and keys the cache by them", async () => {
    const { qc } = await settle(() => useMCPPoliciesCatalog("org", "orders", "env-1", "primary"));
    expect(mockList).toHaveBeenCalledWith(
      { orgName: "org" },
      { proxyId: "orders", endpointId: "primary", environmentUuid: "env-1" },
      expect.any(Function),
    );
    await expect(mockList.mock.calls[0][2]!()).resolves.toBe("t");
    expect(qc.getQueryCache().getAll().map((q) => q.queryKey)).toEqual([
      ["MCP policies catalog", "org", "orders", "env-1", "primary"],
    ]);
  });

  it("treats an empty proxy id, environment uuid and endpoint id as unset", async () => {
    const { qc } = await settle(() => useMCPPoliciesCatalog("org", "", "", ""));
    expect(mockList.mock.calls[0][1]).toEqual({
      proxyId: undefined,
      endpointId: undefined,
      environmentUuid: undefined,
    });
    expect(qc.getQueryCache().getAll().map((q) => q.queryKey)).toEqual([
      ["MCP policies catalog", "org", undefined, undefined, undefined],
    ]);
  });

  it("keeps the exact gateway version and the major version a proxy saves", async () => {
    mockList.mockResolvedValue({
      count: 1,
      hubAvailable: true,
      availabilityScope: "org_managed",
      availabilityKnown: true,
      list: [{ name: "mcp-auth", version: "v1.2.7", source: "hub", status: "installed", categories: ["MCP"] }],
    });
    const { qc } = await settle(() => useMCPPoliciesCatalog("org"));
    const data = qc.getQueryData<MCPPoliciesCatalogResponse>(
      ["MCP policies catalog", "org", undefined, undefined, undefined],
    );
    expect(data?.data.map((p) => [p.name, p.version, p.savedVersion])).toEqual([
      ["mcp-auth", "v1.2.7", "v1"],
    ]);
  });

  it.each([
    ["no org", () => undefined, () => useMCPPoliciesCatalog(undefined)],
    ["the gateway module absent", () => modules.installed.clear(), () => useMCPPoliciesCatalog("org")],
  ])("stays idle with %s", async (_n, arrange, use) => {
    arrange();
    const { query } = await settle(use);
    expect(mockList).not.toHaveBeenCalled();
    expect(query.fetchStatus).toBe("idle");
  });
});
