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

// These pages render real MUI forms, which can be slow on a busy CI runner.
vi.setConfig({ testTimeout: 30000 });


const hoisted = vi.hoisted(() => ({
  proxy: {
    data: undefined as unknown,
    isLoading: false,
    error: null as unknown,
    refetch: vi.fn(),
  },
  environments: { data: [] as unknown[], isLoading: false },
  update: {
    mutateAsync: vi.fn(),
    isPending: false,
    error: null as unknown,
  },
  gateways: { data: { gateways: [] as unknown[] }, isLoading: false, error: null },
}));

vi.mock("@agent-management-platform/api-client", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useGetMCPProxy: () => hoisted.proxy,
  useListEnvironments: () => hoisted.environments,
  useUpdateMCPProxy: () => hoisted.update,
  useListGateways: () => hoisted.gateways,
}));
vi.mock("@agent-management-platform/feature-management", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useFeatureFlag: () => false,
}));
vi.mock("@agent-management-platform/views", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useSnackBar: () => ({ pushSnackBar: vi.fn() }),
}));
vi.mock("@agent-management-platform/shared-component", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useUnsavedChangesGuard: () => ({ allowNavigation: (fn: () => void) => fn() }),
}));

import { EditMCPProxy } from "./EditMCPProxy";

const Location = () => <div data-testid="location">{useLocation().pathname}</div>;

const renderPage = () =>
  render(
    <MemoryRouter
      initialEntries={["/org/acme/mcp-proxies/view/github/edit"]}
      future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
    >
      <Routes>
        <Route
          path="/org/:orgId/mcp-proxies/view/:proxyId/edit"
          element={<EditMCPProxy />}
        />
        <Route path="*" element={<Location />} />
      </Routes>
    </MemoryRouter>,
  );

const aclPolicy = {
  name: "mcp-acl-list",
  version: "v1",
  params: { tools: { mode: "deny", exceptions: ["search"] } },
};

const proxy = {
  id: "github",
  name: "GitHub",
  version: "1.0.0",
  context: "/default/github",
  description: "Code tools",
  mcpServer: "github",
  endpoints: [
    {
      id: "primary",
      name: "Primary",
      upstream: {
        main: {
          url: "https://mcp.example.com/mcp",
          auth: { type: "api-key", header: "Authorization" },
        },
      },
      capabilities: { tools: [{ name: "search" }], resources: [], prompts: [] },
      policies: [aclPolicy],
      security: { enabled: true, identity: { enabled: true } },
      gateways: ["dev-gw"],
      environments: [{ environmentUuid: "env-dev", gatewayId: "gw-dev" }],
    },
  ],
};

beforeEach(() => {
  hoisted.proxy = {
    data: proxy,
    isLoading: false,
    error: null,
    refetch: vi.fn(),
  };
  hoisted.environments = {
    data: [
      { id: "env-dev", name: "dev", displayName: "Development" },
      { id: "env-prod", name: "prod", displayName: "Production" },
    ],
    isLoading: false,
  };
  hoisted.update = {
    mutateAsync: vi.fn().mockResolvedValue({}),
    isPending: false,
    error: null,
  };
  hoisted.gateways = {
    data: {
      gateways: [
        {
          uuid: "gw-dev",
          name: "dev-gw",
          gatewayType: "EGRESS",
          environments: [{ id: "env-dev", name: "dev" }],
        },
        {
          uuid: "gw-prod",
          name: "prod-gw",
          gatewayType: "EGRESS",
          environments: [{ id: "env-prod", name: "prod" }],
        },
      ],
    },
    isLoading: false,
    error: null,
  };
});

