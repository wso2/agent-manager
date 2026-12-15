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
  APIPortalDocument,
  APIPortalDocumentList,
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
  WebhookSecret,
  PortalWebhookSecretParams,
  WebhookSecretCreateRequest,
  WebhookSecretPathParams,
  WebhookSecretVersionPathParams,
} from "@agent-management-platform/types";
import { CARD_TOO_DEEP_MESSAGE, isNestedTooDeeply } from "../card-depth";
import {
  encodeRequired,
  httpDELETE,
  httpGET,
  httpPOST,
  httpPUT,
  httpPUTRaw,
  SERVICE_BASE,
} from "../../shared/utils";

const API_VERSION = "ai-control-plane.choreolabs.com/v1";

/** The page asked for when the caller names none: the largest the API serves. */
const PORTAL_PAGE_LIMIT = 100;

/** Turns an ApiPortal document into the flat shape the console works with. */
export function portalFromDocument(doc: APIPortalDocument): APIPortal {
  const { metadata, spec } = doc;
  return {
    id: metadata.uid ?? "",
    handle: metadata.name,
    name: spec.displayName ?? "",
    description: spec.description ?? "",
    url: spec.url ?? "",
    publicUrl: spec.publicUrl,
    status: doc.status?.state ?? "pending",
    createdBy: doc.status?.createdBy ?? "",
    createdAt: metadata.creationTimestamp ?? "",
    updatedAt: doc.status?.updateTimestamp ?? "",
  };
}

export function portalListFromDocuments(list: APIPortalDocumentList): APIPortalListResponse {
  return {
    portals: list.list.map(portalFromDocument),
    count: list.count,
    total: list.pagination?.total ?? list.count,
  };
}

/** The document that registers a portal; metadata.name is its handle. */
export function documentFromPortalCreate(body: APIPortalCreateRequest): APIPortalDocument {
  const { handle, name, ...rest } = body;
  return {
    apiVersion: API_VERSION,
    kind: "ApiPortal",
    metadata: { name: handle },
    spec: { displayName: name, ...rest },
  };
}

/** The document that changes a portal; spec fields left out keep their stored values. */
export function documentFromPortalUpdate(
  portalHandle: string,
  body: APIPortalUpdateRequest,
): APIPortalDocument {
  const { name, ...rest } = body;
  return {
    apiVersion: API_VERSION,
    kind: "ApiPortal",
    metadata: { name: portalHandle },
    spec: { ...(name !== undefined ? { displayName: name } : {}), ...rest },
  };
}

export async function listAPIPortals(
  params: ListAPIPortalsPathParams,
  getToken?: () => Promise<string>,
): Promise<APIPortalDocumentList> {
  const token = getToken ? await getToken() : undefined;
  const query = params.query?.trim();
  const res = await httpGET(`${SERVICE_BASE}/api-portals`, {
    searchParams: {
      limit: String(params.limit ?? PORTAL_PAGE_LIMIT),
      ...(params.offset ? { offset: String(params.offset) } : {}),
      ...(query ? { query } : {}),
      ...(params.sortBy ? { sortBy: params.sortBy } : {}),
      ...(params.sortOrder ? { sortOrder: params.sortOrder } : {}),
    },
    token,
  });
  if (!res.ok) throw await res.json();
  return res.json();
}

function portalPath(params: APIPortalPathParams): string {
  const portal = encodeRequired(params.portalHandle, "portalHandle");
  return `${SERVICE_BASE}/api-portals/${portal}`;
}

