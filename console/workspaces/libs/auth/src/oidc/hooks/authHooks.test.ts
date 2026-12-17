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

import { act, createElement } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AuthHooks } from "../../types";

const makeManager = () => ({
  getUser: vi.fn().mockResolvedValue(null),
  signinRedirect: vi.fn().mockResolvedValue(undefined),
  signinRedirectCallback: vi.fn(),
  signinSilent: vi.fn(),
  signoutRedirect: vi.fn().mockResolvedValue(undefined),
  removeUser: vi.fn().mockResolvedValue(undefined),
  events: {
    addUserLoaded: vi.fn(),
    addUserUnloaded: vi.fn(),
    removeUserLoaded: vi.fn(),
    removeUserUnloaded: vi.fn(),
  },
  metadataService: { getEndSessionEndpoint: vi.fn() },
});

type Manager = ReturnType<typeof makeManager>;
const oidc = vi.hoisted(() => ({ manager: undefined as unknown as Manager }));

vi.mock("../userManager", () => ({ createUserManager: () => oidc.manager }));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const SIGN_OUT_URL = "http://localhost:3000/login";

let root: Root | undefined;
let latest: AuthHooks | undefined;

async function mount(search = "") {
  window.history.replaceState(null, "", `/login${search}`);
  (window as unknown as { __RUNTIME_CONFIG__: unknown }).__RUNTIME_CONFIG__ = {
    authMode: "oidc",
    authConfig: { afterSignOutUrl: SIGN_OUT_URL },
  };
  vi.resetModules();
  const { AuthProvider } = await import("../AuthProvider");
  const { useAuthHooks } = await import("./authHooks");
  const Probe = () => {
    latest = useAuthHooks();
    return null;
  };
  const host = document.createElement("div");
  root = createRoot(host);
  await act(async () => {
    root!.render(createElement(AuthProvider, null, createElement(Probe)));
  });
  await act(async () => {});
}

const signedIn = (overrides: Record<string, unknown> = {}) => ({
  access_token: "access",
  refresh_token: "refresh",
  expired: false,
  profile: { sub: "admin" },
  state: undefined,
  ...overrides,
});

beforeEach(() => {
  oidc.manager = makeManager();
  latest = undefined;
});

afterEach(() => {
  act(() => root?.unmount());
  root = undefined;
});

describe("OIDC auth hooks", () => {
  it("sends the user to the provider with the page to come back to", async () => {
    await mount();

    latest!.login("/org/default/projects");

    expect(oidc.manager.signinRedirect).toHaveBeenCalledWith({ state: { returnTo: "/org/default/projects" } });
  });

  it("completes a callback and returns to the page saved in the sign-in state", async () => {
    oidc.manager.signinRedirectCallback.mockResolvedValue(
      signedIn({ state: { returnTo: "/org/default/projects" } }),
    );

    await mount("?code=c&state=s");

    expect(oidc.manager.signinRedirectCallback).toHaveBeenCalled();
    expect(latest!.isAuthenticated).toBe(true);
    expect(latest!.returnPath).toBe("/org/default/projects");
  });

  it("ignores a saved page that is not on this site", async () => {
    oidc.manager.signinRedirectCallback.mockResolvedValue(signedIn({ state: { returnTo: "//evil.example/x" } }));

    await mount("?code=c&state=s");

    expect(latest!.returnPath).toBeUndefined();
  });

  it("gives the access token", async () => {
    oidc.manager.getUser.mockResolvedValue(signedIn());

    await mount();

    expect(latest!.isAuthenticated).toBe(true);
    await expect(latest!.getToken()).resolves.toBe("access");
  });

  it("expired user without refresh token is not authenticated", async () => {
    oidc.manager.getUser.mockResolvedValue(signedIn({ expired: true, refresh_token: undefined }));

    await mount();

    expect(latest!.isAuthenticated).toBe(false);
    await expect(latest!.getToken()).resolves.toBe("");
  });

  it("logout with end_session_endpoint signs out at the provider", async () => {
    oidc.manager.getUser.mockResolvedValue(signedIn());
    oidc.manager.metadataService.getEndSessionEndpoint.mockResolvedValue("http://idp/endsession");
    await mount();

    await latest!.logout();

    expect(oidc.manager.signoutRedirect).toHaveBeenCalled();
  });

  it("logout without end_session_endpoint removes the user and goes to the sign-out URL", async () => {
    oidc.manager.getUser.mockResolvedValue(signedIn());
    oidc.manager.metadataService.getEndSessionEndpoint.mockResolvedValue(undefined);
    const assign = vi.fn();
    vi.spyOn(window, "location", "get").mockReturnValue({ ...window.location, assign } as Location);
    await mount();

    await latest!.logout();

    expect(oidc.manager.signoutRedirect).not.toHaveBeenCalled();
    expect(oidc.manager.removeUser).toHaveBeenCalled();
    expect(assign).toHaveBeenCalledWith(SIGN_OUT_URL);
    vi.restoreAllMocks();
  });

  it("renews silently only with a refresh token", async () => {
    oidc.manager.getUser.mockResolvedValue(signedIn({ refresh_token: undefined }));
    await mount();

    await expect(latest!.trySignInSilently()).resolves.toBe(false);
    expect(oidc.manager.signinSilent).not.toHaveBeenCalled();
  });
});
