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
import { describe, expect, it, vi } from "vitest";

const access = vi.hoisted(() => ({ catalog: false }));
vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureAccess: (key: string) => key === "catalog_item_read" && access.catalog,
}));
// The page is tested on its own; importing it for real here only makes load() slow.
vi.mock("./Catalog", () => ({ Catalog: () => null }));

import { catalogPlugin } from "./plugin";

const activated = () => renderHook(() => catalogPlugin.useActivation!()).result.current;

describe("catalogPlugin", () => {
  it("is hidden from a user without catalog_item:read", () => {
    access.catalog = false;
    expect(activated()).toBe(false);
  });

  it("shows for a user with catalog_item:read", () => {
    access.catalog = true;
    expect(activated()).toBe(true);
  });

  it("loads the page on demand and lists it under Home", async () => {
    const route = catalogPlugin.contributions.find((c) => c.type === "route") as {
      path: string;
      load: () => Promise<{ default: unknown }>;
    };
    expect(route.path).toBe("/org/:orgId/catalog/*");
    const { Catalog } = await import("./Catalog");
    await expect(route.load()).resolves.toEqual({ default: Catalog });
    expect(catalogPlugin.contributions.find((c) => c.type === "nav-item")).toMatchObject({
      section: "main",
      order: 7,
      label: "Catalog",
    });
  });
});