describe("EditMCPProxy", () => {
  it("shows a load error with retry when the proxy cannot be loaded", () => {
    hoisted.proxy = {
      data: undefined,
      isLoading: false,
      error: new Error("proxy not found"),
      refetch: vi.fn(),
    };
    renderPage();

    expect(screen.getByText("Couldn't load this MCP proxy")).toBeInTheDocument();
    expect(screen.getByText("proxy not found")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(hoisted.proxy.refetch).toHaveBeenCalled();
  });

  it("shows no form while loading", () => {
    hoisted.proxy = { ...hoisted.proxy, data: undefined, isLoading: true };
    renderPage();

    expect(screen.getByText("Edit MCP Proxy")).toBeInTheDocument();
    expect(screen.queryByLabelText("Name")).not.toBeInTheDocument();
  });

  it("prefills the form with the proxy and its endpoints", () => {
    renderPage();

    expect(screen.getByLabelText("Name")).toHaveValue("GitHub");
    expect(screen.getByLabelText("Handle")).toHaveValue("github");
    expect(screen.getByLabelText("Handle")).toBeDisabled();
    expect(screen.getByLabelText("Version")).toHaveValue("1.0.0");
    expect(screen.getByLabelText("Context (optional)")).toHaveValue("/default/github");
    expect(screen.getByText("Primary")).toBeInTheDocument();
    expect(screen.getByText("Development")).toBeInTheDocument();
    expect(screen.getByText("1 of 2 environments have an endpoint.")).toBeInTheDocument();
  });

  it("requires a name before saving", () => {
    renderPage();

    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "" } });

    expect(screen.getByText("Name is required")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
  });

  it("saves the edited fields, keeps the server it fronts and the endpoint's policies and security", async () => {
    renderPage();

    fireEvent.change(screen.getByLabelText("Name"), {
      target: { value: "  GitHub Tools  " },
    });
    fireEvent.change(screen.getByLabelText("Description (optional)"), {
      target: { value: "" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(hoisted.update.mutateAsync).toHaveBeenCalledTimes(1));
    const call = hoisted.update.mutateAsync.mock.calls[0][0];
    expect(call.params).toEqual({ orgName: "acme", proxyId: "github" });
    expect(call.body).toMatchObject({
      id: "github",
      name: "GitHub Tools",
      version: "1.0.0",
      context: "/default/github",
      description: undefined,
      mcpServer: "github",
    });
    expect(call.body.endpoints).toHaveLength(1);
    expect(call.body.endpoints[0]).toMatchObject({
      id: "primary",
      name: "Primary",
      policies: [aclPolicy],
      security: { enabled: true, identity: { enabled: true } },
      gateways: ["dev-gw"],
    });
    expect(await screen.findByTestId("location")).toHaveTextContent(
      "/org/acme/mcp-proxies/view/github",
    );
  });

  it("shows the update error", () => {
    hoisted.update = { ...hoisted.update, error: new Error("version conflict") };
    renderPage();

    expect(screen.getByText("version conflict")).toBeInTheDocument();
  });

  it("returns to the view page on cancel", () => {
    renderPage();

    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));

    expect(screen.getByTestId("location")).toHaveTextContent(
      "/org/acme/mcp-proxies/view/github",
    );
  });

  it("removes an endpoint from the saved proxy", async () => {
    renderPage();

    fireEvent.click(screen.getByRole("button", { name: "Remove endpoint" }));
    expect(screen.getByText("No endpoints configured yet.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(hoisted.update.mutateAsync).toHaveBeenCalledTimes(1));
    expect(hoisted.update.mutateAsync.mock.calls[0][0].body.endpoints).toEqual([]);
  });

  it("edits an endpoint in place", async () => {
    renderPage();

    fireEvent.click(screen.getByRole("button", { name: "Edit endpoint" }));

    // Page-level actions hide while the endpoint form is open.
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
    expect(screen.getByLabelText("Endpoint Name (optional)")).toHaveValue("Primary");
    expect(screen.queryByLabelText("MCP Server Endpoint URL")).not.toBeInTheDocument();
    // Nothing changed yet, so Update stays disabled.
    expect(screen.getByRole("button", { name: "Update endpoint" })).toBeDisabled();

    fireEvent.change(screen.getByLabelText("Endpoint Name (optional)"), {
      target: { value: "Main" },
    });
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "Update endpoint" })).toBeEnabled(),
    );
    fireEvent.click(screen.getByRole("button", { name: "Update endpoint" }));

    expect(await screen.findByText("Main")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(hoisted.update.mutateAsync).toHaveBeenCalledTimes(1));
    expect(hoisted.update.mutateAsync.mock.calls[0][0].body.endpoints[0]).toMatchObject({
      id: "primary",
      name: "Main",
    });
  });

  it("edits an endpoint whose gateway the form cannot show, keeping that gateway", async () => {
    // dev-gw is not in the organization's gateway list, so the form has no environment for it.
    hoisted.gateways = {
      ...hoisted.gateways,
      data: { gateways: [] },
    };
    renderPage();

    fireEvent.click(screen.getByRole("button", { name: "Edit endpoint" }));
    fireEvent.change(screen.getByLabelText("Endpoint Name (optional)"), {
      target: { value: "Main" },
    });
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "Update endpoint" })).toBeEnabled(),
    );
    fireEvent.click(screen.getByRole("button", { name: "Update endpoint" }));

    expect(await screen.findByText("Main")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(hoisted.update.mutateAsync).toHaveBeenCalledTimes(1));
    expect(hoisted.update.mutateAsync.mock.calls[0][0].body.endpoints[0]).toMatchObject({
      id: "primary",
      name: "Main",
      gateways: ["dev-gw"],
    });
  });
});

