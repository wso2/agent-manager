/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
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

import React, { useCallback, useMemo, useState } from "react";
import { generatePath, useLocation, useNavigate, useParams } from "react-router-dom";
import {
  Box,
  Button,
  Card,
  Chip,
  Divider,
  Form,
  MenuItem,
  PageContent,
  Skeleton,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { Bot, Lock, Server, Brain } from "@wso2/oxygen-ui-icons-react";
import { useAuthHooks } from "@agent-management-platform/auth";
import { useListOrgAgents, useListProjects } from "@agent-management-platform/api-client";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import {
  absoluteRouteMap,
  type ResourceSummaryState,
} from "@agent-management-platform/types";
import {
  IconTile,
  RadioMark,
  TextInput,
  returnToState,
  useAgentTypes,
  usePageFooter,
  useResourceSummaries,
  type AgentTypeOption,
} from "@agent-management-platform/views";
import {
  ResourceSummaryBoundary,
  ResourceSummaryProbe,
} from "../OrganizationOverview/ResourceSummaryProbe";

const orgRoutes = absoluteRouteMap.children.org;

type ResourceKind = "agent" | "mcp" | "llm";

const greeting = (date = new Date()) => {
  const hour = date.getHours();
  if (hour < 12) return "Good morning";
  if (hour < 18) return "Good afternoon";
  return "Good evening";
};

const sectionLabelSx = {
  letterSpacing: "0.08em",
  textTransform: "uppercase",
  color: "text.secondary",
  fontWeight: 500,
} as const;

interface ResourceOption {
  kind: ResourceKind;
  title: string;
  description: string;
  icon: React.ReactNode;
  count?: number;
}

function ResourceChoiceCard({
  option,
  selected,
  onSelect,
}: {
  option: ResourceOption;
  selected: boolean;
  onSelect: () => void;
}) {
  return (
    <Form.CardButton
      role="radio"
      aria-checked={selected}
      selected={selected}
      onClick={onSelect}
      sx={{ height: "100%" }}
    >
      <Form.CardContent sx={{ width: "100%", height: "100%", p: 2 }}>
        <Stack spacing={1.5} sx={{ height: "100%" }}>
          <Stack direction="row" justifyContent="space-between" alignItems="flex-start">
            <IconTile selected={selected} size={44}>
              {option.icon}
            </IconTile>
            <RadioMark selected={selected} />
          </Stack>
          <Box sx={{ flex: 1 }}>
            <Typography variant="h6" component="h3">
              {option.title}
            </Typography>
            <Typography variant="body2" color="text.secondary">
              {option.description}
            </Typography>
          </Box>
          {option.count === undefined ? (
            <Skeleton variant="text" width={120} />
          ) : (
            <Typography variant="caption" color="text.secondary">
              {option.count} in your organization
            </Typography>
          )}
        </Stack>
      </Form.CardContent>
    </Form.CardButton>
  );
}

function HostingCard({
  title,
  description,
  illustration,
  selected,
  locked,
  lockedLabel,
  onSelect,
}: {
  title: string;
  description: string;
  illustration?: React.ReactNode;
  selected: boolean;
  locked?: boolean;
  lockedLabel?: string;
  onSelect: () => void;
}) {
  return (
    <Form.CardButton
      role="radio"
      aria-checked={selected}
      selected={selected}
      disabled={locked}
      onClick={onSelect}
      sx={{ height: "100%" }}
    >
      <Form.CardContent sx={{ width: "100%", height: "100%", p: 2 }}>
        <Stack direction="row" spacing={2} alignItems="center">
          <Box
            sx={{
              width: 120,
              height: 96,
              flexShrink: 0,
              display: { xs: "none", sm: "flex" },
              alignItems: "center",
              justifyContent: "center",
              borderRadius: 1,
              bgcolor: "action.hover",
              opacity: locked ? 0.6 : 1,
            }}
          >
            {illustration}
          </Box>
          <Box sx={{ flex: 1, minWidth: 0 }}>
            <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap">
              <Typography variant="h6" component="h3">
                {title}
              </Typography>
              {locked && lockedLabel && (
                <Chip size="small" variant="outlined" color="warning" icon={<Lock size={12} />} label={lockedLabel} />
              )}
            </Stack>
            <Typography variant="body2" color="text.secondary">
              {description}
            </Typography>
          </Box>
          <RadioMark selected={selected} />
        </Stack>
      </Form.CardContent>
    </Form.CardButton>
  );
}

/**
 * The organization's Home page: a quick start that asks what to create (and,
 * for an agent, where it will run), then sends you to that resource's own
 * create form. Resource counts and links come from the modules that own the
 * resources, the same way the organization overview's cards do.
 */
export const Home: React.FC = () => {
  const { orgId = "" } = useParams<{ orgId: string }>();
  const navigate = useNavigate();
  const location = useLocation();
  const footer = usePageFooter();
  const { userInfo } = useAuthHooks();
  const summaries = useResourceSummaries();
  const agentTypes = useAgentTypes();
  const { canWrite: canWriteProject } = useResourceAccess("project");

  const [summaryStates, setSummaryStates] = useState<Record<string, ResourceSummaryState>>({});
  const reportSummary = useCallback((key: string, state: ResourceSummaryState) => {
    setSummaryStates((prev) => ({ ...prev, [key]: state }));
  }, []);
  const [failed, setFailed] = useState<ReadonlySet<string>>(new Set());
  const failSummary = useCallback((key: string) => {
    setFailed((prev) => new Set(prev).add(key));
  }, []);

  const { data: agents, isLoading: isLoadingAgents } = useListOrgAgents({ orgName: orgId });
  const { data: projects } = useListProjects({ orgName: orgId });
  const projectList = useMemo(() => projects?.list ?? [], [projects]);

  const [kind, setKind] = useState<ResourceKind>("agent");
  const [agentTypeKey, setAgentTypeKey] = useState<string>();
  const [projectChoice, setProjectChoice] = useState<string>();

  const summaryOf = (pluginId: string) => {
    const summary = summaries.find((s) => s.pluginId === pluginId);
    return summary && !failed.has(summary.key)
      ? { summary, state: summaryStates[summary.key] }
      : undefined;
  };
  const mcp = summaryOf("mcp-proxies");
  const llm = summaryOf("llm-providers");

  const options: ResourceOption[] = [
    {
      kind: "agent",
      title: "Agent",
      description: "Build or register an agent and give it model and tool access.",
      icon: <Bot size={22} />,
      count: isLoadingAgents ? undefined : agents?.agents.length ?? 0,
    },
    ...(mcp
      ? [{
          kind: "mcp" as const,
          title: "MCP server",
          description: "Put a tool server behind the gateway and control which tools agents can call.",
          icon: <Server size={22} />,
          count: mcp.state?.isLoading ? undefined : mcp.state?.count ?? (mcp.state ? 0 : undefined),
        }]
      : []),
    ...(llm
      ? [{
          kind: "llm" as const,
          title: "LLM provider",
          description: "Connect a provider, set budgets and guardrails, share models with teams.",
          icon: <Brain size={22} />,
          count: llm.state?.isLoading ? undefined : llm.state?.count ?? (llm.state ? 0 : undefined),
        }]
      : []),
  ];

  // The selected agent type: the user's pick, else the first one offered.
  const agentType: AgentTypeOption | undefined =
    agentTypes.find((t) => t.key === agentTypeKey) ?? agentTypes[0];
  // Only the external type exists without the agent runtime module, so a
  // locked "platform-hosted" card shows what installing it would add.
  const showLockedHosting = agentTypes.length < 2;
  const projectName = projectChoice ?? projectList[0]?.metadata.name;

  const selectedOption = options.find((o) => o.kind === kind) ?? options[0];

  let ctaLabel = "";
  let summaryLine = selectedOption?.title ?? "";
  let onCreate: (() => void) | undefined;
  let ctaDisabled = false;

  if (kind === "agent") {
    summaryLine = `Agent${agentType ? ` · ${agentType.title.replace("Externally-Hosted", "Externally hosted")}` : ""}`;
    ctaLabel = agentType?.ctaLabel ?? "Create agent";
    if (!canWriteProject && projectList.length === 0) ctaDisabled = true;
    onCreate = () => {
      if (projectName && agentType) {
        navigate(generatePath(agentType.route.path, { orgId, projectId: projectName }), {
          state: returnToState(location),
        });
      } else {
        // An agent lives in a project, so an organization without one starts there.
        navigate(generatePath(orgRoutes.children.newProject.path, { orgId }), {
          state: returnToState(location),
        });
      }
    };
    if (!projectName) ctaLabel = "Create a project first";
  } else {
    const target = kind === "mcp" ? mcp : llm;
    ctaLabel = target?.state?.actionLabel ?? "Continue";
    ctaDisabled = !target?.state;
    onCreate = () => {
      if (target?.state) navigate(target.state.to, { state: returnToState(location) });
    };
  }

  return (
    <PageContent fullWidth footer={footer}>
      {summaries.map((summary) => (
        <ResourceSummaryBoundary key={summary.key} summaryKey={summary.key} onFail={failSummary}>
          <ResourceSummaryProbe
            summaryKey={summary.key}
            useSummary={summary.useSummary}
            onReport={reportSummary}
          />
        </ResourceSummaryBoundary>
      ))}
      <Stack spacing={{ xs: 3, md: 4 }}>
        <Stack spacing={1}>
          <Typography variant="h1" component="h1" sx={{ fontWeight: 600 }}>
            {greeting()}
            {userInfo?.givenName && (
              <>
                {", "}
                <Box component="span" sx={{ color: "primary.main" }}>
                  {userInfo.givenName}
                </Box>
              </>
            )}
          </Typography>
          <Typography variant="body1" color="text.secondary">
            Create something new below, or pick up where your teams left off.
          </Typography>
        </Stack>

        <Card variant="outlined">
          <Box sx={{ px: { xs: 2, md: 3 }, py: 2.5 }}>
            <Typography variant="h4" component="h2" sx={{ fontWeight: 600 }}>
              Quick start
            </Typography>
            <Typography variant="body2" color="text.secondary">
              Choose what to create. You&apos;ll fill in the details on the next page.
            </Typography>
          </Box>
          <Divider />

          <Stack spacing={3} sx={{ px: { xs: 2, md: 3 }, py: 3 }}>
            <Stack spacing={1.5}>
              <Typography variant="caption" sx={sectionLabelSx}>
                1 · What do you want to create?
              </Typography>
              <Box
                role="radiogroup"
                aria-label="What do you want to create?"
                sx={{
                  display: "grid",
                  gap: 2,
                  gridTemplateColumns: {
                    xs: "1fr",
                    sm: "repeat(2, minmax(0, 1fr))",
                    lg: `repeat(${options.length}, minmax(0, 1fr))`,
                  },
                }}
              >
                {options.map((option) => (
                  <ResourceChoiceCard
                    key={option.kind}
                    option={option}
                    selected={option.kind === kind}
                    onSelect={() => setKind(option.kind)}
                  />
                ))}
              </Box>
            </Stack>

            {kind === "agent" && (
              <Stack spacing={1.5}>
                <Typography variant="caption" sx={sectionLabelSx}>
                  2 · Where will it run?
                </Typography>
                <Box
                  role="radiogroup"
                  aria-label="Where will it run?"
                  sx={{
                    display: "grid",
                    gap: 2,
                    gridTemplateColumns: { xs: "1fr", lg: "repeat(2, minmax(0, 1fr))" },
                  }}
                >
                  {agentTypes.map((type) => {
                    const Illustration = type.illustration;
                    return (
                      <HostingCard
                        key={type.key}
                        title={type.title.replace("Externally-Hosted", "Externally hosted")}
                        description={type.description}
                        illustration={<Illustration width={96} height={80} />}
                        selected={type.key === agentType?.key}
                        onSelect={() => setAgentTypeKey(type.key)}
                      />
                    );
                  })}
                  {showLockedHosting && (
                    <HostingCard
                      title="Platform-hosted agent"
                      description="Deploy and manage agents with full lifecycle support, including built-in CI/CD, scaling, observability, and governance."
                      selected={false}
                      locked
                      lockedLabel="Agent runtime module"
                      onSelect={() => undefined}
                    />
                  )}
                </Box>
                {projectList.length > 1 && (
                  <Box sx={{ maxWidth: 320 }}>
                    <TextInput
                      select
                      label="Project"
                      value={projectName ?? ""}
                      onChange={(event) => setProjectChoice(event.target.value)}
                    >
                      {projectList.map((project) => (
                        <MenuItem key={project.metadata.name} value={project.metadata.name}>
                          {project.spec.displayName || project.metadata.name}
                        </MenuItem>
                      ))}
                    </TextInput>
                  </Box>
                )}
              </Stack>
            )}
          </Stack>

          <Divider />
          <Stack
            direction="row"
            alignItems="center"
            justifyContent="space-between"
            spacing={2}
            sx={{ px: { xs: 2, md: 3 }, py: 2 }}
          >
            <Typography variant="body2" color="text.secondary">
              {summaryLine}
            </Typography>
            <Button variant="contained" onClick={onCreate} disabled={ctaDisabled}>
              {ctaLabel}
            </Button>
          </Stack>
        </Card>
      </Stack>
    </PageContent>
  );
};

export default Home;
