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
import { httpDELETE, httpGET, httpPOST, httpPUT } from "../../shared/utils";
import { describeHttpCases, getToken, type HttpMocks } from "../../test-utils/http-cases";
import {
  createMCPProxy,
  deleteMCPProxy,
  getMCPProxy,
  getProjectMCPProxy,
  hydrateProxyFromServer,
  listAvailableMCPPolicies,
  listMCPProxies,
  proxyFromDocument,
  proxyListFromDocuments,
  documentFromProxy,
  updateDocumentFromProxy,
  updateMCPProxy,
} from "./mcp-proxies";

vi.mock("../../shared/utils", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../shared/utils")>()),
  httpGET: vi.fn(),
  httpPOST: vi.fn(),
  httpPUT: vi.fn(),
  httpDELETE: vi.fn(),
}));

const mockGET = vi.mocked(httpGET);

beforeEach(() => {
  mockGET.mockReset();
  mockGET.mockResolvedValue({ ok: true, json: async () => ({ list: [] }) } as Response);
});

describe("listMCPProxies", () => {
  it("sends the project query param when provided", async () => {
    await listMCPProxies({ orgName: "org" }, { limit: 50, offset: 0, project: "p1" });
    expect(mockGET.mock.calls[0][1]?.searchParams).toEqual({
      limit: "50",
      offset: "0",
      project: "p1",
    });
  });

  it("sends allProjects when asked for every project's proxies", async () => {
    await listMCPProxies({ orgName: "org" }, { allProjects: true });
    expect(vi.mocked(httpGET)).toHaveBeenLastCalledWith(
      expect.any(String),
      expect.objectContaining({ searchParams: { allProjects: "true" } }),
    );
  });

  it("omits project when not provided (org-only list)", async () => {
    await listMCPProxies({ orgName: "org" }, { limit: 50, offset: 0 });
    expect(mockGET.mock.calls[0][1]?.searchParams).toEqual({ limit: "50", offset: "0" });
  });
});

describe("getProjectMCPProxy", () => {
  it("reads the proxy from its project route", async () => {
    await getProjectMCPProxy({ orgName: "org", projName: "p 1", proxyId: "orders" });
    expect(String(mockGET.mock.calls[0][0])).toMatch(
      /\/orgs\/org\/projects\/p%201\/mcp-proxies\/orders$/,
    );
  });

  it("refuses a missing project rather than calling the org route", async () => {
    await expect(
      getProjectMCPProxy({ orgName: "org", projName: undefined, proxyId: "orders" }),
    ).rejects.toThrow();
    expect(mockGET).not.toHaveBeenCalled();
  });
});

const ORG = "/api/v1/orgs/acme%20corp";
const PROXIES = "/api/v1/mcp-proxies";
const proxy = { orgName: "acme corp", proxyId: "orders/v1" };
const body = { id: "orders", name: "Orders MCP", version: "v1.0" };
const doc = documentFromProxy(body as never);
const httpMocks = {
  GET: vi.mocked(httpGET),
  POST: vi.mocked(httpPOST),
  PUT: vi.mocked(httpPUT),
  DELETE: vi.mocked(httpDELETE),
} as unknown as HttpMocks;

describeHttpCases("MCP proxy API", httpMocks, [
  {
    name: "listMCPProxies without a query",
    call: () => listMCPProxies({ orgName: "acme corp" }, undefined, getToken),
    method: "GET", url: PROXIES,
  },
  {
    name: "listAvailableMCPPolicies",
    call: () => listAvailableMCPPolicies({ orgName: "acme corp" }, undefined, getToken),
    method: "GET", url: `${PROXIES}/policies`,
  },
  {
    name: "createMCPProxy posts a document",
    call: () => createMCPProxy({ orgName: "acme corp" }, doc, getToken),
    method: "POST", url: PROXIES, body: doc,
  },
  { name: "getMCPProxy", call: () => getMCPProxy(proxy, getToken), method: "GET", url: `${PROXIES}/orders%2Fv1` },
  {
    name: "getProjectMCPProxy",
    call: () => getProjectMCPProxy({ ...proxy, projName: "p 1" }, getToken),
    method: "GET", url: `${ORG}/projects/p%201/mcp-proxies/orders%2Fv1`,
  },
  {
    name: "updateMCPProxy puts a document",
    call: () => updateMCPProxy(proxy, doc, getToken),
    method: "PUT", url: `${PROXIES}/orders%2Fv1`, body: doc,
  },
  {
    name: "deleteMCPProxy", call: () => deleteMCPProxy(proxy, getToken),
    method: "DELETE", url: `${PROXIES}/orders%2Fv1`, returnsBody: false,
  },
]);

