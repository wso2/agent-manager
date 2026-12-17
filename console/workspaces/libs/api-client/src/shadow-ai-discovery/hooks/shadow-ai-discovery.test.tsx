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
import {
  invalidatedKeys,
  renderHook,
  seed,
  type RenderedHook,
} from "../../test-utils/render-hook";

const ui = vi.hoisted(() => ({ pushSnackBar: vi.fn(), getToken: async () => "tok" }));
const apis = vi.hoisted(() => ({ deleteShadowFinding: vi.fn() }));

vi.mock("@agent-management-platform/views", () => ({
  useSnackBar: () => ({ pushSnackBar: ui.pushSnackBar }),
  useIsUIModuleInstalled: () => true,
}));
vi.mock("@agent-management-platform/auth", () => ({
  useAuthHooks: () => ({ getToken: ui.getToken, isAuthenticated: true, logout: vi.fn() }),
}));
vi.mock("../../acp-core/hooks/telemetry", () => ({
  ConsoleAction: {}, markSessionExpired: vi.fn(), useTrack: () => ({ track: vi.fn() }),
}));
vi.mock("../apis/shadow-ai-discovery", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../apis/shadow-ai-discovery")>()),
  deleteShadowFinding: apis.deleteShadowFinding,
}));

import { useDeleteShadowFinding } from "./shadow-ai-discovery";

let rendered: RenderedHook<unknown> | undefined;
afterEach(() => {
  rendered?.unmount();
  rendered = undefined;
  vi.resetAllMocks();
});

describe("useDeleteShadowFinding", () => {
  // The deleted agent's page, another agent's page, the lists and the summary.
  const keys = [
    ["shadow-ai-discovery", "findings", "acme", "one", "f1"],
    ["shadow-ai-discovery", "findings", "acme", "one", "f2"],
    ["shadow-ai-discovery", "findings", "acme", "unmanaged"],
    ["shadow-ai-discovery", "summary", "acme"],
  ] as const;

  const deleteWith = async (outcome: () => Promise<void>) => {
    apis.deleteShadowFinding.mockImplementation(outcome);
    const hook = await renderHook(() => useDeleteShadowFinding());
    rendered = hook as RenderedHook<unknown>;
    seed(hook.client, keys);
    const result = await hook.result.current.mutateAsync("f1").then(
      () => "deleted",
      () => "failed",
    );
    return { result, invalidated: invalidatedKeys(hook.client, keys) };
  };

  it("refreshes everything but the deleted agent's own page", async () => {
    const { result, invalidated } = await deleteWith(async () => undefined);
    expect(result).toBe("deleted");
    expect(apis.deleteShadowFinding).toHaveBeenCalledWith("f1", ui.getToken);
    expect(invalidated).toEqual([keys[1], keys[2], keys[3]]);
  });

  it("counts an agent another admin already deleted as deleted", async () => {
    const { result } = await deleteWith(() =>
      Promise.reject(Object.assign(new Error("gone"), { status: 404 })),
    );
    expect(result).toBe("deleted");
  });

  it("fails on another error, and then refreshes the agent's page too", async () => {
    const { result, invalidated } = await deleteWith(() =>
      Promise.reject(Object.assign(new Error("boom"), { status: 500 })),
    );
    expect(result).toBe("failed");
    expect(invalidated).toEqual(keys.map((k) => [...k]));
  });
});
