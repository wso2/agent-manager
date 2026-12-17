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

import { describe, expect, it, vi } from "vitest";
import { PLUGIN_API_VERSION, PLUGIN_PAGE_TABS, absoluteRouteMap } from "@agent-management-platform/types";
import { apiPortalsPlugin, useAgentPublishActivation } from "./plugin";
import { OrgAPIPortals } from "./index";

const access = vi.hoisted(() => ({ keys: [] as string[] }));

vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureAccess: (key: string) => {
    access.keys.push(key);
    return key === "api_portal_read";
  },
}));
vi.mock("./APIPortalsPage", () => ({ OrgAPIPortals: () => null }));
const routeAgent = vi.hoisted(() => ({ agent: undefined as unknown, isLoading: false }));
vi.mock("@agent-management-platform/api-client", () => ({
  useRouteAgent: () => ({ data: routeAgent.agent, isLoading: routeAgent.isLoading }),
}));

describe("apiPortalsPlugin", () => {
  it("declares the plugin at the current API version", () => {
    expect(apiPortalsPlugin.id).toBe("api-portals");
    expect(apiPortalsPlugin.name).toBe("AI Hubs");
    expect(apiPortalsPlugin.apiVersion).toBe(PLUGIN_API_VERSION);
  });

  it("mounts the org page under the API portals path", async () => {
    const route = apiPortalsPlugin.contributions.find((c) => c.type === "route");
    expect(route).toMatchObject({
      id: "page",
      level: "org",
      path: `${absoluteRouteMap.children.org.children.apiPortals.path}/*`,
    });
    const loaded = await (route as { load: () => Promise<{ default: unknown }> }).load();
    expect(loaded.default).toBe(OrgAPIPortals);
  });

  it("puts the listing page under the MCP server it publishes, so its trail and nav item continue", () => {
    const org = absoluteRouteMap.children.org.children;
    const byId = (id: string) => apiPortalsPlugin.contributions.find((c) => c.id === id);
    expect(byId("mcp-proxy-listing-page")).toMatchObject({
      type: "route",
      level: "org",
      path: "/org/:orgId/mcp-proxies/view/:proxyId/publish/:portalHandle",
    });
    expect(org.mcpProxies.children.view.children.publish.path).toBe(
      "/org/:orgId/mcp-proxies/view/:proxyId/publish/:portalHandle",
    );
    // No nav item needs to give these pages away any more.
    expect(byId("nav")).not.toHaveProperty("inactivePaths");
  });

  it("shows the Portals nav item to users who can read portals", () => {
    const nav = apiPortalsPlugin.contributions.find((c) => c.type === "nav-item") as {
      section: string;
      label: string;
      route: unknown;
      useActivation: () => boolean;
    };
    expect(nav).toMatchObject({ label: "AI Hubs", section: "infrastructure" });
    expect(nav.route).toBe(absoluteRouteMap.children.org.children.apiPortals);
    expect(nav.useActivation()).toBe(true);
    expect(access.keys).toContain("api_portal_read");
  });

  it("adds the Publish tab to an MCP proxy's page, linked as ?tab=publish", () => {
    expect(apiPortalsPlugin.contributions.find((c) => c.type === "page-tab")).toMatchObject({
      id: "publish",
      page: PLUGIN_PAGE_TABS.mcpProxy,
      label: "Publish",
    });
  });

  it("adds an agent's Publish tab and its pages under the agent's environment", () => {
    const env =
      absoluteRouteMap.children.org.children.projects.children.agents.children.environment.children;
    const byId = (id: string) => apiPortalsPlugin.contributions.find((c) => c.id === id);
    expect(byId("agent-publish-page")).toMatchObject({
      type: "route",
      level: "agent",
      path: "/org/:orgId/project/:projectId/agents/:agentId/environment/:envId/publish",
    });
    expect(byId("agent-listing-page")).toMatchObject({
      type: "route",
      level: "agent",
      path: "/org/:orgId/project/:projectId/agents/:agentId/environment/:envId/publish/:portalHandle",
    });
    expect(byId("agent-publish-tab")).toMatchObject({
      type: "agent-tab",
      label: "Publish",
      route: env.publish,
    });
  });

  it("shows the agent's Publish tab for external agents to those who can read publications", () => {
    access.keys = [];
    routeAgent.agent = { provisioning: { type: "external" } };
    // The mock grants only api_portal_read, so not publications read: hidden.
    expect(useAgentPublishActivation()).toBe(false);
    expect(access.keys).toContain("api_portal_publications_read");
  });
});
