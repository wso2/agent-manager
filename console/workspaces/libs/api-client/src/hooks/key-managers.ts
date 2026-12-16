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

import { useQueryClient } from "@tanstack/react-query";
import { useAuthHooks } from "@agent-management-platform/auth";
import type {
  CreateKeyManagerPathParams,
  DeleteKeyManagerPathParams,
  DiscoverKeyManagerEndpointsPathParams,
  GetKeyManagerPathParams,
  KeyManager,
  KeyManagerDiscoveryRequest,
  KeyManagerDiscoveryResponse,
  KeyManagerListResponse,
  KeyManagerRequest,
  ListKeyManagersPathParams,
  UpdateKeyManagerPathParams,
} from "@agent-management-platform/types";
import { useApiMutation, useApiQuery } from "./react-query-notifications";
import {
  createKeyManager,
  deleteKeyManager,
  discoverKeyManagerEndpoints,
  getKeyManager,
  listKeyManagers,
  updateKeyManager,
} from "../apis/key-managers";

const LIST_KEY = "key-managers";
const DETAIL_KEY = "key-manager";

/**
 * `enabled: false` skips the read, for a user who may not read key managers; `silent` leaves a
 * failure to the page, for a page that only uses the list to decorate its own.
 */
export function useListKeyManagers(
  params: ListKeyManagersPathParams,
  { enabled = true, silent = false }: { enabled?: boolean; silent?: boolean } = {},
) {
  const { getToken } = useAuthHooks();
  return useApiQuery<KeyManagerListResponse>({
    queryKey: [LIST_KEY, params],
    queryFn: () => listKeyManagers(params, getToken),
    enabled: enabled && !!params.orgName,
    silent,
  });
}

export function useGetKeyManager(params: GetKeyManagerPathParams) {
  const { getToken } = useAuthHooks();
  return useApiQuery<KeyManager>({
    queryKey: [DETAIL_KEY, params],
    queryFn: () => getKeyManager(params, getToken),
    enabled: !!params.orgName && !!params.keyManagerName,
  });
}

export function useCreateKeyManager() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    KeyManager,
    unknown,
    { params: CreateKeyManagerPathParams; body: KeyManagerRequest }
  >({
    action: { verb: "create", target: "key manager" },
    // The form shows the error itself.
    showError: false,
    mutationFn: ({ params, body }) => createKeyManager(params, body, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: [LIST_KEY] });
    },
  });
}

export function useUpdateKeyManager() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    KeyManager,
    unknown,
    { params: UpdateKeyManagerPathParams; body: KeyManagerRequest }
  >({
    action: { verb: "update", target: "key manager" },
    // The form shows the error itself.
    showError: false,
    mutationFn: ({ params, body }) => updateKeyManager(params, body, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: [LIST_KEY] });
      queryClient.invalidateQueries({ queryKey: [DETAIL_KEY] });
      // OAuth2 keys carry their key manager's name, which an update may change.
      queryClient.invalidateQueries({ queryKey: ["oauth2-keys"] });
      queryClient.invalidateQueries({ queryKey: ["oauth2-key"] });
    },
  });
}

export function useDeleteKeyManager() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<void, unknown, DeleteKeyManagerPathParams>({
    action: { verb: "delete", target: "key manager" },
    mutationFn: (params) => deleteKeyManager(params, getToken),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: [LIST_KEY] });
      queryClient.invalidateQueries({ queryKey: [DETAIL_KEY] });
    },
  });
}

/**
 * Reads the endpoints from a discovery document to fill the form. Notifications are off: the
 * form shows the result next to the field.
 */
export function useDiscoverKeyManagerEndpoints() {
  const { getToken } = useAuthHooks();
  return useApiMutation<
    KeyManagerDiscoveryResponse,
    unknown,
    { params: DiscoverKeyManagerEndpointsPathParams; body: KeyManagerDiscoveryRequest }
  >({
    mutationFn: ({ params, body }) => discoverKeyManagerEndpoints(params, body, getToken),
    showSuccess: false,
    showError: false,
  });
}