const managedByGateway = {
  manager: "ai-gateway",
  managerDisplayName: "AI Gateway",
  managerActive: true,
  sourceLabel: "gw-prod",
  editableFields: ["description"],
};

describe("EditMCPProxy of a managed proxy", () => {
  beforeEach(() => {
    hoisted.proxy = { ...hoisted.proxy, data: { ...proxy, managed: managedByGateway } };
  });

  it("enables only the description and locks the endpoints", () => {
    renderPage();

    expect(screen.getByLabelText("Description (optional)")).toBeEnabled();
    expect(screen.getByLabelText("Name")).toBeDisabled();
    expect(screen.getByLabelText("Handle")).toBeDisabled();
    expect(screen.getByLabelText("Version")).toBeDisabled();
    expect(screen.getByLabelText("Context (optional)")).toBeDisabled();
    expect(screen.getByRole("button", { name: "Edit endpoint" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Remove endpoint" })).toBeDisabled();
    // The proxy has its one endpoint, so no other can be added.
    expect(screen.queryByRole("button", { name: "Add endpoint" })).not.toBeInTheDocument();
  });

  it("says why", () => {
    renderPage();
    expect(screen.getByText(/^Managed by the gateway "gw-prod"\./)).toBeInTheDocument();
  });

  it("sends the whole document with the new description", async () => {
    renderPage();

    fireEvent.change(screen.getByLabelText("Description (optional)"), {
      target: { value: "New words" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(hoisted.update.mutateAsync).toHaveBeenCalledTimes(1));
    const call = hoisted.update.mutateAsync.mock.calls[0][0];
    expect(call.body).toMatchObject({
      id: "github",
      name: "GitHub",
      version: "1.0.0",
      context: "/default/github",
      description: "New words",
      mcpServer: "github",
    });
    expect(call.body.endpoints).toEqual(proxy.endpoints);
    expect(call.body.endpoints).toHaveLength(1);
    expect(call.body.endpoints[0]).toMatchObject({
      id: "primary",
      policies: [aclPolicy],
      gateways: ["dev-gw"],
    });
  });

  it("is unchanged without managed", () => {
    hoisted.proxy = { ...hoisted.proxy, data: proxy };
    renderPage();

    expect(screen.getByLabelText("Name")).toBeEnabled();
    expect(screen.getByRole("button", { name: "Edit endpoint" })).toBeEnabled();
    expect(screen.queryByText(/^Managed by/)).not.toBeInTheDocument();
  });
});
