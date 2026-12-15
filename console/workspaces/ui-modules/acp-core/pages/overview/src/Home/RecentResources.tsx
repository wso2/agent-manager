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

import { Link as RouterLink, generatePath } from "react-router-dom";
import { formatDistanceToNowStrict } from "date-fns";
import {
  Avatar,
  Box,
  Card,
  Chip,
  Divider,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { ArrowRight, Bot, History, Network, Plug, Waypoints } from "@wso2/oxygen-ui-icons-react";
import {
  useListAllLLMProviders,
  useListAllMCPProxies,
  useListAllMCPServers,
  useListOrgAgents,
} from "@agent-management-platform/api-client";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import { absoluteRouteMap } from "@agent-management-platform/types";
import { OverflowTooltip, SecondaryText } from "@agent-management-platform/views";

const org = absoluteRouteMap.children.org.children;
export const RECENT_LIMIT = 5;
// A row is about 63px; the list keeps room for three so one or two items don't look stranded.
const ROW_HEIGHT = 63;
const MIN_ROWS = 3;

export type RecentKind = "agent" | "llm" | "mcp" | "proxy";

/** Each kind's label, icon and avatar colour, so a kind reads the same in every row. */
const KINDS = {
  agent: { label: "Agent", icon: Bot, color: "primary" },
  llm: { label: "LLM provider", icon: Network, color: "blue" },
  mcp: { label: "MCP server", icon: Plug, color: "success" },
  proxy: { label: "Proxy", icon: Waypoints, color: "warning" },
} as const;

export interface RecentItem {
  key: string;
  name: string;
  kind: RecentKind;
  details: string[];
  /** ISO time it last changed, else when it was created. */
  time?: string;
  to: string;
  actionLabel: string;
}

const timeOf = (item: RecentItem) => (item.time ? Date.parse(item.time) || 0 : 0);

/** The newest items first; items with no time go last. */
export function latest(items: RecentItem[], limit = RECENT_LIMIT): RecentItem[] {
  return [...items].sort((a, b) => timeOf(b) - timeOf(a)).slice(0, limit);
}

function ago(time?: string) {
  const date = time ? new Date(time) : undefined;
  return date && !Number.isNaN(date.getTime())
    ? formatDistanceToNowStrict(date, { addSuffix: true })
    : undefined;
}

/**
 * Gathers the organization's agents, LLM providers, MCP servers and MCP proxies. Each list
 * is read in full, since the servers page by creation time and the newest can sit past
 * the first page.
 */
function useRecentItems(orgId: string, { mcp, llm }: { mcp: boolean; llm: boolean }) {
  const agents = useListOrgAgents({ orgName: orgId });
  const providers = useListAllLLMProviders({ orgName: llm ? orgId : "" });
  const servers = useListAllMCPServers({ orgName: mcp ? orgId : "" });
  // Members without proxy-read access would only get a denied request.
  const { canRead: canReadProxies } = useResourceAccess("mcp_proxy");
  const proxies = useListAllMCPProxies({ orgName: canReadProxies ? orgId : "" });

  const items: RecentItem[] = [
    ...(agents.data?.agents ?? []).map((a) => ({
      key: `agent:${a.projectName}/${a.name}`,
      name: a.displayName || a.name,
      kind: "agent" as const,
      details: [
        ...(a.provisioningType
          ? [a.provisioningType === "external" ? "Externally hosted" : "Platform hosted"]
          : []),
        a.projectDisplayName,
      ],
      time: a.updatedAt ?? a.createdAt,
      to: generatePath(org.projects.children.agents.path, {
        orgId,
        projectId: a.projectName,
        agentId: a.name,
      }),
      actionLabel: "View agent",
    })),
    ...(llm ? providers.data?.providers ?? [] : []).map((p) => ({
      key: `llm:${p.id}`,
      name: p.name || p.id,
      kind: "llm" as const,
      details: p.description ? [p.description] : [],
      time: p.updatedAt ?? p.createdAt,
      to: generatePath(org.llmProviders.children.view.path, { orgId, providerId: p.id }),
      actionLabel: "View provider",
    })),
    ...(mcp ? servers.data?.servers ?? [] : []).map((s) => ({
      key: `mcp:${s.id}`,
      name: s.name || s.id,
      kind: "mcp" as const,
      details: s.tools ? [`${s.tools.length} ${s.tools.length === 1 ? "tool" : "tools"}`] : [],
      time: s.updatedAt ?? s.createdAt,
      to: generatePath(org.mcpServers.children.view.path, { orgId, mcpServerId: s.id }),
      actionLabel: "View server",
    })),
    // Project-owned proxies live on their project's routes, so only org proxies are listed.
    ...(proxies.data?.list ?? [])
      .filter((p) => p.id && !p.projectName)
      .map((p) => ({
        key: `proxy:${p.id}`,
        name: p.name || p.id!,
        kind: "proxy" as const,
        details: p.mcpServer ? [`Routes to ${p.mcpServer}`] : [],
        time: p.updatedAt ?? p.createdAt,
        to: generatePath(org.mcpProxies.children.view.path, { orgId, proxyId: p.id! }),
        actionLabel: "View proxy",
      })),
  ];

  const isLoading =
    agents.isLoading ||
    (llm && providers.isLoading) ||
    (mcp && servers.isLoading) ||
    proxies.isLoading;
  return { items: latest(items), isLoading };
}

function RecentRow({ item }: { item: RecentItem }) {
  const { label, icon: Icon, color } = KINDS[item.kind];
  const when = ago(item.time);
  const details = [...item.details, ...(when ? [when] : [])].join(" · ");
  return (
    <Stack
      direction="row"
      alignItems="center"
      spacing={2}
      sx={{ px: { xs: 2, md: 3 }, py: 1.125 }}
    >
      <Avatar variant="light" color={color} sx={{ width: 36, height: 36 }}>
        <Icon size={18} aria-hidden />
      </Avatar>
      <Box sx={{ flex: 1, minWidth: 0 }}>
        <OverflowTooltip title={item.name}>
          <Typography variant="body1" fontWeight={500} noWrap>
            {item.name}
          </Typography>
        </OverflowTooltip>
        {details && (
          <OverflowTooltip title={details}>
            <SecondaryText noWrap>{details}</SecondaryText>
          </OverflowTooltip>
        )}
      </Box>
      <Chip
        size="small"
        variant="outlined"
        label={label}
        sx={{ display: { xs: "none", sm: "inline-flex" } }}
      />
      <Stack
        component={RouterLink}
        to={item.to}
        direction="row"
        alignItems="center"
        spacing={0.75}
        sx={{
          color: "primary.main",
          textDecoration: "none",
          flexShrink: 0,
          "&:hover": { textDecoration: "underline" },
        }}
      >
        <Typography variant="subtitle2" color="inherit" noWrap>
          {item.actionLabel}
        </Typography>
        <ArrowRight size={16} aria-hidden />
      </Stack>
    </Stack>
  );
}

/** The organization's most recently changed resources, across every kind. */
export function RecentResources({
  orgId,
  mcp,
  llm,
}: {
  orgId: string;
  mcp: boolean;
  llm: boolean;
}) {
  const { items, isLoading } = useRecentItems(orgId, { mcp, llm });
  // Shown only once every list has loaded and there is something in one of them, so an
  // organization with no resources never sees the section (not even a loading flash).
  if (isLoading || items.length === 0) return null;

  return (
    <Card variant="outlined" component="section" aria-labelledby="home-recent-title">
      <Stack direction="row" alignItems="center" spacing={1.5} sx={{ px: { xs: 2, md: 3 }, py: 1.5 }}>
        <Box sx={{ display: "flex", color: "primary.main" }}>
          <History size={20} aria-hidden />
        </Box>
        <Typography id="home-recent-title" variant="h6" component="h2" fontWeight={600}>
          Recent
        </Typography>
        <Typography variant="body2" color="text.secondary">
          Latest {RECENT_LIMIT} resources across all kinds
        </Typography>
      </Stack>
      <Divider />
      <Stack
        sx={{
          minHeight: MIN_ROWS * ROW_HEIGHT,
          "& > *": { borderBottom: 1, borderColor: "divider" },
          // A list that fills its space ends at the card's edge, which draws its own line.
          ...(items.length >= MIN_ROWS && { "& > :last-child": { borderBottom: 0 } }),
        }}
      >
        {items.map((item) => (
          <RecentRow key={item.key} item={item} />
        ))}
      </Stack>
    </Card>
  );
}

