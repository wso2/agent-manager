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

import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

// These pages render real MUI forms, which can be slow on a busy CI runner.
vi.setConfig({ testTimeout: 30000 });


const hoisted = vi.hoisted(() => ({
  create: { mutateAsync: vi.fn(), isPending: false },
  servers: {
    data: {
      servers: [
        { id: "github", name: "GitHub Server", upstream: { url: "https://mcp.example.com/mcp" } },
      ],
      total: 1,
    },
  },
  environments: { data: [] as unknown[] },
  gateways: { data: { gateways: [] as unknown[] }, isLoading: false, error: null },
  pushSnackBar: vi.fn(),
  serverById: {} as Record<string, unknown>,
}));

vi.mock("@agent-management-platform/api-client", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useCreateMCPProxy: () => hoisted.create,
  useListEnvironments: () => hoisted.environments,
  useListMCPServers: () => hoisted.servers,
  useGetMCPServer: (params: { mcpServerId?: string }) => ({
    data: hoisted.serverById[params.mcpServerId ?? ""],
  }),
  useListGateways: () => hoisted.gateways,
}));
vi.mock("@agent-management-platform/feature-management", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useFeatureFlag: () => false,
}));
vi.mock("@agent-management-platform/views", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useSnackBar: () => ({ pushSnackBar: hoisted.pushSnackBar }),
}));
vi.mock("@agent-management-platform/shared-component", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useUnsavedChangesGuard: () => ({ allowNavigation: (fn: () => void) => fn() }),
}));

import { AddMCPProxyForm } from "./AddMCPProxyForm";

const Location = () => <div data-testid="location">{useLocation().pathname}</div>;

const onCancel = vi.fn();

const renderForm = (search = "") =>
  render(
    <MemoryRouter
      initialEntries={[`/org/acme/mcp-proxies/add${search}`]}
      future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
    >
      <Routes>
        <Route
          path="/org/:orgId/mcp-proxies/add"
          element={<AddMCPProxyForm onCancel={onCancel} />}
        />
        <Route path="*" element={<Location />} />
      </Routes>
    </MemoryRouter>,
  );

const chooseServer = (name: string) => {
  fireEvent.mouseDown(screen.getByRole("combobox"));
  fireEvent.click(within(screen.getByRole("listbox")).getByRole("option", { name }));
};

const addEndpoint = async () => {
  fireEvent.click(screen.getByRole("button", { name: "Add endpoint" }));
  const addButton = await screen.findByRole("button", { name: "Add endpoint" });
  await waitFor(() => expect(addButton).toBeEnabled(), { timeout: 8000 });
  fireEvent.click(addButton);
};

beforeEach(() => {
  onCancel.mockReset();
  hoisted.servers = {
    data: {
      servers: [
        { id: "github", name: "GitHub Server", upstream: { url: "https://mcp.example.com/mcp" } },
      ],
      total: 1,
    },
  };
  hoisted.create.mutateAsync.mockReset().mockResolvedValue({});
  hoisted.pushSnackBar.mockReset();
  hoisted.environments = {
    data: [{ id: "env-dev", name: "dev", displayName: "Development" }],
  };
  hoisted.gateways = {
    data: {
      gateways: [
        {
          uuid: "gw-dev",
          name: "dev-gw",
          displayName: "Dev Gateway",
          gatewayType: "EGRESS",
          environments: [{ id: "env-dev", name: "dev" }],
        },
      ],
    },
    isLoading: false,
    error: null,
  };
});

