/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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
import { describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";

const { pushSnackBar, logout, track, markSessionExpired, runtimeConfig } = vi.hoisted(() => ({
  pushSnackBar: vi.fn(),
  logout: vi.fn(),
  track: vi.fn(),
  markSessionExpired: vi.fn(),
  runtimeConfig: { current: undefined as { shadowAgentsEnabled?: boolean } | undefined },
}));
vi.mock("./runtime-config", () => ({
  useRuntimeConfig: () => ({ data: runtimeConfig.current }),
}));
vi.mock("@agent-management-platform/views", () => ({
  useSnackBar: () => ({ pushSnackBar }),
}));
vi.mock("@agent-management-platform/auth", () => ({
  useAuthHooks: () => ({ getToken: async () => "t", isAuthenticated: true, logout }),
}));
vi.mock("./telemetry", () => ({
  ConsoleAction: { ErrorShown: "error-shown" },
  markSessionExpired,
  useTrack: () => ({ track }),
}));
vi.mock("../apis/shadowAgents", () => ({
  createShadowConnection: vi.fn(async (_org: string, body: { name: string }) => {
    if (body.name === "taken") {
      throw Object.assign(new Error("HTTP error! status: 409"), { status: 409 });
    }
    return { id: "c9", name: body.name };
  }),
  deleteShadowConnection: vi.fn(async () => undefined),
  deleteShadowFinding: vi.fn(async () => undefined),
  deleteShadowScan: vi.fn(async () => undefined),
  listShadowScans: vi.fn(async () => ({ scans: [], total: 0, limit: 10, offset: 20 })),
  uploadShadowScanResults: vi.fn(async () => {
    throw Object.assign(new Error("the scan is not waiting for results"), { status: 409 });
  }),
}));

import {
  deleteShadowConnection,
  deleteShadowFinding,
  deleteShadowScan,
  listShadowScans,
} from "../apis/shadowAgents";
import {
  selectionDeleteMessage,
  useCreateShadowConnection,
  useDeleteShadowConnection,
  useDeleteShadowFindingSelection,
  useDeleteShadowScan,
  useDeleteUnmanagedAgent,
  useShadowAgentsEnabled,
  useShadowScans,
  useUploadShadowScanResults,
} from "./shadowAgents";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

describe("useShadowAgentsEnabled", () => {
  const read = (config: { shadowAgentsEnabled?: boolean } | undefined) => {
    runtimeConfig.current = config;
    let enabled: boolean | undefined;
    const Probe = () => {
      enabled = useShadowAgentsEnabled();
      return null;
    };
    const root = createRoot(document.createElement("div"));
    act(() => root.render(createElement(Probe)));
    act(() => root.unmount());
    return enabled;
  };

  it("is on only when the service says so", () => {
    expect(read({ shadowAgentsEnabled: true })).toBe(true);
    expect(read({ shadowAgentsEnabled: false })).toBe(false);
    // An older service that does not send the field, and a config that has
    // not loaded or failed, keep the features hidden.
    expect(read({})).toBe(false);
    expect(read(undefined)).toBe(false);
  });
});

describe("useDeleteShadowConnection", () => {
  it("drops the deleted connection from the cached list before the refetch", async () => {
    const key = ["shadow-agents", "connections", "o"];
    const qc = new QueryClient();
    qc.setQueryData(key, { connections: [{ id: "a" }, { id: "b" }] });
    // Hold the refetch so the assertion sees the cache before it completes.
    const invalidate = vi.spyOn(qc, "invalidateQueries").mockImplementation(async () => undefined);
    const result = {} as { current: ReturnType<typeof useDeleteShadowConnection> };
    const Probe = () => {
      result.current = useDeleteShadowConnection("o");
      return null;
    };
    const root = createRoot(document.createElement("div"));
    await act(async () =>
      root.render(createElement(QueryClientProvider, { client: qc }, createElement(Probe))),
    );

    await act(async () => {
      await result.current.mutateAsync("a");
    });

    expect(deleteShadowConnection).toHaveBeenCalledWith("o", "a", expect.any(Function));
    expect(qc.getQueryData(key)).toEqual({ connections: [{ id: "b" }] });
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ["shadow-agents"] });
    act(() => root.unmount());
  });
});

