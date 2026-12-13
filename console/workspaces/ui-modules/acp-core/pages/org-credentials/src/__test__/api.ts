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

// Test-only: what the Credentials page's API hooks return, as a test sets them. Imports nothing
// that imports the api-client, so a vi.mock factory of the api-client can load it.

import { vi } from "vitest";
import type { IdentityProvider, IdentityProviderKeyProperty, OAuth2Key } from "@agent-management-platform/types";

export const keyProperties: IdentityProviderKeyProperty[] = [
  { name: "client_name", label: "Application name", type: "string", required: true },
  {
    name: "grant_types",
    label: "Grant types",
    type: "multiselect",
    required: true,
    options: [
      { value: "client_credentials", label: "Client credentials" },
      { value: "authorization_code", label: "Authorization code" },
    ],
  },
  {
    name: "redirect_uris",
    label: "Callback URLs",
    type: "string_list",
    required: false,
    requiredWhen: { property: "grant_types", anyOf: ["authorization_code"] },
  },
  {
    name: "token_endpoint_auth_method",
    label: "Client authentication method",
    type: "select",
    required: false,
    options: [
      { value: "client_secret_basic", label: "Basic" },
      { value: "client_secret_post", label: "Post" },
    ],
  },
  {
    name: "ext_application_token_lifetime",
    label: "Token lifetime",
    type: "number",
    required: false,
    description: "Seconds.",
  },
  {
    name: "ext_public_client",
    label: "Public client",
    type: "boolean",
    required: false,
    description: "No secret.",
  },
];

export const importProperties: IdentityProviderKeyProperty[] = [
  { name: "client_name", label: "Name", type: "string", required: true },
  { name: "consumerKey", label: "Consumer Key", type: "string", required: true },
];

export const registeringIdentityProvider = {
  id: "prod",
  displayName: "Production",
  type: "thunderid",
  description: "Registers clients.",
  tokenEndpoint: "https://idp.example.com/token",
  keyProperties,
} as unknown as IdentityProvider;

export const provisionIdentityProvider = {
  id: "partner",
  displayName: "Partner",
  type: "provision",
  tokenEndpoint: "https://partner.example.com/token",
  keyProperties: importProperties,
} as unknown as IdentityProvider;

export const registeredKey: OAuth2Key = {
  id: "orders",
  displayName: "Orders",
  identityProviderId: "prod",
  identityProviderDisplayName: "Production",
  consumerKey: "client-1",
  createdAt: "2026-01-01T00:00:00Z",
  properties: {
    client_name: "Orders",
    grant_types: ["client_credentials"],
    token_endpoint_auth_method: "client_secret_basic",
  },
} as OAuth2Key;

export const importedKey: OAuth2Key = {
  id: "billing",
  displayName: "Billing",
  identityProviderId: "partner",
  identityProviderDisplayName: "Partner",
  consumerKey: "billing-client",
  properties: { client_name: "Billing", consumerKey: "billing-client" },
} as OAuth2Key;

const mutation = () => ({
  mutate: vi.fn(),
  mutateAsync: vi.fn(),
  reset: vi.fn(),
  isPending: false,
  error: null as unknown,
});
const query = (data: unknown) => ({
  data,
  isLoading: false,
  error: null as unknown,
  refetch: vi.fn(),
});

/** An LLM service provider's API key as the gateway lists it, with the provider it is on. */
export interface ProviderKey {
  name: string;
  displayName: string;
  maskedApiKey?: string;
  status: string;
  providerId: string;
}

const multi = <T>(value: T) => ({ ...value, isLoading: false, isError: false });

/** What the mocked hooks return; reset with resetApi before each test. */
export const api = {
  keys: query(undefined),
  idps: query(undefined),
  key: query(undefined),
  create: mutation(),
  update: mutation(),
  remove: mutation(),
  token: mutation(),
  providers: query(undefined),
  gatewayConfigs: multi({ configs: new Map<string, unknown>() }),
  providerKeys: multi({ keys: [] as ProviderKey[] }),
  createProviderKey: mutation(),
  revokeProviderKey: mutation(),
};

export function resetApi() {
  api.keys = query({ count: 2, list: [registeredKey, importedKey] });
  api.idps = query({ count: 2, list: [registeringIdentityProvider, provisionIdentityProvider] });
  api.key = query(registeredKey);
  api.create = mutation();
  api.update = mutation();
  api.remove = mutation();
  api.token = mutation();
  // OpenAI takes API keys; Anthropic has API-key authentication off.
  api.providers = query({
    providers: [
      { uuid: "u1", id: "openai", name: "OpenAI", template: "openai" },
      { uuid: "u2", id: "anthropic", name: "Anthropic", template: "anthropic" },
    ],
    total: 2,
    limit: 100,
    offset: 0,
  });
  api.gatewayConfigs = multi({
    configs: new Map<string, unknown>([
      ["openai", { security: { enabled: true, apiKey: { enabled: true } } }],
      ["anthropic", { security: { enabled: true, apiKey: { enabled: false } } }],
    ]),
  });
  api.providerKeys = multi({
    keys: [
      {
        name: "k1",
        displayName: "Prod key",
        maskedApiKey: "sk-****abcd",
        status: "active",
        providerId: "openai",
      },
    ],
  });
  api.createProviderKey = mutation();
  api.createProviderKey.mutateAsync.mockResolvedValue({ apiKey: "sk-new" });
  api.revokeProviderKey = mutation();
}

const none = () => query(undefined);

/** The api-client mock: vi.mock("@agent-management-platform/api-client", () => apiClientMock()). */
export function apiClientMock() {
  return {
    ConsoleAction: {},
    useTrack: () => ({ track: vi.fn() }),
    extractServerErrorMessage: (e: unknown) => (e instanceof Error ? e.message : undefined),
    useListOAuth2Keys: () => api.keys,
    // A disabled read returns nothing, as React Query does.
    useListIdentityProviders: (_: unknown, options?: { enabled?: boolean }) =>
      options?.enabled === false ? none() : api.idps,
    useGetOAuth2Key: ({ keyId }: { keyId?: string }) => (keyId ? api.key : none()),
    useCreateOAuth2Key: () => api.create,
    useUpdateOAuth2Key: () => api.update,
    useDeleteOAuth2Key: () => api.remove,
    useGenerateOAuth2KeyToken: () => api.token,
    useListLLMProviders: () => api.providers,
    useLLMProvidersGatewayConfigs: () => api.gatewayConfigs,
    // Only the asked providers' keys, as the hook reads one query per provider.
    useLLMProvidersAPIKeys: (_: string, providerIds: string[]) => ({
      ...api.providerKeys,
      keys: api.providerKeys.keys.filter((k) => providerIds.includes(k.providerId)),
    }),
    useCreateLLMProviderAPIKey: () => api.createProviderKey,
    useRevokeLLMProviderAPIKey: () => api.revokeProviderKey,
    llmProviderAPIKeyName: (handle: string) => `provider-${handle}-test`,
  };
}
