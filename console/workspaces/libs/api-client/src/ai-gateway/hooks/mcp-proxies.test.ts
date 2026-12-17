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

import { act } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";

const modules = vi.hoisted(() => ({ installed: new Set(["ai-gateway"]), pushSnackBar: vi.fn() }));
vi.mock("@agent-management-platform/views", () => ({
  useSnackBar: () => ({ pushSnackBar: modules.pushSnackBar }),
  useIsUIModuleInstalled: (id: string) => modules.installed.has(id),
}));
vi.mock("@agent-management-platform/auth", () => ({
  useAuthHooks: () => ({ getToken: async () => "t", isAuthenticated: true, logout: vi.fn() }),
}));
vi.mock("../../acp-core/hooks/telemetry", () => ({
  ConsoleAction: {}, markSessionExpired: vi.fn(), useTrack: () => ({ track: vi.fn() }),
}));
vi.mock("../apis/mcp-proxies", async (importOriginal) => ({
  // The document conversions stay real; only the requests are mocked.
  ...(await importOriginal<object>()),
  createMCPProxy: vi.fn(),
  deleteMCPProxy: vi.fn(),
  getMCPProxy: vi.fn(),
  getProjectMCPProxy: vi.fn(),
  listMCPProxies: vi.fn(),
  updateMCPProxy: vi.fn(),
  listAvailableMCPPolicies: vi.fn(),
}));
vi.mock("../../acp-core/apis/mcp-servers", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  getMCPServer: vi.fn(),
}));
vi.mock("../apis/mcp-proxy-scopes", async (importOriginal) => ({
  // The document conversions stay real; only the requests are mocked.
  ...(await importOriginal<object>()),
  listMCPProxyScopes: vi.fn(),
  createMCPProxyScope: vi.fn(),
  updateMCPProxyScope: vi.fn(),
  deleteMCPProxyScope: vi.fn(),
}));

import * as proxiesApi from "../apis/mcp-proxies";
import * as scopesApi from "../apis/mcp-proxy-scopes";
import * as serversApi from "../../acp-core/apis/mcp-servers";
import { POLL_INTERVAL } from "../../shared/utils";
import { cleanupHooks, flush, renderHook } from "../../test-utils/query-hooks";
import { describeMutationHooks, describeQueryHooks } from "../../test-utils/hook-cases";
import { renderHook as renderPlainHook, type RenderedHook } from "../../test-utils/render-hook";
import {
  useCreateMCPProxy,
  useDeleteMCPProxy,
  useGetMCPProxy,
  useGetProjectMCPProxy,
  useListMCPProxies,
  useListProjectMCPProxies,
  useListScopedMCPProxies,
  useUpdateMCPProxy,
} from "./mcp-proxies";
import {
  useCreateMCPProxyScope, useDeleteMCPProxyScope, useListMCPProxyScopes, useUpdateMCPProxyScope,
} from "./mcp-proxy-scopes";

const setModulePresent = (present: boolean) => {
  if (present) modules.installed.add("ai-gateway");
  else modules.installed.clear();
};

const m = vi.mocked(proxiesApi);
const s = vi.mocked(scopesApi);
const org = { orgName: "o" };
const proxy = { orgName: "o", proxyId: "px" };
const projectProxy = { ...proxy, projName: "p" };

// The API serves documents; the hooks hand the UI the flat shapes it still works on.
const doc = {
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "McpProxy",
  metadata: { name: "orders", createdBy: "chamila" },
  spec: { displayName: "Orders MCP", version: "v1.0", context: "/orders" },
};
const project = { orgName: "o", projName: "web" };
const projectDoc = {
  ...doc,
  metadata: {
    name: "web-orders",
    annotations: { "ai-control-plane.choreolabs.com/project-id": "web" },
  },
};
const docList = { count: 1, list: [doc], pagination: { limit: 20, offset: 0, total: 1 } };
const flat = proxiesApi.proxyFromDocument(doc as never);
const flatList = proxiesApi.proxyListFromDocuments(docList as never);

const scopeDoc = {
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "McpProxyScope",
  metadata: { name: "read" },
  spec: { scope: "orders:read", tools: ["list_orders"] },
};
const scopeDocList = { count: 1, list: [scopeDoc] };
const flatScope = scopesApi.scopeFromDocument(scopeDoc as never);
const flatScopeList = scopesApi.scopeListFromDocuments(scopeDocList as never);