export async function getAPIPortal(
  params: APIPortalPathParams,
  getToken?: () => Promise<string>,
): Promise<APIPortalDocument> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(portalPath(params), { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function createAPIPortal(
  _params: ListAPIPortalsPathParams,
  body: APIPortalDocument,
  getToken?: () => Promise<string>,
): Promise<APIPortalDocument> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(`${SERVICE_BASE}/api-portals`, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

export async function updateAPIPortal(
  params: APIPortalPathParams,
  body: APIPortalDocument,
  getToken?: () => Promise<string>,
): Promise<APIPortalDocument> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPUT(portalPath(params), body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

/** Removes a portal registration; nothing changes on the portal. */
export async function deleteAPIPortal(
  params: APIPortalPathParams,
  getToken?: () => Promise<string>,
): Promise<void> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpDELETE(portalPath(params), { token });
  if (!res.ok) throw await res.json();
}

/** Calls the portal once with its credential; nothing changes on the portal. */
export async function checkAPIPortalConnection(
  params: APIPortalPathParams,
  getToken?: () => Promise<string>,
): Promise<APIPortalConnectionCheck> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(`${portalPath(params)}/check-connection`, {}, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

/** Where an MCP proxy is listed or drafted, one entry per portal. */
export async function listMCPProxyPublications(
  params: MCPProxyPublicationsPathParams,
  getToken?: () => Promise<string>,
): Promise<MCPProxyPublicationListResponse> {
  const proxyId = encodeRequired(params.proxyId, "proxyId");
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(`${SERVICE_BASE}/mcp-proxies/${proxyId}/publications`, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

function publicationBase(params: MCPProxyPublicationPathParams): string {
  const portal = encodeRequired(params.portalHandle, "portalHandle");
  const proxyId = encodeRequired(params.proxyId, "proxyId");
  return `${SERVICE_BASE}/api-portals/${portal}/mcp-proxies/${proxyId}`;
}

/**
 * The revision of a listing that a change starts from: the draft's `updatedAt` or, without a
 * draft, the live listing's; null when there is neither. The change is refused when the listing
 * is at another one by now (isListingChangedError). Left out, nothing is checked.
 */
export type ListingRevision = string | null;

function revisionHeaders(from?: ListingRevision): Record<string, string> | undefined {
  if (from === undefined) return undefined;
  return from === null ? { "If-None-Match": "*" } : { "If-Match": `"${from}"` };
}

/** The revision a change left the draft at, for the next change to start from. */
function revisionOf(res: Response): string | undefined {
  return res.headers.get("ETag")?.replace(/^"|"$/g, "") || undefined;
}

/** Someone else changed the listing since the revision a change was based on. */
export function isListingChangedError(error: unknown): boolean {
  const code = (error as { body?: { code?: unknown } } | null)?.body?.code;
  return code === "PUBLICATION_CHANGED" || code === "PUBLICATION_DRAFT_CHANGED";
}

/**
 * Whether a publish failed because another agent's listing on the portal holds the draft's
 * handle (409). Saving the draft again gives it a free one.
 */
export function isListingHandleTakenError(error: unknown): boolean {
  const code = (error as { body?: { code?: unknown } } | null)?.body?.code;
  return code === "API_PORTAL_LISTING_HANDLE_TAKEN";
}

export async function saveMCPProxyPublicationDraft(
  params: MCPProxyPublicationPathParams,
  body: MCPProxyPublicationDraftRequest,
  getToken?: () => Promise<string>,
  from?: ListingRevision,
): Promise<MCPProxyPublicationDraft> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPUT(`${publicationBase(params)}/draft`, body, { token, headers: revisionHeaders(from) });
  if (!res.ok) throw await res.json();
  return res.json();
}

/** Pushes the draft to the portal; the first publish creates the listing. */
export async function publishMCPProxy(
  params: MCPProxyPublicationPathParams,
  getToken?: () => Promise<string>,
  from?: ListingRevision,
): Promise<MCPProxyPublication> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(`${publicationBase(params)}/publish`, {}, { token, headers: revisionHeaders(from) });
  if (!res.ok) throw await res.json();
  return res.json();
}

/** Removes the listing from the portal; it is kept as a draft. */
export async function unpublishMCPProxy(
  params: MCPProxyPublicationPathParams,
  getToken?: () => Promise<string>,
  from?: ListingRevision,
): Promise<void> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(`${publicationBase(params)}/unpublish`, {}, { token, headers: revisionHeaders(from) });
  if (!res.ok) throw await res.json();
}

/** The MCP server's draft listing for a portal, or null when it has none. */
export async function getMCPProxyPublicationDraft(
  params: MCPProxyPublicationPathParams,
  getToken?: () => Promise<string>,
): Promise<MCPProxyPublicationDraft | null> {
  const token = getToken ? await getToken() : undefined;
  return noneOn404(async () => {
    const res = await httpGET(`${publicationBase(params)}/draft`, { token });
    return res.json();
  });
}

/** The tools, resources and prompts the draft will list, or null before any are set. */
export async function getMCPProxyPublicationDraftDefinition(
  params: MCPProxyPublicationPathParams,
  getToken?: () => Promise<string>,
): Promise<MCPProxyDefinition | null> {
  const token = getToken ? await getToken() : undefined;
  return noneOn404(async () => {
    const res = await httpGET(`${publicationBase(params)}/draft/definition`, { token });
    return res.json();
  });
}

/** Replaces what the draft lists; the server checks it lists at least one named entry. */
export async function replaceMCPProxyPublicationDraftDefinition(
  params: MCPProxyPublicationPathParams,
  body: MCPProxyDefinition,
  getToken?: () => Promise<string>,
  from?: ListingRevision,
): Promise<string | undefined> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPUT(`${publicationBase(params)}/draft/definition`, body, { token, headers: revisionHeaders(from) });
  return revisionOf(res);
}

/**
 * Everything the MCP server offered (listed or not) when the draft or the live listing
 * was last synced with it; a listing saved before that was recorded returns its own
 * definition. Null when the listing has neither.
 */
export async function getMCPProxyListingSyncedDefinition(
  params: MCPProxyPublicationPathParams,
  which: "draft" | "publication",
  getToken?: () => Promise<string>,
): Promise<MCPProxyDefinition | null> {
  const token = getToken ? await getToken() : undefined;
  return noneOn404(async () => {
    const res = await httpGET(`${publicationBase(params)}/${which}/synced-definition`, { token });
    return res.json();
  });
}

/** Records what the MCP server offered when the draft was synced with it; may be empty. */
export async function replaceMCPProxyPublicationDraftSyncedDefinition(
  params: MCPProxyPublicationPathParams,
  body: MCPProxyDefinition,
  getToken?: () => Promise<string>,
  from?: ListingRevision,
): Promise<string | undefined> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPUT(`${publicationBase(params)}/draft/synced-definition`, body, { token, headers: revisionHeaders(from) });
  return revisionOf(res);
}

/** The live listing on a portal, or null when the MCP server isn't published there. */
export async function getMCPProxyPublication(
  params: MCPProxyPublicationPathParams,
  getToken?: () => Promise<string>,
): Promise<MCPProxyPublication | null> {
  const token = getToken ? await getToken() : undefined;
  return noneOn404(async () => {
    const res = await httpGET(`${publicationBase(params)}/publication`, { token });
    return res.json();
  });
}

/** What the live listing lists, or null when it has no definition. */
export async function getMCPProxyPublicationDefinition(
  params: MCPProxyPublicationPathParams,
  getToken?: () => Promise<string>,
): Promise<MCPProxyDefinition | null> {
  const token = getToken ? await getToken() : undefined;
  return noneOn404(async () => {
    const res = await httpGET(`${publicationBase(params)}/publication/definition`, { token });
    return res.json();
  });
}

/** Marks the live listing as deprecated on the portal; publishing again lifts it. */
export async function deprecateMCPProxy(
  params: MCPProxyPublicationPathParams,
  getToken?: () => Promise<string>,
  from?: ListingRevision,
): Promise<MCPProxyPublication> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(`${publicationBase(params)}/deprecate`, {}, { token, headers: revisionHeaders(from) });
  return res.json();
}

