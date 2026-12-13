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

import { fireEvent, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const hoisted = vi.hoisted(() => ({
  server: { data: undefined as unknown, isLoading: false, error: null as unknown },
}));

vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: {},
  useTrack: () => ({ track: vi.fn() }),
  useGetMCPServer: () => hoisted.server,
}));

import { renderWithProviders } from "../__test__/renderWithProviders";
import { ViewMCPServer } from "./ViewMCPServer";

const renderPage = (access: Record<string, boolean> = {}) =>
  renderWithProviders(<ViewMCPServer />, {
    path: "/org/acme/mcp-servers/view/orders",
    route: "/org/:orgId/mcp-servers/view/:mcpServerId",
    access,
  });

beforeEach(() => {
  hoisted.server = {
    data: {
      id: "orders",
      name: "Orders",
      upstream: { url: "https://mcp.example.com/mcp", auth: { type: "api-key", header: "X-Key" } },
      tools: [{ name: "lookup_order" }],
    },
    isLoading: false,
    error: null,
  };
});

describe("ViewMCPServer", () => {
  it("shows the server and opens its edit page from the header", () => {
    renderPage();
    expect(screen.getByText("https://mcp.example.com/mcp")).toBeInTheDocument();
    expect(screen.getByText("lookup_order")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Edit MCP server" }));
    expect(screen.getByText("at /org/acme/mcp-servers/view/orders/edit")).toBeInTheDocument();
  });

  it("marks a managed server in its header", () => {
    hoisted.server = {
      ...hoisted.server,
      data: { ...(hoisted.server.data as object), managed: {
        manager: "ai-gateway",
        managerDisplayName: "AI Gateway",
        managerActive: true,
        sourceLabel: "prod-eu",
        editableFields: ["description"],
      } },
    };
    renderPage();
    expect(screen.getByText("Managed by AI Gateway · prod-eu")).toBeInTheDocument();
  });

  it("offers no edit to users who may not update servers", () => {
    renderPage({ mcp_server_update: false });
    expect(screen.queryByRole("button", { name: "Edit MCP server" })).not.toBeInTheDocument();
  });
});
