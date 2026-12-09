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

const h = vi.hoisted(() => ({
  list: { data: undefined as unknown, isLoading: false, isError: false },
  keys: { keys: [] as unknown[], isLoading: false, isError: false },
  keysFor: vi.fn(),
  createKey: vi.fn(),
  revokeKey: vi.fn(),
  access: new Set<string>(),
}));

vi.mock("react-router-dom", () => ({ useParams: () => ({ orgId: "acme" }) }));
vi.mock("@agent-management-platform/api-client", () => ({
  llmProviderAPIKeyName: (id: string) => `provider-${id}-x`,
  useListLLMProviders: () => h.list,
  useLLMProvidersAPIKeys: (org: string, ids: string[]) => {
    h.keysFor(org, ids);
    return h.keys;
  },
  useCreateLLMProviderAPIKey: () => ({ mutateAsync: h.createKey, isPending: false }),
  useRevokeLLMProviderAPIKey: () => ({ mutate: h.revokeKey, isPending: true }),
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureManagement: () => ({ hasAccess: (k: string) => h.access.has(k) }),
}));

import { useLLMProviderAPIKeySource } from "./useLLMProviderAPIKeySource";

const apiKeyAuth = { apiKey: { enabled: true } };
const providers = [
  { uuid: "u1", id: "openai", name: "OpenAI", security: apiKeyAuth },
  { uuid: "u2", id: "local", name: "Local", security: { apiKey: { enabled: false } } },
];

beforeEach(() => {
  vi.clearAllMocks();
  h.list = { data: { providers, total: 2 }, isLoading: false, isError: false };
  h.keys = { keys: [{ name: "k1", providerId: "u1" }], isLoading: false, isError: false };
  h.access = new Set(["llm_provider_api_key_manage"]);
});

describe("useLLMProviderAPIKeySource", () => {
  it("lists the providers that use API keys, and their keys", () => {
    const { result } = renderHook(() => useLLMProviderAPIKeySource());
    expect(h.keysFor).toHaveBeenCalledWith("acme", ["u1"]);
    expect(result.current).toMatchObject({
      resources: [{ id: "u1", label: "OpenAI" }],
      keys: [{ name: "k1", providerId: "u1", resourceId: "u1" }],
      isLoading: false,
      isError: false,
      canManage: true,
      isCreating: false,
      isRevoking: true,
      notice: undefined,
    });
  });

  it("is loading or failed when either the providers or the keys are", () => {
    h.list = { ...h.list, isLoading: true };
    h.keys = { ...h.keys, isError: true };
    const { result } = renderHook(() => useLLMProviderAPIKeySource());
    expect(result.current.isLoading).toBe(true);
    expect(result.current.isError).toBe(true);
  });

  it("follows the user's access", () => {
    h.access = new Set();
    const { result } = renderHook(() => useLLMProviderAPIKeySource());
    expect(result.current.canManage).toBe(false);
  });

  it("says when only the first providers are shown", () => {
    h.list = { ...h.list, data: { providers, total: 150 } };
    const { result } = renderHook(() => useLLMProviderAPIKeySource());
    expect(result.current.notice).toContain("first 100 LLM service providers");
  });

  it("has nothing to list before the providers load", () => {
    h.list = { data: undefined, isLoading: true, isError: false };
    h.keys = { keys: [], isLoading: false, isError: false };
    const { result } = renderHook(() => useLLMProviderAPIKeySource());
    expect(result.current.resources).toEqual([]);
    expect(h.keysFor).toHaveBeenCalledWith("acme", []);
  });

  it("creates a key on a listed provider, named after it", async () => {
    h.createKey.mockResolvedValue({ apiKey: "sk-new" });
    const { result } = renderHook(() => useLLMProviderAPIKeySource());
    let created: string | undefined;
    await act(async () => {
      created = await result.current.create("u1", {
        displayName: "Prod",
        expiresAt: "2030-01-01T00:00:00Z",
      });
    });
    expect(created).toBe("sk-new");
    expect(h.createKey).toHaveBeenCalledWith({
      params: { orgName: "acme", providerId: "u1" },
      body: { name: "provider-openai-x", displayName: "Prod", expiresAt: "2030-01-01T00:00:00Z" },
    });
  });

  it("creates nothing on a provider it does not list", async () => {
    const { result } = renderHook(() => useLLMProviderAPIKeySource());
    let created: string | undefined = "unset";
    await act(async () => {
      created = await result.current.create("u2", {
        displayName: "Prod",
        expiresAt: "2030-01-01T00:00:00Z",
      });
    });
    expect(created).toBeUndefined();
    expect(h.createKey).not.toHaveBeenCalled();
  });

  it("revokes a key on its provider", () => {
    const { result } = renderHook(() => useLLMProviderAPIKeySource());
    result.current.revoke("u1", "k1");
    expect(h.revokeKey).toHaveBeenCalledWith({ orgName: "acme", providerId: "u1", keyName: "k1" });
  });
});
