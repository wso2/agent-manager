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
  httpGET: vi.fn(),
  httpPOST: vi.fn(),
  httpPUT: vi.fn(),
  httpDELETE: vi.fn(),
}));
vi.mock("../../shared/utils", async (original) => ({
  ...(await original<object>()),
  ...h,
}));
import {
  listMCPProxyIssuers,
  getMCPProxyIssuer,
  createMCPProxyIssuer,
  updateMCPProxyIssuer,
  deleteMCPProxyIssuer,
} from "./mcp-proxy-issuers";
import type { MCPProxyIssuerDocument } from "@agent-management-platform/types";
const body: MCPProxyIssuerDocument = {
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "MCPProxyIssuer",
  metadata: { name: "id/1" },
  spec: { issuer: "https://idp.example.com", audience: null, tools: [] },
};
const params = { orgName: "org", proxyId: "mcp/1", issuerId: "id/1" };
const token = vi.fn(async () => "synthetic");
beforeEach(() => {
  vi.clearAllMocks();
  for (const f of Object.values(h))
    f.mockResolvedValue({ ok: true, json: async () => body });
});
describe("MCP issuer API", () => {
  it.each([
    [
      "list",
      h.httpGET,
      () => listMCPProxyIssuers(params, token),
      "/api/v1/mcp-proxies/mcp%2F1/issuers",
    ],
    [
      "get",
      h.httpGET,
      () => getMCPProxyIssuer(params, token),
      "/api/v1/mcp-proxies/mcp%2F1/issuers/id%2F1",
    ],
    [
      "create",
      h.httpPOST,
      () => createMCPProxyIssuer(params, body, token),
      "/api/v1/mcp-proxies/mcp%2F1/issuers",
    ],
    [
      "update",
      h.httpPUT,
      () => updateMCPProxyIssuer(params, body, token),
      "/api/v1/mcp-proxies/mcp%2F1/issuers/id%2F1",
    ],
    [
      "delete",
      h.httpDELETE,
      () => deleteMCPProxyIssuer(params, token),
      "/api/v1/mcp-proxies/mcp%2F1/issuers/id%2F1",
    ],
  ] as const)(
    "%s uses encoded path, user token and document",
    async (name, http, call, path) => {
      await call();
      expect(http).toHaveBeenCalledWith(
        path,
        ...(name === "create" || name === "update" ? [body] : []),
        { token: "synthetic" },
      );
    },
  );
  it("throws server failures and refuses missing identifiers before sending", async () => {
    h.httpPUT.mockResolvedValue({
      ok: false,
      json: async () => ({ reason: "invalid_rule" }),
    });
    await expect(updateMCPProxyIssuer(params, body)).rejects.toEqual({
      reason: "invalid_rule",
    });
    await expect(
      listMCPProxyIssuers({ ...params, proxyId: undefined }),
    ).rejects.toThrow();
    await expect(
      getMCPProxyIssuer({ ...params, issuerId: undefined }),
    ).rejects.toThrow();
    expect(h.httpGET).not.toHaveBeenCalled();
  });
  it("handles successful no-body deletion", async () => {
    h.httpDELETE.mockResolvedValue({ ok: true, status: 204 });
    await expect(deleteMCPProxyIssuer(params)).resolves.toBeUndefined();
  });
});
