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

import type { DocumentMetadata, OrgPathParams, PaginationMeta } from "./common";

/** Readiness of an API portal registration; only an active portal can be published to. */
export type APIPortalStatus = "pending" | "active" | "failed";

/** An API portal registered for the organization. Its shared key is never returned. */
export interface APIPortal {
  id: string;
  handle: string;
  name: string;
  description: string;
  /** The portal root this service pushes listings to. */
  url: string;
  /**
   * The portal organization's URL as browsers reach it, e.g.
   * https://portal.example.com/api-portal/acme, for "View in portal" links;
   * unset means the default organization under url.
   */
  publicUrl?: string;
  status: APIPortalStatus;
  createdBy: string;
  createdAt: string;
  updatedAt: string;
}

/** Registers a portal. The shared key is stored encrypted and never returned. */
export interface APIPortalCreateRequest {
  name: string;
  handle: string;
  description?: string;
  url: string;
  publicUrl?: string;
  /** The raw shared key the portal accepts, 64 hex characters. */
  sharedKey: string;
}

/** Changes a portal; fields left out keep their value. */
export interface APIPortalUpdateRequest {
  name?: string;
  description?: string;
  url?: string;
  /** An empty string clears it, so links use the default organization under url. */
  publicUrl?: string;
  /** A new shared key replaces the stored one. */
  sharedKey?: string;
}

/** What calling a portal once with its credential showed. */
export interface APIPortalConnectionCheck {
  ok: boolean;
  failure?:
    | "unreachable"
    | "tls"
    | "unauthorized"
    | "rejected"
    | "unexpected_status";
  /** What happened, and what to fix when it failed. */
  message: string;
}

/** One version of a webhook secret; its value is never returned after it is made. */
export interface WebhookSecretVersion {
  version: number;
  /** The prefix and the last four characters. */
  maskedSecret: string;
  /** The `secret_hash` a delivery signed with this version carries. */
  hash: string;
  createdBy?: string;
  createdAt: string;
}

/**
 * A secret a developer portal signs its events (webhook deliveries) to this
 * organization with (the AI Hub's `/webhook-secrets`). The console issues one
 * per API portal: id = the portal's handle, name = the portal's name, and
 * referenceId = the portal's id, which is how the portal's page finds it.
 */
export interface WebhookSecret {
  id: string;
  name: string;
  /** Who signs with it: `PORTAL` for a developer portal. */
  type: string;
  /** What the secret is for, as given when it was created: the API portal's id. */
  referenceId?: string;
  createdBy?: string;
  createdAt: string;
  updatedAt: string;
  /** Newest first. */
  versions: WebhookSecretVersion[];
  /** The new version's value: only in the reply to a create or a rotation. */
  secret?: string;
}

export interface WebhookSecretCreateRequest {
  id: string;
  name?: string;
  /** What the secret is for; it can't change later. The console sets the API portal's id. */
  referenceId?: string;
}

export interface APIPortalListResponse {
  portals: APIPortal[];
  count: number;
  /** How many portals match in all, across pages. */
  total: number;
}

/** What the caller sets on an ApiPortal document. On update, a field left out keeps its value. */
export interface APIPortalSpec {
  displayName?: string;
  description?: string;
  url?: string;
  /** On update, an empty string clears it, so links use the default organization under url. */
  publicUrl?: string;
  /** Write-only: never returned. */
  sharedKey?: string;
}

/** An API portal as the API sends and takes it: metadata.name is the handle. */
export interface APIPortalDocument {
  apiVersion: "ai-control-plane.choreolabs.com/v1";
  kind: "ApiPortal";
  metadata: DocumentMetadata;
  spec: APIPortalSpec;
  /** Server-populated; ignored on input. */
  /** Observed state: set by the server, ignored on input. */
  status?: { state: APIPortalStatus; createdBy?: string; updateTimestamp?: string };
}

export interface APIPortalDocumentList {
  count: number;
  list: APIPortalDocument[];
  pagination: Partial<PaginationMeta>;
}

/** Counts of what a listing's definition lists. */
export interface MCPDefinitionSummary {
  tools: number;
  resources: number;
  prompts: number;
}

