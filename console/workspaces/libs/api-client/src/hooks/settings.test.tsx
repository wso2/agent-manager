/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { afterEach, describe, expect, it, vi } from "vitest";
import { renderHook, waitFor, type RenderedHook } from "../__test__/renderHook";

const ui = vi.hoisted(() => ({ pushSnackBar: vi.fn(), getToken: async () => "tok" }));
const getSettings = vi.hoisted(() => vi.fn());

vi.mock("@agent-management-platform/views", () => ({
  useSnackBar: () => ({ pushSnackBar: ui.pushSnackBar }),
}));
vi.mock("@agent-management-platform/auth", () => ({
  useAuthHooks: () => ({ getToken: ui.getToken, isAuthenticated: true, logout: vi.fn() }),
}));
vi.mock("./telemetry", () => ({
  ConsoleAction: {},
  markSessionExpired: vi.fn(),
  useTrack: () => ({ track: vi.fn() }),
}));
vi.mock("../apis/settings", () => ({ getSettings }));

import { useGetSettings } from "./settings";

let rendered: RenderedHook<unknown> | undefined;
afterEach(() => {
  rendered?.unmount();
  rendered = undefined;
  vi.resetAllMocks();
});

describe("useGetSettings", () => {
  it("reads the settings with the caller's token and keeps them", async () => {
    const settings = { keyManagerConfiguration: [{ type: "thunderid" }] };
    getSettings.mockResolvedValue(settings);
    const hook = await renderHook(() => useGetSettings({ orgName: "o" }));
    rendered = hook as RenderedHook<unknown>;
    await waitFor(() => hook.result.current.data !== undefined);
    expect(getSettings).toHaveBeenCalledWith({ orgName: "o" }, ui.getToken);
    expect(hook.result.current.data).toEqual(settings);
    expect(hook.result.current.isStale).toBe(false);
  });

  it.each([
    [false, true],
    [true, false],
  ])("silent %s: reports a failure %s", async (silent, reported) => {
    getSettings.mockRejectedValue(
      Object.assign(new Error("HTTP error! status: 500"), { status: 500 }),
    );
    const hook = await renderHook(() => useGetSettings({ orgName: "o" }, { silent }));
    rendered = hook as RenderedHook<unknown>;
    await waitFor(() => hook.result.current.isError);
    if (reported) {
      expect(ui.pushSnackBar).toHaveBeenCalledWith(expect.objectContaining({ type: "error" }));
    } else {
      expect(ui.pushSnackBar).not.toHaveBeenCalled();
    }
  });
});
