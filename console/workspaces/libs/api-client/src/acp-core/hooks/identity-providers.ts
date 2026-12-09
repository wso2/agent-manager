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
  CreateIdpPathParams,
  DeleteIdpPathParams,
  DiscoverIdpEndpointsPathParams,
  GetIdpPathParams,
  ListIdpsPathParams,
  Idp,
  IdpCreateRequest,
  IdpDiscoveryRequest,
  IdpDiscoveryResponse,
  IdpListResponse,
  IdpUpdateRequest,
  UpdateIdpPathParams,
} from "@agent-management-platform/types";
import { useApiMutation, useApiQuery } from "../../shared/react-query-notifications";
import {
  createIdp,
  deleteIdp,
  discoverIdpEndpoints,
  getIdp,
  listIdps,
  idpFromDocument,
  idpListFromDocuments,
  updateIdp,
} from "../apis/identity-providers";

const LIST_KEY = "identity-providers";
const DETAIL_KEY = "identity-provider";

/**
 * `enabled: false` skips the read, for a user who may not read identity providers; `silent` leaves
 * a failure to the page, for a page that only uses the list to decorate its own.
 */
export function useListIdps(
  params: ListIdpsPathParams,
  { enabled = true, silent = false }: { enabled?: boolean; silent?: boolean } = {},
) {
  const { getToken } = useAuthHooks();
  return useApiQuery<IdpListResponse>({
    queryKey: [LIST_KEY, params],
    queryFn: async () => idpListFromDocuments(await listIdps(params, getToken)),
    enabled: enabled && !!params.orgName,
    silent,
  });
}

export function useGetIdp(params: GetIdpPathParams) {
  const { getToken } = useAuthHooks();
  return useApiQuery<Idp>({
    queryKey: [DETAIL_KEY, params],
    queryFn: async () => idpFromDocument(await getIdp(params, getToken)),
    enabled: !!params.orgName && !!params.idpId,
  });
}

export function useCreateIdp() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    Idp,
    unknown,
    { params: CreateIdpPathParams; body: IdpCreateRequest }
  >({
    action: { verb: "create", target: "identity provider" },
    // The form shows the error itself.
    showError: false,
    mutationFn: async ({ params, body }) =>
      idpFromDocument(await createIdp(params, body, getToken)),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: [LIST_KEY] });
    },
  });
}

export function useUpdateIdp() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    Idp,
    unknown,
    { params: UpdateIdpPathParams; body: IdpUpdateRequest }
  >({
    action: { verb: "update", target: "identity provider" },
    // The form shows the error itself.
    showError: false,
    mutationFn: async ({ params, body }) =>
      idpFromDocument(await updateIdp(params, body, getToken)),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: [LIST_KEY] });
      queryClient.invalidateQueries({ queryKey: [DETAIL_KEY] });
      // OAuth2 keys carry their identity provider's name, which an update may change.
      queryClient.invalidateQueries({ queryKey: ["oauth2-keys"] });
      queryClient.invalidateQueries({ queryKey: ["oauth2-key"] });
    },
  });
}

export function useDeleteIdp() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<void, unknown, DeleteIdpPathParams>({
    action: { verb: "delete", target: "identity provider" },
    mutationFn: (params) => deleteIdp(params, getToken),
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
export function useDiscoverIdpEndpoints() {
  const { getToken } = useAuthHooks();
  return useApiMutation<
    IdpDiscoveryResponse,
    unknown,
    { params: DiscoverIdpEndpointsPathParams; body: IdpDiscoveryRequest }
  >({
    mutationFn: ({ params, body }) => discoverIdpEndpoints(params, body, getToken),
    showSuccess: false,
    showError: false,
  });
}