/** What the portal lists for an MCP server; each entry is an object with at least a name. */
export interface MCPProxyDefinition {
  tools?: Record<string, unknown>[];
  resources?: Record<string, unknown>[];
  prompts?: Record<string, unknown>[];
}

/** Whether AI agents in the portal may discover and call a listing. */
export type ListingAgentVisibility = "VISIBLE" | "HIDDEN";

/** Contacts the portal shows with a listing. */
export interface ListingOwners {
  businessOwner?: string;
  businessOwnerEmail?: string;
  technicalOwner?: string;
  technicalOwnerEmail?: string;
}

/** A listing's details besides its name, version and description. */
export interface ListingDetails {
  agentVisibility: ListingAgentVisibility;
  /** The production URL the listing shows; empty for none. */
  productionUrl: string;
  /** The sandbox URL the listing shows; empty for none. */
  sandboxUrl: string;
  tags: string[];
  /** Handles of the portal views that show the listing; none means the portal's default view. */
  labels: string[];
  owners: ListingOwners;
}

/** A subscription plan a listing offers. */
export interface ListingPlan {
  /** The plan's handle, as sent in subscriptionPlanIds. */
  id: string;
  /** The plan's name now; empty when the plan no longer exists. */
  displayName: string;
}

export interface MCPProxyPublicationDraftRequest extends Partial<ListingDetails> {
  displayName: string;
  version: string;
  description?: string;
  /**
   * Handles of the plans the listing offers, from those the MCP server offers. Left out keeps the
   * draft's (none for a new draft); empty offers none.
   */
  subscriptionPlanIds?: string[];
}

export interface MCPProxyPublicationDraft extends ListingDetails {
  portalHandle: string;
  proxyId: string;
  displayName: string;
  version: string;
  description: string;
  endpointUrl: string;
  definition: MCPDefinitionSummary;
  /** Left out when a change succeeded but the content couldn't be read back. */
  hasThumbnail?: boolean;
  hasLandingPage?: boolean;
  /** The subscription plans the draft offers. */
  subscriptionPlans: ListingPlan[];
  updatedBy: string;
  updatedAt: string;
}

export type MCPProxyPublicationStatus = "PUBLISHED" | "DEPRECATED";

export interface MCPProxyPublication extends ListingDetails {
  portalHandle: string;
  portalName: string;
  proxyId: string;
  displayName: string;
  version: string;
  description: string;
  endpointUrl: string;
  /** DEPRECATED: still listed, marked as deprecated, until unpublished or published again. */
  status: MCPProxyPublicationStatus;
  definition: MCPDefinitionSummary;
  /** Left out when a change succeeded but the content couldn't be read back. */
  hasThumbnail?: boolean;
  hasLandingPage?: boolean;
  /** The subscription plans the live listing offers. */
  subscriptionPlans: ListingPlan[];
  /** The listing's page on the portal. */
  viewUrl: string;
  /** Who last published or deprecated the listing, and when. */
  updatedBy: string;
  updatedAt: string;
}

/** Where an MCP proxy is listed or drafted, per portal. */
export interface MCPProxyPublicationSummary {
  portalHandle: string;
  portalName: string;
  /** PUBLISHED or DEPRECATED when the portal lists the proxy; DRAFT when only a draft exists. */
  state: "DRAFT" | MCPProxyPublicationStatus;
  /** A draft exists; for a published proxy, it holds changes not yet published. */
  hasDraft: boolean;
  displayName: string;
  version: string;
  viewUrl?: string;
  /** When the published listing was last published or deprecated. */
  updatedAt?: string;
}

export interface MCPProxyPublicationListResponse {
  count: number;
  list: MCPProxyPublicationSummary[];
  /** The gateway URL the proxy is served on now; left out when it isn't deployed. */
  gatewayUrl?: string;
}

