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

const REDACTED = "***REDACTED***";

const hoisted = vi.hoisted(() => ({
  server: { data: undefined as unknown, isLoading: false, error: null as unknown },
  fetchInfo: { mutateAsync: vi.fn(), isPending: false },
  update: { mutateAsync: vi.fn(), isPending: false },
}));

vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: {},
  useTrack: () => ({ track: vi.fn() }),
  useGetMCPServer: () => hoisted.server,
  useFetchMCPServerInfo: () => hoisted.fetchInfo,
  useUpdateMCPServer: () => hoisted.update,
}));

import { renderWithProviders } from "../__test__/renderWithProviders";
import { EditMCPServer } from "./EditMCPServer";

const server = {
  id: "orders",
  name: "Orders",
  description: "order tools",
  upstream: {
    url: "https://mcp.example.com/mcp",
    auth: { type: "api-key", header: "X-API-Key", value: REDACTED },
  },
  mcpSpecVersions: ["2025-06-18"],
  tools: [{ name: "lookup_order" }],
  prompts: [],
  resources: [],
  serverInfo: { name: "orders" },
};

const renderPage = (access: Record<string, boolean> = {}) =>
  renderWithProviders(<EditMCPServer />, {
    path: "/org/acme/mcp-servers/view/orders/edit",
    route: "/org/:orgId/mcp-servers/view/:mcpServerId/edit",
    access,
  });

beforeEach(() => {
  vi.clearAllMocks();
  hoisted.server = { data: server, isLoading: false, error: null };
  hoisted.update.mutateAsync.mockResolvedValue(server);
  hoisted.fetchInfo.mutateAsync.mockResolvedValue({
    serverInfo: { name: "orders", version: "2" },
    tools: [{ name: "lookup_order" }, { name: "cancel_order" }],
    prompts: [],
    resources: [],
    supportedVersions: ["2025-11-25"],
  });
});

describe("EditMCPServer", () => {
  it("keeps the stored credential by sending the redacted value back", async () => {
    renderPage();
    expect(screen.getByLabelText("Name")).toHaveValue("Orders");
    expect(screen.getByLabelText("URL")).toHaveValue("https://mcp.example.com/mcp");
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Orders API" } });
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));

    await waitFor(() => expect(hoisted.update.mutateAsync).toHaveBeenCalled());
    expect(hoisted.update.mutateAsync).toHaveBeenCalledWith({
      params: { orgName: "acme", mcpServerId: "orders" },
      body: {
        ...server,
        name: "Orders API",
        upstream: {
          url: "https://mcp.example.com/mcp",
          auth: { type: "api-key", header: "X-API-Key", value: REDACTED },
        },
      },
    });
    // Back on the server's own page.
    expect(await screen.findByText("at /org/acme/mcp-servers/view/orders")).toBeInTheDocument();
  });

  it("removes the credential with the header", async () => {
    renderPage();
    fireEvent.change(screen.getByLabelText("Header"), { target: { value: "" } });
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(hoisted.update.mutateAsync).toHaveBeenCalled());
    expect(hoisted.update.mutateAsync.mock.calls[0][0].body.upstream).toEqual({
      url: "https://mcp.example.com/mcp",
    });
  });

  it("re-fetches the tools with a re-entered credential and saves them", async () => {
    renderPage();
    fireEvent.change(screen.getByLabelText("Value"), { target: { value: "new-secret" } });
    fireEvent.click(screen.getByRole("button", { name: "Fetch tools again" }));
    expect(await screen.findByText("cancel_order")).toBeInTheDocument();
    expect(hoisted.fetchInfo.mutateAsync).toHaveBeenCalledWith(
      expect.objectContaining({
        params: { orgName: "acme" },
        body: {
          url: "https://mcp.example.com/mcp",
          auth: { type: "api-key", header: "X-API-Key", value: "new-secret" },
        },
      }),
    );

    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(hoisted.update.mutateAsync).toHaveBeenCalled());
    const body = hoisted.update.mutateAsync.mock.calls[0][0].body;
    expect(body.tools).toEqual([{ name: "lookup_order" }, { name: "cancel_order" }]);
    expect(body.mcpSpecVersions).toEqual(["2025-11-25"]);
    expect(body.upstream.auth.value).toBe("new-secret");
  });

  it("asks for the credential before fetching with a stored one", async () => {
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "Fetch tools again" }));
    expect(
      await screen.findByText("Enter the credential value again to fetch the tools."),
    ).toBeInTheDocument();
    expect(hoisted.fetchInfo.mutateAsync).not.toHaveBeenCalled();
  });

  it("asks for the tools again after the URL changes", () => {
    renderPage();
    fireEvent.change(screen.getByLabelText("URL"), { target: { value: "https://b.example.com/mcp" } });
    expect(screen.getByRole("button", { name: "Save changes" })).toBeDisabled();
  });

  it("sends users who may not update servers back to the server", () => {
    renderPage({ mcp_server_update: false });
    expect(screen.getByText("at /org/acme/mcp-servers/view/orders")).toBeInTheDocument();
  });

  it("lets a user who may update but not create servers save, but not fetch tools", async () => {
    // fetch-server-info needs mcp_server:create.
    renderPage({ mcp_server_create: false });
    expect(screen.getByRole("button", { name: "Fetch tools again" })).toBeDisabled();
    expect(
      screen.getByText("Fetching the tools needs the permission to create MCP servers."),
    ).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Description (optional)"), {
      target: { value: "all order tools" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(hoisted.update.mutateAsync).toHaveBeenCalled());
    expect(hoisted.update.mutateAsync.mock.calls[0][0].body.description).toBe("all order tools");
    expect(hoisted.fetchInfo.mutateAsync).not.toHaveBeenCalled();
  });
});
