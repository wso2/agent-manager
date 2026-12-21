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
import {
  renderHook,
  testQueryClient,
  waitFor,
  type RenderedHook,
} from "../../test-utils/render-hook";

const ui = vi.hoisted(() => ({
  pushSnackBar: vi.fn(),
  installed: true as boolean | undefined,
  // Made at runtime: no literal token.
  getToken: async () => crypto.randomUUID(),
}));
const api = vi.hoisted(() => ({
  getObservabilityPlane: vi.fn(),
  connectObservabilityPlane: vi.fn(),
  newObservabilityPlaneCredential: vi.fn(),
  createObservabilityPlaneJoinCode: vi.fn(),
  joinObservabilityPlane: vi.fn(),
  removeObservabilityPlaneOrganization: vi.fn(),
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
  ConsoleAction: {},
  markSessionExpired: vi.fn(),
  useTrack: () => ({ track: vi.fn() }),
}));
vi.mock("../apis/plane", () => api);
vi.mock("../apis/setup", () => setupApi);

import { useAgentSetup } from "./setup";
import {
  useConnectObservabilityPlane,
  useDisconnectObservabilityPlane,
  useJoinObservabilityPlane,
  useNewObservabilityPlaneCredential,
  useObservabilityPlane,
  useRemoveObservabilityPlaneOrganization,
} from "./plane";

const SHARED: AgentSetup = {
  plane: "shared",
  otlpEndpoint: "http://localhost:4318",
  controllerUrl: "http://localhost:9098",
};
const ADDRESSES = {
  otlpEndpoint: "https://otel.acme.example.com",
  gatewayOtlpEndpoint: "https://gateway-otel.acme.example.com:4319",
  controllerUrl: "https://traces.acme.example.com",
};
const OWN: AgentSetup = { plane: "own", ...ADDRESSES };
const PLANE: ObservabilityPlane = {
  id: "plane-1",
  name: "Acme plane",
  ...ADDRESSES,
  owner: true,
  serving: false,
  connectedAt: "2026-12-15T00:00:00Z",
  connected: false,
};
const SPAN_KEY = ["span-key", "o", "p", "a", "default"];

let rendered: RenderedHook<unknown>[] = [];
const keep = <T,>(hook: RenderedHook<T>) => {
  rendered.push(hook as RenderedHook<unknown>);
  return hook;
};

/** Everything the client holds, as text: a credential must be in none of it. */
const cached = (client: QueryClient) =>
  JSON.stringify([
    client
      .getQueryCache()
      .getAll()
      .map((q) => q.state.data),
    client
      .getMutationCache()
      .getAll()
      .map((m) => m.state.data),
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

  it("reads it again while polling", async () => {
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
    const drawer = keep(await renderHook(() => useAgentSetup(true), { client }));
    expect(drawer.result.current.data).toEqual(SHARED);
    expect(setupApi.getAgentSetup).not.toHaveBeenCalled();
  });

  it("reads the setup again once older, so a plane change made elsewhere shows", async () => {
    const client = appClient();
    client.setQueryData(["observability-setup"], SHARED, { updatedAt: Date.now() - 9000 });
    setupApi.getAgentSetup.mockResolvedValue(OWN);
    const drawer = keep(await renderHook(() => useAgentSetup(true), { client }));
    await waitFor(() => drawer.result.current.data?.plane === "own");
    expect(drawer.result.current.data?.otlpEndpoint).toBe(OWN.otlpEndpoint);
  });

  it("reads the setup again on a timer only while no plane keeps the organization's traces", async () => {
    const client = testQueryClient();
    setupApi.getAgentSetup.mockResolvedValue({ plane: "none" });
    keep(await renderHook(() => useAgentSetup(true), { client }));
    const query = client.getQueryCache().find({ queryKey: ["observability-setup"] });
    await waitFor(() => query?.state.data !== undefined);
    const options = query?.options as { refetchInterval?: unknown } | undefined;
    const every = options?.refetchInterval as (q: unknown) => number | false;
    expect(every(query)).toBeGreaterThan(0);
    client.setQueryData(["observability-setup"], OWN);
    expect(every(query)).toBe(false);
    client.setQueryData(["observability-setup"], { ...SHARED, connected: false });
    expect(every(query)).toBeGreaterThan(0);
    client.setQueryData(["observability-setup"], { ...SHARED, connected: true });
    expect(every(query)).toBe(false);
  });

  it("asks nothing while disabled", async () => {
    keep(await renderHook(() => useAgentSetup(false)));
    expect(setupApi.getAgentSetup).not.toHaveBeenCalled();
  });
});

