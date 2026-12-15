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
import { QueryClient } from "@tanstack/react-query";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AgentSetup, ObservabilityPlane } from "@agent-management-platform/types";
import { renderHook, testQueryClient, waitFor, type RenderedHook } from "../../test-utils/render-hook";

const ui = vi.hoisted(() => ({
  pushSnackBar: vi.fn(),
  installed: true as boolean | undefined,
  getToken: async () => "tok",
}));
const api = vi.hoisted(() => ({
  getObservabilityPlane: vi.fn(),
  connectObservabilityPlane: vi.fn(),
  rotateObservabilityPlaneCredential: vi.fn(),
  disconnectObservabilityPlane: vi.fn(),
}));
const setupApi = vi.hoisted(() => ({ getAgentSetup: vi.fn() }));

vi.mock("@agent-management-platform/views", () => ({
  useSnackBar: () => ({ pushSnackBar: ui.pushSnackBar }),
  useIsUIModuleInstalled: () => ui.installed,
}));
vi.mock("@agent-management-platform/auth", () => ({
  useAuthHooks: () => ({ getToken: ui.getToken, isAuthenticated: true, logout: vi.fn() }),
}));
vi.mock("../../acp-core/hooks/telemetry", () => ({
  ConsoleAction: {}, markSessionExpired: vi.fn(), useTrack: () => ({ track: vi.fn() }),
}));
vi.mock("../apis/plane", () => api);
vi.mock("../apis/setup", () => setupApi);

import { useAgentSetup } from "./setup";
import {
  useConnectObservabilityPlane,
  useDisconnectObservabilityPlane,
  useObservabilityPlane,
  useRotateObservabilityPlaneCredential,
} from "./plane";

const SHARED: AgentSetup = {
  otlpEndpoint: "http://localhost:4318",
  queryUrl: "http://localhost:9098",
  plane: "shared",
};
const ADDRESSES = {
  otlpEndpoint: "https://otel.acme.example.com",
  gatewayOtlpEndpoint: "https://gateway-otel.acme.example.com:4319",
  queryUrl: "https://traces.acme.example.com",
};
const OWN: AgentSetup = { ...ADDRESSES, plane: "own", sharedQueryUrl: SHARED.queryUrl };
const PLANE: ObservabilityPlane = {
  ...ADDRESSES,
  credentialId: "cred-1",
  connectedAt: "2026-12-15T00:00:00Z",
  connected: false,
};

let rendered: RenderedHook<unknown>[] = [];
const keep = <T,>(hook: RenderedHook<T>) => {
  rendered.push(hook as RenderedHook<unknown>);
  return hook;
};

/** Everything the client holds, as text: the credential must be in none of it. */
const cached = (hook: RenderedHook<unknown>) =>
  JSON.stringify([
    hook.client.getQueryCache().getAll().map((q) => q.state.data),
    hook.client.getMutationCache().getAll().map((m) => m.state.data),
  ]);

beforeEach(() => {
  ui.installed = true;
  setupApi.getAgentSetup.mockResolvedValue(SHARED);
  api.getObservabilityPlane.mockResolvedValue(PLANE);
});

afterEach(() => {
  rendered.forEach((hook) => hook.unmount());
  rendered = [];
  vi.resetAllMocks();
});

