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
  AgentCard,
  AgentPublication,
  AgentPublicationDraft,
  AgentPublicationDraftRequest,
  AgentPublicationListResponse,
  AgentPublicationPathParams,
  AgentPublicationsPathParams,
  APIPortal,
  APIPortalConnectionCheck,
  APIPortalCreateRequest,
  APIPortalListResponse,
  APIPortalPathParams,
  APIPortalUpdateRequest,
  ListAPIPortalsPathParams,
  MCPProxyDefinition,
  MCPProxyPublication,
  MCPProxyPublicationDraft,
  MCPProxyPublicationDraftRequest,
  MCPProxyPublicationListResponse,
  MCPProxyPublicationPathParams,
  MCPProxyPublicationsPathParams,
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
  listMCPProxyPublications,
  getMCPProxyPublication,
  getMCPProxyPublicationDefinition,
  getMCPProxyPublicationDraft,
  getMCPProxyPublicationDraftDefinition,
  replaceMCPProxyPublicationDraftDefinition,
  getMCPProxyListingSyncedDefinition,
  replaceMCPProxyPublicationDraftSyncedDefinition,
  publishMCPProxy,
  saveMCPProxyPublicationDraft,
  unpublishMCPProxy,
  deprecateMCPProxy,
  getMCPProxyListingThumbnail,
  getMCPProxyListingLandingPage,
  saveMCPProxyDraftThumbnail,
  saveMCPProxyDraftLandingPage,
  deleteMCPProxyDraftContent,
  listAgentPublications,
  saveAgentPublicationDraft,
  publishAgent,
  unpublishAgent,
  deprecateAgent,
  getAgentPublicationDraft,
  getAgentPublication,
  getAgentListingCard,
  replaceAgentPublicationDraftCard,
  getAgentListingThumbnail,
  getAgentListingLandingPage,
  saveAgentDraftThumbnail,
  saveAgentDraftLandingPage,
  deleteAgentDraftContent,
  documentFromPortalCreate,
  documentFromPortalUpdate,
  portalFromDocument,
  portalListFromDocuments,
  type ListingTier,
  type ListingRevision,
} from "../apis/api-portals";
import {
  extractServerErrorMessage,
  MAX_SNACKBAR_REASON_LENGTH,
  useApiMutation,
  useApiQuery,
} from "../../shared/react-query-notifications";
import { useUIModulePresent } from "../../shared/useUIModulePresent";
import { POLL_INTERVAL } from "../../shared/utils";
import { depthSafeSharing } from "../card-depth";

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
      queryClient.invalidateQueries({ queryKey: ["mcp-proxy-publications"] });
      queryClient.invalidateQueries({ queryKey: ["agent-publications"] });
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

export function useListMCPProxyPublications(params: MCPProxyPublicationsPathParams) {
  const portalPresent = useUIModulePresent("ai-hub");
  const { getToken } = useAuthHooks();
  return useApiQuery<MCPProxyPublicationListResponse>({
    queryKey: ["mcp-proxy-publications", params],
    queryFn: () => listMCPProxyPublications(params, getToken),
    enabled: portalPresent && !!params.orgName && !!params.proxyId,
  });
}

export function useSaveMCPProxyPublicationDraft() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    MCPProxyPublicationDraft,
    unknown,
    {
      params: MCPProxyPublicationPathParams;
      body: MCPProxyPublicationDraftRequest;
      from?: ListingRevision;
    }
  >({
    // A step of the publish flow, which announces its own outcome.
    action: { verb: "update", target: "listing draft" },
    showSuccess: false,
    // The page shows the server's full reason inline (a toast is one line and cuts it off).
    showError: false,
    mutationFn: ({ params, body, from }) =>
      saveMCPProxyPublicationDraft(params, body, getToken, from),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["mcp-proxy-publications"] });
    },
  });
}

export function usePublishMCPProxy() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    MCPProxyPublication,
    unknown,
    { params: MCPProxyPublicationPathParams; from?: ListingRevision }
  >({
    action: { verb: "publish", target: "MCP proxy" },
    // The page shows its own toast naming the AI Hub (e.g. "Published to <name>."), so none here.
    showSuccess: false,
    // The page shows the server's full reason inline (a toast is one line and cuts it off).
    showError: false,
    mutationFn: ({ params, from }) => publishMCPProxy(params, getToken, from),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["mcp-proxy-publications"] });
    },
  });
}