// The UI still works on the flat proxy, so the conversions must carry every field across.
describe("MCP proxy document conversions", () => {
  const full = {
    id: "orders",
    name: "Orders MCP",
    version: "v1.0",
    description: "order tools",
    context: "/orders",
    vhost: "api.example.com",
    mcpServer: "orders-server",
    inCatalog: true,
    endpoints: [
      {
        id: "primary",
        resilience: { timeout: "15s" },
        gateways: ["egress"],
      },
    ],
    subscriptionPlans: ["gold", "silver"],
  };

  it("names a server's proxy after its server, and the label to spec.displayName", () => {
    const document = documentFromProxy(full as never);
    expect(document.apiVersion).toBe("ai-control-plane.choreolabs.com/v1");
    expect(document.kind).toBe("McpProxy");
    expect(document.metadata.name).toBe("orders-server");
    expect(document.spec.displayName).toBe("Orders MCP");
    expect(document.spec).not.toHaveProperty("id");
    expect(document.spec).not.toHaveProperty("name");
    expect(documentFromProxy({ ...full, mcpServer: undefined } as never).metadata.name).toBe("orders");
  });

  it("leaves the offered plans out when the body has none, so an update keeps them", () => {
    const withoutPlans = { ...full, subscriptionPlans: undefined };
    expect(documentFromProxy(withoutPlans as never).spec).not.toHaveProperty("subscriptionPlans");
    const none = documentFromProxy({ ...full, subscriptionPlans: [] } as never);
    expect(none.spec.subscriptionPlans).toEqual([]);
  });

  it("sends the one endpoint's settings flat on the spec", () => {
    const security = { enabled: true, apiKey: { enabled: true, key: "X-API-Key", in: "header" } };
    const policies = [{ name: "guard", version: "v1" }];
    const endpoints = [{ ...full.endpoints[0], security, policies }];
    const document = documentFromProxy({ ...full, endpoints } as never);
    expect(document.spec).toMatchObject({
      gateways: ["egress"], resilience: { timeout: "15s" }, security, policies,
    });
    expect(document.spec).not.toHaveProperty("endpoints");
  });

  it("carries every spec key back through a round trip, as the one endpoint", () => {
    // A document without status places the endpoint nowhere.
    expect(proxyFromDocument(documentFromProxy(full as never))).toEqual({
      ...full,
      id: "orders-server",
      projectName: undefined,
      endpoints: [{ ...full.endpoints[0], id: "default", placements: [] }],
    });
  });

  it("places the one endpoint on every gateway status reports", () => {
    const placed = {
      ...documentFromProxy(full as never),
      status: {
        gateways: [
          { gatewayId: "11111111-1111-1111-1111-111111111111", gatewayName: "egress", status: "DEPLOYING" },
          { gatewayId: "22222222-2222-2222-2222-222222222222", gatewayName: "other", status: "FAILED" },
        ],
      },
    };

    const [endpoint, extra] = proxyFromDocument(placed as never).endpoints ?? [];

    expect(extra).toBeUndefined();
    expect(endpoint.gateways).toEqual(["egress"]);
    expect(endpoint.placements).toEqual(placed.status.gateways);
    expect(endpoint).not.toHaveProperty("environments");
  });

  it("sends the endpoint's gateways, never its derived environments or placements", () => {
    const endpoint = {
      ...full.endpoints[0],
      placements: [{ gatewayId: "gw-1", gatewayName: "egress", status: "DEPLOYED" }],
      environments: [{ environmentUuid: "env-1", gatewayId: "gw-1" }],
    };
    const document = documentFromProxy({ ...full, endpoints: [endpoint] } as never);
    expect(document.spec.gateways).toEqual(["egress"]);
    expect(JSON.stringify(document)).not.toContain("environments");
    expect(JSON.stringify(document)).not.toContain("placements");
  });

  it("only the first endpoint reaches the document: a proxy has one", () => {
    const document = documentFromProxy({
      ...full, endpoints: [...full.endpoints, { id: "secondary", gateways: ["other"] }],
    } as never);
    expect(document.spec.gateways).toEqual(["egress"]);
  });

  it("names the update document after the path's proxy, not the body", () => {
    const document = updateDocumentFromProxy("orders-v2", full as never);
    expect(document.metadata.name).toBe("orders-v2");
    expect(document.spec.displayName).toBe("Orders MCP");
  });

  it("keeps the placement on an update without endpoints, and undeploys on an empty list", () => {
    const withoutEndpoints = { ...full, endpoints: undefined };
    const document = documentFromProxy(withoutEndpoints as never);
    expect(document.spec).not.toHaveProperty("gateways");
    expect(document.spec).not.toHaveProperty("security");

    const cleared = documentFromProxy({ ...full, endpoints: [] } as never);
    expect(cleared.spec.gateways).toEqual([]);
  });

  it("carries the project as the project-id annotation, both ways", () => {
    const document = documentFromProxy({ ...full, projectName: "shop" } as never);
    expect(document.metadata.annotations).toEqual({ "ai-control-plane.choreolabs.com/project-id": "shop" });
    expect(document.spec).not.toHaveProperty("projectName");
    expect(proxyFromDocument(document).projectName).toBe("shop");
    expect(updateDocumentFromProxy("x", { ...full, projectName: "shop" } as never).metadata.annotations)
      .toEqual({ "ai-control-plane.choreolabs.com/project-id": "shop" });
  });

  it("reads a URL proxy's upstream and what it serves onto its endpoint", () => {
    const tools = [{ name: "forecast" }];
    const [endpoint] = proxyFromDocument({
      apiVersion: "ai-control-plane.choreolabs.com/v1", kind: "McpProxy", metadata: { name: "weather" },
      spec: {
        displayName: "Weather", version: "v1.0", upstream: { url: "https://mcp.example.com/mcp" },
        tools, mcpSpecVersions: ["2025-06-18"], gateways: [],
      },
    } as never).endpoints ?? [];
    expect(endpoint.upstream).toEqual({ main: { url: "https://mcp.example.com/mcp", auth: undefined } });
    expect(endpoint.capabilities).toEqual({ tools, resources: [], prompts: [] });
    expect(endpoint.mcpSpecVersions).toEqual(["2025-06-18"]);
  });

  it("sends a URL proxy's upstream back on update, keeping the stored credential", () => {
    const read = proxyFromDocument({
      apiVersion: "ai-control-plane.choreolabs.com/v1", kind: "McpProxy", metadata: { name: "weather" },
      spec: {
        displayName: "Weather", version: "v1.0", gateways: ["blue"], tools: [{ name: "forecast" }],
        upstream: { url: "https://mcp.example.com/mcp", auth: { type: "api-key", header: "X-Key" } },
      },
    } as never);
    const update = updateDocumentFromProxy("weather", read);
    expect(update.spec.upstream).toEqual({ url: "https://mcp.example.com/mcp", auth: { type: "api-key", header: "X-Key" } });
    expect(update.spec.mcpServer).toBeUndefined();
    expect(update.spec).not.toHaveProperty("tools");

    const [endpoint] = read.endpoints ?? [];
    const withKey = { ...read, endpoints: [{ ...endpoint, upstream: { main: { url: "https://mcp.example.com/mcp",
      auth: { type: "api-key", header: "X-Key", value: "new-key" } } } }] };
    expect(updateDocumentFromProxy("weather", withKey as never).spec.upstream?.auth?.value).toBe("new-key");
  });

  it("sends no upstream for a server's proxy, whose server is its source", () => {
    const serverProxy = hydrateProxyFromServer(
      proxyFromDocument({
        apiVersion: "ai-control-plane.choreolabs.com/v1", kind: "McpProxy", metadata: { name: "github" },
        spec: { displayName: "GitHub", version: "v1.0", mcpServer: "github", gateways: [] },
      } as never),
      { upstream: { url: "https://api.githubcopilot.com/mcp" } } as never,
    );
    const update = updateDocumentFromProxy("github", serverProxy);
    expect(update.spec.mcpServer).toBe("github");
    expect(update.spec).not.toHaveProperty("upstream");
  });

  it("gives a proxy with neither an MCP server nor a URL no endpoint, as before", () => {
    const leftover = proxyFromDocument({
      apiVersion: "ai-control-plane.choreolabs.com/v1", kind: "McpProxy",
      metadata: { name: "published", annotations: { "ai-control-plane.choreolabs.com/project-id": "shop" } },
      spec: { displayName: "Published", version: "v1.0" },
    } as never);
    expect(leftover.endpoints).toBeUndefined();
    expect(leftover.projectName).toBe("shop");
  });

  it("reads a page of sparse documents as the flat list the table renders", () => {
    const list = proxyListFromDocuments({
      count: 1,
      list: [documentFromProxy(full as never)],
      pagination: { limit: 20, offset: 0, total: 7 },
    });
    expect(list.count).toBe(1);
    expect(list.pagination).toEqual({ count: 7, limit: 20, offset: 0 });
    expect(list.list[0]).toEqual({
      managed: undefined,
      gateways: undefined,
      id: "orders-server",
      name: "Orders MCP",
      version: "v1.0",
      description: "order tools",
      context: "/orders",
      mcpServer: "orders-server",
      projectName: undefined,
      createdBy: undefined,
      createdAt: undefined,
      updatedAt: undefined,
    });
  });

  const managed = {
  manager: "ai-gateway", managerDisplayName: "AI Gateway", managerActive: true,
  sourceLabel: "edge-1", editableFields: ["description"],
};

  it("maps status.managed to a flat managed, absent when the proxy is not imported", () => {
    const base = documentFromProxy(full as never);
    expect(proxyFromDocument({ ...base, status: { managed } }).managed).toEqual(managed);
    expect(proxyFromDocument(base).managed).toBeUndefined();
  });

  it("carries managed and the placed gateway ids onto the list row", () => {
    const base = documentFromProxy(full as never);
    const list = proxyListFromDocuments({
      list: [
        {
          ...base,
          status: {
            managed,
            gateways: [
              { gatewayId: "gw-1", gatewayName: "default", status: "DEPLOYED" },
            ],
          },
        },
        base,
      ],
    } as never);
    expect(list.list[0].managed).toEqual(managed);
    expect(list.list[0].gateways).toEqual(["gw-1"]);
    expect(list.list[1].managed).toBeUndefined();
    expect(list.list[1].gateways).toBeUndefined();
  });

  it("never sends the MCP server's upstream, capabilities or versions on an endpoint", () => {
    const endpoint = {
      ...full.endpoints[0],
      upstream: { main: { url: "https://mcp.example" } },
      capabilities: { tools: [{ name: "lookup" }] },
      mcpSpecVersions: ["2025-11-25"],
    };
    const document = documentFromProxy({ ...full, endpoints: [endpoint] } as never);
    expect(document.spec).not.toHaveProperty("upstream");
    expect(document.spec).not.toHaveProperty("tools");
    expect(document.spec).not.toHaveProperty("mcpSpecVersions");
    expect(document.spec.mcpServer).toBe("orders-server");
  });
});

