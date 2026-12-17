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
import { PLUGIN_API_VERSION, absoluteRouteMap } from "@agent-management-platform/types";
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
});
