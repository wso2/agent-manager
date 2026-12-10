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
vi.mock("../apis/llm-proxies", () => ({
  createLLMProxy: vi.fn(),
  createLLMProxyAPIKey: vi.fn(),
  deleteLLMProxy: vi.fn(),
  getLLMProxy: vi.fn(),
  listLLMProxies: vi.fn(),
  listLLMProxyAPIKeys: vi.fn(),
  revokeLLMProxyAPIKey: vi.fn(),
  rotateLLMProxyAPIKey: vi.fn(),
  updateLLMProxy: vi.fn(),
}));

import * as api from "../apis/llm-proxies";
import { describeMutationHooks, describeQueryHooks } from "../../test-utils/hook-cases";
import {
  useCreateLLMProxy,
  useCreateLLMProxyAPIKey,
  useDeleteLLMProxy,
  useGetLLMProxy,
  useListLLMProxies,
  useListLLMProxyAPIKeys,
  useRevokeLLMProxyAPIKey,
  useRotateLLMProxyAPIKey,
  useUpdateLLMProxy,
} from "./llm-proxies";

const setModulePresent = (present: boolean) => {
  if (present) modules.installed.add("ai-gateway");
  else modules.installed.clear();
};

const m = vi.mocked(api);
const proj = { orgName: "o", projName: "p" };
const projOnly = { projName: "p" };
const proxy = { ...projOnly, proxyId: "px" };
const page = { limit: 10, offset: 0 };

describeQueryHooks("LLM proxy queries", [
  {
    name: "useListLLMProxies",
    use: () => useListLLMProxies(projOnly, page),
    api: m.listLLMProxies, args: [projOnly, page], key: ["llm-proxies", "org-1", projOnly, page],
    idle: [() => useListLLMProxies({ projName: "" })],
  },
  {
    name: "useGetLLMProxy",
    use: () => useGetLLMProxy(proxy),
    api: m.getLLMProxy, args: [proxy], key: ["llm-proxy", "org-1", proxy],
    idle: [() => useGetLLMProxy({ ...proxy, proxyId: "" })],
  },
  {
    name: "useListLLMProxyAPIKeys",
    use: () => useListLLMProxyAPIKeys(proxy),
    api: m.listLLMProxyAPIKeys, args: [proxy], key: ["llm-proxy-api-keys", "org-1", "p", "px"],
    idle: [() => useListLLMProxyAPIKeys({ ...proxy, proxyId: "" })],
  },
], { setModulePresent });

const SEEDED = {
  proxies: ["llm-proxies", proj],
  proxy: ["llm-proxy", proxy],
  proxyKeys: ["llm-proxy-api-keys", "o", "p", "px"],
} as const;

const keyBody = { name: "k" };

describeMutationHooks("LLM proxy mutations", SEEDED, [
  {
    name: "useCreateLLMProxy", use: useCreateLLMProxy, api: m.createLLMProxy,
    variables: { kind: "LlmProxy" }, args: [{ kind: "LlmProxy" }], invalidates: ["proxies"],
  },
  {
    name: "useUpdateLLMProxy", use: useUpdateLLMProxy, api: m.updateLLMProxy,
    variables: { params: proxy, body: { kind: "LlmProxy" } }, args: [proxy, { kind: "LlmProxy" }],
    invalidates: ["proxies", "proxy"],
  },
  {
    name: "useDeleteLLMProxy", use: useDeleteLLMProxy, api: m.deleteLLMProxy,
    variables: proxy, args: [proxy], invalidates: ["proxies"],
  },
  {
    name: "useCreateLLMProxyAPIKey", use: useCreateLLMProxyAPIKey, api: m.createLLMProxyAPIKey,
    variables: { params: proxy, body: keyBody }, args: [proxy, keyBody], invalidates: ["proxy", "proxyKeys"],
  },
  {
    name: "useRotateLLMProxyAPIKey", use: useRotateLLMProxyAPIKey, api: m.rotateLLMProxyAPIKey,
    variables: { params: { ...proxy, keyName: "k" }, body: {} }, args: [{ ...proxy, keyName: "k" }, {}], invalidates: ["proxyKeys"],
  },
  {
    name: "useRevokeLLMProxyAPIKey", use: useRevokeLLMProxyAPIKey, api: m.revokeLLMProxyAPIKey,
    variables: { ...proxy, keyName: "k" }, args: [{ ...proxy, keyName: "k" }], invalidates: ["proxy", "proxyKeys"],
  },
]);
