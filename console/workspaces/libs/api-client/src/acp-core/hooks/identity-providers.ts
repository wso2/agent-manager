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

import { useQueryClient } from "@tanstack/react-query";
import { useAuthHooks } from "@agent-management-platform/auth";
import type {
  CreateIdentityProviderPathParams,
  DeleteIdentityProviderPathParams,
  DiscoverIdentityProviderEndpointsPathParams,
  GetIdentityProviderPathParams,
  ListIdentityProvidersPathParams,
  IdentityProvider,
  IdentityProviderCreateRequest,
  IdentityProviderDiscoveryRequest,
  IdentityProviderDiscoveryResponse,
  IdentityProviderListResponse,
  IdentityProviderUpdateRequest,
  UpdateIdentityProviderPathParams,
} from "@agent-management-platform/types";
import { useApiMutation, useApiQuery } from "../../shared/react-query-notifications";
import {
  createIdentityProvider,
  deleteIdentityProvider,
  discoverIdentityProviderEndpoints,
  getIdentityProvider,
  listIdentityProviders,
  identityProviderFromDocument,
  identityProviderListFromDocuments,
  updateIdentityProvider,
} from "../apis/identity-providers";

const LIST_KEY = "identity-providers";
const DETAIL_KEY = "identity-provider";

/**
 * `enabled: false` skips the read, for a user who may not read identity providers; `silent` leaves
 * a failure to the page, for a page that only uses the list to decorate its own.
 */
export function useListIdentityProviders(
  params: ListIdentityProvidersPathParams,
  { enabled = true, silent = false }: { enabled?: boolean; silent?: boolean } = {},
) {
  const { getToken } = useAuthHooks();
  return useApiQuery<IdentityProviderListResponse>({
    queryKey: [LIST_KEY, params],
    queryFn: async () =>
      identityProviderListFromDocuments(await listIdentityProviders(params, getToken)),
    enabled: enabled && !!params.orgName,
    silent,
  });
}

export function useGetIdentityProvider(params: GetIdentityProviderPathParams) {
  const { getToken } = useAuthHooks();
  return useApiQuery<IdentityProvider>({
    queryKey: [DETAIL_KEY, params],
    queryFn: async () => identityProviderFromDocument(await getIdentityProvider(params, getToken)),
    enabled: !!params.orgName && !!params.identityProviderId,
  });
}

export function useCreateIdentityProvider() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    IdentityProvider,
    unknown,
    { params: CreateIdentityProviderPathParams; body: IdentityProviderCreateRequest }
  >({
    action: { verb: "create", target: "identity provider" },
    // The form shows the error itself.
    showError: false,
    mutationFn: async ({ params, body }) =>
      identityProviderFromDocument(await createIdentityProvider(params, body, getToken)),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: [LIST_KEY] });
    },
  });
}

export function useUpdateIdentityProvider() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    IdentityProvider,
    unknown,
    { params: UpdateIdentityProviderPathParams; body: IdentityProviderUpdateRequest }
  >({
    action: { verb: "update", target: "identity provider" },
    // The form shows the error itself.
    showError: false,
    mutationFn: async ({ params, body }) =>
      identityProviderFromDocument(await updateIdentityProvider(params, body, getToken)),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: [LIST_KEY] });
      queryClient.invalidateQueries({ queryKey: [DETAIL_KEY] });
      // OAuth2 keys carry their identity provider's name, which an update may change.
      queryClient.invalidateQueries({ queryKey: ["oauth2-keys"] });
      queryClient.invalidateQueries({ queryKey: ["oauth2-key"] });
    },
  });
}

export function useDeleteIdentityProvider() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<void, unknown, DeleteIdentityProviderPathParams>({
    action: { verb: "delete", target: "identity provider" },
    mutationFn: (params) => deleteIdentityProvider(params, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: [LIST_KEY] });
      queryClient.invalidateQueries({ queryKey: [DETAIL_KEY] });
    },
  });
}

/**
 * Reads the endpoints from a discovery document to fill the form. Notifications
 * are off: the form shows the result next to the field.
 */
export function useDiscoverIdentityProviderEndpoints() {
  const { getToken } = useAuthHooks();
  return useApiMutation<
    IdentityProviderDiscoveryResponse,
    unknown,
    { params: DiscoverIdentityProviderEndpointsPathParams; body: IdentityProviderDiscoveryRequest }
  >({
    mutationFn: ({ params, body }) => discoverIdentityProviderEndpoints(params, body, getToken),
    showSuccess: false,
    showError: false,
  });
}
