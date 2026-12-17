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

vi.mock("@agent-management-platform/views", () => ({ useSnackBar: () => ({ pushSnackBar: vi.fn() }) }));
vi.mock("@agent-management-platform/auth", () => ({
  useAuthHooks: () => ({ getToken: async () => "t", isAuthenticated: true, logout: vi.fn() }),
}));
vi.mock("../../acp-core/hooks/telemetry", () => ({
  ConsoleAction: {}, markSessionExpired: vi.fn(), useTrack: () => ({ track: vi.fn() }),
}));
vi.mock("../apis/a2a-proxy", () => ({
  getA2AProxy: vi.fn(),
  listA2AProxies: vi.fn(),
  createA2AProxy: vi.fn(async () => undefined),
  updateA2AProxy: vi.fn(async () => undefined),
  deleteA2AProxy: vi.fn(async () => undefined),
  refreshA2AProxy: vi.fn(async () => undefined),
}));

import {
  createA2AProxy, deleteA2AProxy, getA2AProxy, listA2AProxies, refreshA2AProxy, updateA2AProxy,
} from "../apis/a2a-proxy";
import {
  useDeleteA2AProxy, useGetA2AProxy, useIsSavingA2AProxy, useListA2AProxies, useRefreshA2AProxy,
  useSetA2AProxy,
} from "./a2a-proxy";
import { cleanupHooks, flush, renderHook, runMutation } from "../../test-utils/query-hooks";
import { a2aProxyQueryKey, agentCardQueryKey } from "./a2a-query-keys";
import { POLL_INTERVAL } from "../../shared/utils";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const params = { orgName: "o", projName: "p", agentName: "a", envId: "dev" };
const notFound = () => Object.assign(new Error("nf"), { status: 404 });

let unmount: (() => void) | undefined;
afterEach(() => unmount?.());

async function mount<T>(useHook: () => T) {
  const result = {} as { current: T };
  const Probe = () => {
    result.current = useHook();
    return null;
  };
  const qc = new QueryClient();
  const root = createRoot(document.createElement("div"));
  await act(async () =>
    root.render(createElement(QueryClientProvider, { client: qc }, createElement(Probe))),
  );
  unmount = () => act(() => root.unmount());
  return { result, qc };
}

describe("useGetA2AProxy", () => {
  it("reads a direct environment as null", async () => {
    vi.mocked(getA2AProxy).mockRejectedValueOnce(notFound());
    const { qc } = await mount(() => useGetA2AProxy(params));
    await act(async () => { await new Promise((r) => setTimeout(r, 20)); });
    expect(qc.getQueryData(a2aProxyQueryKey(params))).toBeNull();
    expect(qc.getQueryState(a2aProxyQueryKey(params))?.status).toBe("success");
  });

  it.each([
    ["DEPLOYING", POLL_INTERVAL],
    ["UNDEPLOYING", POLL_INTERVAL],
    ["DEPLOYED", false],
    ["UNDEPLOYED", false],
    ["FAILED", false],
  ] as const)("polls while %s only while a transition is in flight", async (status, interval) => {
    vi.mocked(getA2AProxy).mockResolvedValueOnce({
      apiVersion: "ai-control-plane.choreolabs.com/v1", kind: "A2aProxy",
      metadata: { name: "a" }, spec: { agent: "a" }, status: { state: status },
    });
    const { qc } = await mount(() => useGetA2AProxy(params));
    await act(async () => { await new Promise((r) => setTimeout(r, 20)); });
    const query = qc.getQueryCache().find({ queryKey: a2aProxyQueryKey(params) })!;
    const refetchInterval = query.observers[0].options.refetchInterval;
    expect(typeof refetchInterval === "function" ? refetchInterval(query) : refetchInterval).toBe(interval);
  });
});

describe("useListA2AProxies", () => {
  const item = (name: string, state: string) =>
    ({ metadata: { name }, spec: { agent: name }, status: { state } }) as never;

  it.each([
    ["DEPLOYING", POLL_INTERVAL],
    ["DEPLOYED", false],
  ] as const)("reads every page, and polls only while one is %s", async (state, interval) => {
    const page = (offset: number, proxy: never) =>
      ({ count: 1, list: [proxy], pagination: { limit: 100, offset, total: 2 } });
    vi.mocked(listA2AProxies)
      .mockResolvedValueOnce(page(0, item("a", "DEPLOYED")))
      .mockResolvedValueOnce(page(1, item("b", state)));
    const project = { orgName: "o", projName: "p" };
    const { qc } = await mount(() => useListA2AProxies(project));
    await act(async () => { await new Promise((r) => setTimeout(r, 20)); });
    const query = qc.getQueryCache().find({ queryKey: ["a2a-proxies", project] })!;
    expect(query.state.data).toEqual([item("a", "DEPLOYED"), item("b", state)]);
    expect(listA2AProxies).toHaveBeenLastCalledWith(
      project, { limit: 100, offset: 1 }, expect.any(Function),
    );
    const { refetchInterval } = query.observers[0].options;
    expect(typeof refetchInterval === "function" ? refetchInterval(query) : refetchInterval).toBe(interval);
  });
});

