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
import { comingSoon } from "./ComingSoon";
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
    // The coming-soon items; the locked stand-ins for modules that aren't installed
    // (id "…-unavailable-nav") are tested in moduleItems.test.tsx.
    const navItems = (overviewPlugin.contributions.filter(
      (c) => c.type === "nav-item" && c.level === "org",
    ) as { id: string; label: string; section?: string; locked?: boolean }[]).filter(
      (item) => !item.id.endsWith("-unavailable-nav"),
    );
    const byLabel = Object.fromEntries(navItems.map((item) => [item.label, item]));
    expect(Object.keys(byLabel)).toEqual(
      expect.arrayContaining([
        "Home", "Catalog", "Models", "Credentials", "Analytics", "Traces", "Logs", "Metrics",
        "Monitors", "Budgets", "Price catalog", "API Portal & AI Hub", "Token IdP configs",
      ]),
    );
    expect(byLabel.Skills).toBeUndefined();
    expect(byLabel.Credentials.section).toBe("agent-identities");
    expect(byLabel.Analytics.section).toBe("observability");
    expect(byLabel["Token IdP configs"].section).toBe("infrastructure");
    // Locked as in the design: the agent-level views have no org-wide page yet.
    const locked = navItems.filter((item) => item.locked).map((item) => item.label).sort();
    expect(locked).toEqual(["Logs", "Metrics", "Monitors", "Traces"]);

    const routeIds = overviewPlugin.contributions
      .filter((c) => c.type === "route")
      .map((c) => c.id);
    for (const id of [
      "catalog", "models", "credentials", "analytics", "traces", "logs", "metrics", "monitors",
      "budgets", "price-catalog", "api-portal", "token-idp-configs",
    ]) {
      expect(routeIds).toContain(`${id}-page`);
    }
  });
});
