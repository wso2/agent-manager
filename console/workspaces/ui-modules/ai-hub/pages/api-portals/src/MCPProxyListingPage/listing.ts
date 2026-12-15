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
  ListingPlan,
  MCPProxy,
  MCPProxyDefinition,
  SubscriptionPlan,
} from "@agent-management-platform/types";

/** Limits shared with the service (MCPProxyPublicationDraftRequest). */
export const MAX_DISPLAY_NAME = 255;
export const MAX_VERSION = 30;
export const MAX_DESCRIPTION = 1023;
/** The longest production or sandbox URL a listing keeps. */
export const MAX_URL = 255;

export type ListingKind = "tools" | "resources" | "prompts";
export const LISTING_KINDS: ListingKind[] = ["tools", "resources", "prompts"];

/** Limits of a listing's content (the service checks them too). */
export const MAX_THUMBNAIL_BYTES = 2 * 1024 * 1024;
export const MAX_LANDING_PAGE_BYTES = 1024 * 1024;
export const THUMBNAIL_TYPES = ["image/png", "image/jpeg"];

/** What the form edits on the Details tab. */
export interface ListingDetails {
  displayName: string;
  version: string;
  description: string;
  /** Whether AI agents in the portal may discover and call the MCP proxy. */
  agentVisible: boolean;
  /** The production URL the listing shows; empty for none. */
  productionUrl: string;
  /** The sandbox URL the listing shows; empty for none. */
  sandboxUrl: string;
}

/**
 * What the MCP server offers now, in the listing's shape. Every endpoint of an
 * organization's proxy carries the capabilities of the one MCP server it fronts.
 */
export function definitionFromProxy(
  proxy: MCPProxy | undefined,
): MCPProxyDefinition {
  const listsAny = (caps: NonNullable<NonNullable<MCPProxy["endpoints"]>[number]["capabilities"]>) =>
    (caps.tools?.length ?? 0) + (caps.resources?.length ?? 0) + (caps.prompts?.length ?? 0) > 0;
  const caps = proxy?.endpoints?.find(
    (endpoint) => endpoint.capabilities && listsAny(endpoint.capabilities),
  )?.capabilities;
  // A listing needs a name for every entry: a resource without one goes by its URI.
  const named = (entries: Record<string, unknown>[] | undefined) =>
    (entries ?? [])
      // A server can report anything, null included.
      .filter((entry) => !!entry && typeof entry === "object")
      .map((entry) => (entryName(entry) ? entry : { ...entry, name: entryUri(entry) }))
      .filter((entry) => !!entryName(entry));
  return {
    tools: named(caps?.tools),
    resources: named(caps?.resources),
    prompts: named(caps?.prompts),
  };
}

export function entryUri(entry: Record<string, unknown>): string {
  return typeof entry.uri === "string" ? entry.uri : "";
}

/** What tells entries of a kind apart: a resource's URI (two can share a name), else the name. */
export function entryKey(kind: ListingKind, entry: Record<string, unknown>): string {
  return (kind === "resources" && entryUri(entry)) || entryName(entry);
}

export function entryName(entry: Record<string, unknown>): string {
  return typeof entry.name === "string" ? entry.name : "";
}

export function entryDescription(entry: Record<string, unknown>): string {
  return typeof entry.description === "string" ? entry.description : "";
}

export function countEntries(def: MCPProxyDefinition | undefined): number {
  return LISTING_KINDS.reduce(
    (sum, kind) => sum + (def?.[kind]?.length ?? 0),
    0,
  );
}

/** Text stableJSON writes as it is: brackets, commas and keys. */
class Verbatim {
  constructor(readonly text: string) {}
}

/**
 * An entry's content with its keys sorted, so entries compare the same however stored.
 * It walks the value with its own stack, not by recursion, so content nested however deeply
 * (an Agent Card is written by whoever runs the agent) can't overflow the call stack.
 */
export function stableJSON(value: unknown): string {
  const out: (string | undefined)[] = [];
  // Popped last-in first-out: each container pushes its closing bracket first, then its
  // members in reverse.
  const work: unknown[] = [value];
  while (work.length > 0) {
    const item = work.pop();
    if (item instanceof Verbatim) {
      out.push(item.text);
    } else if (Array.isArray(item)) {
      work.push(new Verbatim("]"));
      for (let i = item.length - 1; i >= 0; i--) {
        work.push(item[i]);
        if (i > 0) work.push(new Verbatim(","));
      }
      work.push(new Verbatim("["));
    } else if (item && typeof item === "object") {
      const entries = Object.entries(item as Record<string, unknown>)
        .filter(([, v]) => v !== undefined)
        .sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0));
      work.push(new Verbatim("}"));
      for (let i = entries.length - 1; i >= 0; i--) {
        const [k, v] = entries[i];
        work.push(v, new Verbatim(`${i > 0 ? "," : ""}${JSON.stringify(k)}:`));
      }
      work.push(new Verbatim("{"));
    } else {
      // As JSON.stringify writes it; undefined in an array is written as nothing.
      out.push(JSON.stringify(item));
    }
  }
  return out.join("");
}

