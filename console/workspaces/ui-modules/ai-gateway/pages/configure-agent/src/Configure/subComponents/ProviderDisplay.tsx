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

import React from "react";
import { Avatar, Box, Chip, Stack, Tooltip, Typography } from "@wso2/oxygen-ui";
import {
  CircleCheck,
  Clock,
  Gauge,
  ServerCog,
  ShieldCheck,
} from "@wso2/oxygen-ui-icons-react";
import type {
  CatalogRateLimitingSummary,
  CatalogSecuritySummary,
} from "@agent-management-platform/types";
import { formatRelativeTime } from "@agent-management-platform/shared-component";

type DeploymentSummary = {
  gatewayName?: string;
  deployedAt?: string;
  environmentName?: string;
};

function getLatestDeployment(
  deployments: DeploymentSummary[] | undefined,
): DeploymentSummary | null {
  if (!deployments?.length) return null;
  const sorted = [...deployments].sort(
    (a, b) =>
      new Date(b.deployedAt ?? 0).getTime() -
      new Date(a.deployedAt ?? 0).getTime(),
  );
  return sorted[0] ?? null;
}

function getEnvironmentNames(
  deployments: DeploymentSummary[] | undefined,
): string[] {
  const names = new Set<string>();
  deployments?.forEach((d) => {
    if (d.environmentName) names.add(d.environmentName);
  });
  return [...names];
}

function formatCost(amount: number): string {
  if (amount < 0.01) return `$${amount.toFixed(6)}`;
  return `$${amount.toFixed(2)}`;
}

function formatResetWindow(duration?: number, unit?: string): string {
  if (!unit) return "";
  const abbrev: Record<string, string> = {
    minute: "min",
    hour: "hr",
    day: "day",
  };
  const u = abbrev[unit.toLowerCase()] ?? unit;
  return duration && duration !== 1 ? `${duration} ${u}` : u;
}

/** One icon-led fact in the card's summary row. */
const MetaItem: React.FC<{
  icon: React.ReactNode;
  tooltip?: React.ReactNode;
  children: React.ReactNode;
}> = ({ icon, tooltip, children }) => {
  const content = (
    <Stack
      direction="row"
      spacing={0.5}
      alignItems="center"
      sx={{ color: "text.secondary", minWidth: 0 }}
    >
      <Box component="span" sx={{ display: "inline-flex", flexShrink: 0 }}>
        {icon}
      </Box>
      <Typography variant="caption" color="text.secondary" noWrap>
        {children}
      </Typography>
    </Stack>
  );
  return tooltip ? (
    <Tooltip title={tooltip} placement="top" arrow>
      {content}
    </Tooltip>
  ) : (
    content
  );
};

/** The quota this agent gets from the provider, as one short line. */
function describeRateLimit(rateLimiting?: CatalogRateLimitingSummary): {
  text: string;
  tooltip: string;
} {
  if (!rateLimiting) {
    return {
      text: "No rate limit",
      tooltip: "This provider has no rate limiting configured.",
    };
  }
  const cl = rateLimiting.consumerLevel;
  const pl = rateLimiting.providerLevel;
  const consumerEnabled = cl?.globalEnabled ?? false;
  const consumerHasLimits =
    consumerEnabled &&
    (cl?.request != null || cl?.token != null || cl?.cost != null);

  if (!consumerEnabled && !pl?.globalEnabled) {
    return {
      text: "Rate limit off",
      tooltip: "Rate limiting is configured but disabled.",
    };
  }

  // Per-consumer limits when set; otherwise the org-wide provider limit applies.
  const scope = consumerHasLimits ? cl : pl;
  const tooltip = consumerHasLimits
    ? "Your quota on this provider"
    : "Org-wide limit: no per-consumer limit is set, so all consumers share the provider limit";

  const parts: string[] = [];
  if (scope?.request) {
    const w = formatResetWindow(scope.request.resetDuration, scope.request.resetUnit);
    parts.push(`${scope.request.limit.toLocaleString()} req${w ? `/${w}` : ""}`);
  }
  if (scope?.token) {
    const w = formatResetWindow(scope.token.resetDuration, scope.token.resetUnit);
    parts.push(`${scope.token.limit.toLocaleString()} tokens${w ? `/${w}` : ""}`);
  }
  if (scope?.cost) {
    const w = formatResetWindow(scope.cost.resetDuration, scope.cost.resetUnit);
    parts.push(`${formatCost(scope.cost.limit)}${w ? `/${w}` : ""}`);
  }
  if (parts.length === 0) {
    return { text: "Rate limited", tooltip: `${tooltip} (no numeric limits set).` };
  }
  return {
    text: `${consumerHasLimits ? "" : "Org-wide: "}${parts.join(" · ")}`,
    tooltip,
  };
}

