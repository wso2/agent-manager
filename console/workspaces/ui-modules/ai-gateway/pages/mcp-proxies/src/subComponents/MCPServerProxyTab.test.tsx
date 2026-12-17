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

import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { MCPServer } from "@agent-management-platform/types";

const hoisted = vi.hoisted(() => ({
  canWrite: true,
  list: { data: undefined as unknown, isLoading: false, error: null as unknown },
  proxy: { data: undefined as unknown, isLoading: false, error: null as unknown },
  refetch: vi.fn(),
  projectList: { data: undefined as unknown, isLoading: false, error: null as unknown },
  getProxy: vi.fn(),
  create: { mutateAsync: vi.fn(), isPending: false },
  update: { mutateAsync: vi.fn(), isPending: false },
  gateways: { data: undefined as unknown, isLoading: false, error: null as unknown },
}));

vi.mock("@agent-management-platform/api-client", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useListAllMCPProxies: () => hoisted.list,
  useListProjectMCPProxies: () => hoisted.projectList,
  useGetMCPProxy: (params: { proxyId: string }, options: unknown) => {
    hoisted.getProxy(params, options);
    return { ...hoisted.proxy, refetch: hoisted.refetch };
  },
  useCreateMCPProxy: () => hoisted.create,
  useUpdateMCPProxy: () => hoisted.update,
  useListGateways: () => hoisted.gateways,
}));
vi.mock("@agent-management-platform/feature-management", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useResourceAccess: () => ({ canRead: true, canWrite: hoisted.canWrite }),
}));
vi.mock("@agent-management-platform/shared-component", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useConfirmationDialog: () => ({ addConfirmation: vi.fn() }),
}));
vi.mock("./proxyName", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  randomNameSuffix: () => "abcde",
}));

import { MCPServerProxyTab } from "./MCPServerProxyTab";

const server = {
  id: "orders",
  name: "Orders",
  upstream: { url: "https://mcp.example.com/mcp" },
  serverInfo: { version: "v1.2.0" },
} as unknown as MCPServer;

const gateway = (name: string) => ({
  uuid: `uuid-${name}`,
  name,
  displayName: name.toUpperCase(),
  gatewayType: "EGRESS",
  vhost: `${name}.example.com`,
  environments: [{ id: "env-dev", name: "dev" }],
});

const proxy = {
  id: "orders-proxy",
  name: "Orders proxy",
  version: "1.0.0",
  context: "/default/orders",
  mcpServer: "orders",
  endpoints: [{ id: "endpoint-1", gateways: [] as string[] }],
};

const Location = () => <div>{`at ${useLocation().pathname}`}</div>;

const renderTab = (shown = server) =>
  render(
    <MemoryRouter future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
      <Routes>
        <Route path="/" element={<MCPServerProxyTab orgName="acme" server={shown} />} />
        <Route path="*" element={<Location />} />
      </Routes>
    </MemoryRouter>,
  );
const createButton = () => screen.getByRole("button", { name: "Create MCP proxy" });

beforeEach(() => {
  vi.clearAllMocks();
  hoisted.canWrite = true;
  hoisted.list = {
    data: { list: [{ id: "other-proxy", mcpServer: "other" }] },
    isLoading: false,
    error: null,
  };
  hoisted.proxy = { data: proxy, isLoading: false, error: null };
  hoisted.refetch.mockImplementation(async () => ({ data: hoisted.proxy.data, error: null }));
  hoisted.gateways = {
    data: { gateways: [gateway("gw-a"), gateway("gw-b")] },
    isLoading: false,
    error: null,
  };
  hoisted.create.mutateAsync.mockResolvedValue({});
  hoisted.update.mutateAsync.mockResolvedValue({});
});

