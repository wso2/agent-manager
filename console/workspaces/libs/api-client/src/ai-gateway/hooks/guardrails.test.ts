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

const modules = vi.hoisted(() => ({ installed: new Set(["ai-gateway"]) }));
vi.mock("@agent-management-platform/views", () => ({
  useSnackBar: () => ({ pushSnackBar: vi.fn() }),
  useIsUIModuleInstalled: (id: string) => modules.installed.has(id),
}));
vi.mock("@agent-management-platform/auth", () => ({
  useAuthHooks: () => ({ getToken: async () => "t", isAuthenticated: true, logout: vi.fn() }),
}));
vi.mock("../../acp-core/hooks/telemetry", () => ({
  ConsoleAction: {}, markSessionExpired: vi.fn(), useTrack: () => ({ track: vi.fn() }),
}));
vi.mock("../apis/llm-provider-gateway", () => ({ listAvailableLLMPolicies: vi.fn() }));

import type { UseQueryResult } from "@tanstack/react-query";
import type { PolicyCatalogResponse } from "@agent-management-platform/types";
import { listAvailableLLMPolicies } from "../apis/llm-provider-gateway";
import { cleanupHooks, flush, renderHook } from "../../test-utils/query-hooks";
import {
  filterRoutingPolicies,
  useLLMPoliciesCatalog,
  useModelPoliciesCatalog,
  useModelRoutingPoliciesCatalog,
  type GuardrailDefinition,
  type GuardrailsCatalogResponse,
} from "./guardrails";

afterEach(() => {
  cleanupHooks();
  modules.installed.add("ai-gateway");
  vi.mocked(listAvailableLLMPolicies).mockReset();
});

async function settle<T>(use: () => T) {
  const { result, qc } = await renderHook(use);
  await flush();
  return { query: result.current as unknown as UseQueryResult, qc };
}

describe("useLLMPoliciesCatalog", () => {
  const catalog: PolicyCatalogResponse = {
    count: 2,
    hubAvailable: true,
    availabilityScope: "deployed",
    availabilityKnown: true,
    list: [
      {
        name: "custom-guard", version: "1.0.3", displayName: "My Guard", description: "mine",
        source: "custom", status: "installed", categories: [], parameters: { a: 1 }, systemParameters: {},
      },
      {
        name: "pii-masking", version: "1.2.0", source: "hub", status: "not_installed",
        missingOn: [{ id: "gw-1", name: "Gateway One" }], categories: ["Guardrails"],
      },
    ],
  };

  it("lists the service's merged catalog for the provider", async () => {
    vi.mocked(listAvailableLLMPolicies).mockResolvedValue(catalog);
    const { qc } = await settle(() => useLLMPoliciesCatalog("o", true, "openai"));

    expect(listAvailableLLMPolicies).toHaveBeenCalledWith(
      { orgName: "o" }, { providerId: "openai" }, expect.any(Function),
    );
    await expect(vi.mocked(listAvailableLLMPolicies).mock.calls[0][2]!()).resolves.toBe("t");
    const data = qc.getQueryData<GuardrailsCatalogResponse>(["LLM gateway policies catalog", "o", "openai"]);
    expect(data).toMatchObject({ count: 2, hubAvailable: true, availabilityScope: "deployed", availabilityKnown: true });
    expect(data?.data).toEqual([
      {
        name: "custom-guard", version: "1.0.3", displayName: "My Guard", description: "mine", provider: "custom",
        source: "custom", status: "installed", missingOn: undefined, categories: [], isLatest: true,
        parameters: { a: 1 }, systemParameters: {},
      },
      expect.objectContaining({
        name: "pii-masking", displayName: "pii-masking", description: "", status: "not_installed",
        missingOn: [{ id: "gw-1", name: "Gateway One" }], parameters: undefined,
      }),
    ]);
  });

  it("returns an empty catalog when the service reports no list", async () => {
    vi.mocked(listAvailableLLMPolicies).mockResolvedValue({
      count: 0, hubAvailable: false, availabilityScope: "org_managed",
    } as never);
    const { qc } = await settle(() => useLLMPoliciesCatalog("o"));
    expect(qc.getQueryData(["LLM gateway policies catalog", "o", undefined])).toEqual({
      count: 0, data: [], hubAvailable: false, availabilityScope: "org_managed", availabilityKnown: true,
    });
  });

  it.each([
    ["without an org", () => useLLMPoliciesCatalog(undefined), () => undefined],
    ["when disabled", () => useLLMPoliciesCatalog("o", false), () => undefined],
    ["when the gateway module is absent", () => useLLMPoliciesCatalog("o"), () => modules.installed.clear()],
  ])("stays idle %s", async (_n, use, arrange) => {
    arrange();
    const { query } = await settle(use);
    expect(listAvailableLLMPolicies).not.toHaveBeenCalled();
    expect(query.fetchStatus).toBe("idle");
  });
});

describe("useModelPoliciesCatalog", () => {
  it("asks for the Model catalog, rate limits included, under its own key", async () => {
    vi.mocked(listAvailableLLMPolicies).mockResolvedValue({
      count: 1, hubAvailable: true, availabilityScope: "org_managed", availabilityKnown: true,
      list: [{ name: "token-based-ratelimit", version: "1.0.0", source: "hub", status: "installed", categories: [] }],
    });
    const { qc } = await settle(() => useModelPoliciesCatalog("o"));

    expect(listAvailableLLMPolicies).toHaveBeenCalledWith({ orgName: "o" }, { for: "model" }, expect.any(Function));
    const data = qc.getQueryData<GuardrailsCatalogResponse>(["LLM gateway policies catalog", "o", undefined, "model"]);
    expect(data?.data.map((p) => p.name)).toEqual(["token-based-ratelimit"]);
  });
});

describe("useModelRoutingPoliciesCatalog", () => {
  it("asks for the routing catalog under its own key", async () => {
    vi.mocked(listAvailableLLMPolicies).mockResolvedValue({
      count: 1, hubAvailable: true, availabilityScope: "org_managed", availabilityKnown: true,
      list: [{ name: "model-round-robin", version: "1.0.0", source: "hub", status: "installed", categories: ["Routing"] }],
    });
    const { qc } = await settle(() => useModelRoutingPoliciesCatalog("o"));

    expect(listAvailableLLMPolicies).toHaveBeenCalledWith(
      { orgName: "o" }, { for: "routing" }, expect.any(Function),
    );
    const data = qc.getQueryData<GuardrailsCatalogResponse>(["LLM gateway policies catalog", "o", undefined, "routing"]);
    expect(data?.data.map((p) => p.name)).toEqual(["model-round-robin"]);
  });
});

describe("filterRoutingPolicies", () => {
  it("keeps only the rows filed under Routing", () => {
    const row = (name: string, categories: string[]) =>
      ({ name, categories }) as GuardrailDefinition;
    expect(
      filterRoutingPolicies([row("a", ["Routing", "AI"]), row("b", ["Guardrails"]), row("c", [])]).map((p) => p.name),
    ).toEqual(["a"]);
  });
});
