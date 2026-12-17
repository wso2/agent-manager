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

import { fireEvent, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const hoisted = vi.hoisted(() => ({
  server: { data: undefined as unknown, isLoading: false, error: null as unknown },
  update: { mutateAsync: vi.fn(), isPending: false },
  remove: { mutate: vi.fn() },
  fetchInfo: { mutateAsync: vi.fn(), isPending: false },
  runtimeConfig: { data: { modules: ["ai-gateway"] } as { modules?: string[] } },
  proxies: [] as { id: string; mcpServer: string }[],
}));

vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: {},
  useTrack: () => ({ track: vi.fn() }),
  useGetMCPServer: () => hoisted.server,
  useUpdateMCPServer: () => hoisted.update,
  useDeleteMCPServer: () => hoisted.remove,
  useFetchMCPServerInfo: () => hoisted.fetchInfo,
  useRuntimeConfig: () => hoisted.runtimeConfig,
  useListAllMCPProxies: () => ({ data: { list: hoisted.proxies }, isLoading: false }),
}));

import { renderWithProviders } from "../__test__/renderWithProviders";
import { ViewMCPServer } from "./ViewMCPServer";

const renderPage = (access: Record<string, boolean> = {}) =>
  renderWithProviders(<ViewMCPServer />, {
    path: "/org/acme/mcp-servers/view/orders",
    route: "/org/:orgId/mcp-servers/view/:mcpServerId",
    access,
  });

const server = {
  id: "orders",
  name: "Orders",
  upstream: { url: "https://mcp.example.com/mcp", auth: { type: "api-key", header: "X-Key" } },
  tools: [{ name: "lookup_order", description: "Finds an order" }],
  serverInfo: { name: "orders", version: "v1.0.0" },
  mcpSpecVersions: ["2025-06-18"],
};

const managed = {
  manager: "ai-gateway",
  managerDisplayName: "AI Gateway",
  managerActive: true,
  sourceLabel: "prod-eu",
  editableFields: ["description"],
};

beforeEach(() => {
  vi.clearAllMocks();
  hoisted.proxies = [];
  hoisted.server = { data: server, isLoading: false, error: null };
  hoisted.update.mutateAsync.mockResolvedValue(server);
  hoisted.runtimeConfig = { data: { modules: ["ai-gateway"] } };
});

