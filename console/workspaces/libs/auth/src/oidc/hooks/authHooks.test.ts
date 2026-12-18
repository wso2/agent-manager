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

import { ErrorResponse } from "oidc-client-ts";
import { act, createElement, StrictMode } from "react";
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
    addAccessTokenExpiring: vi.fn(),
    addAccessTokenExpired: vi.fn(),
    removeUserLoaded: vi.fn(),
    removeUserUnloaded: vi.fn(),
    removeAccessTokenExpiring: vi.fn(),
    removeAccessTokenExpired: vi.fn(),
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

async function mount(search = "", strict = false) {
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
    const tree = createElement(AuthProvider, null, createElement(Probe));
    root!.render(strict ? createElement(StrictMode, null, tree) : tree);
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
  window.sessionStorage.clear();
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

  it("shows why a failed callback failed instead of waiting forever", async () => {
    oidc.manager.signinRedirectCallback.mockRejectedValue(new Error("userinfo failed"));

    await mount("?code=c&state=s");

    expect(latest!.isAuthenticated).toBe(false);
    expect(latest!.signInError).toBe("userinfo failed");
    expect(window.location.search).toBe("");
  });

  it("shows the provider's error instead of sending the user back to it", async () => {
    oidc.manager.signinRedirectCallback.mockRejectedValue(
      new ErrorResponse({ error: "access_denied", error_description: "Not assigned" }),
    );
    await mount("?error=access_denied&error_description=Not%20assigned&state=s");

    expect(latest!.isAuthenticated).toBe(false);
    expect(latest!.signInError).toBe("Not assigned");
    expect(window.location.search).toBe("");
  });

  it("keeps the page a sign-in the provider refused was returning to", async () => {
    oidc.manager.signinRedirectCallback.mockRejectedValue(
      new ErrorResponse({
        error: "access_denied",
        error_description: "Not assigned",
        userState: { returnTo: "/org/default/agents" },
      }),
    );
    await mount("?error=access_denied&error_description=Not%20assigned&state=s");

    expect(latest!.signInError).toBe("Not assigned");
    expect(latest!.returnPath).toBe("/org/default/agents");
  });

  it("shows a provider error that carries no sign-in state", async () => {
    await mount("?error=access_denied&error_description=Not%20assigned");

    expect(oidc.manager.signinRedirectCallback).not.toHaveBeenCalled();
    expect(latest!.signInError).toBe("Not assigned");
  });

  it("signs out when the token expires and there is no refresh token", async () => {
    oidc.manager.getUser.mockResolvedValue(signedIn({ refresh_token: undefined, expired: true }));
    await mount();

    const expired = oidc.manager.events.addAccessTokenExpired.mock.calls[0][0] as () => void;
    await act(async () => expired());

    expect(oidc.manager.removeUser).toHaveBeenCalled();
  });

  it("keeps a session another tab stored when an old session's expiry fires", async () => {
    oidc.manager.getUser.mockResolvedValue(signedIn({ refresh_token: undefined }));
    await mount();
    oidc.manager.getUser.mockResolvedValue(
      signedIn({ access_token: "new", refresh_token: undefined, profile: { sub: "admin", email: "admin@example.com" } }),
    );

    const expired = oidc.manager.events.addAccessTokenExpired.mock.calls[0][0] as () => void;
    await act(async () => expired());

    expect(oidc.manager.removeUser).not.toHaveBeenCalled();
    expect(latest!.userInfo.email).toBe("admin@example.com");
  });

  it("renews with the refresh token before the token expires", async () => {
    oidc.manager.getUser.mockResolvedValue(signedIn());
    oidc.manager.signinSilent.mockResolvedValue(signedIn({ access_token: "renewed" }));
    await mount();

    const expiring = oidc.manager.events.addAccessTokenExpiring.mock.calls[0][0] as () => void;
    await act(async () => expiring());

    expect(oidc.manager.signinSilent).toHaveBeenCalledTimes(1);
  });

  it("signs out when the provider refuses the refresh token", async () => {
    oidc.manager.getUser.mockResolvedValue(signedIn({ expired: true }));
    oidc.manager.signinSilent.mockRejectedValue(new ErrorResponse({ error: "invalid_grant" }));
    await mount();

    await expect(latest!.getToken()).resolves.toBe("");
    expect(oidc.manager.removeUser).toHaveBeenCalled();
  });

  it("renews once for requests that find the token expired together", async () => {
    oidc.manager.getUser.mockResolvedValue(signedIn({ expired: true }));
    let finish: (user: unknown) => void = () => {};
    oidc.manager.signinSilent.mockReturnValue(new Promise((resolve) => (finish = resolve)));
    await mount();

    const tokens = Promise.all([latest!.getToken(), latest!.getToken(), latest!.getToken()]);
    await act(async () => {});
    finish(signedIn({ access_token: "renewed" }));

    await expect(tokens).resolves.toEqual(["renewed", "renewed", "renewed"]);
    expect(oidc.manager.signinSilent).toHaveBeenCalledTimes(1);
  });

  it("asks the provider to sign in again after a sign-out it could not end", async () => {
    oidc.manager.getUser.mockResolvedValue(signedIn());
    oidc.manager.metadataService.getEndSessionEndpoint.mockResolvedValue(undefined);
    const assign = vi.fn();
    const location = vi
      .spyOn(window, "location", "get")
      .mockReturnValue({ ...window.location, assign } as Location);
    await mount();
    await latest!.logout();
    location.mockRestore();

    latest!.login("/");
    expect(oidc.manager.signinRedirect).toHaveBeenLastCalledWith({ state: { returnTo: "/" }, prompt: "login" });
    latest!.login("/");
    expect(oidc.manager.signinRedirect).toHaveBeenLastCalledWith({ state: { returnTo: "/" } });
  });

  it("keeps the session when renewing fails for a reason that may pass", async () => {
    oidc.manager.getUser.mockResolvedValue(signedIn({ expired: true }));
    oidc.manager.signinSilent.mockRejectedValue(new TypeError("Failed to fetch"));
    await mount();

    await expect(latest!.getToken()).resolves.toBe("");
    expect(oidc.manager.removeUser).not.toHaveBeenCalled();
  });

  it("uses the token another tab renewed instead of renewing again", async () => {
    const locks = { request: vi.fn((_name: string, run: () => Promise<unknown>) => run()) };
    Object.defineProperty(navigator, "locks", { configurable: true, value: locks });
    oidc.manager.getUser
      .mockResolvedValueOnce(signedIn({ expired: true }))
      .mockResolvedValueOnce(signedIn({ expired: true }))
      .mockResolvedValue(signedIn({ access_token: "from-other-tab" }));
    await mount();

    await expect(latest!.getToken()).resolves.toBe("from-other-tab");
    expect(locks.request).toHaveBeenCalledWith("amp-oidc-renew", expect.any(Function));
    expect(oidc.manager.signinSilent).not.toHaveBeenCalled();
    Reflect.deleteProperty(navigator, "locks");
  });

  it("does not renew through the provider's page when another tab dropped the refresh token", async () => {
    oidc.manager.getUser
      .mockResolvedValueOnce(signedIn({ expired: true }))
      .mockResolvedValueOnce(signedIn({ expired: true }))
      .mockResolvedValue(null);
    await mount();

    await expect(latest!.getToken()).resolves.toBe("");
    expect(oidc.manager.signinSilent).not.toHaveBeenCalled();
  });

  it("completes the callback once under StrictMode and keeps the return page", async () => {
    oidc.manager.signinRedirectCallback.mockResolvedValue(
      signedIn({ state: { returnTo: "/org/default/projects" } }),
    );

    await mount("?code=c&state=s", true);

    expect(oidc.manager.signinRedirectCallback).toHaveBeenCalledTimes(1);
    expect(latest!.returnPath).toBe("/org/default/projects");
    expect(latest!.signInError).toBeUndefined();
  });

  it("keeps the provider's error under StrictMode", async () => {
    oidc.manager.signinRedirectCallback.mockRejectedValue(
      new ErrorResponse({ error: "access_denied", error_description: "Not assigned" }),
    );
    await mount("?error=access_denied&error_description=Not%20assigned&state=s", true);

    expect(latest!.signInError).toBe("Not assigned");
  });

  it("shows why sign-in could not start", async () => {
    oidc.manager.signinRedirect.mockRejectedValue(new Error("discovery failed"));
    await mount();

    await act(async () => latest!.login("/"));

    expect(latest!.signInError).toBe("discovery failed");
  });

  it("still leaves when the browser refuses to store the sign-out marker", async () => {
    oidc.manager.getUser.mockResolvedValue(signedIn());
    oidc.manager.metadataService.getEndSessionEndpoint.mockResolvedValue(undefined);
    const assign = vi.fn();
    vi.spyOn(window, "location", "get").mockReturnValue({ ...window.location, assign } as Location);
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new DOMException("full", "QuotaExceededError");
    });
    await mount();

    await latest!.logout();

    expect(assign).toHaveBeenCalledWith(`${SIGN_OUT_URL}?reauthenticate=1`);
    vi.restoreAllMocks();
  });

  it("keeps the session when the provider is only briefly unavailable", async () => {
    oidc.manager.getUser.mockResolvedValue(signedIn({ expired: true }));
    oidc.manager.signinSilent.mockRejectedValue(new ErrorResponse({ error: "temporarily_unavailable" }));
    await mount();

    await expect(latest!.getToken()).resolves.toBe("");
    expect(oidc.manager.removeUser).not.toHaveBeenCalled();
  });

  it("keeps a session another tab renewed when this tab's renewal is refused", async () => {
    oidc.manager.getUser
      .mockResolvedValueOnce(signedIn({ expired: true }))
      .mockResolvedValueOnce(signedIn({ expired: true }))
      .mockResolvedValueOnce(signedIn({ expired: true }))
      .mockResolvedValue(signedIn({ access_token: "from-other-tab" }));
    oidc.manager.signinSilent.mockRejectedValue(new ErrorResponse({ error: "invalid_grant" }));
    await mount();

    await latest!.getToken();
    expect(oidc.manager.removeUser).not.toHaveBeenCalled();
  });

  it("carries the sign-in-again hint in the URL when storage refuses it", async () => {
    oidc.manager.getUser.mockResolvedValue(signedIn());
    oidc.manager.metadataService.getEndSessionEndpoint.mockResolvedValue(undefined);
    const assign = vi.fn();
    const location = vi
      .spyOn(window, "location", "get")
      .mockReturnValue({ ...window.location, assign } as Location);
    const setItem = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new DOMException("full", "QuotaExceededError");
    });
    await mount();
    await latest!.logout();
    location.mockRestore();
    setItem.mockRestore();

    expect(assign).toHaveBeenCalledWith(`${SIGN_OUT_URL}?reauthenticate=1`);
    await mount("?reauthenticate=1");
    latest!.login("/");
    expect(oidc.manager.signinRedirect).toHaveBeenLastCalledWith({ state: { returnTo: "/" }, prompt: "login" });
  });

  it("puts the sign-in-again hint before a sign-out URL's fragment", async () => {
    oidc.manager.getUser.mockResolvedValue(signedIn());
    oidc.manager.metadataService.getEndSessionEndpoint.mockResolvedValue(undefined);
    const assign = vi.fn();
    await mount();
    type Runtime = { __RUNTIME_CONFIG__: { authConfig: Record<string, string> } };
    const runtime = window as unknown as Runtime;
    runtime.__RUNTIME_CONFIG__.authConfig.afterSignOutUrl = "/login#signed-out";
    const location = vi
      .spyOn(window, "location", "get")
      .mockReturnValue({ ...window.location, assign } as Location);
    const setItem = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new DOMException("full", "QuotaExceededError");
    });

    await latest!.logout();
    location.mockRestore();
    setItem.mockRestore();

    expect(assign).toHaveBeenCalledWith("/login?reauthenticate=1#signed-out");
  });

  it("decides to sign out inside the tabs' shared lock", async () => {
    let locked = false;
    const locks = {
      request: vi.fn(async (_name: string, run: () => Promise<unknown>) => {
        locked = true;
        try {
          return await run();
        } finally {
          locked = false;
        }
      }),
    };
    Object.defineProperty(navigator, "locks", { configurable: true, value: locks });
    oidc.manager.getUser.mockResolvedValue(signedIn({ expired: true }));
    oidc.manager.signinSilent.mockRejectedValue(new ErrorResponse({ error: "invalid_grant" }));
    let removedWhileLocked: boolean | undefined;
    oidc.manager.removeUser.mockImplementation(async () => {
      removedWhileLocked = locked;
    });
    await mount();

    await latest!.getToken();
    expect(removedWhileLocked).toBe(true);
    Reflect.deleteProperty(navigator, "locks");
  });
  it("signs out under the tabs' shared lock, after a renewal holding it", async () => {
    // A lock that queues callers by name, as Web Locks do.
    const queues = new Map<string, Promise<unknown>>();
    const requested: string[] = [];
    const locks = {
      request: vi.fn((name: string, run: () => Promise<unknown>) => {
        requested.push(name);
        const result = (queues.get(name) ?? Promise.resolve()).then(run);
        queues.set(name, result.catch(() => undefined));
        return result;
      }),
    };
    Object.defineProperty(navigator, "locks", { configurable: true, value: locks });
    const assign = vi.fn();
    const location = vi
      .spyOn(window, "location", "get")
      .mockReturnValue({ ...window.location, assign } as Location);

    for (const endSession of ["https://idp/end", undefined]) {
      oidc.manager = makeManager();
      oidc.manager.getUser.mockResolvedValue(signedIn({ expired: true, id_token: "id" }));
      oidc.manager.metadataService.getEndSessionEndpoint.mockResolvedValue(endSession);
      let finishRenewal!: (user: unknown) => void;
      const renewal = new Promise((resolve) => (finishRenewal = resolve));
      oidc.manager.signinSilent.mockReturnValue(renewal);
      await mount();

      const token = latest!.getToken();
      await act(async () => {});
      const leaving = latest!.logout();
      await act(async () => {});
      expect(oidc.manager.removeUser).not.toHaveBeenCalled();

      finishRenewal(signedIn({ access_token: "renewed" }));
      await act(async () => {
        await token;
        await leaving;
      });
      expect(oidc.manager.removeUser).toHaveBeenCalled();
      if (endSession) {
        // The redirect itself runs outside the lock, so a navigation the user
        // stops cannot hold it.
        expect(oidc.manager.signoutRedirect).toHaveBeenCalledWith({ id_token_hint: "id" });
      } else {
        expect(assign).toHaveBeenCalled();
      }
      act(() => root?.unmount());
    }
    expect(new Set(requested)).toEqual(new Set(["amp-oidc-renew"]));
    expect(requested.length).toBe(4);
    location.mockRestore();
    Reflect.deleteProperty(navigator, "locks");
  });

  it("does not hold the tabs' lock while the sign-out redirect is pending", async () => {
    let locked = false;
    const locks = {
      request: vi.fn(async (_name: string, run: () => Promise<unknown>) => {
        locked = true;
        try {
          return await run();
        } finally {
          locked = false;
        }
      }),
    };
    Object.defineProperty(navigator, "locks", { configurable: true, value: locks });
    oidc.manager.getUser.mockResolvedValue(signedIn());
    oidc.manager.metadataService.getEndSessionEndpoint.mockResolvedValue("https://idp/end");
    let lockedDuringRedirect: boolean | undefined;
    oidc.manager.signoutRedirect.mockImplementation(() => {
      lockedDuringRedirect = locked;
      return new Promise(() => {});
    });
    await mount();

    void latest!.logout();
    await act(async () => {});
    Reflect.deleteProperty(navigator, "locks");

    expect(lockedDuringRedirect).toBe(false);
  });

  it("shows the session another tab renewed when it uses that tab's token", async () => {
    oidc.manager.getUser.mockResolvedValue(signedIn({ access_token: "old", profile: { sub: "admin" } }));
    await mount();
    oidc.manager.getUser.mockResolvedValue(
      signedIn({ access_token: "new", profile: { sub: "admin", email: "admin@example.com" } }),
    );

    await act(async () => {
      await expect(latest!.getToken()).resolves.toBe("new");
    });

    expect(latest!.userInfo.email).toBe("admin@example.com");
    expect(oidc.manager.signinSilent).not.toHaveBeenCalled();
  });

  it("shows the session another tab renewed while this one waited to renew", async () => {
    oidc.manager.getUser
      .mockResolvedValueOnce(signedIn({ expired: true }))
      .mockResolvedValueOnce(signedIn({ expired: true }))
      .mockResolvedValue(signedIn({ access_token: "new", profile: { sub: "admin", email: "admin@example.com" } }));
    await mount();

    await act(async () => {
      await expect(latest!.getToken()).resolves.toBe("new");
    });

    expect(latest!.userInfo.email).toBe("admin@example.com");
  });

  it("still asks for the sign-in form when the first try after sign-out could not start", async () => {
    oidc.manager.getUser.mockResolvedValue(signedIn());
    oidc.manager.metadataService.getEndSessionEndpoint.mockResolvedValue(undefined);
    const assign = vi.fn();
    const location = vi
      .spyOn(window, "location", "get")
      .mockReturnValue({ ...window.location, assign } as Location);
    await mount();
    await latest!.logout();
    location.mockRestore();
    oidc.manager.signinRedirect.mockRejectedValueOnce(new Error("discovery failed"));
    // Storage refuses the marker back, too: it is kept in memory.
    const setItem = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("quota");
    });
    await act(async () => latest!.login("/"));
    setItem.mockRestore();

    latest!.login("/");
    expect(oidc.manager.signinRedirect).toHaveBeenLastCalledWith({ state: { returnTo: "/" }, prompt: "login" });
  });
});
