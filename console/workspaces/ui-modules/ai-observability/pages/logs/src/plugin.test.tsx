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

import { render, renderHook, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import type {
  PluginAgentTabContribution,
  PluginRouteContribution,
} from "@agent-management-platform/types";

vi.mock("@agent-management-platform/api-client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@agent-management-platform/api-client")>()),
  useRouteAgent: vi.fn(),
}));

import { useRouteAgent } from "@agent-management-platform/api-client";
import { logsPlugin } from "./plugin";

describe("logsPlugin", () => {
  const byId = Object.fromEntries(logsPlugin.contributions.map((c) => [c.id, c]));

  it("owns the org-wide Logs menu item, locked, with a coming-soon page behind it", () => {
    expect(byId["org-coming-soon-nav"]).toMatchObject({
      type: "nav-item",
      level: "org",
      section: "observability",
      label: "Logs",
      locked: true,
      route: { path: "/org/:orgId/logs" },
    });
    expect(byId["org-coming-soon-page"]).toMatchObject({
      type: "route",
      level: "org",
      path: "/org/:orgId/logs",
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
    expect(await screen.findByText("Logs is on its way. Check back in a later release."))
      .toBeInTheDocument();
  });

  it("loads the agent-level Runtime logs page", async () => {
    const route = byId["page"] as PluginRouteContribution;
    const { default: Page } = await route.load();
    expect(Page).toBeTypeOf("function");
  });

  describe("Runtime logs tab activation", () => {
    const useActivation = (byId["nav"] as PluginAgentTabContribution).useActivation!;
    const activationFor = (agent: unknown, isLoading = false) => {
      vi.mocked(useRouteAgent).mockReturnValue({ data: agent, isLoading } as ReturnType<
        typeof useRouteAgent
      >);
      return renderHook(() => useActivation()).result.current;
    };

    it("is pending while the agent loads", () => {
      expect(activationFor(undefined, true)).toBeUndefined();
    });

    it("is off when the agent cannot be read", () => {
      expect(activationFor(undefined)).toBe(false);
    });

    it("is off for an external agent, which has no runtime", () => {
      expect(activationFor({ provisioning: { type: "external" } })).toBe(false);
    });

    it("is on for a platform-run agent", () => {
      expect(activationFor({ provisioning: { type: "internal" } })).toBe(true);
    });
  });
});