describe("useCreateShadowConnection", () => {
  const run = async (name: string, options?: { silent?: boolean }) => {
    const qc = new QueryClient();
    vi.spyOn(qc, "invalidateQueries").mockImplementation(async () => undefined);
    const result = {} as { current: ReturnType<typeof useCreateShadowConnection> };
    const Probe = () => {
      result.current = useCreateShadowConnection("o", options);
      return null;
    };
    const root = createRoot(document.createElement("div"));
    await act(async () =>
      root.render(createElement(QueryClientProvider, { client: qc }, createElement(Probe))),
    );
    await act(async () => {
      await result.current
        .mutateAsync({ name, provider: "custom", endpoints: {}, settings: {} })
        .catch(() => undefined);
    });
    act(() => root.unmount());
  };

  it("shows a notice on success and on failure by default", async () => {
    pushSnackBar.mockClear();
    await run("Your inventory");
    expect(pushSnackBar).toHaveBeenCalledWith({
      message: "Source created successfully",
      type: "success",
    });
    pushSnackBar.mockClear();
    await run("taken");
    expect(pushSnackBar).toHaveBeenCalledWith(expect.objectContaining({ type: "error" }));
  });

  it("shows no notice with silent: the caller reports the outcome", async () => {
    pushSnackBar.mockClear();
    await run("Your inventory", { silent: true });
    await run("taken", { silent: true });
    expect(pushSnackBar).not.toHaveBeenCalled();
  });
});

describe("useUploadShadowScanResults", () => {
  it("refreshes the scans when the upload is refused too", async () => {
    const qc = new QueryClient();
    const invalidate = vi.spyOn(qc, "invalidateQueries").mockImplementation(async () => undefined);
    const result = {} as { current: ReturnType<typeof useUploadShadowScanResults> };
    const Probe = () => {
      result.current = useUploadShadowScanResults("o");
      return null;
    };
    const root = createRoot(document.createElement("div"));
    await act(async () =>
      root.render(createElement(QueryClientProvider, { client: qc }, createElement(Probe))),
    );

    await act(async () => {
      await result.current
        .mutateAsync({
          scanId: "s",
          results: { complete: true, scannedRepositories: [], failedRepositories: [], agents: [] },
        })
        .catch(() => undefined);
    });

    expect(invalidate).toHaveBeenCalledWith({ queryKey: ["shadow-agents"] });
    act(() => root.unmount());
  });
});

describe("useShadowScans", () => {
  it("asks for the page it is given and keys the cache by it", async () => {
    const qc = new QueryClient();
    const Probe = () => {
      useShadowScans("o", { limit: 10, offset: 20 });
      return null;
    };
    const root = createRoot(document.createElement("div"));
    await act(async () =>
      root.render(createElement(QueryClientProvider, { client: qc }, createElement(Probe))),
    );

    expect(listShadowScans).toHaveBeenCalledWith("o", expect.any(Function), {
      limit: 10,
      offset: 20,
    });
    expect(
      qc.getQueryData(["shadow-agents", "scans", "o", { limit: 10, offset: 20 }]),
    ).toMatchObject({ offset: 20 });
    act(() => root.unmount());
  });
});

describe("useDeleteShadowScan", () => {
  it("deletes the scan and refreshes the rest, but not the deleted scan's queries", async () => {
    const qc = new QueryClient();
    const invalidate = vi.spyOn(qc, "invalidateQueries").mockImplementation(async () => undefined);
    const result = {} as { current: ReturnType<typeof useDeleteShadowScan> };
    const Probe = () => {
      result.current = useDeleteShadowScan("o");
      return null;
    };
    const root = createRoot(document.createElement("div"));
    await act(async () =>
      root.render(createElement(QueryClientProvider, { client: qc }, createElement(Probe))),
    );

    await act(async () => {
      await result.current.mutateAsync("s1");
    });

    expect(deleteShadowScan).toHaveBeenCalledWith("o", "s1", expect.any(Function));
    const filters = invalidate.mock.lastCall?.[0] as unknown as {
      queryKey: unknown[];
      predicate: (q: { queryKey: unknown[] }) => boolean;
    };
    expect(filters.queryKey).toEqual(["shadow-agents"]);
    const refreshed = (queryKey: unknown[]) => filters.predicate({ queryKey });
    expect(refreshed(["shadow-agents", "scans", "o", { limit: 20, offset: 0 }])).toBe(true);
    expect(refreshed(["shadow-agents", "summary", "o"])).toBe(true);
    expect(refreshed(["shadow-agents", "scans", "o", "s2"])).toBe(true);
    expect(refreshed(["shadow-agents", "scans", "o", "s1"])).toBe(false);
    expect(refreshed(["shadow-agents", "findings", "o", { scanId: "s1" }])).toBe(false);
    act(() => root.unmount());
  });
});

