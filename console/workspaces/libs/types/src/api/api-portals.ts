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