export function useUnpublishMCPProxy() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    void,
    unknown,
    { params: MCPProxyPublicationPathParams; from?: ListingRevision }
  >({
    action: { verb: "unpublish", target: "MCP proxy" },
    // The page shows its own toast naming the AI Hub (e.g. "Published to <name>."), so none here.
    showSuccess: false,
    // The page shows the server's full reason inline (a toast is one line and cuts it off).
    showError: false,
    mutationFn: ({ params, from }) => unpublishMCPProxy(params, getToken, from),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["mcp-proxy-publications"] });
    },
  });
}

// One MCP server's listing on one portal. The keys sit under
// "mcp-proxy-publications", so every publishing mutation refreshes them too.
function listingEnabled(params: MCPProxyPublicationPathParams): boolean {
  return !!params.orgName && !!params.portalHandle && !!params.proxyId;
}

export function useGetMCPProxyPublicationDraft(params: MCPProxyPublicationPathParams) {
  const portalPresent = useUIModulePresent("ai-hub");
  const { getToken } = useAuthHooks();
  return useApiQuery<MCPProxyPublicationDraft | null>({
    queryKey: ["mcp-proxy-publications", "draft", params],
    queryFn: () => getMCPProxyPublicationDraft(params, getToken),
    enabled: portalPresent && listingEnabled(params),
  });
}

/**
 * How a part of a listing is read. With the listing's revision (its `updatedAt`), the part is
 * read again for each one, after it: it is then never older than the listing it is shown with.
 */
export interface ListingPartOptions {
  enabled?: boolean;
  revision?: string;
}

export function useGetMCPProxyPublicationDraftDefinition(
  params: MCPProxyPublicationPathParams,
  options?: ListingPartOptions,
) {
  const portalPresent = useUIModulePresent("ai-hub");
  const { getToken } = useAuthHooks();
  return useApiQuery<MCPProxyDefinition | null>({
    queryKey: ["mcp-proxy-publications", "draft-definition", params, options?.revision],
    queryFn: () => getMCPProxyPublicationDraftDefinition(params, getToken),
    enabled: portalPresent && listingEnabled(params) && (options?.enabled ?? true),
  });
}

export function useGetMCPProxyPublication(params: MCPProxyPublicationPathParams) {
  const portalPresent = useUIModulePresent("ai-hub");
  const { getToken } = useAuthHooks();
  return useApiQuery<MCPProxyPublication | null>({
    queryKey: ["mcp-proxy-publications", "live", params],
    queryFn: () => getMCPProxyPublication(params, getToken),
    enabled: portalPresent && listingEnabled(params),
  });
}

export function useGetMCPProxyPublicationDefinition(
  params: MCPProxyPublicationPathParams,
  options?: ListingPartOptions,
) {
  const portalPresent = useUIModulePresent("ai-hub");
  const { getToken } = useAuthHooks();
  return useApiQuery<MCPProxyDefinition | null>({
    queryKey: ["mcp-proxy-publications", "live-definition", params, options?.revision],
    queryFn: () => getMCPProxyPublicationDefinition(params, getToken),
    enabled: portalPresent && listingEnabled(params) && (options?.enabled ?? true),
  });
}

export function useReplaceMCPProxyPublicationDraftDefinition() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    string | undefined,
    unknown,
    { params: MCPProxyPublicationPathParams; body: MCPProxyDefinition; from?: ListingRevision }
  >({
    // A step of saving the draft, which announces its own outcome.
    action: { verb: "update", target: "listing tools" },
    showSuccess: false,
    // The page shows the server's full reason inline (a toast is one line and cuts it off).
    showError: false,
    mutationFn: ({ params, body, from }) =>
      replaceMCPProxyPublicationDraftDefinition(params, body, getToken, from),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["mcp-proxy-publications"] });
    },
  });
}