describe("ViewMCPServer", () => {
  it("shows the server's details and capabilities, with no deploy action", () => {
    renderPage();
    expect(screen.getByText("Orders")).toBeInTheDocument();
    expect(screen.getByText("v1.0.0")).toBeInTheDocument();
    expect(screen.getByText("lookup_order")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /deploy/i })).not.toBeInTheDocument();
  });

  it("saves a backend connection change from the unsaved-changes bar", async () => {
    renderPage();
    fireEvent.click(screen.getByRole("tab", { name: "Backend connection" }));
    expect(screen.getByLabelText("MCP server URL")).toHaveValue("https://mcp.example.com/mcp");
    expect(screen.queryByText(/unsaved change/)).not.toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("Authentication header"), {
      target: { value: "Authorization" },
    });
    expect(screen.getByText("1 unsaved change")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(hoisted.update.mutateAsync).toHaveBeenCalled());
    expect(hoisted.update.mutateAsync.mock.calls[0][0].body.upstream.auth.header).toBe(
      "Authorization",
    );
  });

  it("discards changes and needs the server info refetched for a new URL", () => {
    renderPage();
    fireEvent.click(screen.getByRole("tab", { name: "Backend connection" }));
    fireEvent.change(screen.getByLabelText("MCP server URL"), {
      target: { value: "https://other.example.com/mcp" },
    });
    expect(screen.getByText("Refetch the server info to save the new URL")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save changes" })).toBeDisabled();

    fireEvent.click(screen.getByRole("button", { name: "Discard" }));
    expect(screen.getByLabelText("MCP server URL")).toHaveValue("https://mcp.example.com/mcp");
    expect(screen.queryByRole("button", { name: "Save changes" })).not.toBeInTheDocument();
  });

  it("ignores a refetch that returns after Discard", async () => {
    let resolveFetch: (v: unknown) => void = () => {};
    hoisted.fetchInfo.mutateAsync.mockReturnValue(new Promise((r) => (resolveFetch = r)));
    renderPage({ mcp_server_create: true });
    fireEvent.click(screen.getByRole("tab", { name: "Backend connection" }));
    fireEvent.change(screen.getByLabelText("Authentication header"), {
      target: { value: "Authorization" },
    });
    fireEvent.change(screen.getByLabelText("Value"), { target: { value: "secret" } });
    fireEvent.click(screen.getByRole("button", { name: "Refetch server info" }));
    fireEvent.click(screen.getByRole("button", { name: "Discard" }));

    resolveFetch({ tools: [{ name: "late_tool" }], supportedVersions: ["2025-06-18"] });
    await waitFor(() => expect(hoisted.fetchInfo.mutateAsync).toHaveBeenCalled());
    await new Promise((r) => setTimeout(r, 0));
    expect(screen.queryByText("Server info refetched. Save the changes to keep it.")).toBeNull();
    expect(screen.queryByRole("button", { name: "Save changes" })).not.toBeInTheDocument();
  });

  it("drops fetched server info when the credential changes", async () => {
    hoisted.fetchInfo.mutateAsync.mockResolvedValue({ tools: [], supportedVersions: [] });
    renderPage({ mcp_server_create: true });
    fireEvent.click(screen.getByRole("tab", { name: "Backend connection" }));
    fireEvent.change(screen.getByLabelText("Authentication header"), {
      target: { value: "Authorization" },
    });
    fireEvent.change(screen.getByLabelText("Value"), { target: { value: "one" } });
    fireEvent.click(screen.getByRole("button", { name: "Refetch server info" }));
    expect(
      await screen.findByText("Server info refetched. Save the changes to keep it."),
    ).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Value"), { target: { value: "two" } });
    expect(screen.queryByText("Server info refetched. Save the changes to keep it.")).toBeNull();
  });

  it("follows a refreshed server in fields the user hasn't edited", () => {
    const view = renderPage();
    fireEvent.click(screen.getByRole("tab", { name: "Backend connection" }));
    hoisted.server = {
      ...hoisted.server,
      data: { ...server, upstream: { ...server.upstream, url: "https://moved.example.com/mcp" } },
    };
    view.rerenderWith(<ViewMCPServer />);
    expect(screen.getByLabelText("MCP server URL")).toHaveValue("https://moved.example.com/mcp");
    expect(screen.queryByText(/unsaved change/)).not.toBeInTheDocument();
  });

  it("marks a managed server and locks its connection", () => {
    hoisted.server = { ...hoisted.server, data: { ...server, managed } };
    renderPage();
    expect(screen.getByText("Gateway import")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Delete MCP server" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Backend connection" }));
    expect(screen.getByLabelText("MCP server URL")).toBeDisabled();
    expect(screen.queryByRole("button", { name: /Refetch/ })).not.toBeInTheDocument();
  });

  it("opens the MCP proxy create page with this server preselected", () => {
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "Create MCP proxy" }));
    expect(
      screen.getByText("at /org/acme/mcp-proxies/add?mcpServer=orders"),
    ).toBeInTheDocument();
  });

  it("opens the server's proxy instead of offering to create one", () => {
    hoisted.proxies = [
      { id: "orders-proxy", mcpServer: "orders" },
      { id: "other-proxy", mcpServer: "other" },
    ];
    renderPage();
    expect(screen.queryByRole("button", { name: "Create MCP proxy" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "View MCP proxy" }));
    expect(screen.getByText("at /org/acme/mcp-proxies/view/orders-proxy")).toBeInTheDocument();
  });

  it("opens the proxies list when the server has several proxies", () => {
    hoisted.proxies = [
      { id: "orders-a", mcpServer: "orders" },
      { id: "orders-b", mcpServer: "orders" },
    ];
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "View MCP proxies" }));
    expect(screen.getByText("at /org/acme/mcp-proxies")).toBeInTheDocument();
  });

  it("offers no proxy creation while the AI Gateway module is off", () => {
    hoisted.runtimeConfig = { data: { modules: [] } };
    renderPage();
    expect(screen.queryByRole("button", { name: "Create MCP proxy" })).not.toBeInTheDocument();
  });

  it("opens the edit page from the header", () => {
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "Edit details" }));
    expect(screen.getByText("at /org/acme/mcp-servers/view/orders/edit")).toBeInTheDocument();
  });

  it("offers no editing or deleting to users without access", () => {
    renderPage({ mcp_server_update: false, mcp_server_write: false });
    expect(screen.queryByRole("button", { name: "Edit details" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Delete MCP server" })).not.toBeInTheDocument();
  });
});