/** Which listing of a portal: the draft, or the live (published) one. */
export type ListingTier = "draft" | "publication";

/** A listing's thumbnail as a Blob, or null when it has none. */
export async function getMCPProxyListingThumbnail(
  params: MCPProxyPublicationPathParams,
  tier: ListingTier,
  getToken?: () => Promise<string>,
): Promise<Blob | null> {
  const token = getToken ? await getToken() : undefined;
  return noneOn404(async () => {
    const res = await httpGET(`${publicationBase(params)}/${tier}/thumbnail`, { token });
    return res.blob();
  });
}

/** A listing's Markdown landing page, or null when it has none. */
export async function getMCPProxyListingLandingPage(
  params: MCPProxyPublicationPathParams,
  tier: ListingTier,
  getToken?: () => Promise<string>,
): Promise<string | null> {
  const token = getToken ? await getToken() : undefined;
  return noneOn404(async () => {
    const res = await httpGET(`${publicationBase(params)}/${tier}/landing-page`, { token });
    return res.text();
  });
}

/** Sets the draft's thumbnail: a PNG or JPEG of at most 2 MiB. */
export async function saveMCPProxyDraftThumbnail(
  params: MCPProxyPublicationPathParams,
  file: Blob,
  fileName: string,
  getToken?: () => Promise<string>,
  from?: ListingRevision,
): Promise<string | undefined> {
  const token = getToken ? await getToken() : undefined;
  const form = new FormData();
  form.append("file", file, fileName);
  const res = await httpPUTRaw(`${publicationBase(params)}/draft/thumbnail`, form, { token, headers: revisionHeaders(from) });
  return revisionOf(res);
}

