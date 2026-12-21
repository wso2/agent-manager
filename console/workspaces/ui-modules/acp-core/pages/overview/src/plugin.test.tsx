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

import { describe, expect, it } from "vitest";
import type {
  PluginNavItemContribution,
  PluginRouteContribution,
} from "@agent-management-platform/types";
import { overviewPlugin } from "./plugin";
import * as pages from "./index";

const byId = Object.fromEntries(overviewPlugin.contributions.map((c) => [c.id, c]));
const load = async (id: string) =>
  (await (byId[id] as PluginRouteContribution).load()).default;

describe("overviewPlugin", () => {
  it.each([
    ["org-page", pages.HomePage],
    ["home-page", pages.HomePage],
    ["project-page", pages.ProjectOverview],
    ["agent-page", pages.OverviewComponent],
    ["edit-project-page", pages.EditProject],
    ["edit-agent-page", pages.EditAgent],
  ])("loads %s from the package's own pages", async (id, page) => {
    expect(await load(id)).toBe(page);
  });

  it("points Home at the project overview inside a project", () => {
    expect(byId["project-home-nav"]).toMatchObject<Partial<PluginNavItemContribution>>({
      type: "nav-item",
      level: "project",
      section: "main",
      // Same label as the org item, so it replaces it inside a project.
      label: (byId["home-nav"] as PluginNavItemContribution).label,
      route: { path: "/org/:orgId/project/:projectId", wildPath: "/org/:orgId/project/:projectId" },
    });
  });

  it("puts Analytics behind a coming-soon page with a divider before its menu item", async () => {
    expect(byId["analytics-nav"]).toMatchObject<Partial<PluginNavItemContribution>>({
      type: "nav-item",
      level: "org",
      section: "footer",
      label: "Analytics",
      dividerBefore: true,
    });
    expect(await load("analytics-page")).toBeTypeOf("function");
  });
});
