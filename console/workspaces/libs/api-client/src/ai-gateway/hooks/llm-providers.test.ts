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

vi.mock("@agent-management-platform/views", () => ({
  useSnackBar: () => ({ pushSnackBar: vi.fn() }),
  useIsUIModuleInstalled: () => true,
}));
vi.mock("@agent-management-platform/auth", () => ({
  useAuthHooks: () => ({ getToken: async () => "t", isAuthenticated: true, logout: vi.fn() }),
}));
vi.mock("../../acp-core/hooks/telemetry", () => ({
  ConsoleAction: {}, markSessionExpired: vi.fn(), useTrack: () => ({ track: vi.fn() }),
}));
vi.mock("../apis/llm-providers", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  listLLMDeployments: vi.fn(),
  listLLMProviderAPIKeys: vi.fn(),
}));

import { listLLMDeployments, listLLMProviderAPIKeys } from "../apis/llm-providers";
import { llmProviderAPIKeyName, useListLLMDeployments, useLLMProvidersAPIKeys } from "./llm-providers";
import { POLL_INTERVAL } from "../../shared/utils";
import { renderHook, waitFor } from "../../test-utils/render-hook";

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

describe("useLLMProvidersAPIKeys", () => {
  it("lists every provider's keys, each tagged with its provider", async () => {
    vi.mocked(listLLMProviderAPIKeys).mockImplementation(async ({ providerId }) =>
      ({ keys: [{ name: `${providerId}-key` }] }) as never,
    );
    const hook = await renderHook(() => useLLMProvidersAPIKeys("o", ["openai", "anthropic"]));
    unmount = hook.unmount;
    await waitFor(() => !hook.result.current.isLoading);
    expect(hook.result.current.isError).toBe(false);
    expect(hook.result.current.keys).toEqual([
      { name: "openai-key", providerId: "openai" },
      { name: "anthropic-key", providerId: "anthropic" },
    ]);
    expect(hook.client.getQueryData(["llm-provider-api-keys", "o", "openai"])).toEqual({ keys: [{ name: "openai-key" }] });
  });

  it("says when one provider's keys cannot be read, and lists the rest", async () => {
    vi.mocked(listLLMProviderAPIKeys).mockImplementation(async ({ providerId }) => {
      if (providerId === "broken") throw new Error("HTTP error! status: 500");
      return { keys: [{ name: "k" }] } as never;
    });
    const hook = await renderHook(() => useLLMProvidersAPIKeys("o", ["broken", "openai"]));
    unmount = hook.unmount;
    await waitFor(() => !hook.result.current.isLoading);
    expect(hook.result.current.isError).toBe(true);
    expect(hook.result.current.keys).toEqual([{ name: "k", providerId: "openai" }]);
  });

  it("asks for nothing without an organization", async () => {
    vi.mocked(listLLMProviderAPIKeys).mockClear();
    const hook = await renderHook(() => useLLMProvidersAPIKeys(undefined, ["openai"]));
    unmount = hook.unmount;
    expect(hook.result.current.keys).toEqual([]);
    expect(listLLMProviderAPIKeys).not.toHaveBeenCalled();
  });
});

describe("llmProviderAPIKeyName", () => {
  it("names the provider and differs each time", () => {
    const first = llmProviderAPIKeyName("openai");
    expect(first).toMatch(/^provider-openai-[a-z0-9]+$/);
    expect(llmProviderAPIKeyName("openai")).not.toBe(first);
  });
});
