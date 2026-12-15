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
import type { PluginRouteContribution } from "@agent-management-platform/types";
import { observabilityPlanePlugin, tracesPlugin, useObservabilityModule } from "./plugin";

describe("tracesPlugin", () => {
  const byId = Object.fromEntries(tracesPlugin.contributions.map((c) => [c.id, c]));

  it("owns the org-wide Traces menu item, locked, with a coming-soon page behind it", () => {
    expect(byId["org-coming-soon-nav"]).toMatchObject({
      type: "nav-item",
      level: "org",
      section: "observability",
      label: "Traces",
      locked: true,
      placeholder: true,
      route: { path: "/org/:orgId/traces" },
    });
    expect(byId["org-coming-soon-page"]).toMatchObject({
      type: "route",
      level: "org",
      placeholder: true,
      path: "/org/:orgId/traces",
    });
  });

  it("loads the coming-soon page without a further chunk", async () => {
    const route = byId["org-coming-soon-page"] as PluginRouteContribution;
    const { default: Page } = await route.load();
    render(
      <MemoryRouter>
        <Page />
      </MemoryRouter>,
    );
    expect(await screen.findByText("Traces is on its way. Check back in a later release."))
      .toBeInTheDocument();
  });
});

describe("observabilityPlanePlugin", () => {
  const byId = Object.fromEntries(observabilityPlanePlugin.contributions.map((c) => [c.id, c]));

  it("adds the organization's Observability plane page and its menu item, while the module is on", () => {
    expect(byId.page).toMatchObject({
      type: "route",
      level: "org",
      path: "/org/:orgId/observability-plane/*",
      useActivation: useObservabilityModule,
    });
    expect(byId.nav).toMatchObject({
      type: "nav-item",
      level: "org",
      section: "observability",
      label: "Observability plane",
      orgOnly: true,
      route: { path: "/org/:orgId/observability-plane" },
      useActivation: useObservabilityModule,
    });
    expect(byId.nav).not.toHaveProperty("locked");
  });
});