/** Sets the draft's Markdown landing page; a blank page removes it. */
export async function saveMCPProxyDraftLandingPage(
  params: MCPProxyPublicationPathParams,
  markdown: string,
  getToken?: () => Promise<string>,
  from?: ListingRevision,
): Promise<string | undefined> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPUTRaw(`${publicationBase(params)}/draft/landing-page`, markdown, {
    token,
    headers: revisionHeaders(from),
    contentType: "text/markdown; charset=utf-8",
  });
  return revisionOf(res);
}

/** Removes the draft's thumbnail or landing page. */
export async function deleteMCPProxyDraftContent(
  params: MCPProxyPublicationPathParams,
  kind: "thumbnail" | "landing-page",
  getToken?: () => Promise<string>,
  from?: ListingRevision,
): Promise<string | undefined> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpDELETE(`${publicationBase(params)}/draft/${kind}`, { token, headers: revisionHeaders(from) });
  return revisionOf(res);
}

// A2A agents. An agent is named by its project and name: the project goes in the query, as on
// the core's agent routes.

/**
 * The project query, passed as the HTTP helpers' searchParams. The helpers add the "?" themselves,
 * so a query baked into the path would gain a stray "?" (project "a b" would arrive as "a b?").
 */
function projectParams(projectName: string | undefined): Record<string, string> {
  encodeRequired(projectName, "projectName");
  return { project: projectName as string };
}

/** Where an agent is listed or drafted, per portal, and what a new listing starts from. */
export async function listAgentPublications(
  params: AgentPublicationsPathParams,
  getToken?: () => Promise<string>,
): Promise<AgentPublicationListResponse> {
  const agent = encodeRequired(params.agentName, "agentName");
  const searchParams = projectParams(params.projectName);
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(`${SERVICE_BASE}/agents/${agent}/publications`, {
    searchParams,
    token,
  });
  if (!res.ok) throw await res.json();
  return res.json();
}

