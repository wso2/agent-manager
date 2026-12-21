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
import {
  PLUGIN_MOUNT_POINTS,
  type PluginPanelContribution,
} from "@agent-management-platform/types";
import { observabilityPlanePlugin, tracesPlugin } from "./plugin";
import { ConfigureInstrumentationButton } from "./overview/ConfigureInstrumentationButton";

describe("tracesPlugin", () => {
  const byId = Object.fromEntries(tracesPlugin.contributions.map((c) => [c.id, c]));

  it("adds Traces to agents only, not to the organization's menu", () => {
    expect(byId.nav).toMatchObject({ type: "agent-tab", label: "Traces" });
    expect(tracesPlugin.contributions.filter((c) => c.type === "nav-item")).toEqual([]);
  });

  it("adds Configure instrumentation to agent overviews only while the module is on", async () => {
    const action = byId["overview-setup-instrumentation"] as PluginPanelContribution;
    expect(action).toMatchObject({
      type: "panel",
      mountPoint: PLUGIN_MOUNT_POINTS.agentOverviewActions,
    });
    // The same activation as the module's other contributions: off when it isn't installed.
    expect(action.useActivation).toBe(
      (byId["setup-agent-steps"] as PluginPanelContribution).useActivation,
    );
    const { default: Button } = await action.load();
    expect(Button).toBe(ConfigureInstrumentationButton);
  });
});

describe("observabilityPlanePlugin", () => {
  const byId = Object.fromEntries(observabilityPlanePlugin.contributions.map((c) => [c.id, c]));

  it("puts the Observability plane page in the Infrastructure menu, beside Gateways", () => {
    expect(byId.nav).toMatchObject({
      type: "nav-item",
      level: "org",
      section: "infrastructure",
      label: "Observability plane",
      route: { path: "/org/:orgId/observability-plane" },
    });
    expect(byId.page).toMatchObject({ type: "route", level: "org", path: "/org/:orgId/observability-plane/*" });
  });

  it("leaves the module check to the shell, so the item stays in the menu, locked, while the module is off", () => {
    expect(byId.nav.useActivation).toBeUndefined();
    expect(byId.page.useActivation).toBeUndefined();
    expect(observabilityPlanePlugin.requires).toMatchObject({
      type: "config-module",
      module: "AI Observability",
      docsPath: "/guides/set-up-traces-and-evaluation/",
    });
  });
});
