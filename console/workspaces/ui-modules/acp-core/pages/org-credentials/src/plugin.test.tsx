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

const hoisted = vi.hoisted(() => ({
  canViewOAuth2Keys: false,
  canViewAPIKeys: false,
  gatewayOn: false as boolean | undefined,
}));

vi.mock("@agent-management-platform/feature-management", () => ({
  useCredentialsFeatures: () => ({
    canViewOAuth2Keys: hoisted.canViewOAuth2Keys,
    canViewAPIKeys: hoisted.canViewAPIKeys,
  }),
}));
vi.mock("@agent-management-platform/views", () => ({
  useIsUIModuleInstalled: (id: string) => (id === "ai-gateway" ? hoisted.gatewayOn : false),
}));

// The page itself is tested on its own; importing it for real here only makes load() slow.
vi.mock("./Credentials.Organization", () => ({ CredentialsOrganization: () => null }));

import { credentialsPlugin } from "./plugin";

const activated = () => renderHook(() => credentialsPlugin.useActivation!()).result.current;

beforeEach(() => {
  hoisted.canViewOAuth2Keys = false;
  hoisted.canViewAPIKeys = false;
  hoisted.gatewayOn = false;
});

describe("credentialsPlugin", () => {
  it("is hidden from a user with neither OAuth2 client nor API key access", () => {
    expect(activated()).toBe(false);
  });

  it("shows for a user who can read OAuth2 clients", () => {
    hoisted.canViewOAuth2Keys = true;
    expect(activated()).toBe(true);
  });

  it("shows for a user whose only access is LLM service providers' API keys, while the AI Gateway is on", () => {
    hoisted.canViewAPIKeys = true;
    hoisted.gatewayOn = true;
    expect(activated()).toBe(true);
    hoisted.gatewayOn = false;
    expect(activated()).toBe(false);
  });

  it("waits while the console learns whether the AI Gateway is on, instead of hiding the page", () => {
    hoisted.canViewAPIKeys = true;
    hoisted.gatewayOn = undefined;
    expect(activated()).toBeUndefined();
    hoisted.canViewOAuth2Keys = true;
    expect(activated()).toBe(true);
  });

  it("loads the page on demand and lists it under Identity & access", async () => {
    const route = credentialsPlugin.contributions.find((c) => c.type === "route") as {
      path: string;
      load: () => Promise<{ default: unknown }>;
    };
    expect(route.path).toBe("/org/:orgId/credentials/*");
    const { CredentialsOrganization } = await import("./Credentials.Organization");
    await expect(route.load()).resolves.toEqual({ default: CredentialsOrganization });
    expect(credentialsPlugin.contributions.find((c) => c.type === "nav-item")).toMatchObject({
      section: "agent-identities",
      label: "Credentials",
    });
  });
});
