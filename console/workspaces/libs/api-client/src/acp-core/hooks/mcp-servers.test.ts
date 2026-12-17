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

import { vi } from "vitest";

// MCP servers are core: the hooks run with no AI Gateway module installed.
vi.mock("@agent-management-platform/views", () => ({
  useSnackBar: () => ({ pushSnackBar: vi.fn() }),
  useIsUIModuleInstalled: () => false,
}));
vi.mock("@agent-management-platform/auth", () => ({
  useAuthHooks: () => ({ getToken: async () => "t", isAuthenticated: true, logout: vi.fn() }),
}));
vi.mock("../../acp-core/hooks/telemetry", () => ({
  ConsoleAction: {}, markSessionExpired: vi.fn(), useTrack: () => ({ track: vi.fn() }),
}));
vi.mock("../apis/mcp-servers", async (importOriginal) => ({
  // The document conversions stay real; only the requests are mocked.
  ...(await importOriginal<object>()),
  createMCPServer: vi.fn(),
  deleteMCPServer: vi.fn(),
  fetchMCPServerInfo: vi.fn(),
  getMCPServer: vi.fn(),
  listMCPServers: vi.fn(),
  detachMCPServer: vi.fn(),
  updateMCPServer: vi.fn(),
}));

import * as api from "../apis/mcp-servers";
import { describeMutationHooks, describeQueryHooks } from "../../test-utils/hook-cases";
import {
  useCreateMCPServer,
  useDeleteMCPServer,
  useFetchMCPServerInfo,
  useGetMCPServer,
  useListMCPServers,
  useListProjectMCPServers,
  useListScopedMCPServers,
  useDetachMCPServer,
  useUpdateMCPServer,
} from "./mcp-servers";

const m = vi.mocked(api);
const org = { orgName: "o" };
const server = { orgName: "o", mcpServerId: "orders" };
const doc = {
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "McpServer",
  metadata: { name: "orders" },
  spec: { displayName: "Orders", upstream: { url: "https://mcp.example" } },
};
const project = { orgName: "o", projName: "web" };
const projectDoc = {
  ...doc,
  metadata: {
    name: "web-orders",
    annotations: { "ai-control-plane.choreolabs.com/project-id": "web" },
  },
};
const flat = api.mcpServerFromDocument(doc as never);

describeQueryHooks("MCP server queries", [
  {
    name: "useListMCPServers flattens the documents",
    use: () => useListMCPServers(org),
    api: m.listMCPServers, args: [org, undefined], key: ["mcp-servers", org, undefined],
    data: { list: [doc] }, expected: { servers: [flat], total: 1 },
    idle: [() => useListMCPServers({ orgName: "" })],
  },
  {
    name: "useListProjectMCPServers leaves out the organization's servers",
    use: () => useListProjectMCPServers(project),
    api: m.listMCPServers, args: [project, { limit: 100, offset: 0, project: "web" }],
    key: ["mcp-servers", project, "project"],
    data: { list: [doc, projectDoc], pagination: { total: 2 } },
    expected: { servers: [api.mcpServerFromDocument(projectDoc as never)], total: 1 },
    idle: [() => useListProjectMCPServers({ orgName: "o", projName: undefined })],
  },
  {
    name: "useListScopedMCPServers in a project keeps the organization's servers",
    use: () => useListScopedMCPServers(project),
    api: m.listMCPServers, args: [project, { limit: 100, offset: 0, project: "web" }],
    key: ["mcp-servers", project, "scoped"],
    data: { list: [doc, projectDoc], pagination: { total: 2 } },
    expected: { servers: [flat, api.mcpServerFromDocument(projectDoc as never)], total: 2 },
    idle: [() => useListScopedMCPServers({ orgName: "", projName: "web" })],
  },
  {
    name: "useListScopedMCPServers without a project lists every project's servers",
    use: () => useListScopedMCPServers({ orgName: "o", projName: undefined }),
    api: m.listMCPServers,
    args: [{ orgName: "o", projName: undefined }, { limit: 100, offset: 0, allProjects: true }],
    key: ["mcp-servers", { orgName: "o", projName: undefined }, "scoped"],
    data: { list: [doc, projectDoc], pagination: { total: 2 } },
    expected: { servers: [flat, api.mcpServerFromDocument(projectDoc as never)], total: 2 },
  },
  {
    name: "useGetMCPServer flattens the document",
    use: () => useGetMCPServer(server),
    api: m.getMCPServer, args: [server], key: ["mcp-server", server], data: doc, expected: flat,
    idle: [() => useGetMCPServer({ ...server, mcpServerId: "" })],
  },
]);

const SEEDED = {
  servers: ["mcp-servers", org],
  server: ["mcp-server", server],
  proxy: ["mcp-proxy", { orgName: "o", proxyId: "px" }],
} as const;

const probe = new AbortController();

describeMutationHooks("MCP server mutations", SEEDED, [
  {
    name: "useCreateMCPServer posts a document", use: useCreateMCPServer, api: m.createMCPServer,
    variables: { params: org, body: flat }, args: [org, api.documentFromMCPServer(flat)],
    response: doc, expected: flat, invalidates: ["servers"],
  },
  {
    name: "useUpdateMCPServer puts a document", use: useUpdateMCPServer, api: m.updateMCPServer,
    variables: { params: server, body: flat }, args: [server, api.documentFromMCPServer(flat)],
    response: doc, expected: flat, invalidates: ["servers", "server", "proxy"],
  },
  {
    name: "useDeleteMCPServer", use: useDeleteMCPServer, api: m.deleteMCPServer,
    variables: server, args: [server], invalidates: ["servers"],
  },
  {
    name: "useDetachMCPServer", use: useDetachMCPServer, api: m.detachMCPServer,
    variables: server, args: [server], response: flat, expected: flat, invalidates: ["servers", "server"],
  },
  {
    name: "useFetchMCPServerInfo", use: useFetchMCPServerInfo, api: m.fetchMCPServerInfo,
    variables: { params: org, body: { url: "u" }, signal: probe.signal },
    args: [org, { url: "u" }], after: [probe.signal], invalidates: [],
  },
]);
