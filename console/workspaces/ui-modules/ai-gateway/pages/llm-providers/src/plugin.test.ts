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

import { renderHook } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { PluginAPIKeySourceContribution } from "@agent-management-platform/types";

const access = vi.hoisted(() => ({ granted: new Set<string>() }));

vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureManagement: () => ({ hasAccess: (k: string) => access.granted.has(k) }),
  useResourceAccess: () => ({ canRead: true, canWrite: true }),
}));
vi.mock("@agent-management-platform/api-client", () => ({ useListLLMProviders: vi.fn() }));
vi.mock("./hooks/useLLMProviderAPIKeySource", () => ({ useLLMProviderAPIKeySource: vi.fn() }));

import { llmProvidersPlugin } from "./plugin";
import { useLLMProviderAPIKeySource } from "./hooks/useLLMProviderAPIKeySource";

const source = llmProvidersPlugin.contributions.find(
  (c) => c.type === "api-key-source",
) as PluginAPIKeySourceContribution;

describe("the LLM provider API key source", () => {
  it("offers the providers' keys to the Credentials page", () => {
    expect(source).toMatchObject({
      id: "llm-provider-api-keys",
      resourceType: "LLM Service Provider",
      order: 10,
    });
    expect(source.useSource).toBe(useLLMProviderAPIKeySource);
  });

  it.each([
    [["llm_provider_read", "llm_provider_api_key_manage"], true],
    [["llm_provider_read"], false],
    [["llm_provider_api_key_manage"], false],
    [[], false],
  ])("with %j is active: %s", (granted, active) => {
    access.granted = new Set(granted);
    expect(renderHook(() => source.useActivation!()).result.current).toBe(active);
  });
});