export const ProviderDisplay: React.FC<{
  provider: {
    name: string;
    template?: string;
    version?: string;
    deployments?: DeploymentSummary[];
    security?: CatalogSecuritySummary;
    rateLimiting?: CatalogRateLimitingSummary;
    policies?: string[];
  } | null;
  isSelected: boolean;
  /**
   * The card shows a provider already chosen: no pick affordance, and room in
   * its top-right corner for the caller's action icons.
   */
  hideCheckbox?: boolean;
  templateInfo?: { displayName: string; logoUrl?: string } | null;
  fallbackLabel?: string;
}> = ({
  provider,
  isSelected,
  templateInfo,
  fallbackLabel = "Select provider",
  hideCheckbox,
}) => {
  const latest = getLatestDeployment(provider?.deployments);
  const envNames = getEnvironmentNames(provider?.deployments);
  const templateLabel = provider?.template
    ? templateInfo?.displayName ?? provider.template
    : undefined;
  const rateLimit = describeRateLimit(provider?.rateLimiting);
  const policies = provider?.policies ?? [];

  return (
    <Stack direction="row" spacing={2} flexGrow={1} alignItems="flex-start">
      <Avatar
        src={templateInfo?.logoUrl}
        alt={templateLabel}
        variant="rounded"
        sx={{
          height: 40,
          width: 40,
          // Brand logos are drawn for a light background (OpenAI's is black),
          // so a logo always sits on white, in either theme.
          backgroundColor: templateInfo?.logoUrl ? "common.white" : "action.selected",
          border: templateInfo?.logoUrl ? 1 : 0,
          borderColor: "divider",
          color: "text.secondary",
          "& img": { objectFit: "contain", p: 0.75 },
        }}
      >
        <ServerCog size={20} />
      </Avatar>

      <Stack spacing={1} flexGrow={1} sx={{ minWidth: 0 }}>
        {/* Name and the environments it is served in, with the template underneath. */}
        <Box sx={{ pr: hideCheckbox ? 8 : 0, minWidth: 0 }}>
          <Stack
            direction="row"
            spacing={0.75}
            alignItems="center"
            flexWrap="wrap"
            useFlexGap
          >
            <Typography variant="subtitle1" sx={{ fontWeight: 600 }} noWrap>
              {provider?.name ?? fallbackLabel}
            </Typography>
            {provider?.deployments &&
              (envNames.length > 0 ? (
                envNames.map((env) => (
                  <Chip key={env} label={env} size="small" variant="outlined" />
                ))
              ) : (
                <Chip
                  label="Not deployed"
                  size="small"
                  color="warning"
                  variant="outlined"
                />
              ))}
          </Stack>
          {templateLabel && (
            <Typography
              variant="caption"
              color="text.secondary"
              component="div"
              noWrap
            >
              {templateLabel}
              {provider?.version ? ` · ${provider.version}` : ""}
            </Typography>
          )}
        </Box>

        {/* Deployment, quota and guardrails at a glance. */}
        <Stack
          direction="row"
          columnGap={2}
          rowGap={0.5}
          alignItems="center"
          flexWrap="wrap"
          useFlexGap
        >
          {latest?.deployedAt && (
            <MetaItem icon={<Clock size={14} />}>
              Deployed {formatRelativeTime(latest.deployedAt)}
            </MetaItem>
          )}
          <MetaItem icon={<Gauge size={14} />} tooltip={rateLimit.tooltip}>
            {rateLimit.text}
          </MetaItem>
          <MetaItem
            icon={<ShieldCheck size={14} />}
            tooltip={
              policies.length ? `Guardrails: ${policies.join(", ")}` : undefined
            }
          >
            {policies.length === 0
              ? "No guardrails"
              : `${policies.slice(0, 3).join(", ")}${
                policies.length > 3 ? ` +${policies.length - 3} more` : ""
              }`}
          </MetaItem>
        </Stack>
      </Stack>

      {/* The current provider, in a picker. */}
      {!hideCheckbox && isSelected && (
        <Box
          sx={{
            display: "inline-flex",
            alignSelf: "center",
            color: "primary.main",
            flexShrink: 0,
          }}
        >
          <CircleCheck size={20} />
        </Box>
      )}
    </Stack>
  );
};
