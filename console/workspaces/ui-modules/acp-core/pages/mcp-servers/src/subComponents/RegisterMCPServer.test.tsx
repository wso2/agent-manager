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
  fetchInfo: { mutateAsync: vi.fn(), isPending: false, reset: vi.fn() },
  create: { mutateAsync: vi.fn(), isPending: false },
}));

vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: {},
  useTrack: () => ({ track: vi.fn() }),
  useFetchMCPServerInfo: () => hoisted.fetchInfo,
  useCreateMCPServer: () => hoisted.create,
}));

import { renderWithProviders } from "../__test__/renderWithProviders";
import { RegisterMCPServer } from "./RegisterMCPServer";

const renderPage = (access: Record<string, boolean> = {}) =>
  renderWithProviders(<RegisterMCPServer />, {
    path: "/org/acme/mcp-servers/add",
    route: "/org/:orgId/mcp-servers/add",
    access,
  });

const info = {
  serverInfo: { name: "orders", version: "1.2.0" },
  tools: [{ name: "lookup_order", description: "Finds an order" }],
  prompts: [],
  resources: [],
  supportedVersions: ["2025-11-25"],
};

beforeEach(() => {
  vi.clearAllMocks();
  hoisted.fetchInfo.mutateAsync.mockResolvedValue(info);
  hoisted.create.mutateAsync.mockResolvedValue({ id: "orders", name: "Orders" });
});

describe("RegisterMCPServer", () => {
  it("fetches the server's tools, then registers it with them", async () => {
    renderPage();
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Orders" } });
    fireEvent.change(screen.getByLabelText("URL"), { target: { value: " https://mcp.example.com/mcp " } });
    fireEvent.change(screen.getByLabelText("Header"), { target: { value: "X-API-Key" } });
    fireEvent.change(screen.getByLabelText("Value"), { target: { value: "secret" } });
    // Nothing to register until the tools are fetched.
    expect(screen.getByRole("button", { name: "Register" })).toBeDisabled();

    fireEvent.click(screen.getByRole("button", { name: "Fetch tools" }));
    expect(await screen.findByText("lookup_order")).toBeInTheDocument();
    expect(hoisted.fetchInfo.mutateAsync).toHaveBeenCalledWith(
      expect.objectContaining({
        params: { orgName: "acme" },
        body: {
          url: "https://mcp.example.com/mcp",
          auth: { type: "api-key", header: "X-API-Key", value: "secret" },
        },
      }),
    );

    fireEvent.click(screen.getByRole("button", { name: "Register" }));
    await waitFor(() => expect(hoisted.create.mutateAsync).toHaveBeenCalled());
    expect(hoisted.create.mutateAsync).toHaveBeenCalledWith({
      params: { orgName: "acme" },
      body: {
        id: "orders",
        name: "Orders",
        description: undefined,
        upstream: {
          url: "https://mcp.example.com/mcp",
          auth: { type: "api-key", header: "X-API-Key", value: "secret" },
        },
        mcpSpecVersions: ["2025-11-25"],
        tools: info.tools,
        prompts: [],
        resources: [],
        serverInfo: info.serverInfo,
      },
    });
    // The fetch came first.
    expect(hoisted.fetchInfo.mutateAsync.mock.invocationCallOrder[0]).toBeLessThan(
      hoisted.create.mutateAsync.mock.invocationCallOrder[0],
    );
    expect(await screen.findByText("at /org/acme/mcp-servers/view/orders")).toBeInTheDocument();
  });

  it("asks for the tools again after the URL changes", async () => {
    renderPage();
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Orders" } });
    fireEvent.change(screen.getByLabelText("URL"), { target: { value: "https://a.example.com/mcp" } });
    fireEvent.click(screen.getByRole("button", { name: "Fetch tools" }));
    await screen.findByText("lookup_order");
    fireEvent.change(screen.getByLabelText("URL"), { target: { value: "https://b.example.com/mcp" } });
    expect(screen.queryByText("lookup_order")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Register" })).toBeDisabled();
  });

  it("shows why the fetch failed", async () => {
    hoisted.fetchInfo.mutateAsync.mockRejectedValue({ message: "the MCP server refused the credential" });
    renderPage();
    fireEvent.change(screen.getByLabelText("URL"), { target: { value: "https://mcp.example.com/mcp" } });
    fireEvent.click(screen.getByRole("button", { name: "Fetch tools" }));
    expect(await screen.findByText("the MCP server refused the credential")).toBeInTheDocument();
    expect(hoisted.create.mutateAsync).not.toHaveBeenCalled();
  });

  it("sends users without write access back to the list", () => {
    renderPage({ mcp_server_create: false });
    expect(screen.getByText("at /org/acme/mcp-servers")).toBeInTheDocument();
  });
});
