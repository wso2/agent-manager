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

import { createContext, useContext, type ReactNode } from "react";
import { generatePath, Link, useLocation, useNavigate, useParams } from "react-router-dom";
import {
  alpha,
  Avatar,
  Box,
  Breadcrumbs,
  Chip,
  Divider,
  IconButton,
  Skeleton,
  Stack,
  Tab,
  Tabs,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { ChevronRight, Edit, Tag } from "@wso2/oxygen-ui-icons-react";
import { useGetAgent, useUserDisplayName } from "@agent-management-platform/api-client";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import { AgentTypeChips } from "@agent-management-platform/shared-component";
import { absoluteRouteMap } from "@agent-management-platform/types";
import {
  CreatedByMetadata,
  CreatedMetadata,
  getAvatarInitials,
  markdownToPlainText,
  PageMetaItem,
  SecondaryText,
  returnToState,
  type ReturnToState,
} from "@agent-management-platform/views";
import type { AgentTab } from "./navigationItems";

const MAX_VISIBLE_LABELS = 3;

const labelText = ([key, value]: [string, string]) =>
  value ? `${key}: ${value}` : key;

/** Up to three label chips, then "+N" whose tooltip lists every label. */
function LabelsSummary({ labels }: { labels: Record<string, string> }) {
  const entries = Object.entries(labels);
  const visible = entries.slice(0, MAX_VISIBLE_LABELS);
  const hiddenCount = entries.length - visible.length;
  return (
    <Stack direction="row" spacing={0.5} alignItems="center">
      {visible.map((entry) => (
        <Chip key={entry[0]} size="small" variant="filled" label={labelText(entry)} />
      ))}
      {hiddenCount > 0 && (
        <Tooltip
          title={
            <Stack spacing={0.5}>
              {entries.map((entry) => (
                <span key={entry[0]}>{labelText(entry)}</span>
              ))}
            </Stack>
          }
        >
          <Chip size="small" variant="filled" label={`+${hiddenCount}`} />
        </Tooltip>
      )}
    </Stack>
  );
}

/** The agent's tabs, supplied by the layout around the page. */
export const AgentTabsContext = createContext<AgentTab[]>([]);

interface AgentFrameHeaderProps {
  /** The page's own header actions, shown beside the edit button. */
  actions?: ReactNode;
}

/**
 * Breadcrumb, agent header and tab bar shown on each of an agent's tab pages.
 * Link state is carried across tabs so the first crumb keeps pointing at where
 * the agent was opened from (Agents, or the project overview).
 */
export function AgentFrameHeader({ actions }: AgentFrameHeaderProps) {
  const tabs = useContext(AgentTabsContext);
  const { orgId, projectId, agentId } = useParams();
  const navigate = useNavigate();
  const location = useLocation();
  const { canWrite } = useResourceAccess("agent");
  const { data: agent, isLoading } = useGetAgent({
    orgName: orgId,
    projName: projectId,
    agentName: agentId,
  });
  // The agent record only carries the creator's id (plus a best-effort
  // username); the profile lookup turns that into their real name.
  const resolvedName = useUserDisplayName({
    orgName: orgId ?? "",
    userId: agent?.createdBy?.id ?? "",
  });
  const createdByName =
    resolvedName ?? agent?.createdBy?.display ?? agent?.createdBy?.id;

  const projectRoutes = absoluteRouteMap.children.org.children.projects;
  const projectOverviewPath = generatePath(projectRoutes.path, { orgId, projectId });
  const orgAgentsPath = generatePath(absoluteRouteMap.children.org.children.orgAgents.path, {
    orgId,
  });
  // Without a trailing slash, so /org/acme/agents/ matches /org/acme/agents.
  const cameFrom = (location.state as ReturnToState | null)?.from
    ?.split("?")[0]
    .replace(/(.)\/+$/, "$1");
  let firstCrumb: { label: string; to: string };
  if (cameFrom === projectOverviewPath) {
    firstCrumb = { label: "Overview", to: projectOverviewPath };
  } else if (cameFrom === orgAgentsPath) {
    // Opened from every project's agents: back there, not to this project's.
    firstCrumb = { label: "Agents", to: orgAgentsPath };
  } else {
    firstCrumb = {
      label: "Agents",
      to: generatePath(projectRoutes.children.agentListing.path, { orgId, projectId }),
    };
  }

  const agentName = agent?.displayName ?? "Agent";
  const activeTab = tabs.find((tab) => tab.isActive);
  const hasLabels = !!agent?.labels && Object.keys(agent.labels).length > 0;
  // Only items that have something to show, so no divider is left dangling.
  const metaItems = [
    hasLabels && (
      <PageMetaItem key="labels" icon={<Tag size={12} />} label="Custom tags">
        <LabelsSummary labels={agent?.labels ?? {}} />
      </PageMetaItem>
    ),
    agent?.createdAt && <CreatedMetadata key="created" createdAt={agent.createdAt} />,
    createdByName && <CreatedByMetadata key="by" createdBy={createdByName} />,
  ].filter(Boolean);

  return (
    <Stack spacing={2} sx={{ width: "100%", mb: 3 }}>
      <Breadcrumbs separator={<ChevronRight size={14} />} aria-label="Breadcrumb">
        <Link
          to={firstCrumb.to}
          state={location.state}
          style={{ color: "inherit", textDecoration: "none" }}
        >
          {firstCrumb.label}
        </Link>
        {/* Two levels: the tabs below already show which page of the agent this is. */}
        <Typography color="text.primary">{agentName}</Typography>
      </Breadcrumbs>

      <Stack direction="row" alignItems="flex-start" spacing={2}>
        <Avatar
          variant="rounded"
          sx={(theme) => ({
            width: 56,
            height: 56,
            flexShrink: 0,
            fontWeight: 600,
            fontSize: 24,
            bgcolor: alpha(theme.palette.primary.main, 0.12),
            color: "primary.main",
          })}
        >
          {isLoading ? (
            <Skeleton variant="rounded" width="100%" height="100%" />
          ) : (
            getAvatarInitials(agentName, { maxChars: 1, fallback: "?" })
          )}
        </Avatar>

        <Stack spacing={0.5} sx={{ flex: 1, minWidth: 0, mt: -0.5 }}>
          {isLoading ? (
            <>
              <Skeleton variant="text" width={200} height={36} />
              <Skeleton variant="text" width={300} height={20} />
            </>
          ) : (
            <>
              <Stack direction="row" spacing={1.5} alignItems="center">
                <Typography variant="h3" component="h1" noWrap sx={{ minWidth: 0 }}>
                  {agentName}
                </Typography>
                <AgentTypeChips
                  provisioning={agent?.provisioning}
                  agentType={agent?.agentType}
                />
              </Stack>
              {agent?.description && (
                <SecondaryText>
                  {markdownToPlainText(agent.description, { oneLine: true })}
                </SecondaryText>
              )}
              {metaItems.length > 0 && (
                <Stack
                  direction="row"
                  alignItems="center"
                  flexWrap="wrap"
                  columnGap={1.5}
                  rowGap={0.5}
                  divider={<Divider orientation="vertical" flexItem />}
                >
                  {metaItems}
                </Stack>
              )}
            </>
          )}
        </Stack>

        <Stack direction="row" spacing={1} alignItems="center">
          {actions}
          {canWrite && (
            <Tooltip title="Edit agent">
              <span>
                <IconButton
                  aria-label="Edit agent"
                  size="small"
                  disabled={!agent}
                  onClick={() =>
                    navigate(
                      generatePath(projectRoutes.children.agents.children.edit.path, {
                        orgId,
                        projectId,
                        agentId,
                      }),
                      // The edit page returns to the tab it was opened from.
                      { state: returnToState(location) },
                    )
                  }
                  sx={(theme) => ({
                    width: 32,
                    height: 32,
                    border: 1,
                    borderColor: "primary.main",
                    borderRadius: "50%",
                    color: "primary.main",
                    "&:hover": { bgcolor: alpha(theme.palette.primary.main, 0.08) },
                  })}
                >
                  <Edit size={16} />
                </IconButton>
              </span>
            </Tooltip>
          )}
        </Stack>
      </Stack>

      {tabs.length > 1 && (
        <Box sx={{ borderBottom: 1, borderColor: "divider" }}>
          <Tabs
            value={activeTab?.key ?? false}
            variant="scrollable"
            allowScrollButtonsMobile
            aria-label="Agent pages"
          >
            {tabs.map((tab) => (
              <Tab
                key={tab.key}
                value={tab.key}
                label={tab.label}
                icon={tab.icon as React.ReactElement}
                iconPosition="start"
                component={Link}
                to={tab.href}
                state={location.state}
              />
            ))}
          </Tabs>
        </Box>
      )}
    </Stack>
  );
}
