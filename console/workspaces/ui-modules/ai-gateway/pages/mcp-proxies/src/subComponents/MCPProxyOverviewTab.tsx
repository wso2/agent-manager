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

import { useMemo, type ReactNode } from "react";
import type {
  MCPEndpointConfig,
  MCPProxy,
} from "@agent-management-platform/types";
import { IconTile } from "@agent-management-platform/views";
import { Box, Card, Chip, Grid, Skeleton, Stack, Typography } from "@wso2/oxygen-ui";
import { KeyRound, Network, Wrench } from "@wso2/oxygen-ui-icons-react";
import { MCPCapabilitiesView } from "../components/MCPCapabilitiesView";
import { CopyField } from "./CopyField";
import {
  getAuthenticationTypeLabel,
  getCapabilityId,
  isToolBlockedByAcl,
  resolveAuthenticationType,
} from "./mcpEndpoints";

// One chip per gateway the selected endpoint is placed on, with its state there
// (Deploying, Deployed, Failed, ...) — the same shape ViewMCPProxy already derives for
// the chips shown next to the endpoint selector, reused here instead of re-deriving a
// separate summary.
export type MCPProxyEnvironmentChip = {
  id: string;
  label: string;
  status?: string;
  /** Where clients reach the proxy on this gateway, once deployed. */
  url?: string;
};

function chipColor(status: string | undefined): "success" | "error" | "default" {
  if (status === "Deployed") return "success";
  if (status === "Failed") return "error";
  return "default";
}

export type MCPProxyOverviewTabProps = {
  proxy: MCPProxy | null | undefined;
  config: MCPEndpointConfig | undefined;
  envChips?: MCPProxyEnvironmentChip[];
  isLoading?: boolean;
};

export function MCPProxyOverviewTab({
  proxy,
  config,
  envChips = [],
  isLoading = false,
}: MCPProxyOverviewTabProps) {
  const toolCapabilities = config?.capabilities?.tools ?? [];

  // Tool identifiers found on this endpoint, extracted once per capabilities
  // change rather than on every filter/lookup below.
  const toolEntries = useMemo(() => {
    const identifiers: string[] = [];
    for (const raw of config?.capabilities?.tools ?? []) {
      const identifier = getCapabilityId("tool", raw);
      if (identifier) identifiers.push(identifier);
    }
    return identifiers;
  }, [config?.capabilities?.tools]);

  // Computed once per tool list / ACL policy change rather than per tool and
  // per render — isToolBlockedByAcl re-parses the ACL policy's params each
  // call. Mirrors the same memoized-Set pattern in MCPProxySecurityTab.tsx.
  const blockedToolIds = useMemo(
    () =>
      new Set(
        toolEntries.filter((identifier) =>
          isToolBlockedByAcl(config, identifier),
        ),
      ),
    // eslint-disable-next-line react-hooks/exhaustive-deps -- only reads config.policies
    [toolEntries, config?.policies],
  );

  if (isLoading) {
    return (
      <Stack spacing={2}>
        <Grid container spacing={2}>
          {[1, 2, 3].map((i) => (
            <Grid key={i} size={{ xs: 12, sm: 6, md: 4 }}>
              <Card variant="outlined" sx={{ p: 2, height: "100%" }}>
                <Stack spacing={1}>
                  <Skeleton variant="text" width="40%" height={16} />
                  <Skeleton variant="text" width="80%" height={20} />
                </Stack>
              </Card>
            </Grid>
          ))}
        </Grid>
      </Stack>
    );
  }

  if (!proxy) {
    return null;
  }

  const totalToolsCount = toolCapabilities.length;
  const disabledToolsCount = toolCapabilities.filter((raw) => {
    const id = getCapabilityId("tool", raw);
    return id ? blockedToolIds.has(id) : false;
  }).length;
  const allowedToolsCount = totalToolsCount - disabledToolsCount;

  const getToolStatus = (
    raw: Record<string, unknown>,
  ): "allowed" | "denied" | undefined => {
    const id = getCapabilityId("tool", raw);
    if (!id) return undefined;
    return blockedToolIds.has(id) ? "denied" : "allowed";
  };

  // Auth Type reflects the proxy's inbound security (the Security tab) — which
  // method clients must authenticate with — not the upstream auth used to reach
  // the backend.
  const authTypeLabel = getAuthenticationTypeLabel(
    resolveAuthenticationType(config),
  );

  const invokable = envChips.filter((chip) => chip.url);
  const upstreamUrl = config?.upstream?.main?.url;

  return (
    <Stack spacing={3}>
      <Grid container spacing={2}>
        <SummaryCard icon={<KeyRound size={20} />} label="Authentication">
          <Typography variant="subtitle2">{authTypeLabel}</Typography>
        </SummaryCard>
        <SummaryCard icon={<Wrench size={20} />} label="Tools">
          <Typography
            variant="subtitle2"
            color={totalToolsCount > 0 ? "text.primary" : "text.secondary"}
          >
            {totalToolsCount > 0
              ? `${allowedToolsCount} allowed · ${disabledToolsCount} disabled`
              : "No tools"}
          </Typography>
        </SummaryCard>
        <SummaryCard icon={<Network size={20} />} label="Deployment">
          {envChips.length === 0 ? (
            <Typography variant="subtitle2" color="text.secondary">
              Not deployed
            </Typography>
          ) : (
            <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap>
              {envChips.map((chip) => (
                <Chip
                  key={chip.id}
                  label={chip.status ? `${chip.label} · ${chip.status}` : chip.label}
                  size="small"
                  variant="outlined"
                  color={chipColor(chip.status)}
                />
              ))}
            </Stack>
          )}
        </SummaryCard>
      </Grid>
      {(invokable.length > 0 || upstreamUrl) && (
        <Stack spacing={2}>
          {invokable.map((chip) => (
            <CopyField
              key={chip.id}
              label={`Invoke URL - ${chip.label}`}
              value={chip.url as string}
            />
          ))}
          {upstreamUrl && <CopyField label="Upstream MCP URL" value={upstreamUrl} />}
        </Stack>
      )}
      <Stack spacing={1.5}>
        <Typography variant="h6">Capabilities</Typography>
        <MCPCapabilitiesView
          tools={config?.capabilities?.tools}
          resources={config?.capabilities?.resources}
          prompts={config?.capabilities?.prompts}
          getToolStatus={getToolStatus}
        />
      </Stack>
    </Stack>
  );
}

function SummaryCard({
  icon,
  label,
  children,
}: {
  icon: ReactNode;
  label: string;
  children: ReactNode;
}) {
  return (
    <Grid size={{ xs: 12, sm: 6, md: 4 }}>
      <Card variant="outlined" sx={{ p: 2, height: "100%" }}>
        <Stack direction="row" spacing={1.5} alignItems="center">
          <IconTile selected size={40}>
            {icon}
          </IconTile>
          <Box sx={{ minWidth: 0 }}>
            <Typography variant="caption" color="text.secondary">
              {label}
            </Typography>
            {children}
          </Box>
        </Stack>
      </Card>
    </Grid>
  );
}
