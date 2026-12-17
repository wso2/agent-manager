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

// A stand-in for @agent-management-platform/api-client: each hook returns what the test put in
// `api`, and mutations record their calls.

import { vi } from "vitest";

const query = (data?: unknown) => ({ data, isLoading: false, isError: false, error: null });
const mutation = () => ({ mutateAsync: vi.fn(), mutate: vi.fn(), isPending: false });

const fresh = () => ({
  model: query(),
  /** The Model's gateway config. */
  modelGateway: query({}),
  endpoint: query(),
  /** Each endpoint's gateway config, by handle. */
  endpointGateways: new Map<string, unknown>(),
  /** A whole query result for an endpoint's gateway config, e.g. still loading or failed. */
  endpointGatewayQueries: new Map<string, unknown>(),
  models: query({ list: [], count: 0, pagination: {} }),
  endpoints: query({ list: [], count: 0, pagination: {} }),
  gateways: query({ gateways: [] }),
  environments: query([{ id: "env-1", name: "default", displayName: "Default" }]),
  keys: query({ keys: [] }),
  updateModelGateway: mutation(),
  updateEndpointGateway: mutation(),
  createKey: mutation(),
  rotateKey: mutation(),
  revokeKey: mutation(),
});

export const api = fresh();

export function resetApi() {
  Object.assign(api, fresh());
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
    useGetModel: () => api.model,
    useGetModelGatewayConfig: () => api.modelGateway,
    useUpdateModelGatewayConfig: () => api.updateModelGateway,
    useGetModelEndpoint: () => api.endpoint,
    useGetModelEndpointGatewayConfig: ({ endpointId }: { endpointId?: string }) =>
      api.endpointGatewayQueries.get(endpointId ?? "") ??
      query(api.endpointGateways.get(endpointId ?? "")),
    useUpdateModelEndpointGatewayConfig: () => api.updateEndpointGateway,
    useListAllModels: () => api.models,
    useListAllModelEndpoints: () => api.endpoints,
    useListGateways: () => api.gateways,
    useListEnvironments: () => api.environments,
    useListModelEndpointAPIKeys: () => api.keys,
    useCreateModelEndpointAPIKey: () => api.createKey,
    useRotateModelEndpointAPIKey: () => api.rotateKey,
    useRevokeModelEndpointAPIKey: () => api.revokeKey,
    useListAllLLMProviders: () => query({ providers: [] }),
    useModelPoliciesCatalog: () => query({ count: 0, data: [] }),
    useGuardrailPolicyDefinition: () => query(),
    filterGuardrailPolicies: (policies: unknown[]) => policies,
  };
}
