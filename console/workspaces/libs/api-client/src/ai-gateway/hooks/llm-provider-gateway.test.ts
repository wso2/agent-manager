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

import { vi } from "vitest";

const modules = vi.hoisted(() => ({ installed: new Set<string>(["ai-gateway"]) }));
vi.mock("@agent-management-platform/views", () => ({
  useSnackBar: () => ({ pushSnackBar: vi.fn() }),
  useIsUIModuleInstalled: (id: string) => modules.installed.has(id),
}));
vi.mock("@agent-management-platform/auth", () => ({
  useAuthHooks: () => ({
    getToken: async () => "t", isAuthenticated: true, logout: vi.fn(), userInfo: { orgId: "org-1" },
  }),
}));
vi.mock("../../acp-core/hooks/telemetry", () => ({
  ConsoleAction: {}, markSessionExpired: vi.fn(), useTrack: () => ({ track: vi.fn() }),
}));
vi.mock("../apis/llm-provider-gateway", () => ({
  createLLMProviderAPIKey: vi.fn(),
  getLLMProviderGatewayConfig: vi.fn(),
  listLLMDeployments: vi.fn(),
  listLLMProviderAPIKeys: vi.fn(),
  listLLMProviderConsumers: vi.fn(),
  restoreLLMDeployment: vi.fn(),
  revokeLLMProviderAPIKey: vi.fn(),
  rotateLLMProviderAPIKey: vi.fn(),
  updateLLMProviderGatewayConfig: vi.fn(),
}));

import * as api from "../apis/llm-provider-gateway";
import { describeMutationHooks, describeQueryHooks } from "../../test-utils/hook-cases";
import {
  useCreateLLMProviderAPIKey,
  useGetLLMProviderGatewayConfig,
  useListLLMDeployments,
  useListLLMProviderAPIKeys,
  useListLLMProviderConsumers,
  useRestoreLLMDeployment,
  useRevokeLLMProviderAPIKey,
  useRotateLLMProviderAPIKey,
  useUpdateLLMProviderGatewayConfig,
} from "./llm-provider-gateway";

const setModulePresent = (present: boolean) => {
  if (present) modules.installed.add("ai-gateway");
  else modules.installed.clear();
};

const m = vi.mocked(api);
const prov = { orgName: "o", providerId: "openai" };

describeQueryHooks("LLM provider gateway queries", [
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
} as const;

const keyBody = { name: "k" };
const depQuery = { deploymentId: "d1", gatewayId: "gw" };
const config = { context: "/openai", gateways: ["gw"] };

describeMutationHooks("LLM provider gateway mutations", SEEDED, [
  {
    name: "useUpdateLLMProviderGatewayConfig", use: useUpdateLLMProviderGatewayConfig,
    api: m.updateLLMProviderGatewayConfig,
    variables: { params: prov, body: config }, args: [prov, config],
    invalidates: ["config", "deployments", "catalog"],
  },
  {
    name: "useRestoreLLMDeployment", use: useRestoreLLMDeployment, api: m.restoreLLMDeployment,
    variables: { params: prov, query: depQuery }, args: [prov, depQuery], invalidates: ["deployments", "config"],
  },
  {
    name: "useCreateLLMProviderAPIKey", use: useCreateLLMProviderAPIKey, api: m.createLLMProviderAPIKey,
    variables: { params: prov, body: keyBody }, args: [prov, keyBody], invalidates: ["providerKeys"],
  },
  {
    name: "useRotateLLMProviderAPIKey", use: useRotateLLMProviderAPIKey, api: m.rotateLLMProviderAPIKey,
    variables: { params: { ...prov, keyName: "k" }, body: {} }, args: [{ ...prov, keyName: "k" }, {}], invalidates: ["providerKeys"],
  },
  {
    name: "useRevokeLLMProviderAPIKey", use: useRevokeLLMProviderAPIKey, api: m.revokeLLMProviderAPIKey,
    variables: { ...prov, keyName: "k" }, args: [{ ...prov, keyName: "k" }], invalidates: ["providerKeys"],
  },
]);
