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

// How a Model's or endpoint's placement on a gateway (its gateway config's deployments) reads.
// `reason` is one string, "CODE" or "CODE: detail"; it is split at the first ": ".

import type {
  GatewayResponse,
  ModelEndpointGatewayConfig,
  ModelGatewayStatus,
  ModelPlacement,
} from "@agent-management-platform/types";

export type ChipColor = "default" | "success" | "info" | "warning" | "error";

export const NOT_SERVED_CODE = "NOT_SERVED_ON_ENDPOINTS";

export interface SplitReason {
  code: string;
  detail: string;
}

/** Splits "CODE: detail" at the first ": "; a bare "CODE" has no detail. */
export function splitReason(reason: string | undefined): SplitReason {
  const text = reason?.trim() ?? "";
  if (!text) return { code: "", detail: "" };
  const i = text.indexOf(": ");
  return i < 0 ? { code: text, detail: "" } : { code: text.slice(0, i), detail: text.slice(i + 2) };
}

export interface NotServedEntry {
  endpoint: string;
  why: string;
}

/**
 * The endpoints a DEPLOYED Model is not served on, from
 * "NOT_SERVED_ON_ENDPOINTS: ep: why; ep2: why". Entries are split only before
 * "<name>: ", so a "; " inside a why stays in it.
 */
export function parseNotServed(reason: string | undefined): NotServedEntry[] {
  const { code, detail } = splitReason(reason);
  if (code !== NOT_SERVED_CODE || !detail) return [];
  return detail
    .split(/;\s+(?=[a-z0-9][a-z0-9-]*: )/)
    .map((part) => {
      const { code: endpoint, detail: why } = splitReason(part);
      return { endpoint, why };
    })
    .filter((e) => e.endpoint);
}

/** What the gateway's failure code means, and what to do about it. */
export function failureSentence(code: string): string {
  switch (code) {
    case "MODEL_ROUTE_ACCESS_DENIED":
      return (
        "The gateway refused this model: an LLM provider's route doesn't allow a path a target " +
        "needs. Allow the path on the provider's route, or make the provider Models only, then " +
        "deploy again."
      );
    case "MODEL_VALIDATION_FAILED":
      return (
        "The gateway refused this definition. Fix what it reports below, in the model or in " +
        "the endpoint it names, or rename a model on the gateway that serves the same model " +
        "name, then deploy again."
      );
    case "DEPLOYMENT_TIMEOUT":
      return (
        "The gateway didn't confirm the deploy in time; it may be offline or busy. Deploy " +
        "again. If it keeps timing out, check that the gateway is connected."
      );
    case "GATEWAY_PROCESSING_ERROR":
      return "The gateway couldn't apply this definition. Fix what it reports below, then deploy again.";
    default:
      return "The deploy failed. Deploy again; if it keeps failing, check that the gateway is connected.";
  }
}

/** One gateway's placement, ready to render. */
export interface PlacementView {
  gatewayId: string;
  gatewayName: string;
  status: string;
  /** Chip text without the gateway name, e.g. "Deployed · not served on partners". */
  label: string;
  color: ChipColor;
  code: string;
  detail: string;
  notServed: NotServedEntry[];
  deployedAt?: string;
  /** True while the gateway is serving it (DEPLOYED, with or without a not-served report). */
  serving: boolean;
  inFlight: boolean;
  failed: boolean;
}

export function placementView(entry: ModelGatewayStatus): PlacementView {
  const { code, detail } = splitReason(entry.reason);
  const notServed = entry.status === "DEPLOYED" ? parseNotServed(entry.reason) : [];
  const base = {
    gatewayId: entry.gatewayId,
    gatewayName: entry.gatewayName || entry.gatewayId,
    status: entry.status,
    code,
    detail,
    notServed,
    deployedAt: entry.deployedAt,
    serving: entry.status === "DEPLOYED",
    inFlight: entry.status === "DEPLOYING" || entry.status === "UNDEPLOYING",
    failed: entry.status === "FAILED",
  };
  switch (entry.status) {
    case "DEPLOYED":
      return notServed.length
        ? {
            ...base,
            label: `Deployed · not served on ${notServed.map((n) => n.endpoint).join(", ")}`,
            color: "warning",
          }
        : { ...base, label: "Deployed", color: "success" };
    case "DEPLOYING":
      return { ...base, label: "Deploying", color: "info" };
    case "UNDEPLOYING":
      return { ...base, label: "Undeploying", color: "info" };
    case "FAILED":
      return { ...base, label: "Failed", color: "error" };
    case "UNDEPLOYED":
      return { ...base, label: "Not deployed", color: "default" };
    default:
      return { ...base, label: entry.status || "Unknown", color: "default" };
  }
}

