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
import { MemoryRouter, Route, Routes } from "react-router-dom";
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
  useListMCPProxies: () => hoisted.list,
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

const renderTable = () =>
  render(
    <ThemeProvider theme={createTheme()}>
      <MemoryRouter
        initialEntries={["/org/acme/mcp-proxies"]}
        future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
      >
        <Routes>
          <Route path="/org/:orgId/mcp-proxies" element={<MCPProxyTable />} />
          <Route path="/org/:orgId/mcp-proxies/view/:proxyId" element={<div>proxy opened</div>} />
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
  it("marks managed rows with the badge and no others", () => {
    renderTable();
    expect(screen.getAllByText("Managed by AI Gateway · gw-prod")).toHaveLength(3);
    expect(row("plain")).toBeTruthy();
    expect(within(row("plain")).queryByText(/Managed by/)).not.toBeInTheDocument();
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
