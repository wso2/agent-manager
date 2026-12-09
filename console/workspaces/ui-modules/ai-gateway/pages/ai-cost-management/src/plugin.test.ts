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

import { beforeEach, describe, expect, it, vi } from "vitest";

const COST_PAGE = "ai-gateway/ai-cost-management";

const hoisted = vi.hoisted(() => ({
  access: new Set<string>(),
  // The pages the server's UI manifest lists; undefined while it has not answered.
  pages: undefined as string[] | undefined,
  loading: false,
}));

vi.mock("@agent-management-platform/api-client", () => ({
  useUIManifest: () => ({
    data: hoisted.pages ? { pages: hoisted.pages } : undefined,
    isLoading: hoisted.loading,
  }),
}));

vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureManagement: () => ({
    hasAccess: (feature: string) => hoisted.access.has(feature),
  }),
}));

import { aiCostManagementPlugin } from "./plugin";

// Loading the page component imports the whole page, which is slow on a busy runner.
vi.setConfig({ testTimeout: 60_000 });

const contributions = aiCostManagementPlugin.contributions as Array<
  Record<string, any> // eslint-disable-line @typescript-eslint/no-explicit-any
>;
const routes = contributions.filter((c) => c.type === "route");
const navItems = contributions.filter((c) => c.type === "nav-item");

describe("aiCostManagementPlugin", () => {
  beforeEach(() => {
    hoisted.access.clear();
    hoisted.pages = [COST_PAGE];
    hoisted.loading = false;
  });

  it("identifies the plugin", () => {
    expect(aiCostManagementPlugin.id).toBe("ai-cost-management");
    expect(aiCostManagementPlugin.name).toBe("Cost management");
  });

  it("activates only with the cost_read feature", () => {
    const activation = aiCostManagementPlugin.useActivation as () => boolean;
    hoisted.access.clear();
    expect(activation()).toBe(false);
    hoisted.access.add("cost_read");
    expect(activation()).toBe(true);
    hoisted.access.clear();
  });

  describe("while cost management is switched off", () => {
    // The server then leaves the page out of the UI manifest. The menu items, the agent's
    // tab and the pages are removed, not shown locked behind a dialog.
    const everyActivation = () => [
      aiCostManagementPlugin.useActivation as () => boolean | undefined,
      ...contributions.map((c) => c.useActivation).filter(Boolean),
    ];

    it("removes everything from a user who may read cost, once the manifest says it is off", () => {
      hoisted.access.add("cost_read");
      hoisted.pages = ["ai-gateway/gateways", "ai-gateway/llm-providers"];
      everyActivation().forEach((use) => expect(use()).toBe(false));
    });

    it("keeps everything while the manifest lists the page", () => {
      hoisted.access.add("cost_read");
      everyActivation().forEach((use) => expect(use()).toBe(true));
    });

    it("waits for the manifest before showing anything", () => {
      hoisted.access.add("cost_read");
      hoisted.pages = undefined;
      hoisted.loading = true;
      everyActivation().forEach((use) => expect(use()).toBeUndefined());
    });

    it("shows nothing when the manifest could not be read", () => {
      hoisted.access.add("cost_read");
      hoisted.pages = undefined;
      everyActivation().forEach((use) => expect(use()).toBe(false));
    });

    it("never waits for a user who may not read cost", () => {
      hoisted.pages = undefined;
      hoisted.loading = true;
      everyActivation().forEach((use) => expect(use()).toBe(false));
    });
  });

  it("registers one wildcard page route per level", () => {
    expect(routes.map((r) => [r.id, r.level])).toEqual([
      ["org-page", "org"],
      ["project-page", "project"],
      ["agent-page", "agent"],
    ]);
    routes.forEach((r) => expect(r.path.endsWith("/*")).toBe(true));
    expect(new Set(routes.map((r) => r.path)).size).toBe(3);
  });

  it("lazy-loads the page component", async () => {
    const loaded = await routes[0].load();
    expect(loaded.default).toBeTypeOf("function");
  });

  it("adds Dashboard and Budgets nav items for the org and project menus", () => {
    for (const level of ["org", "project"]) {
      const items = navItems.filter((n) => n.level === level);
      const byId = Object.fromEntries(items.map((n) => [n.id, n]));
      expect(byId[`${level}-overview-nav`].label).toBe("Dashboard");
      expect(byId[`${level}-overview-nav`].order).toBe(10);
      expect(byId[`${level}-budgets-nav`].label).toBe("Budgets");
      expect(byId[`${level}-budgets-nav`].order).toBe(20);
      items.forEach((n) => {
        expect(n.section).toBe("cost");
        expect(n.useActivation).toBeTypeOf("function");
      });
    }
  });

  it("offers an agent's cost as one tab", async () => {
    expect(navItems.filter((n) => n.level === "agent")).toHaveLength(0);
    const tabs = contributions.filter((c) => c.type === "agent-tab");
    expect(tabs).toHaveLength(1);
    expect(tabs[0]).toMatchObject({
      id: "agent-cost-tab",
      label: "Cost",
      group: "observability",
      order: 40,
    });
    expect(tabs[0].route.path.endsWith("/cost-management")).toBe(true);
    hoisted.access.add("cost_read");
    expect(tabs[0].useActivation()).toBe(true);
    hoisted.access.clear();
    expect(tabs[0].useActivation()).toBe(false);
    const page = await routes.find((r) => r.id === "agent-page")!.load();
    expect(page.default.name).toBe("AgentCost");
  });

  it("limits the overview nav item to its own path", () => {
    const overview = navItems.find((n) => n.id === "org-overview-nav")!;
    expect(overview.route.path).toBe(overview.route.wildPath);
  });

  it("offers the Pricing catalog in both menus, so a project's item opens its own page", () => {
    const pricing = navItems.filter((n) => n.label === "Pricing catalog");
    // A project's menu shows the organization's items, except one that has an item of the
    // same label for the project: without it, the click would jump to organization level.
    expect(pricing.map((n) => [n.id, n.level, n.order])).toEqual([
      ["org-pricing-nav", "org", 30],
      ["project-pricing-nav", "project", 30],
    ]);
    expect(pricing[0].route.path).toBe("/org/:orgId/cost-management/pricing");
    expect(pricing[1].route.path).toBe(
      "/org/:orgId/project/:projectId/cost-management/pricing",
    );
    expect(navItems).toHaveLength(6);
  });

  it("gives nav items the same activation rule as the plugin", () => {
    hoisted.access.add("cost_read");
    navItems.forEach((n) => expect(n.useActivation()).toBe(true));
    hoisted.access.clear();
    navItems.forEach((n) => expect(n.useActivation()).toBe(false));
  });
});
