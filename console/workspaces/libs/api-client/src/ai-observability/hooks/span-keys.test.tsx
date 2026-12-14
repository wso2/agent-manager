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

import { afterEach, describe, expect, it, vi } from "vitest";
import { renderHook, waitFor, type RenderedHook } from "../../test-utils/render-hook";

const ui = vi.hoisted(() => ({
  pushSnackBar: vi.fn(),
  observabilityPresent: true,
  getToken: async () => "tok",
}));
const api = vi.hoisted(() => ({ createSpanKey: vi.fn() }));

vi.mock("@agent-management-platform/views", () => ({
  useSnackBar: () => ({ pushSnackBar: ui.pushSnackBar }),
  useIsUIModuleInstalled: (id: string) => (id === "ai-observability" ? ui.observabilityPresent : true),
}));
vi.mock("@agent-management-platform/auth", () => ({
  useAuthHooks: () => ({ getToken: ui.getToken, isAuthenticated: true, logout: vi.fn() }),
}));
vi.mock("../../acp-core/hooks/telemetry", () => ({
  ConsoleAction: {}, markSessionExpired: vi.fn(), useTrack: () => ({ track: vi.fn() }),
}));
vi.mock("../apis/span-keys", () => api);

import { useSpanKey } from "./span-keys";

const p = { orgName: "o", projName: "p", agentName: "a" };
const body = { expires_in: "720h" };
let rendered: RenderedHook<unknown> | undefined;

afterEach(() => {
  rendered?.unmount();
  rendered = undefined;
  vi.resetAllMocks();
  ui.observabilityPresent = true;
});

describe("useSpanKey", () => {
  it("asks for nothing until enabled, then once, cached for the agent and environment", async () => {
    api.createSpanKey.mockResolvedValue({ token: "signed" });
    const idle = await renderHook(() => useSpanKey(p, body, false, "default"));
    expect(api.createSpanKey).not.toHaveBeenCalled();
    idle.unmount();

    const hook = await renderHook(() => useSpanKey(p, body, true, "default"));
    rendered = hook as RenderedHook<unknown>;
    await waitFor(() => hook.result.current.data !== undefined);
    expect(hook.result.current.data).toEqual({ token: "signed" });
    expect(api.createSpanKey).toHaveBeenCalledTimes(1);
    expect(api.createSpanKey).toHaveBeenCalledWith(p, body, ui.getToken);
    expect(hook.client.getQueryData(["span-key", "o", "p", "a", "default"])).toEqual({ token: "signed" });
  });

  it("leaves a failure to the caller, without a snackbar", async () => {
    api.createSpanKey.mockRejectedValue(Object.assign(new Error("didn't answer"), { status: 503 }));
    const hook = await renderHook(() => useSpanKey(p, body, true));
    rendered = hook as RenderedHook<unknown>;
    await waitFor(() => hook.result.current.error != null);
    expect(api.createSpanKey).toHaveBeenCalledTimes(1);
    expect(ui.pushSnackBar).not.toHaveBeenCalled();
  });

  it("asks for nothing while the observability module is absent", async () => {
    ui.observabilityPresent = false;
    const hook = await renderHook(() => useSpanKey(p, body, true));
    rendered = hook as RenderedHook<unknown>;
    expect(api.createSpanKey).not.toHaveBeenCalled();
  });
});