describe("MCPServerProxyTab", () => {
  it("creates the proxy on the picked gateway, then shows it before the list has it", async () => {
    renderTab();
    expect(createButton()).toBeDisabled();

    fireEvent.click(screen.getByRole("checkbox", { name: "GW-B" }));
    fireEvent.click(createButton());

    expect(await screen.findByText("Orders proxy")).toBeInTheDocument();
    expect(hoisted.create.mutateAsync).toHaveBeenCalledWith({
      params: { orgName: "acme" },
      body: expect.objectContaining({
        id: "orders",
        version: "1.2.0",
        mcpServer: "orders",
        endpoints: [expect.objectContaining({ gateways: ["gw-b"] })],
      }),
    });
    expect(hoisted.getProxy).toHaveBeenCalledWith(
      { orgName: "acme", proxyId: "orders" },
      { watchPlacement: true },
    );
    expect(screen.queryByRole("button", { name: "Create MCP proxy" })).not.toBeInTheDocument();
  });

  it("selects a lone gateway, self-hosted or not, and says it deploys there", async () => {
    hoisted.gateways.data = { gateways: [{ ...gateway("gw-a"), hosting: "SELF_HOSTED" }] };
    renderTab();
    expect(screen.getByRole("alert")).toHaveTextContent("will be deployed to GW-A");
    fireEvent.click(createButton());
    await waitFor(() =>
      expect(hoisted.create.mutateAsync.mock.calls[0][0].body.endpoints[0].gateways).toEqual([
        "gw-a",
      ]),
    );
  });

  it("stays on the form when creating fails", async () => {
    hoisted.create.mutateAsync.mockRejectedValue(new Error("no"));
    renderTab();
    fireEvent.click(screen.getByRole("checkbox", { name: "GW-A" }));
    fireEvent.click(createButton());
    await waitFor(() => expect(hoisted.create.mutateAsync).toHaveBeenCalled());
    expect(createButton()).toBeEnabled();
  });

  it("shows the server's proxy, opens its page and deploys it", async () => {
    hoisted.list.data = { list: [{ id: "orders-proxy", mcpServer: "orders" }] };
    renderTab();
    expect(screen.getByLabelText("Upstream MCP URL")).toHaveValue("https://mcp.example.com/mcp");
    expect(screen.queryByText("Context")).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Deploy to GW-A" }));
    await waitFor(() =>
      expect(hoisted.update.mutateAsync).toHaveBeenCalledWith({
        params: { orgName: "acme", proxyId: "orders-proxy" },
        body: { ...proxy, endpoints: [{ id: "endpoint-1", gateways: ["gw-a"] }] },
      }),
    );

    fireEvent.click(screen.getByRole("button", { name: "View MCP proxy" }));
    expect(screen.getByText("at /org/acme/mcp-proxies/view/orders-proxy")).toBeInTheDocument();
  });

  const deployOnGatewayA = () => {
    hoisted.list.data = { list: [{ id: "orders-proxy", mcpServer: "orders" }] };
    renderTab();
    fireEvent.click(screen.getByRole("button", { name: "Deploy to GW-A" }));
  };

  it("changes the gateways as they are on the server, not as first shown", async () => {
    const description = "changed meanwhile";
    hoisted.refetch.mockResolvedValue({
      data: { ...proxy, description, endpoints: [{ id: "endpoint-1", gateways: ["gw-late"] }] },
      error: null,
    });
    deployOnGatewayA();
    await waitFor(() => expect(hoisted.update.mutateAsync).toHaveBeenCalled());
    expect(hoisted.update.mutateAsync.mock.calls[0][0].body).toMatchObject({
      description,
      endpoints: [{ id: "endpoint-1", gateways: ["gw-late", "gw-a"] }],
    });
  });

  it("saves nothing when the proxy can't be read again", async () => {
    hoisted.refetch.mockResolvedValue({ data: proxy, error: new Error("offline") });
    deployOnGatewayA();
    expect(await screen.findByText(/Could not refresh the MCP proxy/)).toBeInTheDocument();
    expect(hoisted.update.mutateAsync).not.toHaveBeenCalled();
  });

  it("creates a project server's proxy in the server's project", async () => {
    hoisted.projectList = { data: { list: [] }, isLoading: false, error: null };
    renderTab({ ...server, projectName: "web" });
    fireEvent.click(screen.getByRole("checkbox", { name: "GW-A" }));
    fireEvent.click(createButton());
    await waitFor(() => expect(hoisted.create.mutateAsync).toHaveBeenCalled());
    expect(hoisted.create.mutateAsync.mock.calls[0][0].body).toMatchObject({
      mcpServer: "orders",
      projectName: "web",
      context: "/orders-proxy-abcde",
    });
  });

  it("finds a project server's proxy in its project and opens it there", () => {
    hoisted.projectList = {
      data: { list: [{ id: "orders", mcpServer: "orders", projectName: "web" }] },
      isLoading: false,
      error: null,
    };
    renderTab({ ...server, projectName: "web" });
    fireEvent.click(screen.getByRole("button", { name: "View MCP proxy" }));
    expect(screen.getByText("at /org/acme/project/web/mcp-proxies/view/orders")).toBeInTheDocument();
  });

  it("offers no creation when the proxies can't be read", () => {
    hoisted.list = { data: undefined, isLoading: false, error: new Error("boom") };
    renderTab();
    expect(screen.getByRole("alert")).toHaveTextContent("boom");
    expect(screen.queryByRole("button", { name: "Create MCP proxy" })).not.toBeInTheDocument();
  });

  it("offers no creation to users who can't write proxies", () => {
    hoisted.canWrite = false;
    renderTab();
    expect(screen.getByText("No MCP proxy yet")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Create MCP proxy" })).not.toBeInTheDocument();
  });
});
