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

import type { ReactNode } from "react";
import { render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.setConfig({ testTimeout: 30000 });

const hoisted = vi.hoisted(() => ({ access: new Set<string>() }));

vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureManagement: () => ({ hasAccess: (key: string) => hoisted.access.has(key) }),
}));

import { mcpProxiesPlugin } from "./plugin";

const contribution = (type: string) =>
  mcpProxiesPlugin.contributions.find((c) => c.type === type) as unknown as {
    useActivation?: () => boolean;
  };

const Activation = () => (
  <div>{`active=${contribution("nav-item").useActivation!()}`}</div>
);

const renderAtOrg = (element: ReactNode) =>
  render(
    <MemoryRouter
      initialEntries={["/org/acme"]}
      future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
    >
      <Routes>
        <Route path="/org/:orgId" element={element} />
      </Routes>
    </MemoryRouter>,
  );

beforeEach(() => {
  hoisted.access = new Set();
});

describe("mcpProxiesPlugin", () => {
  it("leaves the MCP Servers overview card to the core", () => {
    expect(mcpProxiesPlugin.contributions.some((c) => c.type === "resource-summary")).toBe(false);
  });

  it("shows the MCP proxies item to users who can read proxies, not just servers", () => {
    hoisted.access = new Set(["mcp_server_read"]);
    const { unmount } = renderAtOrg(<Activation />);
    expect(screen.getByText("active=false")).toBeInTheDocument();
    unmount();

    hoisted.access = new Set(["mcp_proxy_read"]);
    renderAtOrg(<Activation />);
    expect(screen.getByText("active=true")).toBeInTheDocument();
  });

  it("offers gateway routing on Register only to users who can read and write proxies", () => {
    const panel = mcpProxiesPlugin.contributions.find((c) => c.id === "route-through-gateway") as
      unknown as { useActivation: () => boolean };
    const PanelActivation = () => <div>{`panel=${panel.useActivation()}`}</div>;

    hoisted.access = new Set(["mcp_proxy_write"]);
    const { unmount } = renderAtOrg(<PanelActivation />);
    expect(screen.getByText("panel=false")).toBeInTheDocument();
    unmount();

    hoisted.access = new Set(["mcp_proxy_read", "mcp_proxy_write"]);
    renderAtOrg(<PanelActivation />);
    expect(screen.getByText("panel=true")).toBeInTheDocument();
  });

  it("adds the Proxy deployment tab to an MCP server's page for users who can read proxies", async () => {
    const tab = mcpProxiesPlugin.contributions.find((c) => c.type === "page-tab") as unknown as {
      page: string;
      useActivation: () => boolean;
      load: () => Promise<{ default: unknown }>;
    };
    expect(tab.page).toBe("mcp-server");
    const TabActivation = () => <div>{`tab=${tab.useActivation()}`}</div>;
    const { unmount } = renderAtOrg(<TabActivation />);
    expect(screen.getByText("tab=false")).toBeInTheDocument();
    unmount();
    hoisted.access = new Set(["mcp_proxy_read"]);
    renderAtOrg(<TabActivation />);
    expect(screen.getByText("tab=true")).toBeInTheDocument();

    const { MCPServerProxyTab } = await import("./subComponents/MCPServerProxyTab");
    await expect(tab.load()).resolves.toEqual({ default: MCPServerProxyTab });
  });

  it("loads the organization page lazily", async () => {
    const route = mcpProxiesPlugin.contributions.find((c) => c.type === "route") as unknown as {
      path: string;
      load: () => Promise<{ default: unknown }>;
    };

    expect(route.path).toBe("/org/:orgId/mcp-proxies/*");
    const { MCPProxiesOrganization } = await import("./MCPProxies.Organization");
    await expect(route.load()).resolves.toEqual({ default: MCPProxiesOrganization });
  });
});