describe("useObservabilityPlane", () => {
  it("reads the plane only when asked and while the module is on", async () => {
    keep(await renderHook(() => useObservabilityPlane(false)));
    ui.installed = undefined;
    keep(await renderHook(() => useObservabilityPlane(true)));
    expect(api.getObservabilityPlane).not.toHaveBeenCalled();

    ui.installed = true;
    const hook = keep(await renderHook(() => useObservabilityPlane(true)));
    await waitFor(() => hook.result.current.data !== undefined);
    expect(hook.result.current.data).toEqual(PLANE);
    expect(api.getObservabilityPlane).toHaveBeenCalledWith(ui.getToken);
  });

  it("reads a plane that is gone as none, in place of the one read before", async () => {
    const client = testQueryClient();
    client.setQueryData(["observability-plane"], { ...PLANE, connected: true });
    api.getObservabilityPlane.mockRejectedValue(
      Object.assign(new Error("HTTP error! status: 404"), { status: 404 }),
    );
    const hook = keep(await renderHook(() => useObservabilityPlane(true), { client }));
    await waitFor(() => hook.result.current.data === null);
    expect(hook.result.current.isError).toBe(false);
  });

  it("reads it again while polling, until the caller stops", async () => {
    keep(await renderHook(() => useObservabilityPlane(true, 10)));
    await waitFor(() => api.getObservabilityPlane.mock.calls.length >= 3);
  });
});

describe("useAgentSetup", () => {
  // The app's own query defaults.
  const appClient = () =>
    new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: 8000 } } });

  it("uses a setup read in the last 8 seconds, as the app's queries do", async () => {
    const client = appClient();
    client.setQueryData(["observability-setup"], SHARED);
    const drawer = keep(await renderHook(() => useAgentSetup(), { client }));
    expect(drawer.result.current.data).toEqual(SHARED);
    expect(setupApi.getAgentSetup).not.toHaveBeenCalled();
  });

  it("reads the setup again once older, so a plane connected elsewhere shows", async () => {
    const client = appClient();
    client.setQueryData(["observability-setup"], SHARED, { updatedAt: Date.now() - 9000 });
    setupApi.getAgentSetup.mockResolvedValue(OWN);

    // The drawer and the Traces page read it through this hook.
    const drawer = keep(await renderHook(() => useAgentSetup(true), { client }));
    await waitFor(() => drawer.result.current.data?.plane === "own");
    expect(drawer.result.current.data?.otlpEndpoint).toBe(OWN.otlpEndpoint);
  });

  it("asks nothing while the module is off", async () => {
    ui.installed = false;
    keep(await renderHook(() => useAgentSetup()));
    expect(setupApi.getAgentSetup).not.toHaveBeenCalled();
  });
});

describe("useConnectObservabilityPlane", () => {
  it("connects, and the drawer then shows the organization's own address", async () => {
    const credential = crypto.randomUUID();
    api.connectObservabilityPlane.mockResolvedValue({ plane: PLANE, credential });
    const client = testQueryClient();
    client.setQueryData(["span-key", "o", "p", "a", "default"], { token: "signed-by-shared" });
    const drawer = keep(await renderHook(() => useAgentSetup(true), { client }));
    await waitFor(() => drawer.result.current.data?.otlpEndpoint === SHARED.otlpEndpoint);

    const page = await renderHook(() => useConnectObservabilityPlane(), { client });
    setupApi.getAgentSetup.mockResolvedValue(OWN);
    let answer: unknown;
    await act(async () => {
      answer = await page.result.current.mutateAsync(ADDRESSES);
    });

    expect(answer).toEqual({ plane: PLANE, credential });
    expect(api.connectObservabilityPlane).toHaveBeenCalledWith(ADDRESSES, ui.getToken);
    await waitFor(() => drawer.result.current.data?.otlpEndpoint === ADDRESSES.otlpEndpoint);
    // A key the shared plane signed would be refused by the new collector.
    expect(client.getQueryData(["span-key", "o", "p", "a", "default"])).toBeUndefined();
    expect(ui.pushSnackBar).not.toHaveBeenCalled();

    // Once the page that shows it is gone, the browser keeps the credential nowhere.
    page.unmount();
    await waitFor(() => client.getMutationCache().getAll().length === 0);
    expect(cached(drawer)).not.toContain(credential);
  });

  it("forgets a plane read before, so the wait for the new one never starts at Connected", async () => {
    const credential = crypto.randomUUID();
    api.connectObservabilityPlane.mockResolvedValue({ plane: PLANE, credential });
    const client = testQueryClient();
    client.setQueryData(["observability-plane"], { ...PLANE, connected: true });
    const page = keep(await renderHook(() => useConnectObservabilityPlane(), { client }));
    await act(async () => {
      await page.result.current.mutateAsync(ADDRESSES);
    });
    expect(client.getQueryData(["observability-plane"])).toBeUndefined();

    let release: (plane: ObservabilityPlane) => void = () => {};
    api.getObservabilityPlane.mockReturnValue(new Promise((resolve) => (release = resolve)));
    const wait = keep(await renderHook(() => useObservabilityPlane(true, 3000), { client }));
    expect(wait.result.current.data).toBeUndefined();
    await act(async () => release(PLANE));
    await waitFor(() => wait.result.current.data?.connected === false);
  });

  it("leaves a failure to the page, with no toast and nothing changed", async () => {
    api.connectObservabilityPlane.mockRejectedValue(
      Object.assign(new Error("queryUrl must be https unless its host is this machine"), { status: 400 }),
    );
    const client = testQueryClient();
    client.setQueryData(["observability-setup"], SHARED);
    const page = keep(await renderHook(() => useConnectObservabilityPlane(), { client }));

    let failure: unknown;
    await act(async () => {
      failure = await page.result.current.mutateAsync(ADDRESSES).catch((e: unknown) => e);
    });

    expect((failure as Error).message).toMatch(/queryUrl must be https/);
    expect(ui.pushSnackBar).not.toHaveBeenCalled();
    expect(client.getQueryState(["observability-setup"])?.isInvalidated).toBe(false);
  });
});