/** The path of one part of an agent's listing on a portal; the project goes in searchParams. */
function agentListingPath(params: AgentPublicationPathParams, part: string): string {
  const portal = encodeRequired(params.portalHandle, "portalHandle");
  const agent = encodeRequired(params.agentName, "agentName");
  return `${SERVICE_BASE}/api-portals/${portal}/agents/${agent}/${part}`;
}

/**
 * The full URL for httpPUTRaw, which, unlike the other helpers, sends the path as it is and
 * takes no searchParams.
 */
function agentListingRawUrl(params: AgentPublicationPathParams, part: string): string {
  const query = new URLSearchParams(projectParams(params.projectName)).toString();
  return `${agentListingPath(params, part)}?${query}`;
}

export async function saveAgentPublicationDraft(
  params: AgentPublicationPathParams,
  body: AgentPublicationDraftRequest,
  getToken?: () => Promise<string>,
  from?: ListingRevision,
): Promise<AgentPublicationDraft> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPUT(agentListingPath(params, "draft"), body, {
    searchParams: projectParams(params.projectName),
    token,
    headers: revisionHeaders(from),
  });
  if (!res.ok) throw await res.json();
  return res.json();
}

/** Pushes the draft to the portal; the first publish creates the listing. */
export async function publishAgent(
  params: AgentPublicationPathParams,
  getToken?: () => Promise<string>,
  from?: ListingRevision,
): Promise<AgentPublication> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(agentListingPath(params, "publish"), {}, {
    searchParams: projectParams(params.projectName),
    token,
    headers: revisionHeaders(from),
  });
  if (!res.ok) throw await res.json();
  return res.json();
}

/** Removes the listing from the portal. */
export async function unpublishAgent(
  params: AgentPublicationPathParams,
  getToken?: () => Promise<string>,
  from?: ListingRevision,
): Promise<void> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(agentListingPath(params, "unpublish"), {}, {
    searchParams: projectParams(params.projectName),
    token,
    headers: revisionHeaders(from),
  });
  if (!res.ok) throw await res.json();
}

/** Marks the live listing as deprecated on the portal; publishing again lifts it. */
export async function deprecateAgent(
  params: AgentPublicationPathParams,
  getToken?: () => Promise<string>,
  from?: ListingRevision,
): Promise<AgentPublication> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(agentListingPath(params, "deprecate"), {}, {
    searchParams: projectParams(params.projectName),
    token,
    headers: revisionHeaders(from),
  });
  return res.json();
}

/** The agent's draft listing for a portal, or null when it has none. */
export async function getAgentPublicationDraft(
  params: AgentPublicationPathParams,
  getToken?: () => Promise<string>,
): Promise<AgentPublicationDraft | null> {
  const token = getToken ? await getToken() : undefined;
  return noneOn404(async () => {
    const res = await httpGET(agentListingPath(params, "draft"), {
      searchParams: projectParams(params.projectName),
      token,
    });
    return res.json();
  });
}

/** The live listing on a portal, or null when the agent isn't published there. */
export async function getAgentPublication(
  params: AgentPublicationPathParams,
  getToken?: () => Promise<string>,
): Promise<AgentPublication | null> {
  const token = getToken ? await getToken() : undefined;
  return noneOn404(async () => {
    const res = await httpGET(agentListingPath(params, "publication"), {
      searchParams: projectParams(params.projectName),
      token,
    });
    return res.json();
  });
}

/** The Agent Card the draft or the live listing holds, or null when it holds none. */
export async function getAgentListingCard(
  params: AgentPublicationPathParams,
  tier: ListingTier,
  getToken?: () => Promise<string>,
): Promise<AgentCard | null> {
  const token = getToken ? await getToken() : undefined;
  return noneOn404(async () => {
    const res = await httpGET(agentListingPath(params, `${tier}/definition`), {
      searchParams: projectParams(params.projectName),
      token,
    });
    return res.json();
  });
}

