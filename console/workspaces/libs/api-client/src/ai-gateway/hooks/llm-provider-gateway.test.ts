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

const modules = vi.hoisted(() => ({ installed: new Set<string>(["ai-gateway"]) }));
vi.mock("@agent-management-platform/views", () => ({
  useSnackBar: () => ({ pushSnackBar: vi.fn() }),
  useIsUIModuleInstalled: (id: string) => modules.installed.has(id),
}));
vi.mock("@agent-management-platform/auth", () => ({
  useAuthHooks: () => ({
    getToken: async () => "t",
    isAuthenticated: true,
    logout: vi.fn(),
    userInfo: { orgId: "org-1" },
  }),
}));
vi.mock("../../acp-core/hooks/telemetry", () => ({
  ConsoleAction: {},
  markSessionExpired: vi.fn(),
  useTrack: () => ({ track: vi.fn() }),
}));
vi.mock("../apis/llm-provider-gateway", () => ({
  createLLMProviderAPIKey: vi.fn(),
  getLLMProviderGatewayConfig: vi.fn(),
  getLLMProviderTemplateGatewayConfig: vi.fn(),
  listLLMDeployments: vi.fn(),
  listLLMProviderAPIKeys: vi.fn(),
  listLLMProviderConsumers: vi.fn(),
  listModelsOnlyLLMProviders: vi.fn(),
  restoreLLMDeployment: vi.fn(),
  revokeLLMProviderAPIKey: vi.fn(),
  rotateLLMProviderAPIKey: vi.fn(),
  updateLLMProviderGatewayConfig: vi.fn(),
  updateLLMProviderTemplateGatewayConfig: vi.fn(),
}));

import * as api from "../apis/llm-provider-gateway";
import { describeMutationHooks, describeQueryHooks } from "../../test-utils/hook-cases";
import { renderHook, waitFor } from "../../test-utils/render-hook";
import {
  llmProviderAPIKeyName,
  useCreateLLMProviderAPIKey,
  useGetLLMProviderGatewayConfig,
  useGetLLMProviderTemplateGatewayConfig,
  useListLLMDeployments,
  useListLLMProviderAPIKeys,
  useListLLMProviderConsumers,
  useLLMProvidersAPIKeys,
  useLLMProvidersGatewayConfigs,
  useLLMProvidersModelsOnly,
  useRestoreLLMDeployment,
  useRevokeLLMProviderAPIKey,
  useRotateLLMProviderAPIKey,
  useUpdateLLMProviderGatewayConfig,
  useUpdateLLMProviderTemplateGatewayConfig,
} from "./llm-provider-gateway";

const setModulePresent = (present: boolean) => {
  if (present) modules.installed.add("ai-gateway");
  else modules.installed.clear();
};

const m = vi.mocked(api);
const prov = { orgName: "o", providerId: "openai" };
const tpl = { orgName: "o", templateId: "acme-llm" };

describeQueryHooks("LLM provider gateway queries", [
  {
    name: "useGetLLMProviderTemplateGatewayConfig",
    use: () => useGetLLMProviderTemplateGatewayConfig(tpl),
    api: m.getLLMProviderTemplateGatewayConfig, args: [tpl],
    key: ["llm-provider-template-gateway-config", tpl],
    idle: [() => useGetLLMProviderTemplateGatewayConfig({ ...tpl, templateId: "" })],
  },
  {
    name: "useGetLLMProviderGatewayConfig",
    use: () => useGetLLMProviderGatewayConfig(prov),
    api: m.getLLMProviderGatewayConfig, args: [prov], key: ["llm-provider-gateway-config", prov],
    idle: [() => useGetLLMProviderGatewayConfig({ ...prov, providerId: "" })],
  },
  {
    name: "useListLLMDeployments",
    use: () => useListLLMDeployments(prov, { status: "DEPLOYED" }),
    api: m.listLLMDeployments, args: [prov, { status: "DEPLOYED" }], key: ["llm-deployments", prov, { status: "DEPLOYED" }],
    data: [{ status: "DEPLOYED" }],
    idle: [() => useListLLMDeployments({ ...prov, providerId: "" })],
  },
  {
    name: "useListLLMProviderConsumers",
    use: () => useListLLMProviderConsumers(prov),
    api: m.listLLMProviderConsumers, args: [prov], key: ["llm-provider-consumers", prov],
    idle: [() => useListLLMProviderConsumers({ ...prov, orgName: "" })],
  },
  {
    name: "useListLLMProviderAPIKeys",
    use: () => useListLLMProviderAPIKeys(prov),
    api: m.listLLMProviderAPIKeys, args: [prov], key: ["llm-provider-api-keys", "o", "openai"],
    idle: [() => useListLLMProviderAPIKeys({ ...prov, providerId: "" })],
  },
], { setModulePresent });