describe("useSetA2AProxy", () => {
  it.each([
    [true, createA2AProxy, updateA2AProxy],
    [false, updateA2AProxy, createA2AProxy],
  ] as const)(
    "with create=%s calls only its own route", async (create, used, unused) => {
      vi.mocked(used).mockClear();
      vi.mocked(unused).mockClear();
      const { result } = await mount(useSetA2AProxy);
      const body = { upstreamAuth: { header: "X-Key" } };
      await act(async () => { await result.current.mutateAsync({ params, body, create }); });
      expect(used).toHaveBeenCalledWith(params, body, expect.any(Function));
      expect(unused).not.toHaveBeenCalled();
    },
  );

  it("refetches the card and routing even when the save fails", async () => {
    vi.mocked(createA2AProxy).mockRejectedValueOnce(new Error("boom"));
    const { result, qc } = await mount(useSetA2AProxy);
    qc.setQueryData(a2aProxyQueryKey(params), null);
    qc.setQueryData(agentCardQueryKey(params), { status: "fetched" });

    await act(async () => {
      await result.current.mutateAsync({ params, body: {}, create: true }).catch(() => undefined);
    });

    expect(qc.getQueryState(a2aProxyQueryKey(params))?.isInvalidated).toBe(true);
    expect(qc.getQueryState(agentCardQueryKey(params))?.isInvalidated).toBe(true);
  });
});

describe("useIsSavingA2AProxy", () => {
  it("is true only while a save for the same environment is pending", async () => {
    let finish!: () => void;
    vi.mocked(updateA2AProxy).mockImplementationOnce(
      () => new Promise<undefined>((resolve) => { finish = () => resolve(undefined); }),
    );
    const { result: seen } = await mount(() => ({
      save: useSetA2AProxy(),
      same: useIsSavingA2AProxy(params),
      other: useIsSavingA2AProxy({ ...params, envId: "prod" }),
    }));
    expect(seen.current.same).toBe(false);

    await act(async () => {
      void seen.current.save.mutateAsync({ params, body: {}, create: false });
      await new Promise((r) => setTimeout(r, 20));
    });
    expect(seen.current.same).toBe(true);
    expect(seen.current.other).toBe(false);

    await act(async () => { finish(); await new Promise((r) => setTimeout(r, 20)); });
    expect(seen.current.same).toBe(false);
  });
});

describe("gateway routing removal and republish", () => {
  afterEach(() => cleanupHooks());

  const SEEDED = {
    proxy: a2aProxyQueryKey(params),
    card: agentCardQueryKey(params),
    otherEnvProxy: a2aProxyQueryKey({ ...params, envId: "prod" }),
  };

  it("removing the routing reads it as direct and refetches the card and routing", async () => {
    vi.mocked(deleteA2AProxy).mockResolvedValueOnce(undefined);
    const { invalidated, qc, error } = await runMutation(useDeleteA2AProxy, params, SEEDED);
    expect(error).toBeUndefined();
    expect(deleteA2AProxy).toHaveBeenCalledWith(params, expect.any(Function));
    expect(qc.getQueryData(a2aProxyQueryKey(params))).toBeNull();
    expect(invalidated).toEqual(["card", "proxy"]);
  });

  it("a failed removal leaves the cached routing alone", async () => {
    vi.mocked(deleteA2AProxy).mockRejectedValueOnce(new Error("conflict"));
    const { invalidated, qc, error } = await runMutation(useDeleteA2AProxy, params, SEEDED);
    expect((error as Error).message).toBe("conflict");
    expect(qc.getQueryData(a2aProxyQueryKey(params))).toEqual({});
    expect(invalidated).toEqual([]);
  });

  it("a republish refetches only this environment's card and routing", async () => {
    vi.mocked(refreshA2AProxy).mockResolvedValueOnce(undefined);
    const { invalidated } = await runMutation(useRefreshA2AProxy, params, SEEDED);
    expect(refreshA2AProxy).toHaveBeenCalledWith(params, expect.any(Function));
    expect(invalidated).toEqual(["card", "proxy"]);
  });

  it.each([
    ["orgName"], ["projName"], ["agentName"], ["envId"],
  ] as const)("does not read the routing without %s", async (missing) => {
    vi.mocked(getA2AProxy).mockClear();
    await renderHook(() => useGetA2AProxy({ ...params, [missing]: "" }));
    await flush();
    expect(getA2AProxy).not.toHaveBeenCalled();
  });

  it("does not read the routing when the caller disables it", async () => {
    vi.mocked(getA2AProxy).mockClear();
    await renderHook(() => useGetA2AProxy(params, { enabled: false }));
    await flush();
    expect(getA2AProxy).not.toHaveBeenCalled();
  });
});
