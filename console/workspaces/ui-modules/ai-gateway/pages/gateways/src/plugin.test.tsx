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


import type { ReactNode } from "react";
import { renderHook } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import {
  FeatureManagementProvider,
  type FeatureAccessConfig,
  type FeatureFlags,
} from "@agent-management-platform/feature-management";

vi.mock("./Gateways.Organization", () => ({ GatewaysOrganization: () => null }));

import { gatewaysPlugin } from "./plugin";

const isActive = (flags: Partial<FeatureFlags>, access: Partial<FeatureAccessConfig>) =>
  renderHook(() => gatewaysPlugin.useActivation!(), {
    wrapper: ({ children }: { children: ReactNode }) => (
      <FeatureManagementProvider featureFlags={flags} featureAccess={access}>
        {children}
      </FeatureManagementProvider>
    ),
  }).result.current;

describe("gatewaysPlugin", () => {
  it("is active for users who can read gateways", () => {
    expect(isActive({}, { gateway_read: true })).toBe(true);
  });

  it("is hidden without gateway read access", () => {
    expect(isActive({}, { gateway_read: false })).toBe(false);
  });

  it("is hidden when gateways are managed outside the console", () => {
    expect(isActive({ externallyManagedGateway: true }, { gateway_read: true })).toBe(false);
  });

  it("routes every gateways path to the organization page", async () => {
    const { GatewaysOrganization } = await import("./Gateways.Organization");
    const route = gatewaysPlugin.contributions.find((c) => c.type === "route") as {
      path: string;
      load: () => Promise<{ default: unknown }>;
    };
    expect(route.path).toBe("/org/:orgId/gateways/*");
    await expect(route.load()).resolves.toEqual({ default: GatewaysOrganization });
  });
});