/** How an entry of the MCP server differs from what the listing was last synced with. */
export type ServerChangeKind = "new" | "changed" | "removed";

export interface ServerChange {
  kind: ListingKind;
  name: string;
  change: ServerChangeKind;
}

const byKey = (kind: ListingKind, entries: Record<string, unknown>[] | undefined) =>
  new Map((entries ?? []).map((entry) => [entryKey(kind, entry), entry]));

/**
 * What changed on the MCP server since the listing was synced with it: entries it
 * offers now that it didn't then (new), entries whose content changed (changed), and
 * entries the listing knew (synced or listed) that it no longer offers (removed).
 */
export function serverChanges(
  listed: MCPProxyDefinition,
  synced: MCPProxyDefinition,
  server: MCPProxyDefinition,
): ServerChange[] {
  const out: ServerChange[] = [];
  for (const kind of LISTING_KINDS) {
    const was = byKey(kind, synced[kind]);
    const listedNow = byKey(kind, listed[kind]);
    const now = byKey(kind, server[kind]);
    for (const [key, entry] of now) {
      const name = entryName(entry);
      const before = was.get(key);
      if (!before) out.push({ kind, name, change: "new" });
      else if (stableJSON(before) !== stableJSON(entry)) out.push({ kind, name, change: "changed" });
    }
    for (const [key, entry] of new Map([...was, ...listedNow])) {
      if (!now.has(key)) out.push({ kind, name: entryName(entry), change: "removed" });
    }
  }
  return out;
}

/**
 * Whether the MCP server now offers an entirely different set (for example, after its
 * endpoint changed): both offer something, and no entry is in both.
 */
export function isNewEntrySet(synced: MCPProxyDefinition, server: MCPProxyDefinition): boolean {
  if (countEntries(synced) === 0 || countEntries(server) === 0) return false;
  return LISTING_KINDS.every((kind) => {
    const was = byKey(kind, synced[kind]);
    return (server[kind] ?? []).every((entry) => !was.has(entryKey(kind, entry)));
  });
}

/**
 * The listing after syncing with the MCP server: what stays listed takes the server's
 * content, what the server dropped goes, and new entries are added, ticked. Entries
 * the user left out stay left out.
 */
export function syncDefinition(
  listed: MCPProxyDefinition,
  synced: MCPProxyDefinition,
  server: MCPProxyDefinition,
): MCPProxyDefinition {
  const out: MCPProxyDefinition = { tools: [], resources: [], prompts: [] };
  for (const kind of LISTING_KINDS) {
    const was = byKey(kind, synced[kind]);
    const listedNow = byKey(kind, listed[kind]);
    out[kind] = (server[kind] ?? []).filter((entry) => {
      const key = entryKey(kind, entry);
      return listedNow.has(key) || !was.has(key);
    });
  }
  return out;
}

/** Whether two definitions list the same entries (compared by content, any order). */
export function sameDefinition(
  a: MCPProxyDefinition,
  b: MCPProxyDefinition,
): boolean {
  return LISTING_KINDS.every((kind) => {
    const left = (a[kind] ?? []).map(stableJSON).sort();
    const right = (b[kind] ?? []).map(stableJSON).sort();
    return (
      left.length === right.length &&
      left.every((value, i) => value === right[i])
    );
  });
}

export function sameDetails(a: ListingDetails, b: ListingDetails): boolean {
  return (
    a.displayName.trim() === b.displayName.trim() &&
    a.version.trim() === b.version.trim() &&
    a.description.trim() === b.description.trim() &&
    a.agentVisible === b.agentVisible &&
    a.productionUrl.trim() === b.productionUrl.trim() &&
    a.sandboxUrl.trim() === b.sandboxUrl.trim()
  );
}

/** A text's length as the service counts it: in characters, an emoji being one. */
export const charCount = (text: string): number => Array.from(text).length;

