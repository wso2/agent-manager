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
}));

vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: {},
  useTrack: () => ({ track: vi.fn() }),
  useGetMCPServer: () => hoisted.server,
  useUpdateMCPServer: () => hoisted.update,
}));

import { renderWithProviders } from "../__test__/renderWithProviders";
import { EditMCPServer } from "./EditMCPServer";

const server = {
  id: "orders",
  name: "Orders",
  description: "order tools",
  upstream: { url: "https://mcp.example.com/mcp" },
  tools: [{ name: "lookup_order" }],
  serverInfo: { name: "orders", version: "v1.0.0" },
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
});

describe("EditMCPServer", () => {
  it("saves the name, version and description, then returns to the server", async () => {
    renderPage();
    expect(screen.getByLabelText("Version")).toHaveValue("v1.0.0");
    expect(screen.getByRole("button", { name: "Save changes" })).toBeDisabled();

    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Orders API" } });
    fireEvent.change(screen.getByLabelText("Version"), { target: { value: "v2.0.0" } });
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));

    await waitFor(() => expect(hoisted.update.mutateAsync).toHaveBeenCalled());
    const { body } = hoisted.update.mutateAsync.mock.calls[0][0];
    expect(body.name).toBe("Orders API");
    expect(body.description).toBe("order tools");
    expect(body.serverInfo).toEqual({ name: "orders", version: "v2.0.0" });
    expect(body.upstream).toEqual(server.upstream);
    expect(await screen.findByText("at /org/acme/mcp-servers/view/orders")).toBeInTheDocument();
  });

  it("keeps a project server's project, which the API refuses to change", async () => {
    hoisted.server = { ...hoisted.server, data: { ...server, projectName: "web" } };
    renderWithProviders(<EditMCPServer />, {
      path: "/org/acme/project/web/mcp-servers/view/orders/edit",
      route: "/org/:orgId/project/:projectId/mcp-servers/view/:mcpServerId/edit",
    });
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Orders API" } });
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(hoisted.update.mutateAsync).toHaveBeenCalled());
    expect(hoisted.update.mutateAsync.mock.calls[0][0].body.projectName).toBe("web");
    expect(
      await screen.findByText("at /org/acme/project/web/mcp-servers/view/orders"),
    ).toBeInTheDocument();
  });

  it("needs a name", () => {
    renderPage();
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "" } });
    fireEvent.blur(screen.getByLabelText("Name"));
    expect(screen.getByText("Enter a name")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save changes" })).toBeDisabled();
  });

  it("cancels back to the server without saving", async () => {
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(await screen.findByText("at /org/acme/mcp-servers/view/orders")).toBeInTheDocument();
    expect(hoisted.update.mutateAsync).not.toHaveBeenCalled();
  });

  it("lets only the description of a managed server change", () => {
    hoisted.server = {
      ...hoisted.server,
      data: {
        ...server,
        managed: {
          manager: "ai-gateway",
          managerDisplayName: "AI Gateway",
          managerActive: true,
          sourceLabel: "prod-eu",
          editableFields: ["description"],
        },
      },
    };
    renderPage();
    expect(screen.getByLabelText("Name")).toBeDisabled();
    expect(screen.getByLabelText("Version")).toBeDisabled();
    expect(screen.getByLabelText("Description (optional)")).toBeEnabled();
  });

  it("sends users who may not update servers back to the server", () => {
    renderPage({ mcp_server_update: false });
    expect(screen.getByText("at /org/acme/mcp-servers/view/orders")).toBeInTheDocument();
  });
});
