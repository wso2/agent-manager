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

// A stand-in for @agent-management-platform/api-client: each hook returns what
// the test put in `api`, and mutations record their calls.

import { vi } from "vitest";

const query = (data?: unknown) => ({ data, isLoading: false, isError: false, error: null });
const mutation = () => ({ mutateAsync: vi.fn(), mutate: vi.fn(), isPending: false });

export const api = {
  models: query({ list: [], count: 0, pagination: {} }),
  model: query(),
  endpoints: query({ list: [], count: 0, pagination: {} }),
  endpoint: query(),
  gateways: query({ gateways: [] }),
  environments: query([{ id: "env-1", name: "default", displayName: "Default" }]),
  providers: query({ providers: [] }),
  modelGateway: query({}),
  keys: query({ keys: [] }),
  transformers: query({ count: 0, data: [] }),
  routingPolicies: query({ count: 0, data: [] }),
  /** The policy hub's catalog URL; "" means no hub is configured. */
  hubUrl: "https://hub.example/policies?categories=LLM+Transformation",
  createModel: mutation(),
  updateModelGateway: mutation(),
  updateModel: mutation(),
  deleteModel: mutation(),
  detachModel: mutation(),
  createEndpoint: mutation(),
  updateEndpoint: mutation(),
  deleteEndpoint: mutation(),
  createKey: mutation(),
  rotateKey: mutation(),
  revokeKey: mutation(),
  templates: query({ templates: [] }),
  createProvider: mutation(),
  /** The second call of an inline provider create: its gateway settings. */
  createProviderGateway: mutation(),
  /** Each provider's gateway settings by handle, e.g. its exposure. */
  providerGatewayConfigs: new Map<string, unknown>(),
};

export const listModelsCalls: unknown[][] = [];

export function resetApi() {
  Object.assign(api, {
    models: query({ list: [], count: 0, pagination: {} }),
    model: query(),
    endpoints: query({ list: [], count: 0, pagination: {} }),
    endpoint: query(),
    gateways: query({ gateways: [] }),
    environments: query([{ id: "env-1", name: "default", displayName: "Default" }]),
    providers: query({ providers: [] }),
    modelGateway: query({}),
    keys: query({ keys: [] }),
    transformers: query({ count: 0, data: [] }),
    routingPolicies: query({ count: 0, data: [] }),
    hubUrl: "https://hub.example/policies?categories=LLM+Transformation",
    createModel: mutation(),
    updateModelGateway: mutation(),
    updateModel: mutation(),
    deleteModel: mutation(),
    detachModel: mutation(),
    createEndpoint: mutation(),
    updateEndpoint: mutation(),
    deleteEndpoint: mutation(),
    createKey: mutation(),
    rotateKey: mutation(),
    revokeKey: mutation(),
    templates: query({ templates: [] }),
    createProvider: mutation(),
    /** The second call of an inline provider create: its gateway settings. */
    createProviderGateway: mutation(),
    providerGatewayConfigs: new Map<string, unknown>(),
  });
  listModelsCalls.length = 0;
}

export { query };

export function apiClientMock() {
  return {
    ConsoleAction: {},
    useTrack: () => ({ track: vi.fn() }),
    MODEL_DIALOG_REFUSAL_CODES: [
      "MODEL_IN_USE",
      "MODEL_ENDPOINT_IN_USE",
      "MODEL_ENDPOINT_UNSERVABLE",
    ],
    modelErrorFromError: (error: unknown) => {
      if (!error || typeof error !== "object") return undefined;
      const body = (error as { body?: unknown }).body ?? error;
      return typeof (body as { code?: unknown }).code === "string" ? body : undefined;
    },
    modelDocument: (name: string, spec: unknown) => ({
      apiVersion: "ai-control-plane.choreolabs.com/v1",
      kind: "Model",
      metadata: { name },
      spec,
    }),
    modelEndpointDocument: (name: string, spec: unknown) => ({
      apiVersion: "ai-control-plane.choreolabs.com/v1",
      kind: "ModelEndpoint",
      metadata: { name },
      spec,
    }),
    useListAllModels: (...args: unknown[]) => {
      listModelsCalls.push(args);
      return api.models;
    },
    useGetModel: () => api.model,
    useListAllModelEndpoints: () => api.endpoints,
    useGetModelEndpoint: () => api.endpoint,
    useListGateways: () => api.gateways,
    useListEnvironments: () => api.environments,
    useListAllLLMProviders: () => api.providers,
    useListLLMProviderTemplates: () => api.templates,
    useCreateLLMProvider: () => api.createProvider,
    useUpdateLLMProviderGatewayConfig: () => api.createProviderGateway,
    // A fixture provider's exposure stands in for its gateway settings.
    useLLMProvidersModelsOnly: (_params: unknown, options?: { enabled?: boolean }) => ({
      modelsOnly: new Set<string>(
        options?.enabled === false
          ? []
          : [
              ...(
                ((api.providers.data as { providers?: { id: string; exposure?: string }[] })
                  ?.providers ?? []) as { id: string; exposure?: string }[]
              )
                .filter((p) => p.exposure === "none")
                .map((p) => p.id),
              ...[...api.providerGatewayConfigs]
                .filter(([, c]) => (c as { exposure?: string } | undefined)?.exposure === "none")
                .map(([id]) => id),
            ],
      ),
      isLoading: false,
    }),
    useGetModelGatewayConfig: () => api.modelGateway,
    useUpdateModelGatewayConfig: () => api.updateModelGateway,
    useListModelEndpointAPIKeys: () => api.keys,
    useCreateModel: () => api.createModel,
    useUpdateModel: () => api.updateModel,
    useDeleteModel: () => api.deleteModel,
    useDetachModel: () => api.detachModel,
    useCreateModelEndpoint: () => api.createEndpoint,
    useUpdateModelEndpoint: () => api.updateEndpoint,
    useDeleteModelEndpoint: () => api.deleteEndpoint,
    useCreateModelEndpointAPIKey: () => api.createKey,
    useRotateModelEndpointAPIKey: () => api.rotateKey,
    useRevokeModelEndpointAPIKey: () => api.revokeKey,
    useModelPoliciesCatalog: () => query({ count: 0, data: [] }),
    useModelRoutingPoliciesCatalog: () => api.routingPolicies,
    // The policy drawer's own catalog, which it leaves disabled when handed one.
    useLLMPoliciesCatalog: () => query(),
    filterRoutingPolicies: (policies: { categories: string[] }[]) =>
      policies.filter((p) => p.categories.includes("Routing")),
    filterGuardrailPolicies: (policies: unknown[]) => policies,
    useTransformerPoliciesCatalog: () => api.transformers,
    getTransformerPoliciesCatalogUrl: () => api.hubUrl,
  };
}