export type ListAPIPortalsPathParams = OrgPathParams & {
  /** Case-insensitive match on the portal's name or handle. */
  query?: string;
  /** Page size (1 to 100) and how many to skip. */
  limit?: number;
  offset?: number;
  /** Sorted by creation time, newest first, unless asked otherwise; ties by handle. */
  sortBy?: "name" | "createdAt";
  sortOrder?: "asc" | "desc";
};
export type APIPortalPathParams = OrgPathParams & { portalHandle: string };
export type WebhookSecretPathParams = OrgPathParams & { secretId: string };
/** An API portal's webhook secret is found by the portal's id (its referenceId). */
export type PortalWebhookSecretParams = OrgPathParams & { portalId: string };
export type WebhookSecretVersionPathParams = WebhookSecretPathParams & { version: number };
export type MCPProxyPublicationsPathParams = OrgPathParams & { proxyId: string };
/** Addresses one MCP proxy's listing on one portal. */
export type MCPProxyPublicationPathParams = OrgPathParams & {
  portalHandle: string;
  proxyId: string;
};

/** An A2A Agent Card, as the agent or the gateway serves it. */
export type AgentCard = Record<string, unknown>;

/** A skill an A2A agent's card lists. */
export interface AgentCardSkill {
  id: string;
  name: string;
  description: string;
}

/** What a listing's Agent Card offers; empty values when it has none. */
export interface AgentCardSummary {
  name: string;
  version: string;
  description: string;
  skills: AgentCardSkill[];
}

export interface AgentPublicationDraftRequest extends Partial<ListingDetails> {
  displayName: string;
  version: string;
  description?: string;
  /** Where A2A clients read the agent's card; the portal shows it. Left out: none. */
  cardUrl?: string;
}

export interface AgentPublicationDraft extends ListingDetails {
  portalHandle: string;
  projectName: string;
  agentName: string;
  displayName: string;
  version: string;
  description: string;
  /** Where the agent was reached when the draft was last saved; empty when unknown. */
  endpointUrl: string;
  /** Where A2A clients read the agent's card, as saved; empty for none. */
  cardUrl: string;
  agentCard: AgentCardSummary;
  /** Left out when a change succeeded but the content couldn't be read back. */
  hasThumbnail?: boolean;
  hasLandingPage?: boolean;
  updatedBy: string;
  updatedAt: string;
}

export interface AgentPublication extends ListingDetails {
  portalHandle: string;
  portalName: string;
  projectName: string;
  agentName: string;
  displayName: string;
  version: string;
  description: string;
  endpointUrl: string;
  cardUrl: string;
  /** DEPRECATED: still listed, marked as deprecated, until unpublished or published again. */
  status: MCPProxyPublicationStatus;
  agentCard: AgentCardSummary;
  /** Left out when a change succeeded but the content couldn't be read back. */
  hasThumbnail?: boolean;
  hasLandingPage?: boolean;
  /** The listing's page on the portal. */
  viewUrl: string;
  /** Who last published or deprecated the listing, and when. */
  updatedBy: string;
  updatedAt: string;
}

/** Where an agent is listed or drafted, per portal (the same shape as an MCP proxy's). */
export type AgentPublicationSummary = MCPProxyPublicationSummary;

/**
 * Whether the agent's Agent Card can be listed: READY (agentCard is set), NOT_READY while it is
 * being fetched, FAILED when fetching it failed for good (the card URL or the agent needs
 * fixing), NOT_EXPOSED when the gateway doesn't serve the agent and it has no card URL.
 */
export type AgentPublicationCardStatus = "READY" | "NOT_READY" | "FAILED" | "NOT_EXPOSED";

export interface AgentPublicationListResponse {
  count: number;
  list: AgentPublicationSummary[];
  cardStatus: AgentPublicationCardStatus;
  /** The gateway doesn't serve the agent: agentUrl, cardUrl and agentCard are its own. */
  direct?: boolean;
  /** The agent's A2A endpoint now, offered as the production URL; left out when unknown. */
  agentUrl?: string;
  /** Where A2A clients read its card now, offered as the card URL; left out when unknown. */
  cardUrl?: string;
  /** The agent's card now; set only when cardStatus is READY. */
  agentCard?: AgentCard;
}

/** Addresses an A2A agent: agent names are unique within a project. */
export type AgentPublicationsPathParams = OrgPathParams & {
  projectName: string;
  agentName: string;
};
/** Addresses one A2A agent's listing on one portal. */
export type AgentPublicationPathParams = AgentPublicationsPathParams & { portalHandle: string };