describe("useDeleteUnmanagedAgent", () => {
  const run = async (fail?: Error) => {
    vi.mocked(deleteShadowFinding).mockReset().mockImplementation(async () => {
      if (fail) throw fail;
    });
    pushSnackBar.mockClear();
    const qc = new QueryClient();
    const invalidate = vi.spyOn(qc, "invalidateQueries").mockImplementation(async () => undefined);
    const result = {} as { current: ReturnType<typeof useDeleteUnmanagedAgent> };
    const Probe = () => {
      result.current = useDeleteUnmanagedAgent("o");
      return null;
    };
    const root = createRoot(document.createElement("div"));
    await act(async () =>
      root.render(createElement(QueryClientProvider, { client: qc }, createElement(Probe))),
    );
    let error: unknown;
    await act(async () => {
      await result.current.mutateAsync("f1").catch((e: unknown) => {
        error = e;
      });
    });
    act(() => root.unmount());
    const filters = invalidate.mock.lastCall?.[0] as unknown as {
      queryKey: unknown[];
      predicate: (q: { queryKey: unknown[] }) => boolean;
    };
    return { error, filters, refreshed: (queryKey: unknown[]) => filters.predicate({ queryKey }) };
  };
  const status = (s: number) => Object.assign(new Error(`status ${s}`), { status: s });

  it("deletes the agent and refreshes the lists, but not the deleted agent's page", async () => {
    const { error, filters, refreshed } = await run();
    expect(error).toBeUndefined();
    expect(deleteShadowFinding).toHaveBeenCalledWith("o", "f1", expect.any(Function));
    expect(filters.queryKey).toEqual(["shadow-agents"]);
    expect(refreshed(["shadow-agents", "findings", "o", { management: "unmanaged" }])).toBe(true);
    expect(refreshed(["shadow-agents", "summary", "o"])).toBe(true);
    expect(refreshed(["shadow-agents", "findings", "o", "one", "f2"])).toBe(true);
    expect(refreshed(["shadow-agents", "findings", "o", "one", "f1"])).toBe(false);
    expect(pushSnackBar).toHaveBeenCalledWith({
      message: "Agent deleted successfully",
      type: "success",
    });
  });

  it("counts an agent already deleted (404) as deleted, with no error", async () => {
    const { error, refreshed } = await run(status(404));
    expect(error).toBeUndefined();
    expect(refreshed(["shadow-agents", "findings", "o", { management: "unmanaged" }])).toBe(true);
    expect(refreshed(["shadow-agents", "findings", "o", "one", "f1"])).toBe(false);
    expect(pushSnackBar).not.toHaveBeenCalledWith(expect.objectContaining({ type: "error" }));
  });

  it("reports any other failure and refreshes the agent's page too", async () => {
    const { error, refreshed } = await run(status(500));
    expect(error).toMatchObject({ status: 500 });
    expect(refreshed(["shadow-agents", "findings", "o", "one", "f1"])).toBe(true);
    expect(pushSnackBar).toHaveBeenCalledWith(expect.objectContaining({ type: "error" }));
  });
});

