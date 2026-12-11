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
  APIPortal,
  APIPortalConnectionCheck,
  APIPortalCreateRequest,
  APIPortalListResponse,
  APIPortalPathParams,
  APIPortalUpdateRequest,
  ListAPIPortalsPathParams,
  PortalWebhookSecretParams,
  WebhookSecret,
  WebhookSecretCreateRequest,
  WebhookSecretPathParams,
  WebhookSecretVersionPathParams,
} from "@agent-management-platform/types";
import {
  apiPortalErrorMessage,
  checkAPIPortalConnection,
  createAPIPortal,
  getPortalWebhookSecret,
  createWebhookSecret,
  rotateWebhookSecret,
  deleteWebhookSecretVersion,
  deleteWebhookSecret,
  deleteAPIPortal,
  getAPIPortal,
  listAPIPortals,
  updateAPIPortal,
  documentFromPortalCreate,
  documentFromPortalUpdate,
  portalFromDocument,
  portalListFromDocuments,
} from "../apis/api-portals";
import {
  extractServerErrorMessage,
  MAX_SNACKBAR_REASON_LENGTH,
  useApiMutation,
  useApiQuery,
} from "../../shared/react-query-notifications";
import { useUIModulePresent } from "../../shared/useUIModulePresent";

export function useListAPIPortals(
  params: ListAPIPortalsPathParams,
  options?: { enabled?: boolean },
) {
  const portalPresent = useUIModulePresent("ai-hub");
  const { getToken } = useAuthHooks();
  return useApiQuery<APIPortalListResponse>({
    queryKey: ["api-portals", params],
    queryFn: () => listAPIPortals(params, getToken).then(portalListFromDocuments),
    // A new search shows the previous results until its own arrive; another organization's never.
    placeholderData: (previous, previousQuery) => {
      const previousParams = previousQuery?.queryKey[1] as ListAPIPortalsPathParams | undefined;
      return previousParams?.orgName === params.orgName ? previous : undefined;
    },
    enabled: portalPresent && !!params.orgName && (options?.enabled ?? true),
  });
}

export function useGetAPIPortal(params: APIPortalPathParams) {
  const portalPresent = useUIModulePresent("ai-hub");
  const { getToken } = useAuthHooks();
  return useApiQuery<APIPortal>({
    queryKey: ["api-portal", params],
    queryFn: () => getAPIPortal(params, getToken).then(portalFromDocument),
    enabled: portalPresent && !!params.orgName && !!params.portalHandle,
  });
}

export function useCreateAPIPortal() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    APIPortal,
    unknown,
    { params: ListAPIPortalsPathParams; body: APIPortalCreateRequest }
  >({
    action: { verb: "create", target: "AI Hub" },
    // The page shows the server's full reason inline (a toast is one line and cuts it off).
    showError: false,
    mutationFn: ({ params, body }) =>
      createAPIPortal(params, documentFromPortalCreate(body), getToken).then(portalFromDocument),
    onSuccess: (created, { params }) => {
      queryClient.invalidateQueries({ queryKey: ["api-portals"] });
      // The handle may have belonged to a portal deleted moments ago: its page opens on
      // the new registration, and its connection is checked afresh.
      const portalParams = { orgName: params.orgName, portalHandle: created.handle };
      queryClient.setQueryData(["api-portal", portalParams], created);
      queryClient.removeQueries({ queryKey: ["api-portal-connection", portalParams] });
    },
  });
}

export function useUpdateAPIPortal() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    APIPortal,
    unknown,
    { params: APIPortalPathParams; body: APIPortalUpdateRequest }
  >({
    action: { verb: "update", target: "AI Hub" },
    // The page shows the server's full reason inline (a toast is one line and cuts it off).
    showError: false,
    mutationFn: ({ params, body }) =>
      updateAPIPortal(params, documentFromPortalUpdate(params.portalHandle, body), getToken)
        .then(portalFromDocument),
    onSuccess: (_, { params }) => {
      queryClient.invalidateQueries({ queryKey: ["api-portals"] });
      queryClient.invalidateQueries({ queryKey: ["api-portal"] });
      // A check still running was made with the old URL or key: drop it and its answer,
      // so the portal's page checks the new registration.
      const connection = { queryKey: ["api-portal-connection", params] };
      void queryClient.cancelQueries(connection);
      queryClient.removeQueries(connection);
    },
  });
}

