/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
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
import type { KeyManager, KeyManagerKeyProperty, OAuth2Key } from "@agent-management-platform/types";

export const keyProperties: KeyManagerKeyProperty[] = [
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

export const importProperties: KeyManagerKeyProperty[] = [
  { name: "client_name", label: "Name", type: "string", required: true },
  { name: "consumerKey", label: "Consumer Key", type: "string", required: true },
];

export const registeringKeyManager = {
  name: "prod",
  displayName: "Production",
  type: "thunderid",
  description: "Registers clients.",
  tokenEndpoint: "https://idp.example.com/token",
  keyProperties,
} as unknown as KeyManager;

export const provisionKeyManager = {
  name: "partner",
  displayName: "Partner",
  type: "provision",
  tokenEndpoint: "https://partner.example.com/token",
  keyProperties: importProperties,
} as unknown as KeyManager;

export const registeredKey: OAuth2Key = {
  name: "orders",
  displayName: "Orders",
  keyManager: "prod",
  keyManagerDisplayName: "Production",
  consumerKey: "client-1",
  createdAt: "2026-01-01T00:00:00Z",
  updatedAt: "2026-01-01T00:00:00Z",
  properties: {
    client_name: "Orders",
    grant_types: ["client_credentials"],
    token_endpoint_auth_method: "client_secret_basic",
  },
} as OAuth2Key;

export const importedKey: OAuth2Key = {
  name: "billing",
  displayName: "Billing",
  keyManager: "partner",
  keyManagerDisplayName: "Partner",
  consumerKey: "billing-client",
  createdAt: "2026-01-01T00:00:00Z",
  updatedAt: "2026-01-01T00:00:00Z",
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

/** What the mocked hooks return; reset with resetApi before each test. */
export const api = {
  keys: query(undefined),
  keyManagers: query(undefined),
  key: query(undefined),
  create: mutation(),
  update: mutation(),
  remove: mutation(),
  token: mutation(),
};

export function resetApi() {
  api.keys = query({ count: 2, list: [registeredKey, importedKey] });
  api.keyManagers = query({ count: 2, list: [registeringKeyManager, provisionKeyManager] });
  api.key = query(registeredKey);
  api.create = mutation();
  api.update = mutation();
  api.remove = mutation();
  api.token = mutation();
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
    useListKeyManagers: (_: unknown, options?: { enabled?: boolean }) =>
      options?.enabled === false ? none() : api.keyManagers,
    useGetOAuth2Key: ({ keyName }: { keyName?: string }) => (keyName ? api.key : none()),
    useCreateOAuth2Key: () => api.create,
    useUpdateOAuth2Key: () => api.update,
    useDeleteOAuth2Key: () => api.remove,
    useGenerateOAuth2KeyToken: () => api.token,
  };
}