/** Why a production or sandbox URL can't be saved, or undefined when it can (empty is fine). */
export function urlProblem(value: string, max = MAX_URL): string | undefined {
  const v = value.trim();
  if (!v) return undefined;
  if (charCount(v) > max) return `Use at most ${max} characters`;
  // URL repairs what the service refuses: "https:example.com", or a stray "%" outside the query
  // (which the service keeps as it is).
  // A "?" after the "#" is part of the fragment, which the service checks.
  const outsideQuery = v.replace(/^([^?#]*)\?[^#]*/, "$1");
  const asWritten = /^https?:\/\/[^/?#]/i.test(v) && !/%(?![0-9a-f]{2})/i.test(outsideQuery);
  try {
    const u = new URL(v);
    if (asWritten && u.host) return undefined;
  } catch {
    // not a URL
  }
  return "Enter a full URL, for example https://mcp.example.com";
}

/** Why a picked thumbnail can't be used, or undefined when it can. */
export function thumbnailProblem(file: File): string | undefined {
  if (!THUMBNAIL_TYPES.includes(file.type)) return "Only JPEG and PNG images are supported.";
  if (file.size > MAX_THUMBNAIL_BYTES) return "The image must be 2 MB or smaller.";
  return undefined;
}

export function landingPageTooLarge(markdown: string): boolean {
  return new TextEncoder().encode(markdown).length > MAX_LANDING_PAGE_BYTES;
}

/** Text on one line, for a heading or list item. */
function oneLine(text: string): string {
  return text.replace(/\s+/g, " ").trim();
}

/** Angle brackets as entities: shown as written, never read as HTML (which is stripped). */
function noTags(text: string): string {
  return text.replace(/</g, "&lt;").replace(/>/g, "&gt;");
}

/** A name shown as it is: Markdown's emphasis, code and link characters escaped. */
function literal(text: string): string {
  return noTags(oneLine(text).replace(/[\\`*_[\]#|]/g, (c) => `\\${c}`));
}

/**
 * A starter landing page from what the listing shows: its name, description, the
 * endpoint developers connect to, and its tools, resources and prompts.
 */
export function landingPageFromDetails(
  details: ListingDetails,
  definition: MCPProxyDefinition,
  endpoint?: string,
): string {
  const sections: string[] = [
    `# ${literal(details.displayName) || "MCP server"}`,
  ];
  const description = noTags(details.description.trim());
  if (description) sections.push(description);
  if (endpoint) {
    sections.push(
      `## Connect\n\nAdd this MCP server to your MCP client with its URL:\n\n\`\`\`\n${endpoint}\n\`\`\``,
    );
  }
  const titles: Record<ListingKind, string> = {
    tools: "Tools",
    resources: "Resources",
    prompts: "Prompts",
  };
  for (const kind of LISTING_KINDS) {
    const entries = definition[kind] ?? [];
    if (entries.length === 0) continue;
    const items = entries.map((entry) => {
      const name = literal(entryName(entry));
      const text = noTags(oneLine(entryDescription(entry)));
      return text ? `- **${name}**: ${text}` : `- **${name}**`;
    });
    sections.push(`## ${titles[kind]}\n\n${items.join("\n")}`);
  }
  return `${sections.join("\n\n")}\n`;
}

/** One plan card on the Subscription plans tab. */
export interface ListingPlanOption {
  id: string;
  displayName: string;
  description?: string;
  expiryTime?: string;
  /** Active, not deprecated and not expired: it can be added and published. */
  usable: boolean;
  /** Why it can't be published, when it can't: shown on the card. */
  problem?: "Deprecated" | "Inactive" | "Expired" | "Not offered" | "Deleted";
  /** The MCP proxy doesn't offer it any more, whatever else is wrong with it. */
  notOffered?: boolean;
  /** Inactive or expired, also when it is shown as deprecated. */
  inactive?: boolean;
}

const expired = (plan: SubscriptionPlan) =>
  !!plan.expiryTime && new Date(plan.expiryTime).getTime() <= Date.now();

/** Why a plan can't be added to a listing or published, if it can't. */
function planProblem(plan: SubscriptionPlan): ListingPlanOption["problem"] {
  if (plan.deprecated) return "Deprecated";
  if (plan.status !== "ACTIVE") return "Inactive";
  return expired(plan) ? "Expired" : undefined;
}

/**
 * The cards: every plan the MCP server offers, then any plan the listing offers that the server
 * no longer does. Names come from the organization's plans, else from
 * what the listing saved, else the handle. While the organization's plans aren't all known
 * (allKnown false), a plan missing from them isn't called deleted: the service checks it.
 */
export function listingPlanOptions(
  orgPlans: SubscriptionPlan[],
  offered: string[],
  selected: string[],
  saved: ListingPlan[] = [],
  allKnown = true,
): ListingPlanOption[] {
  const byId = new Map(orgPlans.map((p) => [p.id, p]));
  const savedNames = new Map(saved.map((p) => [p.id, p.displayName]));
  const ids = [...offered, ...selected.filter((id) => !offered.includes(id))];
  return ids.map((id) => {
    const plan = byId.get(id);
    const problem: ListingPlanOption["problem"] =
      (plan ? planProblem(plan) : allKnown ? "Deleted" : undefined) ??
      (offered.includes(id) ? undefined : "Not offered");
    return {
      id,
      displayName: plan?.displayName || savedNames.get(id) || id,
      description: plan?.description,
      expiryTime: plan?.expiryTime,
      usable: !problem,
      problem,
      notOffered: !offered.includes(id),
      inactive: !!plan && (plan.status !== "ACTIVE" || expired(plan)),
    };
  });
}

/**
 * Deprecated, inactive or expired: the plan is still there and the proxy still offers it, but it
 * can't be picked or published any more.
 */
export const isRetired = (option: ListingPlanOption): boolean =>
  !option.notOffered &&
  (option.problem === "Deprecated" ||
    option.problem === "Inactive" ||
    option.problem === "Expired");

/**
 * The ticked plans a publish would refuse (as Platform API): a deprecated one, and an inactive or
 * expired one the live listing doesn't offer.
 */
export function unpublishablePlans(
  options: ListingPlanOption[],
  selected: string[],
  livePlans: string[],
): ListingPlanOption[] {
  return options.filter(
    (o) =>
      selected.includes(o.id) &&
      (o.problem === "Deprecated" || (isRetired(o) && !livePlans.includes(o.id))),
  );
}

/**
 * The selected plans a draft holds, in the order picked: the usable ones, and the retired ones
 * in `kept` (what a published listing offers or its draft selects) until they are unticked.
 */
export function heldPlanIds(
  options: ListingPlanOption[],
  selected: string[],
  kept: string[],
): string[] {
  const held = new Set(
    options.filter((o) => o.usable || (isRetired(o) && kept.includes(o.id))).map((o) => o.id),
  );
  return selected.filter((id) => held.has(id));
}

/** The same plans, in any order. */
export function samePlanIds(a: string[], b: string[]): boolean {
  return a.length === b.length && a.every((id) => b.includes(id));
}

/** Toggles a plan, keeping the order plans were picked in. */
export function toggleListingPlan(selected: string[], id: string): string[] {
  return selected.includes(id)
    ? selected.filter((s) => s !== id)
    : [...selected, id];
}

/** Which version of the listing the page shows: the editable draft, or what the portal lists. */
export type VersionView = "draft" | "published";

/** The line over a version's tabs: when it last changed, and whether there are unsaved edits. */
export interface ListingBanner {
  text: string;
  unsaved: boolean;
}

/**
 * The banner as the API Control Plane words it: "Edited 5 minutes ago" over a saved draft,
 * "Updated …" or "Deprecated …" over the live listing; none over a new, untouched draft.
 */
export function listingBanner(
  view: VersionView,
  listing: {
    draftUpdatedAt?: string;
    liveUpdatedAt?: string;
    deprecated: boolean;
    isDirty: boolean;
  },
  relative: (iso: string) => string,
): ListingBanner | undefined {
  // "Just now" reads "just now" after the verb.
  const when = (iso: string) => relative(iso).replace(/^Just now$/, "just now");
  if (view === "published") {
    if (!listing.liveUpdatedAt) return undefined;
    return {
      text: `${listing.deprecated ? "Deprecated" : "Updated"} ${when(listing.liveUpdatedAt)}`,
      unsaved: false,
    };
  }
  const edited = listing.draftUpdatedAt ? `Edited ${when(listing.draftUpdatedAt)} ·` : "";
  if (listing.isDirty) return { text: edited, unsaved: true };
  if (!listing.draftUpdatedAt) return undefined;
  return { text: `Edited ${when(listing.draftUpdatedAt)}`, unsaved: false };
}

/** Select all / Clear all on the plans tab: every plan that can be offered, or none. */
export function toggleAllPlans(options: ListingPlanOption[], selected: string[]): string[] {
  const usable = options.filter((o) => o.usable).map((o) => o.id);
  const allSelected = usable.length > 0 && usable.every((id) => selected.includes(id));
  return allSelected ? [] : [...selected, ...usable.filter((id) => !selected.includes(id))];
}