/** Replaces the Agent Card the draft lists; the server checks it is one JSON object. */
export async function replaceAgentPublicationDraftCard(
  params: AgentPublicationPathParams,
  card: AgentCard,
  getToken?: () => Promise<string>,
  from?: ListingRevision,
): Promise<string | undefined> {
  // Serializing it would overflow the call stack, and the server wouldn't take it anyway.
  if (isNestedTooDeeply(card)) throw new Error(CARD_TOO_DEEP_MESSAGE);
  const token = getToken ? await getToken() : undefined;
  const res = await httpPUT(agentListingPath(params, "draft/definition"), card, {
    searchParams: projectParams(params.projectName),
    token,
    headers: revisionHeaders(from),
  });
  return revisionOf(res);
}

/** A listing's thumbnail as a Blob, or null when it has none. */
export async function getAgentListingThumbnail(
  params: AgentPublicationPathParams,
  tier: ListingTier,
  getToken?: () => Promise<string>,
): Promise<Blob | null> {
  const token = getToken ? await getToken() : undefined;
  return noneOn404(async () => {
    const res = await httpGET(agentListingPath(params, `${tier}/thumbnail`), {
      searchParams: projectParams(params.projectName),
      token,
    });
    return res.blob();
  });
}

/** A listing's Markdown landing page, or null when it has none. */
export async function getAgentListingLandingPage(
  params: AgentPublicationPathParams,
  tier: ListingTier,
  getToken?: () => Promise<string>,
): Promise<string | null> {
  const token = getToken ? await getToken() : undefined;
  return noneOn404(async () => {
    const res = await httpGET(agentListingPath(params, `${tier}/landing-page`), {
      searchParams: projectParams(params.projectName),
      token,
    });
    return res.text();
  });
}

/** Sets the draft's thumbnail: a PNG or JPEG of at most 2 MiB. */
export async function saveAgentDraftThumbnail(
  params: AgentPublicationPathParams,
  file: Blob,
  fileName: string,
  getToken?: () => Promise<string>,
  from?: ListingRevision,
): Promise<string | undefined> {
  const token = getToken ? await getToken() : undefined;
  const form = new FormData();
  form.append("file", file, fileName);
  const res = await httpPUTRaw(agentListingRawUrl(params, "draft/thumbnail"), form, { token, headers: revisionHeaders(from) });
  return revisionOf(res);
}

/** Sets the draft's Markdown landing page; a blank page removes it. */
export async function saveAgentDraftLandingPage(
  params: AgentPublicationPathParams,
  markdown: string,
  getToken?: () => Promise<string>,
  from?: ListingRevision,
): Promise<string | undefined> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPUTRaw(agentListingRawUrl(params, "draft/landing-page"), markdown, {
    token,
    headers: revisionHeaders(from),
    contentType: "text/markdown; charset=utf-8",
  });
  return revisionOf(res);
}

/** Removes the draft's thumbnail or landing page. */
export async function deleteAgentDraftContent(
  params: AgentPublicationPathParams,
  kind: "thumbnail" | "landing-page",
  getToken?: () => Promise<string>,
  from?: ListingRevision,
): Promise<string | undefined> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpDELETE(agentListingPath(params, `draft/${kind}`), {
    searchParams: projectParams(params.projectName),
    token,
    headers: revisionHeaders(from),
  });
  return revisionOf(res);
}

/**
 * Runs a GET whose 404 means "there is none". httpGET throws on any non-OK
 * status before the body can be read, so the 404 is caught here.
 */
async function noneOn404<T>(get: () => Promise<T>): Promise<T | null> {
  try {
    return await get();
  } catch (err) {
    if ((err as { status?: unknown } | null)?.status === 404) return null;
    throw err;
  }
}

function webhookSecretPath(params: WebhookSecretPathParams): string {
  return `${SERVICE_BASE}/webhook-secrets/${encodeRequired(params.secretId, "secretId")}`;
}