/** Placements that are on a gateway or on their way (UNDEPLOYED rows are left out). */
export function placementViews(status: ModelPlacement | undefined): PlacementView[] {
  return (status?.gateways ?? []).filter((g) => g.status !== "UNDEPLOYED").map(placementView);
}

/** A short lead-in for the list's Deployment cell, before the reason as sent. */
export function shortReasonSentence(view: PlacementView, servedOn: string[] = []): string {
  if (view.notServed.length) {
    const skipped = new Set(view.notServed.map((n) => n.endpoint));
    const served = servedOn.filter((e) => !skipped.has(e));
    return served.length
      ? `Served on ${served.join(", ")} only. The gateway reported:`
      : "Not served on any endpoint. The gateway reported:";
  }
  if (!view.failed) return "";
  if (view.code === "MODEL_VALIDATION_FAILED") return "The gateway refused its definition:";
  return "The gateway reported:";
}

/** The page header's chip: the best placement, or Not deployed. */
export function overallStatus(status: ModelPlacement | undefined): {
  label: string;
  color: ChipColor;
} {
  const views = placementViews(status);
  const pick =
    views.find((v) => v.serving && !v.notServed.length) ??
    views.find((v) => v.serving) ??
    views.find((v) => v.inFlight) ??
    views.find((v) => v.failed);
  if (!pick) return { label: "Not deployed", color: "default" };
  return { label: pick.label, color: pick.color };
}

// spec.gateways names gateways by handle; the console's rows and forms key them by UUID. Both
// directions look in the org's gateways and in status, which also covers a gateway the list lacks.
function gatewayIndex(gateways: GatewayResponse[], status: ModelPlacement | undefined) {
  const idOf = new Map<string, string>();
  const handleOf = new Map<string, string>();
  for (const g of status?.gateways ?? []) {
    if (!g.gatewayName) continue;
    idOf.set(g.gatewayName, g.gatewayId);
    handleOf.set(g.gatewayId, g.gatewayName);
  }
  for (const g of gateways) {
    idOf.set(g.name, g.uuid);
    handleOf.set(g.uuid, g.name);
  }
  return { idOf, handleOf };
}

/** The handles spec.gateways takes, for gateway UUIDs. */
export function gatewayHandles(
  ids: string[],
  gateways: GatewayResponse[],
  status?: ModelPlacement,
): string[] {
  const { handleOf } = gatewayIndex(gateways, status);
  return ids.map((id) => handleOf.get(id) ?? id);
}

/**
 * The gateways a Model or endpoint runs on, by UUID: its requested placement (handles in
 * spec.gateways), else where status puts it.
 */
export function currentGatewayIds(
  specGateways: string[] | undefined,
  status: ModelPlacement | undefined,
  gateways: GatewayResponse[] = [],
): string[] {
  if (specGateways?.length) {
    const { idOf } = gatewayIndex(gateways, status);
    return specGateways.map((handle) => idOf.get(handle) ?? handle);
  }
  return placementViews(status)
    .filter((v) => v.serving || v.inFlight || v.failed)
    .map((v) => v.gatewayId);
}

export type RowAction = "deploy" | "redeploy" | "undeploy";

/**
 * What a gateway's row offers: deploy (or deploy again after a failure) where nothing is,
 * unless `heldBy`, another gateway of the same environment, has it; that one has to be
 * undeployed first, as for LLM providers.
 */
export function placementRowAction(
  view: PlacementView | undefined,
  heldBy?: string,
): RowAction | undefined {
  if (view?.status === "UNDEPLOYING") return undefined;
  if (view?.failed) return heldBy ? undefined : "redeploy";
  if (view && (view.serving || view.inFlight)) return "undeploy";
  return heldBy ? undefined : "deploy";
}

export const ROW_ACTION_LABELS: Record<RowAction, string> = {
  deploy: "Deploy",
  redeploy: "Deploy again",
  undeploy: "Undeploy",
};

