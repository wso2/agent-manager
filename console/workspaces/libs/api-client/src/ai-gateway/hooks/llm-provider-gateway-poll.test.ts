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
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";

const logout = vi.hoisted(() => vi.fn());

vi.mock("@agent-management-platform/views", () => ({
  useSnackBar: () => ({ pushSnackBar: vi.fn() }),
  useIsUIModuleInstalled: () => true,
}));
vi.mock("@agent-management-platform/auth", () => ({
  useAuthHooks: () => ({ getToken: async () => "t", isAuthenticated: true, logout }),
}));
vi.mock("../../acp-core/hooks/telemetry", () => ({
  ConsoleAction: {}, markSessionExpired: vi.fn(), useTrack: () => ({ track: vi.fn() }),
}));
vi.mock("../apis/llm-provider-gateway", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  listLLMDeployments: vi.fn(),
  listLLMProviderAPIKeys: vi.fn(),
}));

import { listLLMDeployments, listLLMProviderAPIKeys } from "../apis/llm-provider-gateway";
import { useListLLMDeployments, useListLLMProvidersAPIKeys } from "./llm-provider-gateway";
import { markSessionExpired } from "../../acp-core/hooks/telemetry";
import { POLL_INTERVAL } from "../../shared/utils";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const params = { orgName: "o", providerId: "p" };

let unmount: (() => void) | undefined;
afterEach(() => unmount?.());

describe("useListLLMDeployments", () => {
  it.each([
    [["DEPLOYED", "DEPLOYING"], POLL_INTERVAL],
    [["UNDEPLOYING"], POLL_INTERVAL],
    [["DEPLOYED", "FAILED", "ARCHIVED"], false],
    [[], false],
  ] as const)("with statuses %j polls at %s", async (statuses, interval) => {
    vi.mocked(listLLMDeployments).mockResolvedValueOnce(
      statuses.map((status) => ({ status })) as never,
    );
    const qc = new QueryClient();
    const Probe = () => {
      useListLLMDeployments(params);
      return null;
    };
    const root = createRoot(document.createElement("div"));
    await act(async () =>
      root.render(createElement(QueryClientProvider, { client: qc }, createElement(Probe))),
    );
    unmount = () => act(() => root.unmount());
    await act(async () => { await new Promise((r) => setTimeout(r, 20)); });
    const query = qc.getQueryCache().find({ queryKey: ["llm-deployments", params, undefined] })!;
    const refetchInterval = query.observers[0].options.refetchInterval;
    expect(typeof refetchInterval === "function" ? refetchInterval(query) : refetchInterval).toBe(interval);
  });
});

describe("useListLLMProvidersAPIKeys", () => {
  it("lists the keys of several providers, and a provider that fails adds none", async () => {
    vi.mocked(listLLMProviderAPIKeys).mockImplementation(async ({ providerId }) => {
      if (providerId === "u2") throw new Error("no API key auth");
      return { keys: [{ name: "team-alpha-key" }] } as never;
    });
    let seen: ReturnType<typeof useListLLMProvidersAPIKeys> | undefined;
    const Probe = () => {
      seen = useListLLMProvidersAPIKeys("acme", ["u1", "u2"]);
      return null;
    };
    const root = createRoot(document.createElement("div"));
    await act(async () =>
      root.render(
        createElement(QueryClientProvider, { client: new QueryClient() }, createElement(Probe)),
      ),
    );
    unmount = () => act(() => root.unmount());
    await act(async () => { await new Promise((r) => setTimeout(r, 20)); });
    expect(seen?.keys).toEqual([{ providerId: "u1", key: { name: "team-alpha-key" } }]);
    expect(seen?.isLoading).toBe(false);
  });
});

describe("useListLLMProvidersAPIKeys failures", () => {
  it.each([
    [500, true, undefined],
    [403, false, undefined],
    [501, false, { code: "module_disabled" }],
  ] as const)("a provider answering %i counts as failed: %s", async (status, failed, body) => {
    vi.mocked(listLLMProviderAPIKeys).mockImplementation(async ({ providerId }) => {
      if (providerId === "u2") throw Object.assign(new Error("HTTP error"), { status, body });
      return { keys: [{ name: "team-alpha-key" }] } as never;
    });
    let seen: ReturnType<typeof useListLLMProvidersAPIKeys> | undefined;
    const Probe = () => {
      seen = useListLLMProvidersAPIKeys("o", ["u1", "u2"]);
      return null;
    };
    const root = createRoot(document.createElement("div"));
    await act(async () =>
      root.render(
        createElement(QueryClientProvider, { client: new QueryClient() }, createElement(Probe)),
      ),
    );
    unmount = () => act(() => root.unmount());
    await act(async () => { await new Promise((r) => setTimeout(r, 20)); });
    expect(seen?.keys.map((k) => k.providerId)).toEqual(["u1"]);
    expect(seen?.failed).toBe(failed);
  });
});

describe("useListLLMProvidersAPIKeys session", () => {
  it("hands an expired session to the shared handler", async () => {
    vi.mocked(markSessionExpired).mockClear();
    vi.mocked(listLLMProviderAPIKeys).mockImplementation(async () => {
      throw Object.assign(new Error("HTTP error"), { status: 401 });
    });
    const Probe = () => {
      useListLLMProvidersAPIKeys("o", ["u1"]);
      return null;
    };
    const root = createRoot(document.createElement("div"));
    await act(async () =>
      root.render(
        createElement(QueryClientProvider, { client: new QueryClient() }, createElement(Probe)),
      ),
    );
    unmount = () => act(() => root.unmount());
    await act(async () => { await new Promise((r) => setTimeout(r, 20)); });
    expect(markSessionExpired).toHaveBeenCalled();
  });

  it("signs out when the sign-in is no longer valid", async () => {
    logout.mockClear();
    vi.mocked(listLLMProviderAPIKeys).mockImplementation(async () => {
      throw Object.assign(new Error("invalid token"), { code: "SPA-AUTH_CLIENT-VM-IV02" });
    });
    const Probe = () => {
      useListLLMProvidersAPIKeys("o", ["u1"]);
      return null;
    };
    const root = createRoot(document.createElement("div"));
    await act(async () =>
      root.render(
        createElement(QueryClientProvider, { client: new QueryClient() }, createElement(Probe)),
      ),
    );
    unmount = () => act(() => root.unmount());
    await act(async () => { await new Promise((r) => setTimeout(r, 20)); });
    expect(logout).toHaveBeenCalled();
  });

  it("signs out when one provider answers 401 and another says the sign-in is no longer valid", async () => {
    logout.mockClear();
    vi.mocked(listLLMProviderAPIKeys).mockImplementation(async ({ providerId }) => {
      throw providerId === "u1"
        ? Object.assign(new Error("unauthorized"), { status: 401 })
        : Object.assign(new Error("invalid token"), { code: "SPA-AUTH_CLIENT-VM-IV02" });
    });
    const Probe = () => {
      useListLLMProvidersAPIKeys("o", ["u1", "u2"]);
      return null;
    };
    const root = createRoot(document.createElement("div"));
    await act(async () =>
      root.render(
        createElement(QueryClientProvider, { client: new QueryClient() }, createElement(Probe)),
      ),
    );
    unmount = () => act(() => root.unmount());
    await act(async () => { await new Promise((r) => setTimeout(r, 20)); });
    expect(logout).toHaveBeenCalled();
  });
});
