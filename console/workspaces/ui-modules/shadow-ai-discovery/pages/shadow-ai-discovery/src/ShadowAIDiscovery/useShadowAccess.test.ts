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
    expect(useAccessWith("read")).toEqual({
      resolved: true,
      canRead: true,
      canCreate: false,
      canUpdate: false,
      canDelete: false,
      canOnboard: false,
    });
  });

  it("lets a user onboard only with update and agent create, since onboarding creates an agent", () => {
    expect(useAccessWith("read", "update").canOnboard).toBe(false);
    granted.keys = new Set(["shadow_ai_discovery_finding_update", "agent_create"]);
    expect(useShadowAccess().canOnboard).toBe(true);
    granted.keys = new Set(["agent_create"]);
    expect(useShadowAccess().canOnboard).toBe(false);
  });

  it("gives each write permission on its own", () => {
    expect(useAccessWith("read", "create")).toMatchObject({
      canCreate: true,
      canUpdate: false,
      canDelete: false,
    });
    expect(useAccessWith("read", "update")).toMatchObject({
      canCreate: false,
      canUpdate: true,
      canDelete: false,
    });
    expect(useAccessWith("read", "delete")).toMatchObject({
      canCreate: false,
      canUpdate: false,
      canDelete: true,
    });
  });

  it("needs read to see the page, since every list needs it", () => {
    expect(useAccessWith("create", "update", "delete").canRead).toBe(false);
    expect(useAccessWith().canRead).toBe(false);
  });
});