/** What the MCP server offered when the draft or live listing was last synced with it. */
export function useGetMCPProxyListingSyncedDefinition(
  params: MCPProxyPublicationPathParams,
  which: "draft" | "publication",
  options?: ListingPartOptions,
) {
  const portalPresent = useUIModulePresent("ai-hub");
  const { getToken } = useAuthHooks();
  return useApiQuery<MCPProxyDefinition | null>({
    queryKey: ["mcp-proxy-publications", `${which}-synced-definition`, params, options?.revision],
    queryFn: () => getMCPProxyListingSyncedDefinition(params, which, getToken),
    enabled: portalPresent && listingEnabled(params) && (options?.enabled ?? true),
  });
}

export function useReplaceMCPProxyPublicationDraftSyncedDefinition() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    string | undefined,
    unknown,
    { params: MCPProxyPublicationPathParams; body: MCPProxyDefinition; from?: ListingRevision }
  >({
    // A step of saving the draft, which announces its own outcome.
    action: { verb: "update", target: "listing tools" },
    showSuccess: false,
    showError: false,
    mutationFn: ({ params, body, from }) =>
      replaceMCPProxyPublicationDraftSyncedDefinition(params, body, getToken, from),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["mcp-proxy-publications"] });
    },
  });
}

export function useDeprecateMCPProxy() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    MCPProxyPublication,
    unknown,
    { params: MCPProxyPublicationPathParams; from?: ListingRevision }
  >({
    action: { verb: "deprecate", target: "MCP proxy" },
    // The page shows its own toast naming the AI Hub (e.g. "Published to <name>."), so none here.
    showSuccess: false,
    // The page shows the server's full reason inline (a toast is one line and cuts it off).
    showError: false,
    mutationFn: ({ params, from }) => deprecateMCPProxy(params, getToken, from),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["mcp-proxy-publications"] });
    },
  });
}

/** A listing's thumbnail (null when it has none); only fetched when the listing says it has one. */
export function useGetMCPProxyListingThumbnail(
  params: MCPProxyPublicationPathParams,
  tier: ListingTier,
  options?: ListingPartOptions,
) {
  const portalPresent = useUIModulePresent("ai-hub");
  const { getToken } = useAuthHooks();
  return useApiQuery<Blob | null>({
    queryKey: ["mcp-proxy-publications", `${tier}-thumbnail`, params, options?.revision],
    queryFn: () => getMCPProxyListingThumbnail(params, tier, getToken),
    enabled: portalPresent && listingEnabled(params) && (options?.enabled ?? true),
  });
}

/** A listing's Markdown landing page (null when it has none). */
export function useGetMCPProxyListingLandingPage(
  params: MCPProxyPublicationPathParams,
  tier: ListingTier,
  options?: ListingPartOptions,
) {
  const portalPresent = useUIModulePresent("ai-hub");
  const { getToken } = useAuthHooks();
  return useApiQuery<string | null>({
    queryKey: ["mcp-proxy-publications", `${tier}-landing-page`, params, options?.revision],
    queryFn: () => getMCPProxyListingLandingPage(params, tier, getToken),
    enabled: portalPresent && listingEnabled(params) && (options?.enabled ?? true),
  });
}

/**
 * Saves the draft's thumbnail and landing page: a step of saving the draft,
 * which announces its own outcome.
 */
export function useSaveMCPProxyDraftContent() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    string | undefined,
    unknown,
    {
      params: MCPProxyPublicationPathParams;
      /** A new thumbnail, or null to remove it; undefined leaves it. */
      thumbnail?: { file: Blob; name: string } | null;
      /** The landing page; blank removes it; undefined leaves it. */
      landingPage?: string;
      from?: ListingRevision;
    }
  >({
    action: { verb: "update", target: "listing content" },
    showSuccess: false,
    // The page shows the server's full reason inline (a toast is one line and cuts it off).
    showError: false,
    mutationFn: async ({ params, thumbnail, landingPage, from }) => {
      let at: ListingRevision | undefined = from;
      if (thumbnail === null) {
        at = await deleteMCPProxyDraftContent(params, "thumbnail", getToken, at);
      } else if (thumbnail) {
        at = await saveMCPProxyDraftThumbnail(params, thumbnail.file, thumbnail.name, getToken, at);
      }
      if (landingPage !== undefined) {
        at = await saveMCPProxyDraftLandingPage(params, landingPage, getToken, at);
      }
      return at ?? undefined;
    },
    onSettled: () => {
      queryClient.invalidateQueries({ queryKey: ["mcp-proxy-publications"] });
    },
  });
}