describe("hydrateProxyFromServer", () => {
  const flatProxy = {
    id: "orders",
    name: "Orders MCP",
    version: "v1.0",
    mcpServer: "orders-server",
    endpoints: [{ id: "primary", gateways: ["egress"], placements: [] }],
  };
  const server = {
    id: "orders-server",
    name: "Orders",
    upstream: { url: "https://mcp.example", auth: { type: "api-key" as const, header: "X-Key" } },
    tools: [{ name: "lookup" }],
    prompts: [{ name: "p" }],
    resources: [],
    mcpSpecVersions: ["2025-11-25"],
  };

  it("gives every endpoint the server's upstream, capabilities and versions, read only", () => {
    const [endpoint] = hydrateProxyFromServer(flatProxy, server).endpoints ?? [];
    expect(endpoint).toMatchObject({
      id: "primary",
      gateways: ["egress"],
      upstream: { main: { url: "https://mcp.example", auth: { type: "api-key", header: "X-Key" } } },
      capabilities: { tools: [{ name: "lookup" }], prompts: [{ name: "p" }], resources: [] },
      mcpSpecVersions: ["2025-11-25"],
    });
  });

  it("leaves the proxy as it is without a server", () => {
    expect(hydrateProxyFromServer(flatProxy, undefined)).toEqual(flatProxy);
  });
});

