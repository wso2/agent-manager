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

import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { describe, expect, it } from "vitest";
import { comingSoon } from "@agent-management-platform/views";
import { overviewPlugin } from "../plugin";

describe("Home in the sidebar", () => {
  it("is selected on a project's home and edit pages, not on its agents", async () => {
    const { matchPath } = await import("react-router-dom");
    const home = overviewPlugin.contributions.find((c) => c.id === "home-nav") as {
      route: { wildPath: string };
      activePaths?: string[];
    };
    const selects = (path: string) =>
      [home.route.wildPath, ...(home.activePaths ?? [])].some((p) => !!matchPath(p, path));
    expect(selects("/org/acme")).toBe(true);
    expect(selects("/org/acme/home")).toBe(true);
    expect(selects("/org/acme/agents")).toBe(false);
    expect(selects("/org/acme/project/shop")).toBe(true);
    expect(selects("/org/acme/project/shop/edit")).toBe(true);
    expect(selects("/org/acme/project/shop/agents")).toBe(false);
    expect(selects("/org/acme/project/shop/agents/bot")).toBe(false);
  });
});

describe("coming-soon pages", () => {
  it("shows the page title and a coming-soon notice", () => {
    const Page = comingSoon("Budgets");
    render(
      <MemoryRouter>
        <Page />
      </MemoryRouter>,
    );
    expect(screen.getByRole("heading", { name: "Budgets" })).toBeInTheDocument();
    expect(screen.getByText("Coming soon")).toBeInTheDocument();
  });

  it("registers a route and a sidebar item for each upcoming page", () => {
    const navItems = overviewPlugin.contributions.filter(
      (c) => c.type === "nav-item" && c.level === "org",
    ) as {
      id: string;
      label: string;
      section?: string;
      order?: number;
      dividerBefore?: boolean;
      locked?: boolean;
    }[];
    const byLabel = Object.fromEntries(navItems.map((item) => [item.label, item]));
    expect(Object.keys(byLabel)).toEqual(
      expect.arrayContaining([
        "Home", "Analytics",
      ]),
    );
    expect(byLabel.Skills).toBeUndefined();
    // The models plugin serves /models and its menu items: no "Coming soon" page in its way.
    expect(byLabel.Models).toBeUndefined();
    // The Catalog is its own page (acp-core/pages/catalog), no longer a placeholder.
    expect(byLabel.Catalog).toBeUndefined();
    // Budgets and the price catalog are the AI Gateway module's cost pages.
    expect(byLabel.Budgets).toBeUndefined();
    expect(byLabel["Price catalog"]).toBeUndefined();
    // Items of optional modules come from the modules' own plugins, locked while off.
    for (const label of [
      "Agent identities", "Evaluators", "Traces", "Logs", "Metrics", "Monitors",
    ]) {
      expect(byLabel[label]).toBeUndefined();
    }
    // Analytics stands on its own beside Events, not in a section.
    expect(byLabel.Analytics).toMatchObject({ section: "footer", order: 5, dividerBefore: true });

    const routeIds = overviewPlugin.contributions
      .filter((c) => c.type === "route")
      .map((c) => c.id);
    for (const id of [
      "analytics",
    ]) {
      expect(routeIds).toContain(`${id}-page`);
    }
    expect(routeIds).not.toContain("models-page");
  });
});
