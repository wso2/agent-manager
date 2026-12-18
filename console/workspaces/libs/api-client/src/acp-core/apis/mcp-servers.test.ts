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
import type { MCPServerDocument } from "@agent-management-platform/types";
import { httpDELETE, httpGET, httpPOST, httpPUT } from "../../shared/utils";
import { describeHttpCases, getToken, type HttpMocks } from "../../test-utils/http-cases";
import {
  createMCPServer,
  deleteMCPServer,
  documentFromMCPServer,
  fetchMCPServerInfo,
  getMCPServer,
  listMCPServers,
  mcpServerFromDocument,
  mcpServerListFromDocuments,
  detachMCPServer,
  updateMCPServer,
} from "./mcp-servers";

vi.mock("../../shared/utils", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../shared/utils")>()),
  httpGET: vi.fn(),
  httpPOST: vi.fn(),
  httpPUT: vi.fn(),
  httpDELETE: vi.fn(),
}));

const SERVERS = "/api/v2/mcp-servers";
const org = { orgName: "acme corp" };
const server = { ...org, mcpServerId: "orders/v1" };
const httpMocks = {
  GET: vi.mocked(httpGET),
  POST: vi.mocked(httpPOST),
  PUT: vi.mocked(httpPUT),
  DELETE: vi.mocked(httpDELETE),
} as unknown as HttpMocks;

const doc: MCPServerDocument = {
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "McpServer",
  metadata: { name: "orders", creationTimestamp: "2026-11-01T10:00:00Z" },
  spec: {
    displayName: "Orders",
    description: "order tools",
    upstream: { url: "https://mcp.example", auth: { type: "api-key", header: "X-Key", value: "***REDACTED***" } },
    mcpSpecVersions: ["2025-11-25"],
    tools: [{ name: "lookup" }],
    prompts: [],
    resources: [],
    serverInfo: { name: "orders", version: "1.0.0" },
  },
  status: { createdBy: "admin", updateTimestamp: "2026-11-02T10:00:00Z" },
};

beforeEach(() => {
  vi.mocked(httpPOST).mockReset();
});

describeHttpCases("MCP server API", httpMocks, [
  {
    name: "listMCPServers with paging",
    call: () => listMCPServers(org, { limit: 50, offset: 0 }, getToken),
    method: "GET", url: SERVERS, searchParams: { limit: "50", offset: "0" },
  },
  {
    name: "listMCPServers with a project",
    call: () => listMCPServers(org, { project: "web" }, getToken),
    method: "GET", url: SERVERS, searchParams: { project: "web" },
  },
  {
    name: "listMCPServers across projects",
    call: () => listMCPServers(org, { allProjects: true }, getToken),
    method: "GET", url: SERVERS, searchParams: { allProjects: "true" },
  },
  { name: "listMCPServers", call: () => listMCPServers(org, undefined, getToken), method: "GET", url: SERVERS },
  {
    name: "createMCPServer posts a document",
    call: () => createMCPServer(org, doc, getToken),
    method: "POST", url: SERVERS, body: doc,
  },
  { name: "getMCPServer", call: () => getMCPServer(server, getToken), method: "GET", url: `${SERVERS}/orders%2Fv1` },
  {
    name: "updateMCPServer puts a document",
    call: () => updateMCPServer(server, doc, getToken),
    method: "PUT", url: `${SERVERS}/orders%2Fv1`, body: doc,
  },
  {
    name: "deleteMCPServer", call: () => deleteMCPServer(server, getToken),
    method: "DELETE", url: `${SERVERS}/orders%2Fv1`, returnsBody: false,
  },
  {
    name: "detachMCPServer posts to the detach route and returns the server",
    call: () => detachMCPServer(server, getToken),
    method: "POST", url: `${SERVERS}/orders%2Fv1/detach`,
    response: doc, expected: mcpServerFromDocument(doc),
  },
  {
    name: "fetchMCPServerInfo",
    call: () => fetchMCPServerInfo(org, { url: "https://mcp.example" }, getToken),
    method: "POST", url: `${SERVERS}/fetch-server-info`, body: { url: "https://mcp.example" },
  },
]);

describe("fetchMCPServerInfo", () => {
  it("passes the caller's abort signal to the request", async () => {
    vi.mocked(httpPOST).mockResolvedValue(new Response("{}"));
    const controller = new AbortController();
    await fetchMCPServerInfo(org, { url: "u" }, getToken, controller.signal);
    expect(vi.mocked(httpPOST).mock.calls[0][2]).toEqual({ token: "jwt", signal: controller.signal });
  });
});

describe("MCP server document conversions", () => {
  it("maps the handle and label onto the flat server", () => {
    expect(mcpServerFromDocument(doc)).toEqual({
      id: "orders",
      name: "Orders",
      description: "order tools",
      upstream: doc.spec.upstream,
      mcpSpecVersions: ["2025-11-25"],
      tools: [{ name: "lookup" }],
      prompts: [],
      resources: [],
      serverInfo: { name: "orders", version: "1.0.0" },
      createdBy: "admin",
      createdAt: "2026-11-01T10:00:00Z",
      updatedAt: "2026-11-02T10:00:00Z",
    });
  });

  it("round-trips a fetched server back to the same document", () => {
    const sent = documentFromMCPServer(mcpServerFromDocument(doc));
    expect(sent.metadata).toEqual({ name: "orders" });
    expect(JSON.parse(JSON.stringify(sent.spec))).toEqual(doc.spec);
  });

  it("keeps a project server's project through a round trip", () => {
    const annotations = { "ai-control-plane.choreolabs.com/project-id": "web" };
    const flat = mcpServerFromDocument({ ...doc, metadata: { ...doc.metadata, annotations } });
    expect(flat.projectName).toBe("web");
    expect(documentFromMCPServer(flat).metadata).toEqual({ name: "orders", annotations });
  });

  it("reads the list total, falling back to the page", () => {
    expect(mcpServerListFromDocuments({ list: [doc], pagination: { total: 9 } }).total).toBe(9);
    expect(mcpServerListFromDocuments({ list: [doc] })).toMatchObject({ total: 1 });
  });
});