describeQueryHooks("MCP proxy queries", [
  {
    name: "useListMCPProxies",
    use: () => useListMCPProxies(org, { project: "p" }),
    api: m.listMCPProxies, args: [org, { project: "p" }], key: ["mcp-proxies", org, { project: "p" }],
    data: docList, expected: flatList,
    idle: [() => useListMCPProxies({ orgName: "" })],
  },
  {
    name: "useListProjectMCPProxies leaves out the organization's proxies",
    use: () => useListProjectMCPProxies(project),
    api: m.listMCPProxies, args: [project, { limit: 100, offset: 0, project: "web" }],
    key: ["mcp-proxies", project, "project"],
    data: { list: [doc, projectDoc], pagination: { total: 2 } },
    expected: proxiesApi.proxyListFromDocuments(
      { list: [projectDoc], pagination: { total: 1 } } as never,
    ),
    idle: [() => useListProjectMCPProxies({ orgName: "o", projName: undefined })],
  },
  {
    name: "useListScopedMCPProxies in a project keeps the organization's proxies",
    use: () => useListScopedMCPProxies(project),
    api: m.listMCPProxies, args: [project, { limit: 100, offset: 0, project: "web" }],
    key: ["mcp-proxies", project, "scoped"],
    data: { list: [doc, projectDoc], pagination: { total: 2 } },
    expected: proxiesApi.proxyListFromDocuments(
      { list: [doc, projectDoc], pagination: { total: 2 } } as never,
    ),
    idle: [() => useListScopedMCPProxies({ orgName: "", projName: "web" })],
  },
  {
    name: "useListScopedMCPProxies without a project lists every project's proxies",
    use: () => useListScopedMCPProxies({ orgName: "o", projName: undefined }),
    api: m.listMCPProxies,
    args: [{ orgName: "o", projName: undefined }, { limit: 100, offset: 0, allProjects: true }],
    key: ["mcp-proxies", { orgName: "o", projName: undefined }, "scoped"],
    data: { list: [doc, projectDoc], pagination: { total: 2 } },
    expected: proxiesApi.proxyListFromDocuments(
      { list: [doc, projectDoc], pagination: { total: 2 } } as never,
    ),
  },
  {
    name: "useGetMCPProxy",
    use: () => useGetMCPProxy(proxy),
    api: m.getMCPProxy, args: [proxy], key: ["mcp-proxy", proxy],
    data: doc, expected: flat,
    idle: [() => useGetMCPProxy({ ...proxy, proxyId: "" })],
  },
  {
    name: "useGetProjectMCPProxy",
    use: () => useGetProjectMCPProxy(projectProxy),
    api: m.getProjectMCPProxy, args: [projectProxy], key: ["project-mcp-proxy", projectProxy],
    idle: [() => useGetProjectMCPProxy({ ...projectProxy, projName: undefined } as never)],
  },
  {
    name: "useListMCPProxyScopes",
    use: () => useListMCPProxyScopes(proxy),
    api: s.listMCPProxyScopes, args: [proxy], key: ["mcp-proxy-scopes", proxy],
    data: scopeDocList, expected: flatScopeList,
    idle: [() => useListMCPProxyScopes(proxy, { enabled: false }), () => useListMCPProxyScopes({ ...proxy, proxyId: "" })],
  },
], { setModulePresent });

const SEEDED = {
  proxies: ["mcp-proxies", org],
  proxy: ["mcp-proxy", proxy],
  scopes: ["mcp-proxy-scopes", proxy],
  otherScopes: ["mcp-proxy-scopes", { orgName: "o", proxyId: "other" }],
} as const;

const body = { id: "orders", name: "Orders MCP", version: "v1.0", context: "/orders" };
const scope = { ...proxy, scopeAction: "read" };

describeMutationHooks("MCP proxy mutations", SEEDED, [
  {
    name: "useCreateMCPProxy posts a document", use: useCreateMCPProxy, api: m.createMCPProxy,
    variables: { params: org, body },
    args: [org, proxiesApi.documentFromProxy(body as never)],
    response: doc, expected: flat, invalidates: ["proxies"],
  },
  {
    name: "useUpdateMCPProxy puts a document named by the path's proxy", use: useUpdateMCPProxy,
    api: m.updateMCPProxy, variables: { params: proxy, body },
    args: [proxy, proxiesApi.updateDocumentFromProxy("px", body as never)],
    response: doc, expected: flat, invalidates: ["proxies", "proxy"],
  },
  {
    name: "useDeleteMCPProxy", use: useDeleteMCPProxy, api: m.deleteMCPProxy,
    variables: proxy, args: [proxy], invalidates: ["proxies"],
  },
  {
    name: "useCreateMCPProxyScope posts a document named by the action", use: useCreateMCPProxyScope,
    api: s.createMCPProxyScope, variables: { params: proxy, body: { action: "read" } },
    args: [proxy, scopesApi.documentFromScopeRequest({ action: "read" } as never)],
    response: scopeDoc, expected: flatScope, invalidates: ["scopes"],
  },
  {
    name: "useUpdateMCPProxyScope puts a document carrying the declared empty tool list",
    use: useUpdateMCPProxyScope, api: s.updateMCPProxyScope,
    variables: { params: scope, body: { tools: [] } },
    args: [scope, scopesApi.documentFromScopeUpdate("read", { tools: [] } as never)],
    response: scopeDoc, expected: flatScope, invalidates: ["scopes"],
  },
  {
    name: "useDeleteMCPProxyScope", use: useDeleteMCPProxyScope, api: s.deleteMCPProxyScope,
    variables: scope, args: [scope], invalidates: ["scopes"],
  },
]);