export function useDeleteAPIPortal() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<void, unknown, APIPortalPathParams>({
    action: { verb: "delete", target: "AI Hub" },
    errorMessage: (err) =>
      apiPortalErrorMessage(err) ??
      extractServerErrorMessage(err, { maxReasonLength: MAX_SNACKBAR_REASON_LENGTH }) ??
      "Couldn't delete the AI Hub.",
    mutationFn: (params) => deleteAPIPortal(params, getToken),
    onSuccess: (_, params) => {
      queryClient.invalidateQueries({ queryKey: ["api-portals"] });
      // Gone with it: what was read about it, so a portal added again with the same
      // handle never shows the old one's details or connection.
      queryClient.removeQueries({ queryKey: ["api-portal", params] });
      queryClient.removeQueries({ queryKey: ["api-portal-connection", params] });
      // The portal's webhook secret is deleted with it.
      queryClient.invalidateQueries({ queryKey: ["webhook-secret"] });
    },
  });
}

/**
 * The portal's live connection: calls it once with its key (read only) when the
 * page opens, and again on refetch. Not retried: a refusal is an answer.
 */
export function useAPIPortalConnection(params: APIPortalPathParams) {
  const portalPresent = useUIModulePresent("ai-hub");
  const { getToken } = useAuthHooks();
  return useApiQuery<APIPortalConnectionCheck>({
    queryKey: ["api-portal-connection", params],
    queryFn: () => checkAPIPortalConnection(params, getToken),
    enabled: portalPresent && !!params.orgName && !!params.portalHandle,
    retry: false,
    staleTime: 30_000,
  });
}

/** An API portal's webhook secret (found by the portal's id), or null when it has none. */
export function usePortalWebhookSecret(params: PortalWebhookSecretParams, enabled = true) {
  const portalPresent = useUIModulePresent("ai-hub");
  const { getToken } = useAuthHooks();
  return useApiQuery<WebhookSecret | null>({
    queryKey: ["webhook-secret", params],
    queryFn: () => getPortalWebhookSecret(params, getToken),
    enabled: enabled && portalPresent && !!params.orgName && !!params.portalId,
  });
}

/** Creates a webhook secret. The caller shows the value from the reply; it never comes back. */
export function useCreateWebhookSecret() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<WebhookSecret, unknown, WebhookSecretCreateRequest>({
    action: { verb: "create", target: "webhook secret" },
    showSuccess: false,
    errorMessage: (err) => {
      const e = err as { message?: string; body?: { code?: string } } | null;
      if (e?.body?.code === "WEBHOOK_SECRET_EXISTS") {
        // The id is taken by a secret made for something else (or left by a deleted portal).
        return "A webhook secret with this AI Hub's handle already exists for something else. " +
          "Delete it through the webhook secrets API, then generate again.";
      }
      return e?.message || "Couldn't generate the webhook secret.";
    },
    mutationFn: (body) => createWebhookSecret(body, getToken),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["webhook-secret"] }),
  });
}

/** Rotates a webhook secret. The caller shows the new value from the reply. */
export function useRotateWebhookSecret() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<WebhookSecret, unknown, WebhookSecretPathParams>({
    action: { verb: "rotate", target: "webhook secret" },
    showSuccess: false,
    errorMessage: (err) => {
      // Write calls throw an Error with the server's reply in body (finalizeHttpWriteResponse).
      const e = err as { message?: string; body?: { code?: string } } | null;
      if (e?.body?.code === "WEBHOOK_SECRET_VERSION_LIMIT") {
        return "This secret has the most versions it can keep. Delete an old version, then rotate.";
      }
      return e?.message || "Couldn't rotate the webhook secret.";
    },
    mutationFn: (params) => rotateWebhookSecret(params, getToken),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["webhook-secret"] }),
  });
}

/** Deletes a webhook secret with all its versions. */
export function useDeleteWebhookSecret() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<void, unknown, WebhookSecretPathParams>({
    action: { verb: "delete", target: "webhook secret" },
    showSuccess: false,
    mutationFn: (params) => deleteWebhookSecret(params, getToken),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["webhook-secret"] }),
  });
}

/** Deletes one version of a webhook secret; deliveries signed with it are refused from then on. */
export function useDeleteWebhookSecretVersion() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<void, unknown, WebhookSecretVersionPathParams>({
    action: { verb: "delete", target: "webhook secret version" },
    showSuccess: false,
    mutationFn: (params) => deleteWebhookSecretVersion(params, getToken),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["webhook-secret"] }),
  });
}
