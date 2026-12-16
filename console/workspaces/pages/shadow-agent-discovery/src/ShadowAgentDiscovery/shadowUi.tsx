/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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

import { useState } from "react";
import { Box, Chip, IconButton, Tooltip } from "@wso2/oxygen-ui";
import {
  Ban,
  Check,
  CircleCheck,
  CircleDashed,
  CircleX,
  Clock,
  Copy,
  TriangleAlert,
} from "@wso2/oxygen-ui-icons-react";
import { generatePath } from "react-router-dom";
import {
  absoluteRouteMap,
  type ShadowCallOutcome,
  type ShadowFindingKind,
  type ShadowOwnerHint,
  type ShadowProvider,
  type ShadowReviewedBy,
  type ShadowScanResponse,
  type ShadowScanStatus,
} from "@agent-management-platform/types";

// The unmanaged agents are listed and opened in the agent registry; Shadow Agent Discovery
// only finds them.
const registryRoutes = absoluteRouteMap.children.org.children.agentRegistry;

/** The agent registry's Unmanaged tab, filtered to one platform when given. */
export function unmanagedAgentsPath(orgId: string, platform?: string): string {
  const params = new URLSearchParams({ management: "unmanaged" });
  if (platform) params.set("foundOn", platform);
  return `${generatePath(registryRoutes.path, { orgId })}?${params.toString()}`;
}

/** An unmanaged agent's page in the agent registry. */
export function unmanagedAgentPath(orgId: string, findingId: string): string {
  return generatePath(registryRoutes.children.unmanagedAgent.path, { orgId, findingId });
}

export const PROVIDER_LABELS: Record<ShadowProvider, string> = {
  openai: "OpenAI",
  anthropic: "Anthropic",
  bedrock: "Amazon Bedrock",
  google: "Google Agent Platform",
  foundry: "Microsoft Foundry",
  custom: "Your inventory",
  github: "GitHub",
};

/** Source repository hosts: scanned by the scan command on the customer's machine. */
export const SOURCE_HOSTS: string[] = ["github"];

/**
 * Bring your own inventory: agents from files the customer uploads. Neither an AI
 * platform nor a source host, and never scanned or tested.
 */
export const CUSTOM_PLATFORM = "custom";

/** Sources whose agents come from uploaded inventory files. */
export const FILE_UPLOAD_SOURCES: string[] = [CUSTOM_PLATFORM];

/**
 * The summary's latest scan when it is a cloud scan. An inventory upload records an
 * already-finished scan; the server leaves it out of latestScan, and it is never
 * the scan to show as running or as the last scan.
 */
export function latestCloudScan(
  summary: { latestScan?: ShadowScanResponse } | undefined,
): ShadowScanResponse | undefined {
  const s = summary?.latestScan;
  return s && !s.inventoryUpload ? s : undefined;
}

/** The platforms whose agent listings a scan reads, in display order. */
export const AGENT_PLATFORMS: ShadowProvider[] = [
  "openai",
  "anthropic",
  "bedrock",
  "google",
  "foundry",
  "custom",
];

/** What a scan of each platform discovers, one line for the Add platform cards. */
export const DISCOVERS: Record<string, string> = {
  openai: "Assistants and agents in your OpenAI projects",
  anthropic: "Managed agents in your Anthropic workspaces",
  bedrock: "Bedrock agents and AgentCore runtimes",
  google: "Agent Runtime engines and Agent Registry agents",
  foundry: "Agents in your Foundry projects",
  custom: "Agents listed in a JSON, CSV or Excel file you upload, in the Agent Manager format",
  github: "Agents in your repositories' code",
};

export function providerLabel(p: string): string {
  return PROVIDER_LABELS[p as ShadowProvider] ?? p;
}

/**
 * The platform's name inside a sentence: "your inventory" for Bring your own
 * inventory (lowercase, so it reads naturally), the platform's label otherwise.
 */
export function providerInSentence(p: string): string {
  return p === CUSTOM_PLATFORM ? "your inventory" : providerLabel(p);
}

function countOf(n: number, one: string, many: string): string {
  return `${n} ${n === 1 ? one : many}`;
}

