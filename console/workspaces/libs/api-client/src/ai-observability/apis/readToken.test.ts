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

import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ReadToken } from "@agent-management-platform/types";
import { httpPOST } from "../../shared/utils";
import { mintReadToken, ReadTokenCache, tokenLifetime, type TraceScope } from "./readToken";

vi.mock("../../shared/utils", () => ({
  httpPOST: vi.fn(),
  moduleBase: (module: string) => `/m/${module}`,
}));

const mockPOST = vi.mocked(httpPOST);

const SCOPE: TraceScope = { organization: "org", project: "proj", agent: "agent", environment: "dev" };

/** A JWT whose payload is claims, base64url-encoded; the signature is not checked here. */
function jwt(claims: object): string {
  const b64url = (s: string) => btoa(s).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
  return `${b64url('{"alg":"RS256"}')}.${b64url(JSON.stringify(claims))}.sig`;
}

beforeEach(() => {
  mockPOST.mockReset();
});

describe("mintReadToken", () => {
  it("asks the observability module for the agent's read token with the sign-in token", async () => {
    const minted = { token: "t", expiresAt: "2026-12-02T10:15:00Z", queryUrl: "http://localhost:9098" };
    mockPOST.mockResolvedValue(new Response(JSON.stringify(minted)));
    await expect(mintReadToken(SCOPE, async () => "sign-in")).resolves.toEqual(minted);
    expect(mockPOST).toHaveBeenCalledWith(
      "/m/observability/read-token",
      { project: "proj", agent: "agent", environment: "dev" },
      { token: "sign-in" },
    );
  });

  it("names no environment when the scope has none", async () => {
    mockPOST.mockResolvedValue(new Response("{}"));
    await mintReadToken({ organization: "org", project: "proj", agent: "agent" });
    expect(mockPOST.mock.calls[0][1]).toEqual({ project: "proj", agent: "agent" });
  });

  it("passes on httpPOST's error", async () => {
    const err = Object.assign(new Error("HTTP error! status: 403"), { status: 403 });
    mockPOST.mockRejectedValue(err);
    await expect(mintReadToken(SCOPE)).rejects.toBe(err);
  });
});

describe("tokenLifetime", () => {
  it("is exp less iat", () => {
    expect(tokenLifetime(jwt({ iat: 1000, exp: 1900 }))).toBe(900_000);
  });

  it.each([
    ["no iat", jwt({ exp: 1900 })],
    ["exp before iat", jwt({ iat: 1900, exp: 1000 })],
    ["not a JWT", "opaque"],
    ["a payload that isn't JSON", "a.b.c"],
  ])("is 0 for %s", (_, token) => {
    expect(tokenLifetime(token)).toBe(0);
  });

  it("reads base64url", () => {
    // This payload's base64url holds both "-" and "_".
    expect(tokenLifetime(jwt({ iat: 1000, exp: 1060, x: ">>>???" }))).toBe(60_000);
  });
});

describe("ReadTokenCache", () => {
  // A minute-long token, from a server whose clock may differ from now; its
  // renewal point is 40 seconds after it arrives.
  let now: number;
  let mints: number;
  let serverClock: number;
  const mint = vi.fn(async (): Promise<ReadToken> => {
    mints += 1;
    const iat = Math.floor(serverClock / 1000);
    return {
      token: jwt({ n: mints, iat, exp: iat + 60 }),
      expiresAt: new Date((iat + 60) * 1000).toISOString(),
      queryUrl: "q",
    };
  });
  const n = (t: ReadToken) => JSON.parse(atob(t.token.split(".")[1].replace(/-/g, "+").replace(/_/g, "/"))).n;

  beforeEach(() => {
    now = Date.parse("2026-12-02T10:00:00Z");
    serverClock = now;
    mints = 0;
    mint.mockClear();
  });

  it("keeps a token until two-thirds of its lifetime, then renews it silently", async () => {
    const cache = new ReadTokenCache(mint, () => now);
    expect(n(await cache.get(SCOPE))).toBe(1);
    now += 39_000;
    expect(n(await cache.get(SCOPE))).toBe(1);
    now += 1_000;
    expect(n(await cache.get(SCOPE))).toBe(2);
    expect(mint).toHaveBeenCalledTimes(2);
  });

  it("counts the lifetime from the token, whatever the browser's clock says", async () => {
    // The browser's clock is 10 minutes ahead of the server's: by it, the
    // token expired before it arrived.
    serverClock = now - 10 * 60_000;
    const cache = new ReadTokenCache(mint, () => now);
    await cache.get(SCOPE);
    now += 39_000;
    expect(n(await cache.get(SCOPE))).toBe(1);
    expect(mint).toHaveBeenCalledTimes(1);
  });

  it("mints a new token when asked to renew", async () => {
    const cache = new ReadTokenCache(mint, () => now);
    await cache.get(SCOPE);
    expect(n(await cache.get(SCOPE, true))).toBe(2);
    expect(n(await cache.get(SCOPE))).toBe(2);
  });

  it("shares one mint among concurrent calls for a scope", async () => {
    const cache = new ReadTokenCache(mint, () => now);
    const [a, b] = await Promise.all([cache.get(SCOPE), cache.get(SCOPE)]);
    expect([n(a), n(b)]).toEqual([1, 1]);
    expect(mint).toHaveBeenCalledTimes(1);
  });

  it("keeps one token per organization, project, agent and environment", async () => {
    const cache = new ReadTokenCache(mint, () => now);
    const scopes: TraceScope[] = [
      SCOPE,
      { ...SCOPE, organization: "other" },
      { ...SCOPE, project: "other" },
      { ...SCOPE, agent: "other" },
      { ...SCOPE, environment: "other" },
      { ...SCOPE, environment: undefined },
    ];
    for (const scope of scopes) await cache.get(scope);
    for (const scope of scopes) await cache.get(scope);
    expect(mint).toHaveBeenCalledTimes(scopes.length);
  });

  it("drops every token on clear, and keeps none minted before it", async () => {
    let release: () => void = () => undefined;
    const slow = vi.fn(
      (): Promise<ReadToken> =>
        new Promise((resolve) => {
          release = () => resolve({ token: jwt({ iat: 0, exp: 60 }), expiresAt: "", queryUrl: "q" });
        }),
    );
    const cache = new ReadTokenCache(slow, () => now);
    const inFlight = cache.get(SCOPE);
    cache.clear();
    release();
    await inFlight;
    cache.get(SCOPE);
    expect(slow).toHaveBeenCalledTimes(2);
  });

  it("renews at the next call when the lifetime can't be read", async () => {
    const odd = vi.fn(async (): Promise<ReadToken> => ({ token: "t", expiresAt: "soon", queryUrl: "q" }));
    const cache = new ReadTokenCache(odd, () => now);
    await cache.get(SCOPE);
    await cache.get(SCOPE);
    expect(odd).toHaveBeenCalledTimes(2);
  });
});
