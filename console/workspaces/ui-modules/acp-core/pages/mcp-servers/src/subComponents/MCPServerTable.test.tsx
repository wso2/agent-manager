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

import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const hoisted = vi.hoisted(() => ({
  list: { data: undefined as unknown, isLoading: false, error: null as unknown },
  deleteServer: vi.fn(),
}));

vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: {},
  useTrack: () => ({ track: vi.fn() }),
  useListScopedMCPServers: () => hoisted.list,
  useListAllProjects: () => ({
    data: { list: [{ metadata: { name: "web" }, spec: { displayName: "Web shop" } }] },
  }),
  useDeleteMCPServer: () => ({ mutate: hoisted.deleteServer }),
}));

import { renderWithProviders } from "../__test__/renderWithProviders";
import { MCPServerTable } from "./MCPServerTable";

const server = (id: string, name: string) => ({
  id,
  name,
  upstream: { url: `https://${id}.example.com/mcp` },
  createdAt: new Date().toISOString(),
});

const managed = {
  manager: "ai-gateway",
  managerDisplayName: "AI Gateway",
  managerActive: true,
  sourceLabel: "prod-eu",
  editableFields: ["description"],
};

const renderInProject = () =>
  renderWithProviders(<MCPServerTable createAction={null} />, {
    path: "/org/acme/project/web/mcp-servers",
    route: "/org/:orgId/project/:projectId/mcp-servers",
  });

const renderTable = (access: Record<string, boolean> = {}) =>
  renderWithProviders(<MCPServerTable createAction={null} />, {
    path: "/org/acme/mcp-servers",
    route: "/org/:orgId/mcp-servers",
    access,
  });

const row = (name: string) => screen.getByText(name).closest("tr") as HTMLElement;

beforeEach(() => {
  vi.clearAllMocks();
  hoisted.list = {
    data: { servers: [{ ...server("orders", "Orders"), managed }, server("weather", "Weather")], total: 2 },
    isLoading: false,
    error: null,
  };
});

describe("MCPServerTable", () => {
  it("marks a managed server and keeps it from being deleted, without Detach", () => {
    renderTable();
    expect(within(row("Orders")).getByText("Gateway import")).toBeInTheDocument();
    expect(within(row("Weather")).queryByText("Gateway import")).not.toBeInTheDocument();
    expect(within(row("Orders")).getByRole("button", { name: "Delete" })).toBeDisabled();
    expect(within(row("Weather")).getByRole("button", { name: "Delete" })).toBeEnabled();
    expect(within(row("Orders")).queryByRole("button", { name: "Detach" })).not.toBeInTheDocument();
  });

  it("deletes a server it does not manage after confirmation", async () => {
    renderTable();
    fireEvent.click(within(row("Weather")).getByRole("button", { name: "Delete" }));
    const dialog = await screen.findByRole("dialog");
    expect(dialog).toHaveTextContent("Its MCP proxy, if it has one, is deleted with it.");
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
    await waitFor(() =>
      expect(hoisted.deleteServer).toHaveBeenCalledWith({ orgName: "acme", mcpServerId: "weather" }),
    );
  });

  it("filters servers by name or URL", () => {
    renderTable();
    fireEvent.change(screen.getByPlaceholderText("Search MCP servers"), { target: { value: "weather.example" } });
    expect(screen.queryByText("Orders")).not.toBeInTheDocument();
    expect(screen.getByText("Weather")).toBeInTheDocument();
  });

  it("shows the project each server is from, and finds servers by it", () => {
    hoisted.list.data = {
      servers: [server("orders", "Orders"), { ...server("cart", "Cart"), projectName: "web" }],
      total: 2,
    };
    renderTable();
    expect(screen.getByRole("columnheader", { name: "Project" })).toBeInTheDocument();
    expect(within(row("Cart")).getByText("Web shop")).toBeInTheDocument();
    expect(row("Orders")).not.toHaveTextContent("Organization");

    fireEvent.change(screen.getByPlaceholderText("Search MCP servers"), { target: { value: "web shop" } });
    expect(screen.getByText("Cart")).toBeInTheDocument();
    expect(screen.queryByText("Orders")).not.toBeInTheDocument();
  });

  it("warns that deleting an organization server from a project affects every project", async () => {
    renderInProject();
    fireEvent.click(within(row("Weather")).getByRole("button", { name: "Delete" }));
    expect(await screen.findByRole("dialog")).toHaveTextContent("every project loses it");
  });

  it("opens a server's page when its row is clicked", () => {
    renderTable();
    fireEvent.click(screen.getByText("Weather"));
    expect(screen.getByText(/at \/org\/acme\/mcp-servers\/view\/weather/)).toBeInTheDocument();
  });

  it("opens a project's server in its project from the organization's list", () => {
    hoisted.list.data = { servers: [{ ...server("cart", "Cart"), projectName: "web" }], total: 1 };
    renderTable();
    fireEvent.click(screen.getByText("Cart"));
    expect(screen.getByText("at /org/acme/project/web/mcp-servers/view/cart")).toBeInTheDocument();
  });

  it("opens an organization server at organization level from a project's list", () => {
    renderInProject();
    fireEvent.click(screen.getByText("Weather"));
    expect(screen.getByText("at /org/acme/mcp-servers/view/weather")).toBeInTheDocument();
  });
});
