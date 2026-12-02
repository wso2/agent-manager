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

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ReadToken } from "@agent-management-platform/types";
import type * as ReadTokenApi from "../apis/readToken";
import { mintReadToken, type ReadTokenSource, type TraceScope } from "../apis/readToken";
import { useReadToken } from "./readToken";

// The signed-in session useAuthHooks reports; tests change it between renders.
const auth = vi.hoisted(() => ({
  isAuthenticated: true,
  userInfo: { sub: "user", orgId: "org-id" } as { sub?: string; orgId?: string },
  getToken: async () => "sign-in",
}));

vi.mock("@agent-management-platform/auth", () => ({ useAuthHooks: () => auth }));
vi.mock("../apis/readToken", async (importOriginal) => ({
  ...(await importOriginal<typeof ReadTokenApi>()),
  mintReadToken: vi.fn(),
}));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const mockMint = vi.mocked(mintReadToken);

const SCOPE: TraceScope = { organization: "org", project: "proj", agent: "agent", environment: "dev" };

const NOW = Date.parse("2026-12-02T10:00:00Z");

/** A 15-minute read token numbered n, as observability's module mints it. */
function readToken(n: number): ReadToken {
  const iat = Math.floor(Date.now() / 1000);
  const b64url = (s: string) => btoa(s).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
  return {
    token: `${b64url('{"alg":"RS256"}')}.${b64url(JSON.stringify({ iat, exp: iat + 900 }))}.t${n}`,
    expiresAt: new Date((iat + 900) * 1000).toISOString(),
    queryUrl: "http://localhost:9098",
  };
}

/** Which mint a token came from. */
const n = (t: ReadToken) => t.token.split(".t")[1];

let root: Root | undefined;
let source: ReadTokenSource;

/** Renders useReadToken for scope, or renders it again after auth changed. */
function render(scope: Partial<TraceScope> | undefined = SCOPE) {
  function Probe() {
    source = useReadToken(scope);
    return null;
  }
  root ??= createRoot(document.createElement("div"));
  act(() => {
    root!.render(<Probe />);
  });
}

beforeEach((ctx) => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(NOW);
  let mints = 0;
  mockMint.mockReset();
  mockMint.mockImplementation(async (): Promise<ReadToken> => readToken((mints += 1)));
  // A user of its own per test, so tokens kept by another test are dropped.
  auth.isAuthenticated = true;
  auth.userInfo = { sub: ctx.task.name, orgId: "org-id" };
  localStorage.clear();
  sessionStorage.clear();
});

afterEach(() => {
  act(() => root?.unmount());
  root = undefined;
  vi.useRealTimers();
});

describe("useReadToken", () => {
  it("renews a read token silently before it expires", async () => {
    render();
    expect(n(await source())).toBe("1");
    vi.setSystemTime(NOW + 9 * 60_000);
    expect(n(await source())).toBe("1");
    // Two-thirds of 15 minutes, still 5 minutes before expiry.
    vi.setSystemTime(NOW + 10 * 60_000);
    expect(n(await source())).toBe("2");
    expect(mockMint).toHaveBeenCalledWith(SCOPE, auth.getToken);
  });

  it("mints a new one when asked to renew, as after a 401", async () => {
    render();
    await source();
    expect(n(await source(true))).toBe("2");
  });

  it("drops every read token on sign-out", async () => {
    render();
    await source();
    auth.isAuthenticated = false;
    render();
    await expect(source()).rejects.toThrow();
    auth.isAuthenticated = true;
    render();
    expect(n(await source())).toBe("2");
  });

  it("drops every read token when the organization changes", async () => {
    render();
    await source();
    auth.userInfo = { ...auth.userInfo, orgId: "another-org-id" };
    render();
    expect(n(await source())).toBe("2");
  });

  it("drops every read token when another user signs in", async () => {
    render();
    await source();
    auth.userInfo = { ...auth.userInfo, sub: "another-user" };
    render();
    expect(n(await source())).toBe("2");
  });

  it("keeps read tokens in memory only", async () => {
    const setItem = vi.spyOn(Storage.prototype, "setItem");
    const idb = { open: vi.fn() };
    vi.stubGlobal("indexedDB", idb);
    try {
      render();
      await source();
      await source(true);
      expect(setItem).not.toHaveBeenCalled();
      expect(localStorage.length).toBe(0);
      expect(sessionStorage.length).toBe(0);
      expect(idb.open).not.toHaveBeenCalled();
    } finally {
      setItem.mockRestore();
      vi.unstubAllGlobals();
    }
  });

  it("refuses while the scope is incomplete", async () => {
    render({ organization: "org", project: "proj" });
    await expect(source()).rejects.toThrow("Missing required parameters");
    expect(mockMint).not.toHaveBeenCalled();
  });
});