describe("useGetMCPProxy", () => {
  afterEach(() => cleanupHooks());

  it("fills each endpoint with what its MCP server serves", async () => {
    m.getMCPProxy.mockReset().mockResolvedValue({
      ...doc,
      spec: { ...doc.spec, mcpServer: "orders-server", gateways: ["gw"] },
    } as never);
    vi.mocked(serversApi.getMCPServer).mockReset().mockResolvedValue({
      apiVersion: "ai-control-plane.choreolabs.com/v1",
      kind: "McpServer",
      metadata: { name: "orders-server" },
      spec: { displayName: "Orders", upstream: { url: "https://mcp.example" }, tools: [{ name: "lookup" }] },
    });
    const { qc } = await renderHook(() => useGetMCPProxy(proxy));
    await flush();
    expect(serversApi.getMCPServer).toHaveBeenCalledWith(
      { orgName: "o", mcpServerId: "orders-server" }, expect.any(Function),
    );
    const cached = qc.getQueryData<{ endpoints?: unknown[] }>(["mcp-proxy", proxy]);
    const endpoint = cached?.endpoints?.[0];
    expect(endpoint).toMatchObject({
      id: "default",
      upstream: { main: { url: "https://mcp.example" } },
      capabilities: { tools: [{ name: "lookup" }] },
    });
  });

  it("still serves the proxy when its MCP server cannot be read, and says so", async () => {
    m.getMCPProxy.mockReset().mockResolvedValue({
      ...doc,
      spec: { ...doc.spec, mcpServer: "orders-server", gateways: ["gw"] },
    } as never);
    // e.g. mcp_proxy:read without mcp_server:read.
    vi.mocked(serversApi.getMCPServer).mockReset().mockRejectedValue({ status: 403 });
    const { qc } = await renderHook(() => useGetMCPProxy(proxy));
    await flush();
    expect(qc.getQueryState(["mcp-proxy", proxy])?.status).toBe("success");
    const cached = qc.getQueryData<{ mcpServerUnreadable?: boolean; endpoints?: unknown[] }>([
      "mcp-proxy",
      proxy,
    ]);
    expect(cached?.mcpServerUnreadable).toBe(true);
    expect(cached?.endpoints?.[0]).toEqual({ id: "default", gateways: ["gw"], placements: [] });
  });
});

describe("useGetMCPProxy polling", () => {
  afterEach(() => {
    cleanupHooks();
    vi.useRealTimers();
  });

  it.each([
    ["re-reads while a gateway is deploying", "DEPLOYING", true, true],
    ["stops once it settled", "DEPLOYED", true, false],
    ["never re-reads unless asked to", "DEPLOYING", false, false],
  ])("%s", async (_, status, watchPlacement, polls) => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    m.getMCPProxy.mockReset().mockResolvedValue({
      ...doc,
      spec: { ...doc.spec, upstream: { url: "https://mcp.example" }, gateways: ["gw"] },
      status: { gateways: [{ gatewayId: "u", gatewayName: "gw", status }] },
    } as never);
    await renderHook(() => useGetMCPProxy(proxy, { watchPlacement }));
    await flush();
    const before = m.getMCPProxy.mock.calls.length;
    await act(() => vi.advanceTimersByTimeAsync(POLL_INTERVAL + 100));
    expect(m.getMCPProxy.mock.calls.length > before).toBe(polls);
  });
});

describe("useDeleteMCPProxy errors", () => {
  let rendered: RenderedHook<ReturnType<typeof useDeleteMCPProxy>> | undefined;
  afterEach(() => {
    rendered?.unmount();
    rendered = undefined;
    modules.pushSnackBar.mockReset();
  });

  const deleteFailing = async (error: Error) => {
    m.deleteMCPProxy.mockReset().mockRejectedValue(error);
    rendered = await renderPlainHook(useDeleteMCPProxy);
    const hook = rendered;
    await act(async () => {
      await hook.result.current.mutateAsync(proxy).catch(() => undefined);
    });
  };
  type ErrorBody = { code: string; message: string; reason?: string };
  const serverError = (status: number, response: ErrorBody) =>
    Object.assign(new Error(response.message), { status, body: response });

  it("tells the user where to remove a proxy its gateway still runs", async () => {
    await deleteFailing(serverError(409, {
      code: "ARTIFACT_DEPLOYED", message: "Artifact is deployed",
      reason: "the artifact is still deployed on the gateway that created it; remove it there first",
    }));

    expect(modules.pushSnackBar).toHaveBeenCalledWith({
      message: "Deployed on its gateway: remove it there first", type: "error",
    });
  });

  it("keeps the server's message for any other error", async () => {
    const message = "cannot delete MCP proxy: it has associated MCP proxy mappings";
    await deleteFailing(serverError(409, { code: "CONFLICT", message }));

    expect(modules.pushSnackBar).toHaveBeenCalledWith({ message, type: "error" });
  });
});