/** What a GitHub connection scans: "acme · All repositories · Public only". */
export function sourceScopeLabel(
  provider: string,
  settings: Record<string, unknown> | undefined,
): string {
  const s = settings ?? {};
  const listed = (v: unknown) => (Array.isArray(v) ? v.length : 0);
  const parts = [typeof s.organization === "string" ? s.organization : ""];
  if (provider === "github") {
    parts.push(
      s.allRepositories === true
        ? "All repositories"
        : countOf(listed(s.repositories), "repository", "repositories"),
      s.privateRepositories === true ? "Private and public" : "Public only",
    );
  }
  return parts.filter(Boolean).join(" · ");
}

export const KIND_LABELS: Record<ShadowFindingKind, string> = {
  platform_agent: "Agent",
  runtime: "Agent runtime",
  code_agent: "Agent in code",
};

/**
 * What an agent is at its platform. Anthropic's is a "Claude agent", not its product name
 * "Managed Agent", which would read as Agent Manager's Managed status.
 */
const PLATFORM_KIND_LABELS: Record<string, Partial<Record<ShadowFindingKind, string>>> = {
  openai: { platform_agent: "Agent" },
  anthropic: { platform_agent: "Claude agent" },
  bedrock: { runtime: "AgentCore runtime", platform_agent: "Bedrock agent" },
  google: { runtime: "Agent Runtime engine", platform_agent: "Agent Registry agent" },
  foundry: { platform_agent: "Foundry agent" },
  custom: { platform_agent: "Agent" },
};

/** The kind's label for the agent's platform. */
export function kindLabel(k: string, provider?: string): string {
  return (
    PLATFORM_KIND_LABELS[provider ?? ""]?.[k as ShadowFindingKind] ??
    KIND_LABELS[k as ShadowFindingKind] ??
    k
  );
}

/** Whether an agent is managed: onboarded into Agent Manager as an external agent. */
export function OnboardingChip({ onboarded }: { onboarded: boolean }) {
  return onboarded ? (
    <Chip
      size="small"
      color="success"
      variant="outlined"
      icon={<CircleCheck size={14} />}
      label="Managed"
    />
  ) : (
    <Chip size="small" variant="outlined" icon={<CircleDashed size={14} />} label="Unmanaged" />
  );
}

/**
 * Marks a code agent that AI-enhanced detection confirmed; nothing for agents
 * the rules proved.
 */
export function AiReviewChip({ reviewedBy }: { reviewedBy?: ShadowReviewedBy }) {
  if (reviewedBy !== "ai_review") return null;
  // describeChild keeps "AI" as the chip's accessible name.
  return (
    <Tooltip
      title={
        "Confirmed by AI-enhanced detection, not by the scan's rules. " +
        "Open the agent to check its evidence."
      }
      describeChild
    >
      <Chip size="small" variant="outlined" label="AI" />
    </Tooltip>
  );
}

/** The agent name rules of the console's Register an agent page. */
export const AGENT_NAME_PATTERN = /^[a-z][a-z0-9-]*[a-z0-9]$|^[a-z]$/;
export const AGENT_NAME_MAX_LENGTH = 25;

/** A suggested agent name from a display name: lowercase, digits and "-". */
export function suggestAgentName(displayName: string): string {
  let s = displayName
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^[^a-z]+/, "")
    .replace(/-+/g, "-");
  s = s.slice(0, AGENT_NAME_MAX_LENGTH).replace(/-+$/, "");
  return s || "agent";
}

/** A copyable code block: commands or environment variables. */
export function CodeHint({ code, label }: { code: string; label: string }) {
  const [copied, setCopied] = useState(false);
  const copy = () => {
    void navigator.clipboard
      ?.writeText(code)
      .then(() => setCopied(true))
      .catch(() => setCopied(false));
  };
  return (
    <Box
      sx={{
        position: "relative",
        border: 1,
        borderColor: "divider",
        borderRadius: 1,
        bgcolor: "action.hover",
        my: 1,
      }}
    >
      <Box
        component="pre"
        aria-label={label}
        sx={{ m: 0, p: 1.5, pr: 5, overflowX: "auto", fontSize: 12, fontFamily: "monospace" }}
      >
        {code}
      </Box>
      <Tooltip title={copied ? "Copied" : "Copy"}>
        <IconButton
          size="small"
          aria-label={`Copy ${label}`}
          sx={{ position: "absolute", top: 4, right: 4 }}
          onClick={copy}
        >
          {copied ? <Check size={16} /> : <Copy size={16} />}
        </IconButton>
      </Tooltip>
    </Box>
  );
}

