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
  CreateOAuth2KeyPathParams,
  DeleteOAuth2KeyPathParams,
  GenerateOAuth2KeyTokenPathParams,
  GetOAuth2KeyPathParams,
  ListOAuth2KeysPathParams,
  OAuth2Key,
  OAuth2KeyCreateRequest,
  OAuth2KeyListQuery,
  OAuth2KeyListResponse,
  OAuth2KeyTokenRequest,
  OAuth2KeyTokenResponse,
  OAuth2KeyUpdateRequest,
  UpdateOAuth2KeyPathParams,
} from "@agent-management-platform/types";
import { useApiMutation, useApiQuery } from "../../shared/react-query-notifications";
import { isNotFoundError } from "../../shared/utils";
import {
  createOAuth2Key,
  deleteOAuth2Key,
  generateOAuth2KeyToken,
  getOAuth2Key,
  listOAuth2Keys,
  oauth2KeyFromDocument,
  oauth2KeyListFromDocuments,
  updateOAuth2Key,
} from "../apis/oauth2-keys";

const LIST_KEY = "oauth2-keys";
const DETAIL_KEY = "oauth2-key";

export function useListOAuth2Keys(
  params: ListOAuth2KeysPathParams,
  query: OAuth2KeyListQuery = {},
) {
  const { getToken } = useAuthHooks();
  return useApiQuery<OAuth2KeyListResponse>({
    queryKey: [LIST_KEY, params, query],
    queryFn: async () =>
      oauth2KeyListFromDocuments(await listOAuth2Keys(params, getToken, query)),
    enabled: !!params.orgName,
  });
}

export function useGetOAuth2Key(params: GetOAuth2KeyPathParams) {
  const { getToken } = useAuthHooks();
  return useApiQuery<OAuth2Key>({
    queryKey: [DETAIL_KEY, params],
    queryFn: async () => oauth2KeyFromDocument(await getOAuth2Key(params, getToken)),
    enabled: !!params.orgName && !!params.keyId,
    // The drawer shows a failed read of the client's properties itself.
    silent: true,
  });
}

export function useCreateOAuth2Key() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    OAuth2Key,
    unknown,
    { params: CreateOAuth2KeyPathParams; body: OAuth2KeyCreateRequest }
  >({
    action: { verb: "create", target: "OAuth2 client" },
    // The form shows the error itself.
    showError: false,
    mutationFn: async ({ params, body }) =>
      oauth2KeyFromDocument(await createOAuth2Key(params, body, getToken)),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: [LIST_KEY] });
    },
    // The response carries the consumer secret: kept while the page that shows it once is open,
    // collected a second after it closes.
    gcTime: 1000,
  });
}

/** The update page shows a refusal itself. */
export function useUpdateOAuth2Key() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    OAuth2Key,
    unknown,
    { params: UpdateOAuth2KeyPathParams; body: OAuth2KeyUpdateRequest }
  >({
    action: { verb: "update", target: "OAuth2 client" },
    showError: false,
    mutationFn: async ({ params, body }) =>
      oauth2KeyFromDocument(await updateOAuth2Key(params, body, getToken)),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: [LIST_KEY] });
      queryClient.invalidateQueries({ queryKey: [DETAIL_KEY] });
    },
  });
}

/**
 * The page shows a refusal itself, since some are answered with an offer instead (deleting only the
 * platform's record). A key that is already gone (404) leaves the list as a deleted one does.
 */
export function useDeleteOAuth2Key() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  const refresh = () => {
    queryClient.invalidateQueries({ queryKey: [LIST_KEY] });
    queryClient.invalidateQueries({ queryKey: [DETAIL_KEY] });
  };
  return useApiMutation<void, unknown, DeleteOAuth2KeyPathParams>({
    action: { verb: "delete", target: "OAuth2 client" },
    showError: false,
    mutationFn: (params) => deleteOAuth2Key(params, getToken),
    onSuccess: refresh,
    onError: (error) => {
      if (isNotFoundError(error)) refresh();
    },
  });
}

/**
 * The dialog shows the token, so there is no success notification. The mutation carries the
 * consumer secret and the issued token, so it leaves the cache a second after nothing observes it:
 * soon, without the zero-delay collection that would spin while a cancelled request is pending.
 */
export function useGenerateOAuth2KeyToken() {
  const { getToken } = useAuthHooks();
  return useApiMutation<
    OAuth2KeyTokenResponse,
    unknown,
    { params: GenerateOAuth2KeyTokenPathParams; body: OAuth2KeyTokenRequest }
  >({
    action: { verb: "generate", target: "access token" },
    // The dialog shows the error itself.
    showError: false,
    mutationFn: ({ params, body }) => generateOAuth2KeyToken(params, body, getToken),
    showSuccess: false,
    gcTime: 1000,
  });
}
