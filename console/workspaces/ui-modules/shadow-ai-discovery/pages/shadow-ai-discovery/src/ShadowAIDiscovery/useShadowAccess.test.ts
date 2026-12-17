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
import { useShadowAccess } from "./useShadowAccess";

const granted = vi.hoisted(() => ({ keys: new Set<string>() }));

vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureAccess: (key: string) => granted.keys.has(key),
}));

const useAccessWith = (...actions: string[]) => {
  granted.keys = new Set(actions.map((a) => `shadow_ai_discovery_finding_${a}`));
  return useShadowAccess();
};

describe("useShadowAccess", () => {
  it("lets a reader see the page, read-only", () => {
    expect(useAccessWith("read")).toEqual({ resolved: true, canRead: true, canManage: false });
  });

  it("manages only with the create, update and delete scopes together", () => {
    expect(useAccessWith("read", "create", "update", "delete").canManage).toBe(true);
    // One flow often needs more than one: a scan command is created, then its results uploaded.
    expect(useAccessWith("read", "create").canManage).toBe(false);
    expect(useAccessWith("read", "create", "update").canManage).toBe(false);
    expect(useAccessWith("read", "update", "delete").canManage).toBe(false);
  });

  it("lets a manager read, and shows nothing without any scope", () => {
    expect(useAccessWith("create", "update", "delete").canRead).toBe(true);
    expect(useAccessWith()).toEqual({ resolved: true, canRead: false, canManage: false });
  });
});
