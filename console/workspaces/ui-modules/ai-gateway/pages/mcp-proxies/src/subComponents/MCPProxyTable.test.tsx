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

import { fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";

vi.setConfig({ testTimeout: 30000 });

const hoisted = vi.hoisted(() => ({
  canWrite: true,
  list: { data: undefined as unknown, isLoading: false, error: null as unknown },
  deleteProxy: vi.fn(),
  addConfirmation: vi.fn(),
}));

vi.mock("@agent-management-platform/api-client", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useListScopedMCPProxies: () => hoisted.list,
  useListAllProjects: () => ({
    data: { list: [{ metadata: { name: "web" }, spec: { displayName: "Web shop" } }] },
  }),
  useDeleteMCPProxy: () => ({ mutate: hoisted.deleteProxy, isPending: false }),
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useResourceAccess: () => ({ canRead: true, canWrite: hoisted.canWrite }),
}));
vi.mock("@agent-management-platform/shared-component", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useConfirmationDialog: () => ({ addConfirmation: hoisted.addConfirmation }),
}));

import { MCPProxyTable } from "./MCPProxyTable";

const managed = {
  manager: "ai-gateway",
  managerDisplayName: "AI Gateway",
  managerActive: true,
  sourceLabel: "gw-prod",
  editableFields: ["description"],
};
const DEPLOYED_TIP = "Deployed on its gateway: remove it there first";

const proxy = (id: string, extra: Record<string, unknown> = {}) => ({
  id,
  name: id,
  version: "1.0.0",
  ...extra,
});

const Location = () => <div>{`at ${useLocation().pathname}`}</div>;

const renderTable = (path = "/org/acme/mcp-proxies") =>
  render(
    <ThemeProvider theme={createTheme()}>
      <MemoryRouter
        initialEntries={[path]}
        future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
      >
        <Routes>
          <Route path="/org/:orgId/mcp-proxies" element={<MCPProxyTable />} />
          <Route path="/org/:orgId/project/:projectId/mcp-proxies" element={<MCPProxyTable />} />
          <Route path="/org/:orgId/mcp-proxies/view/:proxyId" element={<><div>proxy opened</div><Location /></>} />
          <Route path="*" element={<Location />} />
        </Routes>
      </MemoryRouter>
    </ThemeProvider>,
  );

const row = (name: string) => screen.getByText(name).closest("tr, [role=row], div[class*=Row]") as HTMLElement;
const deleteOf = (name: string) => {
  const r = screen.getByText(name).closest("[class*=MuiTableRow], [role=row], tr") ?? document.body;
  return within(r as HTMLElement).getByRole("button", { name: "Delete" });
};

beforeEach(() => {
  hoisted.canWrite = true;
  hoisted.deleteProxy.mockReset();
  hoisted.list = {
    data: {
      list: [
        proxy("placed", { managed, gateways: ["gw-1"] }),
        proxy("unplaced", { managed, gateways: [] }),
        proxy("absent", { managed }),
        proxy("plain"),
      ],
    },
    isLoading: false,
    error: null,
  };
});

describe("MCPProxyTable of managed proxies", () => {
  it("marks each gateway import in the list", () => {
    renderTable();
    expect(within(row("placed")).getByText("Gateway import")).toBeInTheDocument();
    expect(within(row("plain")).queryByText("Gateway import")).not.toBeInTheDocument();
  });

  it("disables Delete with a tooltip while the gateway still runs the proxy", () => {
    renderTable();
    expect(deleteOf("placed")).toBeDisabled();
    expect(screen.getByLabelText(DEPLOYED_TIP)).toBeInTheDocument();
  });

  it("does not open the proxy when a disabled Delete is clicked", () => {
    renderTable();
    fireEvent.click(deleteOf("placed").parentElement as HTMLElement);
    expect(screen.queryByText("proxy opened")).not.toBeInTheDocument();
  });

  it("keeps Delete enabled when the proxy is placed nowhere, or has no placement list", () => {
    renderTable();
    expect(deleteOf("unplaced")).toBeEnabled();
    expect(deleteOf("absent")).toBeEnabled();
  });

  it("leaves an unmanaged row unchanged", () => {
    renderTable();
    expect(deleteOf("plain")).toBeEnabled();
    expect(screen.getAllByLabelText(DEPLOYED_TIP)).toHaveLength(1);
  });
});

describe("MCPProxyTable of a server's proxy", () => {
  it("disables Delete for a proxy that goes with its MCP server, and says why", () => {
    hoisted.list.data = {
      list: [
        proxy("github", { mcpServer: "github" }),
        proxy("from-url"),
        proxy("older-name", { mcpServer: "jira" }),
        proxy("imported", { mcpServer: "imported", managed, gateways: [] }),
      ],
    };
    renderTable();
    expect(deleteOf("github")).toBeDisabled();
    expect(
      screen.getAllByLabelText("Created from an MCP server: delete the MCP server to remove it"),
    ).toHaveLength(1);
    expect(deleteOf("from-url")).toBeEnabled();
    expect(deleteOf("older-name")).toBeEnabled();
    expect(deleteOf("imported")).toBeEnabled();
  });
});

describe("MCPProxyTable across projects", () => {
  beforeEach(() => {
    hoisted.addConfirmation.mockReset();
    hoisted.list.data = { list: [proxy("shared"), proxy("cart", { projectName: "web" })] };
  });

  it("shows the project each proxy is from, and finds proxies by it", () => {
    renderTable();
    expect(screen.getByRole("columnheader", { name: "Project" })).toBeInTheDocument();
    expect(within(row("cart")).getByText("Web shop")).toBeInTheDocument();
    expect(row("shared")).not.toHaveTextContent("Organization");

    fireEvent.change(screen.getByPlaceholderText("Search MCP proxies"), { target: { value: "web shop" } });
    expect(screen.getByText("cart")).toBeInTheDocument();
    expect(screen.queryByText("shared")).not.toBeInTheDocument();
  });

  it("opens each proxy where it lives, whichever page lists it", () => {
    const { unmount } = renderTable();
    fireEvent.click(screen.getByText("cart"));
    expect(screen.getByText("at /org/acme/project/web/mcp-proxies/view/cart")).toBeInTheDocument();
    unmount();

    renderTable("/org/acme/project/web/mcp-proxies");
    fireEvent.click(screen.getByText("shared"));
    expect(screen.getByText("at /org/acme/mcp-proxies/view/shared")).toBeInTheDocument();
  });

  it("warns that deleting an organization proxy from a project affects every project", () => {
    renderTable("/org/acme/project/web/mcp-proxies");
    const warning = { description: expect.stringContaining("every project loses it") };
    fireEvent.click(deleteOf("cart"));
    expect(hoisted.addConfirmation).not.toHaveBeenCalledWith(expect.objectContaining(warning));
    fireEvent.click(deleteOf("shared"));
    expect(hoisted.addConfirmation).toHaveBeenLastCalledWith(expect.objectContaining(warning));
  });
});