/**
 * An API portal's webhook secret (versions masked): the one created with the portal's
 * id as its referenceId, or null when there is none. A secret made for anything else
 * isn't the portal's, even when its id is the portal's handle. Should there be more
 * than one, the newest is the portal's.
 */
export async function getPortalWebhookSecret(
  params: PortalWebhookSecretParams,
  getToken?: () => Promise<string>,
): Promise<WebhookSecret | null> {
  if (!params.portalId) throw new Error("Missing required parameter: portalId");
  const token = getToken ? await getToken() : undefined;
  const res = await httpGET(`${SERVICE_BASE}/webhook-secrets`, {
    searchParams: { referenceId: params.portalId },
    token,
  });
  if (!res.ok) throw await res.json();
  const { list = [] } = (await res.json()) as { list?: WebhookSecret[] };
  // Compared as instants: the server trims trailing zeros from the fraction, so the
  // strings differ in length and don't sort as text.
  return list.reduce<WebhookSecret | null>(
    (newest, s) =>
      (!newest || Date.parse(s.createdAt) > Date.parse(newest.createdAt) ? s : newest),
    null,
  );
}

/** Creates a webhook secret; the reply carries its value, once (`secret`). */
export async function createWebhookSecret(
  body: WebhookSecretCreateRequest,
  getToken?: () => Promise<string>,
): Promise<WebhookSecret> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(`${SERVICE_BASE}/webhook-secrets`, body, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

/**
 * Adds a version to a webhook secret; older versions keep working. The reply
 * carries the new value, once.
 */
export async function rotateWebhookSecret(
  params: WebhookSecretPathParams,
  getToken?: () => Promise<string>,
): Promise<WebhookSecret> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpPOST(`${webhookSecretPath(params)}/rotate`, {}, { token });
  if (!res.ok) throw await res.json();
  return res.json();
}

/** Deletes a webhook secret with all its versions; deliveries signed with it are refused after. */
export async function deleteWebhookSecret(
  params: WebhookSecretPathParams,
  getToken?: () => Promise<string>,
): Promise<void> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpDELETE(webhookSecretPath(params), { token });
  if (!res.ok) throw await res.json();
}

/** Deletes one version of a webhook secret; the last one can't be deleted (409). */
export async function deleteWebhookSecretVersion(
  params: WebhookSecretVersionPathParams,
  getToken?: () => Promise<string>,
): Promise<void> {
  const token = getToken ? await getToken() : undefined;
  const res = await httpDELETE(`${webhookSecretPath(params)}/versions/${params.version}`, { token });
  if (!res.ok) throw await res.json();
}

/** What the console says for the portal errors the server names by code: the API calls
 * them API portals, the console AI Hubs. Undefined for any other error. */
const PORTAL_ERROR_MESSAGES: Record<string, string> = {
  API_PORTAL_NOT_FOUND: "This AI Hub doesn't exist. It may have been removed.",
  API_PORTAL_EXISTS: "An AI Hub with this handle already exists. Choose another handle.",
  API_PORTAL_URL_TAKEN: "This portal is already added as an AI Hub in this organization.",
  API_PORTAL_UNAVAILABLE:
    "The AI Hub couldn't be reached, or it refused the Portal Access Key. Check the URL and the key.",
  CONFLICT: "This AI Hub was changed at the same time. Reload the page and try again.",
  API_PORTAL_AGENTS_NOT_ENABLED:
    "This AI Hub doesn't take agents. Turn on agents in the portal first, then try again.",
  API_PORTAL_LISTING_HANDLE_TAKEN:
    "Another agent's listing on this AI Hub uses this name. Publish again to get a new one.",
};

export function apiPortalErrorMessage(error: unknown): string | undefined {
  const e = error as { code?: unknown; body?: { code?: unknown } } | null;
  const code = e?.body?.code ?? e?.code;
  return typeof code === "string" ? PORTAL_ERROR_MESSAGES[code] : undefined;
}
