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

// Test-only: what the identity provider page's API hooks return, as a test sets them. Imports
// nothing that imports the api-client, so a vi.mock factory of the api-client can load it.

import { vi } from "vitest";
import type { IdentityProvider, IdentityProviderConfiguration } from "@agent-management-platform/types";

export const types: IdentityProviderConfiguration[] = [
  {
    type: "custom",
    displayName: "Custom",
    grantTypes: [{ value: "client_credentials", label: "Client Credentials" }],
  },
  {
    type: "thunderid",
    displayName: "ThunderID",
    grantTypes: [
      { value: "client_credentials", label: "Client Credentials" },
      { value: "authorization_code", label: "Authorization Code" },
    ],
  },
] as IdentityProviderConfiguration[];

export const registeringIdentityProvider: IdentityProvider = {
  id: "prod",
  displayName: "Production",
  type: "thunderid",
  tokenEndpoint: "https://idp.example.com/token",
  authorizationEndpoint: "https://idp.example.com/authorize",
  keyProperties: [],
  provisioning: {
    registrationEndpoint: "https://idp.example.com/register",
    supportedGrantTypes: ["client_credentials"],
    authMethod: "client_credentials",
    clientId: "amp-provisioner",
    scopes: ["dcr"],
    resource: "https://idp.example.com/api",
    hasClientSecret: true,
    hasPassword: false,
    hasApiKey: false,
  },
  createdAt: "2026-01-01T00:00:00Z",
  updatedAt: "2026-01-02T00:00:00Z",
} as IdentityProvider;

export const provisionIdentityProvider: IdentityProvider = {
  id: "partner",
  displayName: "Partner",
  type: "provision",
  tokenEndpoint: "https://partner.example.com/token",
  keyProperties: [],
} as IdentityProvider;

const mutation = () => ({
  mutate: vi.fn(),
  mutateAsync: vi.fn(),
  isPending: false,
  error: null as unknown,
});

/** What the mocked hooks return; reset with resetApi before each test. */
export const api = {
  list: { data: undefined as unknown, isLoading: false, error: null as unknown },
  get: { data: undefined as unknown, isLoading: false, error: null as unknown, refetch: vi.fn() },
  settings: {
    data: { identityProviderConfiguration: types } as unknown,
    isLoading: false,
    error: null as unknown,
    refetch: vi.fn(),
  },
  create: mutation(),
  update: mutation(),
  remove: mutation(),
  discover: mutation(),
};

export function resetApi() {
  api.list = {
    data: { count: 2, list: [registeringIdentityProvider, provisionIdentityProvider] },
    isLoading: false,
    error: null,
  };
  api.get = { data: registeringIdentityProvider, isLoading: false, error: null, refetch: vi.fn() };
  api.settings = {
    data: { identityProviderConfiguration: types },
    isLoading: false,
    error: null,
    refetch: vi.fn(),
  };
  api.create = mutation();
  api.update = mutation();
  api.remove = mutation();
  api.discover = mutation();
}

/** The api-client mock: vi.mock("@agent-management-platform/api-client", () => apiClientMock()). */
export function apiClientMock() {
  return {
    ConsoleAction: {},
    useTrack: () => ({ track: vi.fn() }),
    extractServerErrorMessage: (e: unknown) => (e instanceof Error ? e.message : undefined),
    useListIdentityProviders: () => api.list,
    useGetIdentityProvider: ({ identityProviderId }: { identityProviderId?: string }) =>
      identityProviderId
        ? api.get
        : { data: undefined, isLoading: false, error: null, refetch: vi.fn() },
    useGetSettings: () => api.settings,
    useCreateIdentityProvider: () => api.create,
    useUpdateIdentityProvider: () => api.update,
    useDeleteIdentityProvider: () => api.remove,
    useDiscoverIdentityProviderEndpoints: () => api.discover,
  };
}