describe("listAvailableMCPPolicies", () => {
  it("scopes the catalog to the proxy when given one", async () => {
    await listAvailableMCPPolicies({ orgName: "org" }, { proxyId: "orders" });
    expect(mockGET.mock.calls[0][1]?.searchParams).toEqual({ proxyId: "orders" });
  });

  it("treats an empty proxyId as no proxy", async () => {
    await listAvailableMCPPolicies({ orgName: "org" }, { proxyId: "" });
    expect(mockGET.mock.calls[0][1]?.searchParams).toBeUndefined();
  });

  it("sends environmentUuid together with proxyId", async () => {
    await listAvailableMCPPolicies(
      { orgName: "org" },
      { proxyId: "orders", environmentUuid: "env-1" },
    );
    expect(mockGET.mock.calls[0][1]?.searchParams).toEqual({
      proxyId: "orders",
      environmentUuid: "env-1",
    });
  });

  it("sends endpointId together with proxyId", async () => {
    await listAvailableMCPPolicies(
      { orgName: "org" },
      { proxyId: "orders", endpointId: "primary" },
    );
    expect(mockGET.mock.calls[0][1]?.searchParams).toEqual({
      proxyId: "orders",
      endpointId: "primary",
    });
  });

  it("treats an empty environmentUuid as unset", async () => {
    await listAvailableMCPPolicies({ orgName: "org" }, { environmentUuid: "" });
    expect(mockGET.mock.calls[0][1]?.searchParams).toBeUndefined();
  });
});