// A2A agents. The keys sit under "agent-publications", so every agent publishing mutation
// refreshes them all, as for MCP proxies.

/**
 * Agent Manager's rule for a status the server is still working on (as for the gateway's Agent
 * Card): read again every POLL_INTERVAL while the card is being fetched (NOT_READY), and stop on
 * any other status, with no data, or when a read fails (the page shows the error and its Try
 * again). No cap: a NOT_READY that comes back later is polled again.
 */
export function agentCardPollInterval(state: {
  data?: AgentPublicationListResponse;
  status?: string;
}): number | false {
  if (state.status === "error") return false;
  return state.data?.cardStatus === "NOT_READY" ? POLL_INTERVAL : false;
}

export function useListAgentPublications(params: AgentPublicationsPathParams) {
  const portalPresent = useUIModulePresent("ai-hub");
  const { getToken } = useAuthHooks();
  return useApiQuery<AgentPublicationListResponse>({
    queryKey: ["agent-publications", params],
    queryFn: () => listAgentPublications(params, getToken),
    enabled: portalPresent && !!params.orgName && !!params.projectName && !!params.agentName,
    // The card is being fetched: read again until it is, so Publish turns on by itself.
    refetchInterval: (query) => agentCardPollInterval(query.state),
    // The answer holds the agent's card, which may be nested too deeply to share by recursion.
    structuralSharing: depthSafeSharing,
  });
}

function agentListingEnabled(params: AgentPublicationPathParams): boolean {
  return !!params.orgName && !!params.portalHandle && !!params.projectName && !!params.agentName;
}

export function useGetAgentPublicationDraft(params: AgentPublicationPathParams) {
  const portalPresent = useUIModulePresent("ai-hub");
  const { getToken } = useAuthHooks();
  return useApiQuery<AgentPublicationDraft | null>({
    queryKey: ["agent-publications", "draft", params],
    queryFn: () => getAgentPublicationDraft(params, getToken),
    enabled: portalPresent && agentListingEnabled(params),
  });
}

export function useGetAgentPublication(params: AgentPublicationPathParams) {
  const portalPresent = useUIModulePresent("ai-hub");
  const { getToken } = useAuthHooks();
  return useApiQuery<AgentPublication | null>({
    queryKey: ["agent-publications", "live", params],
    queryFn: () => getAgentPublication(params, getToken),
    enabled: portalPresent && agentListingEnabled(params),
  });
}

/** The Agent Card a listing holds (null when it holds none). */
export function useGetAgentListingCard(
  params: AgentPublicationPathParams,
  tier: ListingTier,
  options?: ListingPartOptions,
) {
  const portalPresent = useUIModulePresent("ai-hub");
  const { getToken } = useAuthHooks();
  return useApiQuery<AgentCard | null>({
    queryKey: ["agent-publications", `${tier}-card`, params, options?.revision],
    queryFn: () => getAgentListingCard(params, tier, getToken),
    structuralSharing: depthSafeSharing,
    enabled: portalPresent && agentListingEnabled(params) && (options?.enabled ?? true),
  });
}

/** A listing's thumbnail (null when it has none); only fetched when the listing says it has one. */
export function useGetAgentListingThumbnail(
  params: AgentPublicationPathParams,
  tier: ListingTier,
  options?: ListingPartOptions,
) {
  const portalPresent = useUIModulePresent("ai-hub");
  const { getToken } = useAuthHooks();
  return useApiQuery<Blob | null>({
    queryKey: ["agent-publications", `${tier}-thumbnail`, params, options?.revision],
    queryFn: () => getAgentListingThumbnail(params, tier, getToken),
    enabled: portalPresent && agentListingEnabled(params) && (options?.enabled ?? true),
  });
}

