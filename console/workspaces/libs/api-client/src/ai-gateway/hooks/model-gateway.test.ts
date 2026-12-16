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

import { describe, expect, it, vi } from "vitest";

const modules = vi.hoisted(() => ({ installed: new Set(["ai-gateway"]) }));
vi.mock("@agent-management-platform/views", () => ({
  useSnackBar: () => ({ pushSnackBar: vi.fn() }),
  useIsUIModuleInstalled: (id: string) => modules.installed.has(id),
}));
vi.mock("@agent-management-platform/auth", () => ({
  useAuthHooks: () => ({ getToken: async () => "t", isAuthenticated: true, logout: vi.fn() }),
}));
vi.mock("../../acp-core/hooks/telemetry", () => ({
  ConsoleAction: {},
  markSessionExpired: vi.fn(),
  useTrack: () => ({ track: vi.fn() }),
}));
vi.mock("../apis/model-gateway", () => ({
  createModelEndpointAPIKey: vi.fn(),
  getModelEndpointGatewayConfig: vi.fn(),
  getModelGatewayConfig: vi.fn(),
  listModelEndpointAPIKeys: vi.fn(),
  revokeModelEndpointAPIKey: vi.fn(),
  rotateModelEndpointAPIKey: vi.fn(),
  updateModelEndpointGatewayConfig: vi.fn(),
  updateModelGatewayConfig: vi.fn(),
}));

import * as gatewayApi from "../apis/model-gateway";
import { describeMutationHooks, describeQueryHooks } from "../../test-utils/hook-cases";
import { POLL_INTERVAL } from "../../shared/utils";
import {
  placementRefetchInterval,
  useCreateModelEndpointAPIKey,
  useGetModelEndpointGatewayConfig,
  useGetModelGatewayConfig,
  useListModelEndpointAPIKeys,
  useRevokeModelEndpointAPIKey,
  useRotateModelEndpointAPIKey,
  useUpdateModelEndpointGatewayConfig,
  useUpdateModelGatewayConfig,
} from "./model-gateway";

const setModulePresent = (present: boolean) => {
  if (present) modules.installed.add("ai-gateway");
  else modules.installed.clear();
};

const g = vi.mocked(gatewayApi);
const model = { orgName: "o", modelId: "chat" };
const endpoint = { orgName: "o", endpointId: "partners" };
const key = { ...endpoint, keyName: "k" };

describeQueryHooks(
  "Model gateway queries",
  [
    {
      name: "useGetModelGatewayConfig",
      use: () => useGetModelGatewayConfig(model),
      api: g.getModelGatewayConfig,
      args: [model],
      key: ["model-gateway-config", model],
      idle: [() => useGetModelGatewayConfig({ ...model, modelId: "" })],
    },
    {
      name: "useGetModelEndpointGatewayConfig",
      use: () => useGetModelEndpointGatewayConfig(endpoint),
      api: g.getModelEndpointGatewayConfig,
      args: [endpoint],
      key: ["model-endpoint-gateway-config", endpoint],
      idle: [() => useGetModelEndpointGatewayConfig({ ...endpoint, endpointId: undefined })],
    },
    {
      name: "useListModelEndpointAPIKeys",
      use: () => useListModelEndpointAPIKeys(endpoint),
      api: g.listModelEndpointAPIKeys,
      args: [endpoint],
      key: ["model-endpoint-api-keys", endpoint],
      // Users without the api_key_manage scope never call it.
      idle: [() => useListModelEndpointAPIKeys(endpoint, { enabled: false })],
    },
  ],
  { setModulePresent },
);

const SEEDED = {
  modelGateway: ["model-gateway-config", model],
  endpointGateway: ["model-endpoint-gateway-config", endpoint],
  providerGateway: ["llm-provider-gateway-config", { orgName: "o", providerId: "p" }],
  keys: ["model-endpoint-api-keys", endpoint],
  models: ["models", { orgName: "o" }],
} as const;

const placement = { policies: [], gateways: ["edge"] };

describeMutationHooks("Model gateway mutations", SEEDED, [
  {
    name: "useUpdateModelGatewayConfig",
    use: () => useUpdateModelGatewayConfig(),
    api: g.updateModelGatewayConfig,
    variables: { params: model, body: placement },
    args: [model, placement],
    invalidates: ["modelGateway", "providerGateway"],
  },
  {
    name: "useUpdateModelEndpointGatewayConfig",
    use: () => useUpdateModelEndpointGatewayConfig(),
    api: g.updateModelEndpointGatewayConfig,
    variables: { params: endpoint, body: placement },
    args: [endpoint, placement],
    invalidates: ["endpointGateway", "modelGateway"],
  },
  {
    name: "useCreateModelEndpointAPIKey",
    use: () => useCreateModelEndpointAPIKey(),
    api: g.createModelEndpointAPIKey,
    variables: { params: endpoint, body: { displayName: "CI" } },
    args: [endpoint, { displayName: "CI" }],
    invalidates: ["keys"],
  },
  {
    name: "useRotateModelEndpointAPIKey",
    use: () => useRotateModelEndpointAPIKey(),
    api: g.rotateModelEndpointAPIKey,
    variables: { params: key, body: {} },
    args: [key, {}],
    invalidates: ["keys"],
  },
  {
    name: "useRevokeModelEndpointAPIKey",
    use: () => useRevokeModelEndpointAPIKey(),
    api: g.revokeModelEndpointAPIKey,
    variables: key,
    args: [key],
    invalidates: ["keys"],
  },
]);

describe("placementRefetchInterval", () => {
  it("polls while a gateway is deploying or undeploying", () => {
    const at = (status: string) => [{ gatewayId: "g", gatewayName: "G", status }];
    expect(placementRefetchInterval(at("DEPLOYING"))).toBe(POLL_INTERVAL);
    expect(placementRefetchInterval(at("UNDEPLOYING"))).toBe(POLL_INTERVAL);
    expect(placementRefetchInterval(at("DEPLOYED"))).toBe(false);
    expect(placementRefetchInterval(at("FAILED"))).toBe(false);
    expect(placementRefetchInterval(undefined)).toBe(false);
  });
});
