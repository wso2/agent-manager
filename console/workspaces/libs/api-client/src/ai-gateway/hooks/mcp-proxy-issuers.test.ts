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
const h = vi.hoisted(() => ({
  present: true,
  invalidate: vi.fn(),
  list: vi.fn(),
  get: vi.fn(),
  create: vi.fn(),
  update: vi.fn(),
  remove: vi.fn(),
}));
vi.mock("@tanstack/react-query", () => ({
  useQueryClient: () => ({ invalidateQueries: h.invalidate }),
}));
vi.mock("@agent-management-platform/auth", () => ({
  useAuthHooks: () => ({ getToken: () => Promise.resolve("test") }),
}));
vi.mock("../../shared/useUIModulePresent", () => ({
  useUIModulePresent: () => h.present,
}));
vi.mock("../../shared/react-query-notifications", () => ({
  useApiQuery: (opts: unknown) => opts,
  useApiMutation: (opts: unknown) => opts,
}));
vi.mock("../apis/mcp-proxy-issuers", () => ({
  listMCPProxyIssuers: h.list,
  getMCPProxyIssuer: h.get,
  createMCPProxyIssuer: h.create,
  updateMCPProxyIssuer: h.update,
  deleteMCPProxyIssuer: h.remove,
}));
import {
  useListMCPProxyIssuers,
  useGetMCPProxyIssuer,
  useCreateMCPProxyIssuer,
  useUpdateMCPProxyIssuer,
  useDeleteMCPProxyIssuer,
} from "./mcp-proxy-issuers";
const params = { orgName: "org", proxyId: "proxy", issuerId: "issuer" };
type Query = { enabled: boolean; queryFn: () => Promise<unknown> };
type Mutation = {
  mutationFn: (v: unknown) => Promise<unknown>;
  onSuccess: () => void;
};
beforeEach(() => {
  vi.clearAllMocks();
  h.present = true;
});
describe("MCP issuer hooks", () => {
  it("gates list/detail on module and required path values", async () => {
    const list = useListMCPProxyIssuers(params) as unknown as Query;
    expect(list.enabled).toBe(true);
    await list.queryFn();
    expect(h.list).toHaveBeenCalledWith(params, expect.any(Function));
    const detail = useGetMCPProxyIssuer(params) as unknown as Query;
    await detail.queryFn();
    expect(h.get).toHaveBeenCalledWith(params, expect.any(Function));
    h.present = false;
    expect((useListMCPProxyIssuers(params) as unknown as Query).enabled).toBe(
      false,
    );
    expect((useGetMCPProxyIssuer(params) as unknown as Query).enabled).toBe(
      false,
    );
    h.present = true;
    expect(
      (
        useListMCPProxyIssuers({
          ...params,
          proxyId: undefined,
        }) as unknown as Query
      ).enabled,
    ).toBe(false);
    expect(
      (useListMCPProxyIssuers(params, { enabled: false }) as unknown as Query)
        .enabled,
    ).toBe(false);
    expect(
      (
        useGetMCPProxyIssuer({
          ...params,
          issuerId: undefined,
        }) as unknown as Query
      ).enabled,
    ).toBe(false);
  });
  it.each([
    [useCreateMCPProxyIssuer, h.create],
    [useUpdateMCPProxyIssuer, h.update],
    [useDeleteMCPProxyIssuer, h.remove],
  ] as const)(
    "invalidates issuer, proxy and provider usage after mutations",
    async (hook, api) => {
      const mutation = hook() as unknown as Mutation;
      const body = { spec: {} };
      await mutation.mutationFn({ params, body, revision: "r1" });
      expect(api).toHaveBeenCalledWith(
        params,
        ...(api === h.remove ? [] : [body]),
        expect.any(Function),
        ...(api === h.create ? [] : ["r1"]),
      );
      mutation.onSuccess();
      for (const key of [
        "mcp-proxy-issuers",
        "mcp-proxy-issuer",
        "mcp-proxy",
        "mcp-proxies",
        "identity-providers",
      ])
        expect(h.invalidate).toHaveBeenCalledWith({ queryKey: [key] });
    },
  );
});