describe("AddMCPProxyForm", () => {
  it("keeps Create disabled until an endpoint is added and checks the version", () => {
    renderForm();

    expect(screen.getByText("No endpoints added yet.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Create" })).toBeDisabled();

    fireEvent.change(screen.getByLabelText("Version"), {
      target: { value: "v-one" },
    });
    expect(
      screen.getByText("Use a semantic version, e.g. 0.0.1"),
    ).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("Version"), { target: { value: "" } });
    expect(screen.getByText("Version is required")).toBeInTheDocument();
  });

  it("derives the handle and context from the name", () => {
    renderForm();

    fireEvent.change(screen.getByLabelText("Name"), {
      target: { value: "My Docs Server" },
    });

    expect(screen.getByLabelText("Handle")).toHaveValue("my-docs-server");
    expect(screen.getByLabelText("Context (optional)")).toHaveValue(
      "/default/my-docs-server",
    );
  });

  it("flags a handle that is too long", () => {
    renderForm();

    fireEvent.change(screen.getByLabelText("Name"), {
      target: { value: "a".repeat(101) },
    });

    expect(
      screen.getByText("Handle must be at most 100 characters (currently 101)."),
    ).toBeInTheDocument();
  });

  it("cancels through the onCancel callback", () => {
    renderForm();

    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));

    expect(onCancel).toHaveBeenCalledTimes(1);
  });

  it("creates a proxy that fronts the chosen MCP server", async () => {
    renderForm();
    expect(screen.getByRole("button", { name: "Create" })).toBeDisabled();

    chooseServer("GitHub Server");
    // The proxy fields are seeded from the server, and its handle is the server's.
    expect(screen.getByLabelText("Name")).toHaveValue("GitHub Server");
    expect(screen.getByLabelText("Handle")).toHaveValue("github");
    expect(screen.queryByRole("button", { name: "Edit handle" })).not.toBeInTheDocument();

    await addEndpoint();
    // No URL, credential or tools on an endpoint: they are the server's.
    expect(screen.queryByLabelText("MCP Server Endpoint URL")).not.toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("Description (optional)"), {
      target: { value: "  Code tools  " },
    });
    fireEvent.click(screen.getByRole("button", { name: "Create" }));

    await waitFor(() => expect(hoisted.create.mutateAsync).toHaveBeenCalledTimes(1));
    expect(hoisted.create.mutateAsync).toHaveBeenCalledWith({
      params: { orgName: "acme" },
      body: {
        id: "github",
        name: "GitHub Server",
        version: "1.0.0",
        description: "Code tools",
        context: "/default/github-server",
        mcpServer: "github",
        endpoints: [
          {
            id: "endpoint-1",
            name: undefined,
            resilience: undefined,
            policies: undefined,
            security: {
              enabled: true,
              apiKey: { enabled: true, key: "X-API-Key", in: "header" },
            },
            gateways: ["dev-gw"],
          },
        ],
      },
    });
    expect(await screen.findByTestId("location")).toHaveTextContent("/org/acme/mcp-proxies");
  });

  it("keeps Create disabled until a server is chosen", async () => {
    renderForm();
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Docs" } });
    await addEndpoint();
    expect(screen.getByRole("button", { name: "Create" })).toBeDisabled();
    chooseServer("GitHub Server");
    expect(screen.getByRole("button", { name: "Create" })).toBeEnabled();
  });

  it("says when no MCP server is registered", () => {
    hoisted.servers = { data: { servers: [], total: 0 } };
    renderForm();
    expect(screen.getByText(/No MCP servers are registered yet/)).toBeInTheDocument();
  });

  it("removes an added endpoint", async () => {
    renderForm();
    await addEndpoint();

    fireEvent.click(await screen.findByRole("button", { name: "Remove endpoint" }));

    expect(screen.getByText("No endpoints added yet.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Create" })).toBeDisabled();
  });

  it("disables Add endpoint when no environment exists", () => {
    hoisted.environments = { data: [] };
    renderForm();

    expect(screen.getByRole("button", { name: "Add endpoint" })).toBeDisabled();
  });
});

describe("AddMCPProxyForm preselection", () => {
  it("selects the MCP server named in ?mcpServer= and fills its name and context", async () => {
    renderForm("?mcpServer=github");
    expect(await screen.findByText("GitHub Server")).toBeInTheDocument();
    expect(screen.getByDisplayValue("GitHub Server")).toBeInTheDocument();
    expect(screen.getByDisplayValue("/default/github-server")).toBeInTheDocument();
  });

  it("selects a requested server that isn't in the first list page", async () => {
    hoisted.serverById = {
      "far-away": { id: "far-away", name: "Far Away", upstream: { url: "https://far.example/mcp" } },
    };
    renderForm("?mcpServer=far-away");
    expect(await screen.findByDisplayValue("Far Away")).toBeInTheDocument();
    hoisted.serverById = {};
  });

  it("keeps a name typed before the server list arrives", () => {
    const list = hoisted.servers.data;
    hoisted.servers.data = { servers: [], total: 0 };
    const view = renderForm("?mcpServer=github");
    fireEvent.change(screen.getByPlaceholderText("e.g. GitHub MCP Proxy"), {
      target: { value: "Custom" },
    });
    hoisted.servers.data = list;
    view.rerender(
      <MemoryRouter
        initialEntries={["/org/acme/mcp-proxies/add?mcpServer=github"]}
        future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
      >
        <Routes>
          <Route
            path="/org/:orgId/mcp-proxies/add"
            element={<AddMCPProxyForm onCancel={onCancel} />}
          />
        </Routes>
      </MemoryRouter>,
    );
    expect(screen.getByDisplayValue("Custom")).toBeInTheDocument();
    expect(screen.queryByDisplayValue("GitHub Server")).not.toBeInTheDocument();
  });

  it("keeps a server picked by hand before the requested one loads", () => {
    hoisted.servers.data = {
      servers: [
        { id: "github", name: "GitHub Server", upstream: { url: "https://mcp.example.com/mcp" } },
      ],
      total: 1,
    };
    const view = renderForm("?mcpServer=far-away");
    chooseServer("GitHub Server");
    hoisted.serverById = {
      "far-away": { id: "far-away", name: "Far Away", upstream: { url: "https://far.example/mcp" } },
    };
    view.rerender(
      <MemoryRouter
        initialEntries={["/org/acme/mcp-proxies/add?mcpServer=far-away"]}
        future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
      >
        <Routes>
          <Route
            path="/org/:orgId/mcp-proxies/add"
            element={<AddMCPProxyForm onCancel={onCancel} />}
          />
        </Routes>
      </MemoryRouter>,
    );
    expect(screen.getByRole("combobox")).toHaveTextContent("GitHub Server");
    hoisted.serverById = {};
  });

  it("leaves the selector empty for an unknown server", () => {
    renderForm("?mcpServer=missing");
    expect(screen.getByText("Select a registered MCP server")).toBeInTheDocument();
  });
});
