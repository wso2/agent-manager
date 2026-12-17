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

import { screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const hoisted = vi.hoisted(() => ({
  list: { data: undefined as unknown, isLoading: false, error: null as unknown },
  projectList: { data: undefined as unknown, isLoading: false, error: null as unknown },
  listProject: vi.fn(),
}));

vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: {},
  useTrack: () => ({ track: vi.fn() }),
  useListMCPServers: () => hoisted.list,
  useListProjectMCPServers: (params: unknown) => {
    hoisted.listProject(params);
    return hoisted.projectList;
  },
  useDeleteMCPServer: () => ({ mutate: vi.fn() }),
  useDetachMCPServer: () => ({ mutate: vi.fn() }),
}));

import { renderWithProviders } from "./__test__/renderWithProviders";
import { MCPServersOrganization } from "./MCPServers.Organization";

const renderPage = (access: Record<string, boolean> = { mcp_server_write: true }) =>
  renderWithProviders(<MCPServersOrganization />, {
    path: "/org/acme/mcp-servers",
    route: "/org/:orgId/mcp-servers/*",
    access,
  });

beforeEach(() => {
  hoisted.list = { data: { servers: [], total: 0 }, isLoading: false, error: null };
});

describe("MCPServersOrganization with no servers", () => {
  it("shows the page-wide invitation instead of an empty table", () => {
    renderPage();
    expect(screen.getByText("Register tool servers once and share them with your agents."))
      .toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Register your first MCP server" })).toBeInTheDocument();
    expect(screen.getByTestId("mcp-server-animation")).toBeInTheDocument();
    expect(screen.queryByPlaceholderText("Search MCP servers")).not.toBeInTheDocument();
    expect(screen.getAllByRole("link", { name: "Register MCP server" })).toHaveLength(1);
  });

  it("opens the register page from the invitation", () => {
    renderPage();
    expect(screen.getByRole("link", { name: "Register MCP server" })).toHaveAttribute(
      "href",
      "/org/acme/mcp-servers/add",
    );
  });

  it("keeps the register button from users who cannot add servers", () => {
    renderPage({ mcp_server_write: false });
    expect(screen.getByRole("heading", { name: "Register your first MCP server" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Register MCP server" })).not.toBeInTheDocument();
  });
});

describe("MCPServersOrganization in a project", () => {
  const renderProjectPage = () =>
    renderWithProviders(<MCPServersOrganization />, {
      path: "/org/acme/project/web/mcp-servers",
      route: "/org/:orgId/project/:projectId/mcp-servers/*",
      access: { mcp_server_write: true },
    });

  it("lists the project's servers, not the organization's", () => {
    const item = (id: string, name: string) => ({ id, name, upstream: { url: "https://x" } });
    hoisted.list = { data: { servers: [item("o", "Org server")], total: 1 }, isLoading: false, error: null };
    hoisted.projectList = {
      data: { servers: [item("p", "Project server")], total: 1 }, isLoading: false, error: null,
    };
    renderProjectPage();
    expect(hoisted.listProject).toHaveBeenCalledWith({ orgName: "acme", projName: "web" });
    expect(screen.getByText("Project server")).toBeInTheDocument();
    expect(screen.queryByText("Org server")).not.toBeInTheDocument();
  });

  it("registers into the project from its empty state", () => {
    hoisted.projectList = { data: { servers: [], total: 0 }, isLoading: false, error: null };
    renderProjectPage();
    expect(screen.getByRole("link", { name: "Register MCP server" })).toHaveAttribute(
      "href",
      "/org/acme/project/web/mcp-servers/add",
    );
  });
});