/** A listing's Markdown landing page (null when it has none). */
export function useGetAgentListingLandingPage(
  params: AgentPublicationPathParams,
  tier: ListingTier,
  options?: ListingPartOptions,
) {
  const portalPresent = useUIModulePresent("ai-hub");
  const { getToken } = useAuthHooks();
  return useApiQuery<string | null>({
    queryKey: ["agent-publications", `${tier}-landing-page`, params, options?.revision],
    queryFn: () => getAgentListingLandingPage(params, tier, getToken),
    enabled: portalPresent && agentListingEnabled(params) && (options?.enabled ?? true),
  });
}

export function useSaveAgentPublicationDraft() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    AgentPublicationDraft,
    unknown,
    {
      params: AgentPublicationPathParams;
      body: AgentPublicationDraftRequest;
      from?: ListingRevision;
    }
  >({
    // A step of the publish flow, which announces its own outcome.
    action: { verb: "update", target: "listing draft" },
    showSuccess: false,
    // The page shows the server's full reason inline (a toast is one line and cuts it off).
    showError: false,
    mutationFn: ({ params, body, from }) => saveAgentPublicationDraft(params, body, getToken, from),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["agent-publications"] });
    },
  });
}

export function useReplaceAgentPublicationDraftCard() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    string | undefined,
    unknown,
    { params: AgentPublicationPathParams; body: AgentCard; from?: ListingRevision }
  >({
    // A step of saving the draft, which announces its own outcome.
    action: { verb: "update", target: "listing Agent Card" },
    showSuccess: false,
    showError: false,
    mutationFn: ({ params, body, from }) =>
      replaceAgentPublicationDraftCard(params, body, getToken, from),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["agent-publications"] });
    },
  });
}

/**
 * Saves the draft's thumbnail and landing page: a step of saving the draft,
 * which announces its own outcome.
 */
export function useSaveAgentDraftContent() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    string | undefined,
    unknown,
    {
      params: AgentPublicationPathParams;
      /** A new thumbnail, or null to remove it; undefined leaves it. */
      thumbnail?: { file: Blob; name: string } | null;
      /** The landing page; blank removes it; undefined leaves it. */
      landingPage?: string;
      from?: ListingRevision;
    }
  >({
    action: { verb: "update", target: "listing content" },
    showSuccess: false,
    showError: false,
    mutationFn: async ({ params, thumbnail, landingPage, from }) => {
      let at: ListingRevision | undefined = from;
      if (thumbnail === null) {
        at = await deleteAgentDraftContent(params, "thumbnail", getToken, at);
      } else if (thumbnail) {
        at = await saveAgentDraftThumbnail(params, thumbnail.file, thumbnail.name, getToken, at);
      }
      if (landingPage !== undefined) {
        at = await saveAgentDraftLandingPage(params, landingPage, getToken, at);
      }
      return at ?? undefined;
    },
    onSettled: () => {
      queryClient.invalidateQueries({ queryKey: ["agent-publications"] });
    },
  });
}

export function usePublishAgent() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    AgentPublication,
    unknown,
    { params: AgentPublicationPathParams; from?: ListingRevision }
  >({
    action: { verb: "publish", target: "agent" },
    // The page shows its own toast naming the AI Hub, and the server's full reason inline.
    showSuccess: false,
    showError: false,
    mutationFn: ({ params, from }) => publishAgent(params, getToken, from),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["agent-publications"] });
    },
  });
}

export function useUnpublishAgent() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    void,
    unknown,
    { params: AgentPublicationPathParams; from?: ListingRevision }
  >({
    action: { verb: "unpublish", target: "agent" },
    showSuccess: false,
    showError: false,
    mutationFn: ({ params, from }) => unpublishAgent(params, getToken, from),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["agent-publications"] });
    },
  });
}

export function useDeprecateAgent() {
  const { getToken } = useAuthHooks();
  const queryClient = useQueryClient();
  return useApiMutation<
    AgentPublication,
    unknown,
    { params: AgentPublicationPathParams; from?: ListingRevision }
  >({
    action: { verb: "deprecate", target: "agent" },
    showSuccess: false,
    showError: false,
    mutationFn: ({ params, from }) => deprecateAgent(params, getToken, from),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["agent-publications"] });
    },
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