describe("useRotateObservabilityPlaneCredential", () => {
  it("returns the new credential once and reads the plane again", async () => {
    const credential = crypto.randomUUID();
    api.rotateObservabilityPlaneCredential.mockResolvedValue({ plane: PLANE, credential });
    const client = testQueryClient();
    client.setQueryData(["observability-plane"], PLANE);
    client.setQueryData(["observability-setup"], OWN);
    const page = await renderHook(() => useRotateObservabilityPlaneCredential(), { client });

    let answer: unknown;
    await act(async () => {
      answer = await page.result.current.mutateAsync();
    });

    expect(answer).toEqual({ plane: PLANE, credential });
    expect(client.getQueryState(["observability-plane"])?.isInvalidated).toBe(true);
    expect(client.getQueryState(["observability-setup"])?.isInvalidated).toBe(false);
    page.unmount();
    await waitFor(() => client.getMutationCache().getAll().length === 0);
  });
});

describe("useDisconnectObservabilityPlane", () => {
  it("goes back to the shared plane and forgets the plane and its span keys", async () => {
    api.disconnectObservabilityPlane.mockResolvedValue(undefined);
    setupApi.getAgentSetup.mockResolvedValue(OWN);
    const client = testQueryClient();
    client.setQueryData(["observability-plane"], PLANE);
    client.setQueryData(["span-key", "o", "p", "a", "default"], { token: "signed-by-own" });
    const drawer = keep(await renderHook(() => useAgentSetup(true), { client }));
    await waitFor(() => drawer.result.current.data?.plane === "own");
    const page = keep(await renderHook(() => useDisconnectObservabilityPlane(), { client }));

    setupApi.getAgentSetup.mockResolvedValue(SHARED);
    await act(async () => {
      await page.result.current.mutateAsync();
    });

    await waitFor(
      () =>
        drawer.result.current.data?.plane === "shared" &&
        client.getQueryData(["observability-plane"]) === undefined,
    );
    expect(drawer.result.current.data).toEqual(SHARED);
    expect(client.getQueryData(["span-key", "o", "p", "a", "default"])).toBeUndefined();
    expect(ui.pushSnackBar).toHaveBeenCalledWith({
      message: "Observability plane disconnected",
      type: "success",
    });
  });
});
