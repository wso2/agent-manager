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

const ui = vi.hoisted(() => ({ getToken: async () => "tok" }));
const api = vi.hoisted(() => ({
  listEvaluators: vi.fn(),
  getEvaluator: vi.fn(),
  createCustomEvaluator: vi.fn(),
  updateCustomEvaluator: vi.fn(),
}));

vi.mock("@agent-management-platform/views", () => ({
  useSnackBar: () => ({ pushSnackBar: vi.fn() }),
  useIsUIModuleInstalled: () => true,
}));
vi.mock("@agent-management-platform/auth", () => ({
  useAuthHooks: () => ({ getToken: ui.getToken, isAuthenticated: true, logout: vi.fn() }),
}));
vi.mock("../apis/evaluators", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../apis/evaluators")>()),
  ...api,
}));

import {
  useCreateCustomEvaluator,
  useGetEvaluator,
  useListEvaluators,
  useUpdateCustomEvaluator,
} from "./evaluators";

let rendered: RenderedHook<unknown> | undefined;
afterEach(() => {
  rendered?.unmount();
  rendered = undefined;
  vi.clearAllMocks();
});

describe("evaluator hooks", () => {
  it("list an org's evaluators with the query", async () => {
    api.listEvaluators.mockResolvedValue({ evaluators: [], total: 0 });
    const r = await renderHook(() => useListEvaluators({ orgName: "default" }, { source: "custom" }));
    rendered = r;
    await waitFor(() => r.result.current.isSuccess);
    expect(api.listEvaluators).toHaveBeenCalledWith(
      { orgName: "default" },
      { source: "custom" },
      ui.getToken,
    );
  });

  it("read one evaluator, and ask nothing without its ID", async () => {
    rendered = await renderHook(() => useGetEvaluator({ orgName: "default", evaluatorId: "" }));
    rendered.unmount();
    expect(api.getEvaluator).not.toHaveBeenCalled();
    api.getEvaluator.mockResolvedValue({ identifier: "tone" });
    const params = { orgName: "default", evaluatorId: "tone" };
    const r = await renderHook(() => useGetEvaluator(params));
    rendered = r;
    await waitFor(() => r.result.current.isSuccess);
    expect(api.getEvaluator).toHaveBeenCalledWith(params, ui.getToken);
  });

  it("create a custom evaluator in Agent Manager", async () => {
    api.createCustomEvaluator.mockResolvedValue({ identifier: "tone" });
    const body = {
      displayName: "Tone",
      type: "code" as const,
      level: "trace" as const,
      source: "def evaluate(trace): return 1",
    };
    const r = await renderHook(() => useCreateCustomEvaluator({ orgName: "default" }));
    rendered = r;
    r.result.current.mutate(body);
    await waitFor(() => r.result.current.isSuccess);
    expect(api.createCustomEvaluator).toHaveBeenCalledWith({ orgName: "default" }, body, ui.getToken);
  });

  it("update a custom evaluator", async () => {
    api.updateCustomEvaluator.mockResolvedValue({ identifier: "tone" });
    const params = { orgName: "default", identifier: "tone" };
    const r = await renderHook(() => useUpdateCustomEvaluator(params));
    rendered = r;
    r.result.current.mutate({ displayName: "Tone" });
    await waitFor(() => r.result.current.isSuccess);
    expect(api.updateCustomEvaluator).toHaveBeenCalledWith(params, { displayName: "Tone" }, ui.getToken);
  });
});
