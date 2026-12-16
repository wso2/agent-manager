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
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ManagedStatus, MCPEndpointConfig } from "@agent-management-platform/types";

// These pages render real MUI forms, which can be slow on a busy CI runner.
vi.setConfig({ testTimeout: 30000 });

const hoisted = vi.hoisted(() => ({ canWrite: true }));

vi.mock("@agent-management-platform/feature-management", () => ({
  useResourceAccess: () => ({ canRead: true, canWrite: hoisted.canWrite }),
}));
vi.mock("@agent-management-platform/shared-component", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useUnsavedChangesGuard: () => ({ allowNavigation: (fn: () => void) => fn() }),
}));

import { managedLockReason } from "@agent-management-platform/shared-component";
import { MCPProxyConnectionTab } from "./MCPProxyConnectionTab";

const onUpdate = vi.fn();

// What the proxy's endpoint carries once read: its own timeouts, and (read only) its server's
// upstream.
const config = {
  upstream: {
    main: { url: "https://mcp.example.com/mcp", auth: { type: "api-key", header: "Authorization" } },
  },
  resilience: { timeout: "10s" },
} as unknown as MCPEndpointConfig;

const renderTab = (
  tabConfig: MCPEndpointConfig | undefined,
  isLoading = false,
  mcpServerUnreadable = false,
  managed?: ManagedStatus,
) =>
  render(
    <MemoryRouter
      initialEntries={["/org/acme/mcp-proxies/view/github"]}
      future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
    >
      <Routes>
        <Route
          path="/org/:orgId/mcp-proxies/view/:proxyId"
          element={
            <MCPProxyConnectionTab
              config={tabConfig}
              mcpServer="github"
              mcpServerUnreadable={mcpServerUnreadable}
              managed={managed}
              selectedEndpointId="primary"
              isLoading={isLoading}
              onUpdate={onUpdate}
              isUpdating={false}
            />
          }
        />
      </Routes>
    </MemoryRouter>,
  );

beforeEach(() => {
  hoisted.canWrite = true;
  onUpdate.mockReset().mockResolvedValue({});
});

describe("MCPProxyConnectionTab", () => {
  it("shows the MCP server the proxy fronts, read only, with a link to it", () => {
    renderTab(config);
    expect(screen.getByText("https://mcp.example.com/mcp")).toBeInTheDocument();
    expect(screen.getByText("Header Authorization")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "github" })).toHaveAttribute(
      "href",
      "/org/acme/mcp-servers/view/github",
    );
    expect(screen.queryByRole("textbox", { name: /URL/ })).not.toBeInTheDocument();
  });

  it("says when the MCP server could not be read, and still edits the timeouts", () => {
    renderTab({ resilience: { timeout: "10s" } } as MCPEndpointConfig, false, true);
    expect(screen.getByText(/The MCP server github could not be read/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "github" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save" })).toBeInTheDocument();
  });

  it("saves the endpoint's timeouts", async () => {
    renderTab(config);
    fireEvent.click(screen.getByText("Resilience"));
    fireEvent.change(screen.getByLabelText("Idle Timeout"), { target: { value: "30s" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(onUpdate).toHaveBeenCalledWith({ resilience: { timeout: "10s", idleTimeout: "30s" } }),
    );
  });

  it("refuses a timeout that is not a duration", () => {
    renderTab(config);
    fireEvent.click(screen.getByText("Resilience"));
    fireEvent.change(screen.getByLabelText("Request Timeout"), { target: { value: "soon" } });
    expect(screen.getByText("Enter a duration like 5s, 500ms, or 1m")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
  });

  it("hides Save without write access", () => {
    hoisted.canWrite = false;
    renderTab(config);
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
  });

  it("shows placeholders while loading", () => {
    renderTab(undefined, true);
    expect(screen.queryByText("https://mcp.example.com/mcp")).not.toBeInTheDocument();
  });
});

const managedByGateway: ManagedStatus = {
  manager: "ai-gateway",
  managerDisplayName: "AI Gateway",
  managerActive: true,
  sourceLabel: "gw-prod",
  editableFields: ["description"],
};

describe("MCPProxyConnectionTab of a managed proxy", () => {
  it("locks the timeouts, hides Save and Discard, and says why", () => {
    renderTab(config, false, false, managedByGateway);
    fireEvent.click(screen.getByText("Resilience"));
    expect(screen.getByLabelText("Request Timeout")).toBeDisabled();
    expect(screen.getByLabelText("Idle Timeout")).toBeDisabled();
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Discard" })).not.toBeInTheDocument();
    expect(screen.getByText(managedLockReason(managedByGateway))).toBeInTheDocument();
  });

  it("is unchanged without managed", () => {
    renderTab(config);
    fireEvent.click(screen.getByText("Resilience"));
    expect(screen.getByLabelText("Request Timeout")).toBeEnabled();
    expect(screen.getByRole("button", { name: "Save" })).toBeInTheDocument();
    expect(screen.queryByText(/^Managed by/)).not.toBeInTheDocument();
  });
});
