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

import { renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { PluginNavItemContribution } from "@agent-management-platform/types";

const installed = vi.hoisted(() => ({ value: {} as Record<string, boolean | undefined> }));
vi.mock("@agent-management-platform/views", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  useIsUIPageInstalled: (pageKey: string) => installed.value[pageKey],
}));

import { overviewPlugin } from "../plugin";

const navItem = (id: string) =>
  overviewPlugin.contributions.find((c) => c.id === id) as PluginNavItemContribution;

beforeEach(() => {
  installed.value = {};
});

describe("items of modules that aren't installed", () => {
  it("offers locked Agent identities, Groups, Roles and Evaluators", () => {
    for (const [id, label, section] of [
      ["agent-identities-unavailable-nav", "Agent identities", "agent-identities"],
      ["groups-unavailable-nav", "Groups", "agent-identities"],
      ["roles-unavailable-nav", "Roles", "agent-identities"],
      ["evaluators-unavailable-nav", "Evaluators", "evaluation"],
    ]) {
      expect(navItem(id)).toMatchObject({ label, section, locked: true });
    }
  });

  it("shows them only while the page that provides them is not on", () => {
    const useActivation = navItem("groups-unavailable-nav").useActivation!;
    installed.value = { "agent-identity/agent-identity": false };
    expect(renderHook(() => useActivation()).result.current).toBe(true);
    installed.value = { "agent-identity/agent-identity": true };
    expect(renderHook(() => useActivation()).result.current).toBe(false);
    installed.value = { "agent-identity/agent-identity": undefined };
    expect(renderHook(() => useActivation()).result.current).toBeUndefined();
  });

  it("checks the Evaluators page itself, not the whole observability UI module", () => {
    const useActivation = navItem("evaluators-unavailable-nav").useActivation!;
    // Observability is on (its traces page is listed) but evaluators is not.
    installed.value = { "ai-observability": true, "ai-observability/eval": false };
    expect(renderHook(() => useActivation()).result.current).toBe(true);
    installed.value = { "ai-observability": true, "ai-observability/eval": true };
    expect(renderHook(() => useActivation()).result.current).toBe(false);
  });

  it("ask for their server module instead of opening a page", () => {
    expect(navItem("groups-unavailable-nav").requires).toEqual({
      type: "config-module",
      module: "ai-gateway",
    });
    expect(navItem("evaluators-unavailable-nav").requires).toEqual({
      type: "config-module",
      module: "observability",
    });
    // No stand-in pages: the dialog explains instead.
    expect(overviewPlugin.contributions.some((c) => c.id.endsWith("-unavailable-page"))).toBe(false);
  });
});
