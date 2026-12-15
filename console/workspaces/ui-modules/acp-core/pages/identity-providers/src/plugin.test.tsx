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
} from "@agent-management-platform/feature-management";

// The page itself is tested on its own; importing it for real here only makes load() slow.
vi.mock("./IdentityProviders.Organization", () => ({ IdentityProvidersOrganization: () => null }));

import { identityProvidersPlugin } from "./plugin";

const isActive = (access: Partial<FeatureAccessConfig>) =>
  renderHook(() => identityProvidersPlugin.useActivation!(), {
    wrapper: ({ children }: { children: ReactNode }) => (
      <FeatureManagementProvider featureAccess={access}>{children}</FeatureManagementProvider>
    ),
  }).result.current;

describe("identityProvidersPlugin", () => {
  it("is active for users who can read identity providers", () => {
    expect(isActive({ identity_provider_read: true })).toBe(true);
  });

  it("is hidden without identity provider read access", () => {
    expect(isActive({ identity_provider_read: false })).toBe(false);
  });

  it("routes every identity providers path to the organization page", async () => {
    const { IdentityProvidersOrganization } = await import("./IdentityProviders.Organization");
    const route = identityProvidersPlugin.contributions.find((c) => c.type === "route") as {
      path: string;
      load: () => Promise<{ default: unknown }>;
    };
    expect(route.path).toBe("/org/:orgId/identity-providers/*");
    await expect(route.load()).resolves.toEqual({ default: IdentityProvidersOrganization });
  });

  it("lists the page under Infrastructure", () => {
    expect(identityProvidersPlugin.contributions.find((c) => c.type === "nav-item")).toMatchObject({
      level: "org",
      section: "infrastructure",
      label: "Identity providers",
    });
  });
});
