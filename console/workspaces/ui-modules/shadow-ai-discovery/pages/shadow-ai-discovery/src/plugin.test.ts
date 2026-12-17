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
import {
  PLUGIN_API_VERSION,
  PLUGIN_PAGE_TABS,
  absoluteRouteMap,
} from "@agent-management-platform/types";
import { shadowAIDiscoveryPlugin } from "./plugin";
import { ShadowAIDiscovery } from "./index";

const access = vi.hoisted(() => ({ keys: [] as string[] }));

vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureAccess: (key: string) => {
    access.keys.push(key);
    return key === "shadow_ai_discovery_finding_read";
  },
}));
vi.mock("./ShadowAIDiscovery/ShadowAIDiscovery", () => ({ ShadowAIDiscovery: () => null }));
vi.mock("./UnmanagedAgent/UnmanagedAgents", () => ({ UnmanagedAgents: () => null }));
vi.mock("./UnmanagedAgent/UnmanagedAgentPages", () => ({
  UnmanagedAgentPage: () => null,
  UnmanagedAgentOnboardPage: () => null,
}));

describe("shadowAIDiscoveryPlugin", () => {
  it("declares the plugin at the current API version", () => {
    expect(shadowAIDiscoveryPlugin.id).toBe("shadow-ai-discovery");
    expect(shadowAIDiscoveryPlugin.name).toBe("Shadow AI Discovery");
    expect(shadowAIDiscoveryPlugin.apiVersion).toBe(PLUGIN_API_VERSION);
  });

  it("mounts the org page, with its scan and source pages, under its path", async () => {
    const route = shadowAIDiscoveryPlugin.contributions.find((c) => c.type === "route");
    expect(route).toMatchObject({ id: "page", level: "org", path: "/org/:orgId/shadow-ai-discovery/*" });
    const loaded = await (route as { load: () => Promise<{ default: unknown }> }).load();
    expect(loaded.default).toBe(ShadowAIDiscovery);
  });

  it("shows the nav item, below the Catalog, to users who can read findings", () => {
    const nav = shadowAIDiscoveryPlugin.contributions.find((c) => c.type === "nav-item") as {
      level: string;
      section: string;
      order: number;
      label: string;
      route: unknown;
      useActivation: () => boolean;
    };
    expect(nav).toMatchObject({ level: "org", section: "main", order: 8, label: "Shadow AI Discovery" });
    expect(nav.route).toBe(absoluteRouteMap.children.org.children.shadowAiDiscovery);
    expect(nav.useActivation()).toBe(true);
    expect(access.keys).toEqual(["shadow_ai_discovery_finding_read"]);
  });

  it("adds the Unmanaged tab to the Catalog, for users who can read findings", async () => {
    access.keys = [];
    const tab = shadowAIDiscoveryPlugin.contributions.find((c) => c.type === "page-tab") as {
      id: string;
      page: string;
      label: string;
      useActivation: () => boolean;
      load: () => Promise<{ default: unknown }>;
    };
    // The id is the tab's ?tab= value, which this module's "View agents" links set.
    expect(tab).toMatchObject({ id: "unmanaged", page: PLUGIN_PAGE_TABS.catalogAgents, label: "Unmanaged" });
    expect(tab.useActivation()).toBe(true);
    expect(access.keys).toEqual(["shadow_ai_discovery_finding_read"]);
    const { UnmanagedAgents } = await import("./UnmanagedAgent/UnmanagedAgents");
    expect((await tab.load()).default).toBe(UnmanagedAgents);
  });

  it("mounts an unmanaged agent's page and its onboarding page under the Catalog", async () => {
    const catalog = absoluteRouteMap.children.org.children.catalog.children;
    const routes = shadowAIDiscoveryPlugin.contributions.filter(
      (c) => c.type === "route" && c.id !== "page",
    ) as { id: string; level: string; path: string; load: () => Promise<{ default: unknown }> }[];
    expect(routes.map((r) => [r.id, r.level, r.path])).toEqual([
      ["unmanaged-agent", "org", catalog.unmanagedAgent.path],
      ["unmanaged-agent-onboard", "org", catalog.unmanagedAgent.children.onboard.path],
    ]);
    const pages = await import("./UnmanagedAgent/UnmanagedAgentPages");
    expect((await routes[0].load()).default).toBe(pages.UnmanagedAgentPage);
    expect((await routes[1].load()).default).toBe(pages.UnmanagedAgentOnboardPage);
  });
});