const SEEDED = {
  config: ["llm-provider-gateway-config", prov],
  catalog: ["catalog", "llm-providers"],
  deployments: ["llm-deployments", prov],
  providerKeys: ["llm-provider-api-keys", "o", "openai"],
  templateConfig: ["llm-provider-template-gateway-config", tpl],
} as const;

const keyBody = { name: "k" };
const depQuery = { deploymentId: "d1", gatewayId: "gw" };
const config = { context: "/openai", gateways: ["gw"] };
const tokens = { promptTokens: { location: "payload" as const, identifier: "$.usage.in" } };

describeMutationHooks("LLM provider gateway mutations", SEEDED, [
  {
    name: "useUpdateLLMProviderTemplateGatewayConfig", use: useUpdateLLMProviderTemplateGatewayConfig,
    api: m.updateLLMProviderTemplateGatewayConfig,
    variables: { params: tpl, body: tokens }, args: [tpl, tokens],
    invalidates: ["templateConfig"],
  },
  {
    name: "useUpdateLLMProviderGatewayConfig", use: useUpdateLLMProviderGatewayConfig,
    api: m.updateLLMProviderGatewayConfig,
    variables: { params: prov, body: config },
    args: [prov, config],
    invalidates: ["config", "deployments", "catalog"],
  },
  {
    name: "useRestoreLLMDeployment",
    use: useRestoreLLMDeployment,
    api: m.restoreLLMDeployment,
    variables: { params: prov, query: depQuery },
    args: [prov, depQuery],
    invalidates: ["deployments", "config"],
  },
  {
    name: "useCreateLLMProviderAPIKey",
    use: useCreateLLMProviderAPIKey,
    api: m.createLLMProviderAPIKey,
    variables: { params: prov, body: keyBody },
    args: [prov, keyBody],
    invalidates: ["providerKeys"],
  },
  {
    name: "useRotateLLMProviderAPIKey",
    use: useRotateLLMProviderAPIKey,
    api: m.rotateLLMProviderAPIKey,
    variables: { params: { ...prov, keyName: "k" }, body: {} },
    args: [{ ...prov, keyName: "k" }, {}],
    invalidates: ["providerKeys"],
  },
  {
    name: "useRevokeLLMProviderAPIKey",
    use: useRevokeLLMProviderAPIKey,
    api: m.revokeLLMProviderAPIKey,
    variables: { ...prov, keyName: "k" },
    args: [{ ...prov, keyName: "k" }],
    invalidates: ["providerKeys"],
  },
]);