describe("useDeleteShadowFindingSelection", () => {
  const run = async (ids: string[]) => {
    pushSnackBar.mockClear();
    track.mockClear();
    logout.mockClear();
    markSessionExpired.mockClear();
    const qc = new QueryClient();
    const invalidate = vi.spyOn(qc, "invalidateQueries").mockImplementation(async () => undefined);
    const result = {} as { current: ReturnType<typeof useDeleteShadowFindingSelection> };
    const Probe = () => {
      result.current = useDeleteShadowFindingSelection("o");
      return null;
    };
    const root = createRoot(document.createElement("div"));
    await act(async () =>
      root.render(createElement(QueryClientProvider, { client: qc }, createElement(Probe))),
    );
    let outcome: Awaited<ReturnType<typeof result.current.mutateAsync>> | undefined;
    let error: unknown;
    await act(async () => {
      outcome = await result.current.mutateAsync(ids).catch((e: unknown) => {
        error = e;
        return undefined;
      });
    });
    act(() => root.unmount());
    return { outcome, error, invalidate };
  };
  const status = (s: number) => Object.assign(new Error(`status ${s}`), { status: s });
  const ids = Array.from({ length: 12 }, (_, i) => `f${i}`);

  it("deletes each agent at most 5 at a time and refreshes once at the end", async () => {
    let running = 0;
    let most = 0;
    vi.mocked(deleteShadowFinding).mockReset().mockImplementation(async () => {
      running += 1;
      most = Math.max(most, running);
      await new Promise((r) => setTimeout(r, 1));
      running -= 1;
    });
    const { outcome, invalidate } = await run(ids);

    expect(deleteShadowFinding).toHaveBeenCalledTimes(12);
    for (const id of ids) {
      expect(deleteShadowFinding).toHaveBeenCalledWith("o", id, expect.any(Function));
    }
    expect(most).toBe(5);
    expect(outcome?.deleted).toHaveLength(12);
    expect(invalidate).toHaveBeenCalledTimes(1);
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ["shadow-agents"] });
    expect(pushSnackBar).toHaveBeenCalledWith({ message: "Deleted 12 agents", type: "success" });
  });

  it("counts an agent already gone as deleted, and reports the failures as an error", async () => {
    vi.mocked(deleteShadowFinding)
      .mockReset()
      .mockImplementation(async (_org, id) => {
        if (id === "gone") throw status(404);
        if (id === "bad1" || id === "bad2") throw status(500);
      });
    const { error, invalidate } = await run(["a", "gone", "bad1", "b", "bad2"]);

    const result = (error as { result: { deleted: string[]; failed: string[] } }).result;
    expect(result.deleted.sort()).toEqual(["a", "b", "gone"]);
    expect(result.failed.sort()).toEqual(["bad1", "bad2"]);
    expect(invalidate).toHaveBeenCalledTimes(1);
    // The wrapper's own error notice, so it is also counted as an error shown.
    expect(pushSnackBar).toHaveBeenCalledTimes(1);
    expect(pushSnackBar).toHaveBeenCalledWith({
      message: "Deleted 3 of 5 agents. 2 could not be deleted.",
      type: "error",
    });
    expect(track).toHaveBeenCalledWith("error-shown", { operation: "delete:agents", status: 0 });
  });

  it("stops on an ended session and leaves it to the session handling", async () => {
    vi.mocked(deleteShadowFinding)
      .mockReset()
      .mockImplementation(async (_org, id) => {
        if (id === "f2") throw status(401);
        await new Promise((r) => setTimeout(r, 1));
      });
    const { error, invalidate } = await run(ids);

    expect(error).toMatchObject({ status: 401 });
    // The 5 already sent finish; no new one starts.
    expect(deleteShadowFinding).toHaveBeenCalledTimes(5);
    // The lists still refresh for the agents deleted before it.
    expect(invalidate).toHaveBeenCalledTimes(1);
    expect(markSessionExpired).toHaveBeenCalledTimes(1);
    expect(pushSnackBar).not.toHaveBeenCalled();
    expect(track).not.toHaveBeenCalled();
  });

  it("stops when no token can be had, and lets the wrapper log out", async () => {
    const tokenError = Object.assign(new Error("invalid"), { code: "SPA-AUTH_CLIENT-VM-IV02" });
    vi.mocked(deleteShadowFinding)
      .mockReset()
      .mockImplementation(async (_org, id) => {
        if (id === "f0") throw tokenError;
        await new Promise((r) => setTimeout(r, 1));
      });
    const { error, invalidate } = await run(ids);

    expect(error).toBe(tokenError);
    expect(deleteShadowFinding).toHaveBeenCalledTimes(5);
    expect(invalidate).toHaveBeenCalledTimes(1);
    expect(logout).toHaveBeenCalledTimes(1);
    expect(pushSnackBar).not.toHaveBeenCalled();
  });

  it("words one agent in the singular", () => {
    expect(selectionDeleteMessage({ deleted: ["a"], failed: [] })).toBe("Deleted 1 agent");
  });
});