/** Why a gateway can't be deployed to while `heldBy`, of the same environment, has it. */
export function heldSentence(heldBy: string): string {
  return `Deployed on ${heldBy} in this environment. Undeploy it there first to use this gateway.`;
}

/**
 * The human sentence for a gateway's row. `since` is the already formatted
 * deploy time ("2 hours ago"); `endpoints` the ones the Model names.
 */
export function placementSentence(
  view: PlacementView | undefined,
  {
    since,
    endpoints = [],
    heldBy,
  }: {
    since?: string;
    endpoints?: string[];
    /** Another gateway of the same environment that has it. */
    heldBy?: string;
  } = {},
): string {
  if (!view) return heldBy ? heldSentence(heldBy) : "Not deployed.";
  const sinceText = since ? ` since ${since}` : "";
  if (view.serving && view.notServed.length) {
    const skipped = view.notServed.map((n) => n.endpoint);
    const served = endpoints.filter((e) => !skipped.includes(e));
    const lead = served.length
      ? `Serving on ${served.join(", ")}${sinceText}, but`
      : "Deployed, but";
    return (
      `${lead} not on ${skipped.join(", ")}: calls to it there fail. The gateway says why ` +
      "below. This clears by itself once the gateway can serve it there."
    );
  }
  if (view.serving) return `Serving${sinceText}.`;
  if (view.status === "DEPLOYING") return "Waiting for the gateway to confirm.";
  if (view.status === "UNDEPLOYING") return "Waiting for the gateway to remove it.";
  if (view.failed) return failureSentence(view.code);
  return "Not deployed.";
}

/**
 * The gateways serving the default endpoint: each gateway provisions it itself and reports
 * it, and only then does it take effect there. None means it isn't in effect anywhere yet.
 * A connected AI gateway that hasn't reported it doesn't count: its base URL is where the
 * endpoint will be, not proof that it is there.
 */
export function defaultEndpointGateways(config: ModelEndpointGatewayConfig | undefined): string[] {
  return placementViews(placementOf(config))
    .filter((v) => v.serving)
    .map((v) => v.gatewayName);
}

/** Where a gateway config says the Model or endpoint runs, as the placement helpers read it. */
export function placementOf(
  config: { deployments?: ModelGatewayStatus[] } | undefined,
): ModelPlacement {
  return { gateways: config?.deployments };
}

export interface EnvironmentGroup<T> {
  /** The environment's id; empty for gateways with none. */
  id: string;
  label: string;
  rows: T[];
}

/** The group of gateways mapped to no environment, or no longer in the org. */
export const NO_ENVIRONMENT = "No environment";

/**
 * Rows grouped by their gateway's environment (a gateway belongs to one), by environment
 * name, with gateways that have none last.
 */
export function groupByEnvironment<T>(
  rows: T[],
  gatewayOf: (row: T) => GatewayResponse | undefined,
): EnvironmentGroup<T>[] {
  const groups = new Map<string, EnvironmentGroup<T>>();
  for (const row of rows) {
    const env = gatewayOf(row)?.environments?.[0];
    const id = env?.id ?? "";
    let group = groups.get(id);
    if (!group) {
      group = { id, label: env ? env.displayName || env.name : NO_ENVIRONMENT, rows: [] };
      groups.set(id, group);
    }
    group.rows.push(row);
  }
  return [...groups.values()].sort((a, b) =>
    !a.id !== !b.id ? (a.id ? -1 : 1) : a.label.localeCompare(b.label),
  );
}

/**
 * For each gateway the artifact isn't placed on, the name of the gateway of its environment that
 * it is placed on: one gateway per environment, fixed until it is undeployed there, as for LLM
 * providers. Gateways with no environment hold nothing.
 */
export function environmentHolders<T>(
  groups: EnvironmentGroup<T>[],
  isPlaced: (row: T) => boolean,
  idOf: (row: T) => string,
  nameOf: (row: T) => string,
): Map<string, string> {
  const held = new Map<string, string>();
  for (const group of groups) {
    if (!group.id) continue;
    const holder = group.rows.find(isPlaced);
    if (!holder) continue;
    for (const row of group.rows) {
      if (!isPlaced(row)) held.set(idOf(row), nameOf(holder));
    }
  }
  return held;
}