export const SCAN_STATUS_LABELS: Record<ShadowScanStatus, string> = {
  pending: "Waiting for results",
  queued: "Queued",
  running: "Running",
  succeeded: "Succeeded",
  partial: "Partly failed",
  failed: "Failed",
};

/**
 * A scan's status. A cancelled scan is Failed in the API; `cancelled` shows it
 * as Cancelled, since the user stopped it.
 */
export function ScanStatusChip({
  status,
  cancelled = false,
}: {
  status: ShadowScanStatus;
  cancelled?: boolean;
}) {
  if (cancelled) {
    return <Chip size="small" variant="outlined" icon={<Ban size={14} />} label="Cancelled" />;
  }
  const color =
    status === "succeeded"
      ? "success"
      : status === "failed"
        ? "error"
        : status === "partial"
          ? "warning"
          : status === "pending"
            ? "default"
            : "info";
  const Icon =
    status === "succeeded"
      ? CircleCheck
      : status === "failed"
        ? CircleX
        : status === "partial"
          ? TriangleAlert
          : status === "pending"
            ? Clock
            : CircleDashed;
  // Outlined, like the onboarding chip, so status chips read alike across the pages.
  return (
    <Chip
      size="small"
      variant="outlined"
      color={color}
      icon={<Icon size={14} />}
      label={SCAN_STATUS_LABELS[status] ?? status}
    />
  );
}

const OUTCOME_LABELS: Record<ShadowCallOutcome, string> = {
  ok: "OK",
  skipped: "Skipped",
  auth_failed: "Sign-in failed",
  permission_denied: "Permission denied",
  not_found: "Not found",
  rate_limited: "Rate limited",
  unsupported_response: "Unexpected response",
  failed: "Failed",
};

/** The label of a call's or a connection's outcome. */
export function outcomeLabel(outcome: string): string {
  return outcome === "partial"
    ? "Partly failed"
    : (OUTCOME_LABELS[outcome as ShadowCallOutcome] ?? outcome);
}

export function OutcomeChip({ outcome }: { outcome: string }) {
  const color =
    outcome === "ok"
      ? "success"
      : outcome === "skipped"
        ? "default"
        : outcome === "partial" || outcome === "rate_limited" || outcome === "not_found"
          ? "warning"
          : "error";
  return <Chip size="small" variant="outlined" color={color} label={outcomeLabel(outcome)} />;
}

/** The best single line to name who created an agent. */
export function ownerLabel(h: ShadowOwnerHint | undefined): string {
  if (!h) return "";
  return h.email || h.name || h.username || "";
}

/** A short date, or a dash. */
export function shortDate(iso: string | undefined): string {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "—";
  return d.toLocaleDateString(undefined, { year: "numeric", month: "short", day: "numeric" });
}

/**
 * Selection-card styles for a CardActionArea that fills its card: content is
 * top-aligned, so titles line up across a row of cards with different text.
 */
export const selectCardSx = {
  height: "100%",
  display: "flex",
  flexDirection: "column",
  alignItems: "stretch",
  justifyContent: "flex-start",
} as const;

/** A whole number with thousands separators. */
export function formatCount(n: number | undefined): string {
  return (n ?? 0).toLocaleString();
}

/**
 * "2 of 3 parts uploaded" for a scan waiting for the rest of its results'
 * parts; null for any other scan.
 */
export function partsUploadedLabel(
  s: Pick<ShadowScanResponse, "status" | "partsReceived" | "partsTotal">,
): string | null {
  if (s.status !== "pending" || !s.partsTotal) return null;
  const noun = s.partsTotal === 1 ? "part" : "parts";
  return `${s.partsReceived ?? 0} of ${s.partsTotal} ${noun} uploaded`;
}

/** "1 item" / "3 items", with thousands separators. */
export function itemCount(n: number | undefined): string {
  return `${formatCount(n)} ${n === 1 ? "item" : "items"}`;
}

/**
 * The readable names of what a connection check unlocks: an evidence code
 * (e.g. "openai.agent_object") becomes its catalog name; anything else is
 * shown as given.
 */
export function unlockLabels(unlocks: string[], signalNames: Map<string, string>): string[] {
  return [...new Set(unlocks.map((u) => signalNames.get(u) ?? u))];
}
