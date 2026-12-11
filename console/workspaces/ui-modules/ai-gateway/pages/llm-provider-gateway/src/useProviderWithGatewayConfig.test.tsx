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

import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const hoisted = vi.hoisted(() => ({
  provider: { data: undefined as unknown, isLoading: false, error: null as unknown },
  config: { data: undefined as unknown, isLoading: false, error: null as unknown },
  update: { mutateAsync: vi.fn(), isPending: false },
}));

vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: {},
  useTrack: () => ({ track: vi.fn() }),
  useGetLLMProvider: () => hoisted.provider,
  useGetLLMProviderGatewayConfig: () => hoisted.config,
  useUpdateLLMProviderGatewayConfig: () => hoisted.update,
  useListLLMProviderTemplates: () => ({
    data: { templates: [{ id: "openai", name: "OpenAI", metadata: { openapiSpecUrl: "https://spec" } }] },
  }),
}));

import { useProviderWithGatewayConfig } from "./useProviderWithGatewayConfig";

const provider = { uuid: "u-1", id: "openai", name: "OpenAI", template: "openai", upstream: {} };
const config = {
  context: "/openai",
  accessControl: { mode: "allow_all" as const },
  security: { enabled: true },
  inCatalog: true,
  gateways: ["edge"],
};

beforeEach(() => {
  hoisted.provider = { data: provider, isLoading: false, error: null };
  hoisted.config = { data: config, isLoading: false, error: null };
  hoisted.update.mutateAsync.mockReset().mockResolvedValue({ ...config, warnings: [] });
});

describe("useProviderWithGatewayConfig", () => {
  it("gives the tabs the provider with its gateway settings and the template's spec", () => {
    const { result } = renderHook(() => useProviderWithGatewayConfig("acme", "openai"));
    expect(result.current.providerData).toEqual({ ...provider, ...config });
    expect(result.current.openapiSpecUrl).toBe("https://spec");
  });

  it("sends the whole config with the change, since a PUT replaces it, and keeps the placement", async () => {
    const { result } = renderHook(() => useProviderWithGatewayConfig("acme", "openai"));
    await act(() => result.current.onUpdate({ security: { enabled: false } }));
    expect(hoisted.update.mutateAsync).toHaveBeenCalledWith({
      params: { orgName: "acme", providerId: "openai" },
      body: {
        context: "/openai",
        accessControl: { mode: "allow_all" },
        security: { enabled: false },
        inCatalog: true,
      },
    });
  });

  it("sends the placement only when the change names it", async () => {
    const { result } = renderHook(() => useProviderWithGatewayConfig("acme", "openai"));
    await act(() => result.current.onUpdate({ gateways: [] }));
    expect(hoisted.update.mutateAsync.mock.calls[0][0].body.gateways).toEqual([]);
  });

  it("reports the gateways a save could not reach", async () => {
    hoisted.update.mutateAsync.mockResolvedValue({ ...config, warnings: ["edge"] });
    const { result } = renderHook(() => useProviderWithGatewayConfig("acme", "openai"));
    await act(() => result.current.onUpdate({ gateways: ["edge"] }));
    expect(result.current.warnings).toEqual(["edge"]);
  });

  it("turns a load error into an Error", () => {
    hoisted.config = { data: undefined, isLoading: false, error: { message: "forbidden" } };
    const { result } = renderHook(() => useProviderWithGatewayConfig("acme", "openai"));
    expect(result.current.error?.message).toBe("forbidden");
    expect(result.current.providerData).toBeUndefined();
  });
});