describe("the Credentials page's multi-provider reads", () => {
  let unmount: (() => void) | undefined;
  afterEach(() => {
    unmount?.();
    unmount = undefined;
    setModulePresent(true);
  });

  it("lists every provider's keys, each tagged with its provider, in the per-provider cache", async () => {
    m.listLLMProviderAPIKeys.mockImplementation(
      async ({ providerId }) => ({ keys: [{ name: `${providerId}-key` }] }) as never,
    );
    const hook = await renderHook(() => useLLMProvidersAPIKeys("o", ["openai", "anthropic"]));
    unmount = hook.unmount;
    await waitFor(() => !hook.result.current.isLoading);
    expect(hook.result.current.isError).toBe(false);
    expect(hook.result.current.keys).toEqual([
      { name: "openai-key", providerId: "openai" },
      { name: "anthropic-key", providerId: "anthropic" },
    ]);
    expect(hook.client.getQueryData(["llm-provider-api-keys", "o", "openai"])).toEqual({
      keys: [{ name: "openai-key" }],
    });
  });

  it("says when one provider's keys cannot be read, and lists the rest", async () => {
    m.listLLMProviderAPIKeys.mockImplementation(async ({ providerId }) => {
      if (providerId === "broken") throw new Error("HTTP error! status: 500");
      return { keys: [{ name: "k" }] } as never;
    });
    const hook = await renderHook(() => useLLMProvidersAPIKeys("o", ["broken", "openai"]));
    unmount = hook.unmount;
    await waitFor(() => !hook.result.current.isLoading);
    expect(hook.result.current.isError).toBe(true);
    expect(hook.result.current.keys).toEqual([{ name: "k", providerId: "openai" }]);
  });

  it("reads every provider's gateway configuration into the per-provider cache", async () => {
    m.getLLMProviderGatewayConfig.mockImplementation(
      async ({ providerId }) => ({ context: `/${providerId}` }) as never,
    );
    const hook = await renderHook(() =>
      useLLMProvidersGatewayConfigs("o", ["openai", "anthropic"]),
    );
    unmount = hook.unmount;
    await waitFor(() => !hook.result.current.isLoading);
    expect(hook.result.current.configs.get("anthropic")).toEqual({ context: "/anthropic" });
    expect(
      hook.client.getQueryData([
        "llm-provider-gateway-config",
        { orgName: "o", providerId: "openai" },
      ]),
    ).toEqual({ context: "/openai" });
  });

  it("reads the Models-only providers in one request, under the gateway config's key", async () => {
    m.listModelsOnlyLLMProviders.mockResolvedValue({ handles: ["direct", "azure-int"] });
    const hook = await renderHook(() => useLLMProvidersModelsOnly({ orgName: "o" }));
    unmount = hook.unmount;
    await waitFor(() => hook.result.current.modelsOnly.size > 0);
    expect(hook.result.current.modelsOnly).toEqual(new Set(["direct", "azure-int"]));
    expect(m.listModelsOnlyLLMProviders).toHaveBeenCalledTimes(1);
    // A saved gateway config invalidates ["llm-provider-gateway-config"], which covers this key.
    expect(
      hook.client.getQueryData(["llm-provider-gateway-config", "models-only", { orgName: "o" }]),
    ).toEqual({ handles: ["direct", "azure-int"] });
  });

  it("asks nothing for Models-only providers when disabled or while the AI Gateway is off", async () => {
    m.listModelsOnlyLLMProviders.mockClear();
    const disabled = await renderHook(() =>
      useLLMProvidersModelsOnly({ orgName: "o" }, { enabled: false }),
    );
    expect(disabled.result.current.modelsOnly.size).toBe(0);
    disabled.unmount();
    setModulePresent(false);
    const off = await renderHook(() => useLLMProvidersModelsOnly({ orgName: "o" }));
    unmount = off.unmount;
    expect(off.result.current.modelsOnly.size).toBe(0);
    expect(m.listModelsOnlyLLMProviders).not.toHaveBeenCalled();
  });

  it("asks for nothing without an organization, or while the AI Gateway is off", async () => {
    m.listLLMProviderAPIKeys.mockClear();
    m.getLLMProviderGatewayConfig.mockClear();
    const keys = await renderHook(() => useLLMProvidersAPIKeys(undefined, ["openai"]));
    keys.unmount();
    setModulePresent(false);
    const configs = await renderHook(() => useLLMProvidersGatewayConfigs("o", ["openai"]));
    unmount = configs.unmount;
    expect(configs.result.current.configs.get("openai")).toBeUndefined();
    expect(m.listLLMProviderAPIKeys).not.toHaveBeenCalled();
    expect(m.getLLMProviderGatewayConfig).not.toHaveBeenCalled();
  });
});

describe("llmProviderAPIKeyName", () => {
  it("names the provider and differs each time", () => {
    const first = llmProviderAPIKeyName("openai");
    expect(first).toMatch(/^provider-openai-[a-z0-9]+$/);
    expect(llmProviderAPIKeyName("openai")).not.toBe(first);
  });
});
