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
import { apiPortalsPlugin } from "./plugin";
import { OrgAPIPortals } from "./index";

const access = vi.hoisted(() => ({ keys: [] as string[] }));

vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureAccess: (key: string) => {
    access.keys.push(key);
    return key === "api_portal_read";
  },
}));
vi.mock("./APIPortalsPage", () => ({ OrgAPIPortals: () => null }));

describe("apiPortalsPlugin", () => {
  it("declares the plugin at the current API version", () => {
    expect(apiPortalsPlugin.id).toBe("api-portals");
    expect(apiPortalsPlugin.name).toBe("AI Hubs");
    expect(apiPortalsPlugin.apiVersion).toBe(PLUGIN_API_VERSION);
  });

  it("mounts the org page under the API portals path", async () => {
    const route = apiPortalsPlugin.contributions.find((c) => c.type === "route");
    expect(route).toMatchObject({
      id: "page",
      level: "org",
      path: `${absoluteRouteMap.children.org.children.apiPortals.path}/*`,
    });
    const loaded = await (route as { load: () => Promise<{ default: unknown }> }).load();
    expect(loaded.default).toBe(OrgAPIPortals);
  });

  it("shows the Portals nav item to users who can read portals", () => {
    const nav = apiPortalsPlugin.contributions.find((c) => c.type === "nav-item") as {
      section: string;
      label: string;
      route: unknown;
      useActivation: () => boolean;
    };
    expect(nav).toMatchObject({ label: "AI Hubs", section: "infrastructure" });
    expect(nav.route).toBe(absoluteRouteMap.children.org.children.apiPortals);
    expect(nav.useActivation()).toBe(true);
    expect(access.keys).toContain("api_portal_read");
  });
});