describe("useConnectObservabilityPlane", () => {
  it("connects, forgets the plane read before, reads the setup again and keeps the credential nowhere", async () => {
    const credential = crypto.randomUUID();
    api.connectObservabilityPlane.mockResolvedValue({ plane: PLANE, credential });
    const client = testQueryClient();
    client.setQueryData(["observability-plane"], { ...PLANE, connected: true });
    const drawer = keep(await renderHook(() => useAgentSetup(true), { client }));
    await waitFor(() => drawer.result.current.data?.plane === "shared");
    const page = await renderHook(() => useConnectObservabilityPlane(), { client });

    const body = { name: PLANE.name, ...ADDRESSES };
    let answer: unknown;
    await act(async () => {
      answer = await page.result.current.mutateAsync(body);
    });
    expect(answer).toEqual({ plane: PLANE, credential });
    expect(api.connectObservabilityPlane).toHaveBeenCalledWith(body, ui.getToken);
    expect(client.getQueryData(["observability-plane"])).toBeUndefined();
    await waitFor(() => setupApi.getAgentSetup.mock.calls.length >= 2);
    expect(ui.pushSnackBar).not.toHaveBeenCalled();

    // Once the page that shows it is gone, the browser keeps the credential nowhere.
    page.unmount();
    await waitFor(() => client.getMutationCache().getAll().length === 0);
    expect(cached(client)).not.toContain(credential);
  });

  it("leaves a failure to the page, with no toast and nothing changed", async () => {
    api.connectObservabilityPlane.mockRejectedValue(
      Object.assign(new Error("controllerUrl must be https unless its host is this machine"), {
        status: 400,
      }),
    );
    const client = testQueryClient();
    client.setQueryData(["observability-setup"], SHARED);
    const page = keep(await renderHook(() => useConnectObservabilityPlane(), { client }));
    let failure: unknown;
    await act(async () => {
      failure = await page.result.current
        .mutateAsync({ name: PLANE.name, ...ADDRESSES })
        .catch((e: unknown) => e);
    });
    expect((failure as Error).message).toMatch(/controllerUrl must be https/);
    expect(ui.pushSnackBar).not.toHaveBeenCalled();
    expect(client.getQueryState(["observability-setup"])?.isInvalidated).toBe(false);
  });
});

describe("useNewObservabilityPlaneCredential", () => {
  it("returns the new credential once and reads the plane again, not the setup", async () => {
    const credential = crypto.randomUUID();
    api.newObservabilityPlaneCredential.mockResolvedValue({ plane: PLANE, credential });
    const client = testQueryClient();
    client.setQueryData(["observability-plane"], PLANE);
    client.setQueryData(["observability-setup"], OWN);
    const page = await renderHook(() => useNewObservabilityPlaneCredential(), { client });
    let answer: unknown;
    await act(async () => {
      answer = await page.result.current.mutateAsync();
    });
    expect(answer).toEqual({ plane: PLANE, credential });
    expect(client.getQueryState(["observability-plane"])?.isInvalidated).toBe(true);
    expect(client.getQueryState(["observability-setup"])?.isInvalidated).toBe(false);
    page.unmount();
    await waitFor(() => client.getMutationCache().getAll().length === 0);
    expect(cached(client)).not.toContain(credential);
  });
});

describe("the moves", () => {
  /** A client holding a plane, a setup and a span key the old plane signed. */
  const beforeMove = () => {
    const client = testQueryClient();
    client.setQueryData(["observability-plane"], PLANE);
    client.setQueryData(["observability-setup"], SHARED);
    client.setQueryData(SPAN_KEY, { id: crypto.randomUUID() });
    return client;
  };
  /** After a move the setup and the plane are read again, and the old plane's span keys gone. */
  const expectMoved = (client: QueryClient) => {
    expect(client.getQueryState(["observability-setup"])?.isInvalidated).toBe(true);
    expect(client.getQueryState(["observability-plane"])?.isInvalidated).toBe(true);
    expect(client.getQueryData(SPAN_KEY)).toBeUndefined();
  };

  it("joining reads the setup and the plane again and forgets the old plane's span keys", async () => {
    api.joinObservabilityPlane.mockResolvedValue(PLANE);
    const client = beforeMove();
    const page = keep(await renderHook(() => useJoinObservabilityPlane(), { client }));
    const code = crypto.randomUUID();
    await act(async () => {
      await page.result.current.mutateAsync(code);
    });
    expect(api.joinObservabilityPlane).toHaveBeenCalledWith(code, ui.getToken);
    expectMoved(client);
  });

  it("leaving or disconnecting does the same", async () => {
    api.disconnectObservabilityPlane.mockResolvedValue(undefined);
    const client = beforeMove();
    const page = keep(await renderHook(() => useDisconnectObservabilityPlane(), { client }));
    await act(async () => {
      await page.result.current.mutateAsync();
    });
    expectMoved(client);
  });

  it("removing an organization reads the setup and the plane again", async () => {
    api.removeObservabilityPlaneOrganization.mockResolvedValue(undefined);
    const client = testQueryClient();
    client.setQueryData(["observability-plane"], PLANE);
    client.setQueryData(["observability-setup"], OWN);
    const page = keep(
      await renderHook(() => useRemoveObservabilityPlaneOrganization(), { client }),
    );
    await act(async () => {
      await page.result.current.mutateAsync("org-beta");
    });
    expect(api.removeObservabilityPlaneOrganization).toHaveBeenCalledWith("org-beta", ui.getToken);
    expect(client.getQueryState(["observability-setup"])?.isInvalidated).toBe(true);
    expect(client.getQueryState(["observability-plane"])?.isInvalidated).toBe(true);
  });
});
