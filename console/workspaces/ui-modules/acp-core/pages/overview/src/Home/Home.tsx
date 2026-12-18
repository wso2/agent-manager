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

import React, { useCallback, useId, useMemo, useState } from "react";
import { generatePath, useLocation, useNavigate, useParams } from "react-router-dom";
import {
  alpha,
  Box,
  Button,
  Chip,
  Collapse,
  Dialog,
  Divider,
  Form,
  IconButton,
  PageContent,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { Brain, Cpu, Lock, Server, X } from "@wso2/oxygen-ui-icons-react";
import { useAuthHooks } from "@agent-management-platform/auth";
import { HostingDiagram, type HostingSubject, type HostingVariant } from "./HostingDiagram";
import { HomeHero } from "./HomeHero";
import { RecentResources } from "./RecentResources";
import { ProjectPickerDialog } from "./ProjectPickerDialog";
import {
  ResourceCard,
  type ResourceCardData,
} from "../OrganizationOverview/subComponents/ResourceCard";
import { prefersReducedMotion } from "../OrganizationOverview/motion";
import { useListAllProjects } from "@agent-management-platform/api-client";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import {
  absoluteRouteMap,
  type ResourceSummaryState,
} from "@agent-management-platform/types";
import {
  ModuleRequiredDialog,
  RadioMark,
  SecondaryText,
  returnToState,
  useAgentTypesState,
  usePageFooter,
  useResourceSummaries,
  type AgentTypeOption,
} from "@agent-management-platform/views";
import {
  ResourceSummaryBoundary,
  ResourceSummaryProbe,
} from "../OrganizationOverview/ResourceSummaryProbe";

const orgRoutes = absoluteRouteMap.children.org;

const noop = () => undefined;

/** What the add dialog is adding. */
type ResourceKind = "agent" | "mcp";

const sectionLabelSx = {
  letterSpacing: "0.08em",
  textTransform: "uppercase",
  color: "text.secondary",
  fontWeight: 500,
} as const;

/** An agent type's title in sentence case, as this page writes it everywhere. */
const hostingTitle = (title: string) =>
  title.replace("Externally-Hosted Agent", "Externally hosted agent");

export function HostingCard({
  title,
  description,
  variant,
  subject,
  selected,
  locked,
  lockedLabel,
  comingSoon,
  onSelect,
  onLockedClick,
}: {
  title: string;
  description: string;
  variant: HostingVariant;
  subject?: HostingSubject;
  selected: boolean;
  /** Shown but disabled: not built yet. */
  comingSoon?: boolean;
  /** Shown but not selectable: its module isn't installed. Choosing it calls onLockedClick. */
  locked?: boolean;
  lockedLabel?: string;
  onSelect: () => void;
  /** For a locked card: explain what it needs (ModuleRequiredDialog). */
  onLockedClick?: () => void;
}) {
  return (
    <Form.CardButton
      role="radio"
      aria-checked={selected}
      // Locked: never checked; choosing it explains what it needs instead.
      aria-haspopup={locked ? "dialog" : undefined}
      aria-disabled={comingSoon || undefined}
      disabled={comingSoon}
      selected={selected}
      onClick={comingSoon ? undefined : locked ? onLockedClick : onSelect}
      sx={(theme) => ({
        height: "100%",
        ...(selected && { bgcolor: alpha(theme.palette.primary.main, 0.06) }),
      })}
    >
      <Form.CardContent
        sx={{ width: "100%", height: "100%", p: 2, display: "flex", alignItems: "center" }}
      >
        <Stack direction="row" spacing={2.5} alignItems="center" sx={{ width: "100%" }}>
          <HostingDiagram variant={variant} subject={subject} />
          <Box sx={{ flex: 1, minWidth: 0 }}>
            <Stack direction="row" alignItems="center" spacing={1} flexWrap="wrap" useFlexGap>
              <Typography variant="h6" component="h3" fontWeight={600}>
                {title}
              </Typography>
              {comingSoon && (
                <Chip size="small" variant="outlined" color="primary" label="Coming soon" />
              )}
            </Stack>
            {locked && lockedLabel && (
              <Stack
                direction="row"
                alignItems="center"
                spacing={0.75}
                sx={{ mt: 0.5, color: "primary.main" }}
              >
                <Lock size={14} aria-hidden />
                <Typography variant="body2" fontWeight={600} color="inherit">
                  {lockedLabel}
                </Typography>
              </Stack>
            )}
            <SecondaryText sx={{ mt: 0.75 }}>{description}</SecondaryText>
          </Box>
          {!comingSoon && (
            <Box sx={{ alignSelf: "flex-start", flexShrink: 0 }}>
              <RadioMark selected={selected} />
            </Box>
          )}
        </Stack>
      </Form.CardContent>
    </Form.CardButton>
  );
}

/**
 * The organization's Home page: an add dialog that asks where an agent or MCP
 * server will run, then sends you to that resource's own create form. Resource
 * counts and links come from the modules that own the resources, the same way the
 * organization overview's cards do.
 */
export const Home: React.FC = () => {
  const { orgId = "" } = useParams<{ orgId: string }>();
  const navigate = useNavigate();
  const location = useLocation();
  const footer = usePageFooter();
  const { userInfo } = useAuthHooks();
  // Greeted by first name, else the sign-in username; with neither, just "Hello".
  const userName = userInfo?.givenName?.trim() || userInfo?.username?.trim();
  const summaries = useResourceSummaries();
  const { agentTypes, isPending: agentTypesPending } = useAgentTypesState();
  const { canWrite: canWriteProject } = useResourceAccess("project");
  const { canWrite: canWriteMcp } = useResourceAccess("mcp_server");

  const [summaryStates, setSummaryStates] = useState<Record<string, ResourceSummaryState>>({});
  const reportSummary = useCallback((key: string, state: ResourceSummaryState) => {
    setSummaryStates((prev) => ({ ...prev, [key]: state }));
  }, []);
  const [failed, setFailed] = useState<ReadonlySet<string>>(new Set());
  const failSummary = useCallback((key: string) => {
    setFailed((prev) => new Set(prev).add(key));
  }, []);

  const {
    data: projects,
    isLoading: isLoadingProjects,
    isError: projectsFailed,
  } = useListAllProjects({ orgName: orgId });
  const projectList = useMemo(() => projects?.list ?? [], [projects]);

  const [kind, setKind] = useState<ResourceKind>("agent");
  const [agentTypeKey, setAgentTypeKey] = useState<string>();
  const [projectPickerOpen, setProjectPickerOpen] = useState(false);
  const [runtimeDialogOpen, setRuntimeDialogOpen] = useState(false);
  const [chooserOpen, setChooserOpen] = useState(false);
  const chooserTitleId = useId();

  const summaryOf = (pluginId: string) => {
    const summary = summaries.find((s) => s.pluginId === pluginId);
    return summary && !failed.has(summary.key)
      ? { summary, state: summaryStates[summary.key] }
      : undefined;
  };
  const mcp = summaryOf("mcp-servers");
  const llm = summaryOf("llm-providers");
  const models = summaryOf("models");

  // The selected agent type: the user's pick, else the first one offered.
  const agentType: AgentTypeOption | undefined =
    agentTypes.find((t) => t.key === agentTypeKey) ?? agentTypes[0];
  // Only the external type exists without the agent runtime module, so a
  // locked "platform-hosted" card shows what installing it would add.
  // Only once the agent types have settled: while the runtime module activates the list
  // can hold just the external type, and the lock would be wrong.
  const showLockedHosting = !agentTypesPending && agentTypes.length < 2;
  // With one project the agent goes straight there; with more, the user picks one when
  // they continue (ProjectPickerDialog).
  const projectName = projectList[0]?.metadata.name;
  const projectOptions = useMemo(
    () =>
      projectList.map((p) => ({
        name: p.metadata.name,
        displayName: p.spec.displayName || p.metadata.name,
      })),
    [projectList],
  );
  const openAgentForm = (project: string) => {
    if (!agentType) return;
    navigate(generatePath(agentType.route.path, { orgId, projectId: project }), {
      state: returnToState(location),
    });
  };
  // Whether the org has projects is only known once the list has loaded.
  const projectsKnown = !isLoadingProjects && !projectsFailed;

  let ctaLabel = "";
  let summaryLine = "";
  let onCreate: (() => void) | undefined;
  let ctaDisabled = false;

  if (kind === "agent") {
    summaryLine = `Agent${agentType ? ` · ${hostingTitle(agentType.title)}` : ""}`;
    ctaLabel = agentType?.ctaLabel ?? "Create agent";
    // Wait for the projects. With a project, the agent needs a settled agent type to
    // create; without one, the user starts with a new project, which only a writer can.
    const noAgentType = agentTypesPending || !agentType;
    if (!projectsKnown || (projectName ? noAgentType : !canWriteProject)) {
      ctaDisabled = true;
    }
    onCreate = () => {
      if (!projectName) {
        // An agent lives in a project, so an organization without one starts there.
        navigate(generatePath(orgRoutes.children.newProject.path, { orgId }), {
          state: returnToState(location),
        });
      } else if (projectList.length > 1) {
        setProjectPickerOpen(true);
      } else {
        openAgentForm(projectName);
      }
    };
    if (isLoadingProjects) ctaLabel = "Loading projects…";
    else if (projectsFailed) ctaLabel = "Unable to load projects";
    else if (!projectName) ctaLabel = "Create a project first";
  } else {
    summaryLine = "MCP server · External MCP server";
    ctaLabel = mcp?.state?.actionLabel ?? "Continue";
    ctaDisabled = !mcp?.state;
    onCreate = () => {
      if (mcp?.state) navigate(mcp.state.to, { state: returnToState(location) });
    };
  }

  const listPath = (path: string) => generatePath(path, { orgId });
  const mcpListPath = listPath(orgRoutes.children.mcpServers.path);
  const mcpCanAdd = !!mcp?.state && canWriteMcp;
  const sideCards: ResourceCardData[] = [
    ...(llm
      ? [{
          icon: <Brain size={26} />,
          title: "LLM service providers",
          count: llm.state?.count,
          loading: !llm.state || llm.state.isLoading,
          description: "Govern the models your agents call. Set up once for the organization.",
          // The module's own link: its add form for those who may add one, else its list.
          actionLabel: llm.state?.actionLabel ?? "Add an LLM provider",
          to: llm.state?.to ?? listPath(orgRoutes.children.llmProviders.path),
          linkState: returnToState(location),
        }]
      : []),
    ...(mcp
      ? [{
          icon: <Server size={26} />,
          title: "MCP servers",
          count: mcp.state?.count,
          loading: !mcp.state || mcp.state.isLoading,
          description: "Govern the MCP tools your agents can call. Registered once and shared.",
          ...(mcpCanAdd
            ? {
                actionLabel: "Add an MCP server",
                to: mcp.state!.to,
                onAction: () => {
                  setKind("mcp");
                  setChooserOpen(true);
                },
              }
            : {
                actionLabel: "Manage MCP servers",
                to: mcpListPath,
              }),
        }]
      : []),
    // From the Models module's summary, as for LLM providers: hidden without model_read.
    ...(models
      ? [{
          icon: <Cpu size={26} />,
          title: "Models",
          count: models.state?.count,
          loading: !models.state || models.state.isLoading,
          description: "Add a model from a connected provider with pricing and rate limits.",
          // Its add page for those who may add one, else its list.
          actionLabel: models.state?.actionLabel ?? "View models",
          to: models.state?.to ?? listPath(orgRoutes.children.models.path),
          linkState: returnToState(location),
        }]
      : []),
  ];

  return (
    <PageContent fullWidth footer={footer}>
      <ProjectPickerDialog
        open={projectPickerOpen}
        projects={projectOptions}
        actionLabel={agentType?.ctaLabel ?? "Create agent"}
        onContinue={(project) => {
          setProjectPickerOpen(false);
          openAgentForm(project);
        }}
        onClose={() => setProjectPickerOpen(false)}
      />
      <ModuleRequiredDialog
        itemLabel={runtimeDialogOpen ? "Platform-hosted agent" : null}
        module="Agent Runtime"
        // TODO(docs): pass docsPath to the docs page on turning the runtime module on, once
        // the docs site publishes one; until then "How to enable" opens the docs home.
        adds={["Platform-hosted agents", "Built-in CI/CD", "Scaling"]}
        highlight="Platform-hosted agents"
        onClose={() => setRuntimeDialogOpen(false)}
      />
      <Dialog
        open={chooserOpen}
        onClose={() => setChooserOpen(false)}
        maxWidth="lg"
        fullWidth
        aria-labelledby={chooserTitleId}
      >
        <Stack
          direction="row"
          alignItems="flex-start"
          spacing={2}
          sx={{ px: { xs: 2, md: 3 }, pt: 3 }}
        >
          <Stack spacing={0.5} sx={{ flex: 1, minWidth: 0 }}>
            <Typography id={chooserTitleId} variant="h5" component="h2">
              {kind === "mcp" ? "Add an MCP server" : "Add an agent"}
            </Typography>
            <SecondaryText>
              {kind === "mcp"
                ? "Register an MCP server that runs elsewhere. Platform hosting is coming soon."
                : "Connect an agent that runs elsewhere, or deploy one on the platform."}
            </SecondaryText>
          </Stack>
          <IconButton aria-label="Close" onClick={() => setChooserOpen(false)} size="small">
            <X size={18} />
          </IconButton>
        </Stack>
        <Stack sx={{ px: { xs: 2, md: 3 }, pb: 3 }}>
          <Collapse
            in={kind === "agent"}
            timeout={prefersReducedMotion() ? 0 : "auto"}
            unmountOnExit
          >
            <Stack spacing={1.5} sx={{ pt: 2.5 }}>
              <Typography variant="caption" sx={sectionLabelSx}>
                Who manages the runtime?
              </Typography>
              <Box
                role="radiogroup"
                aria-label="Who manages the runtime?"
                sx={{
                  display: "grid",
                  gap: 2,
                  gridTemplateColumns: { xs: "1fr", lg: "repeat(2, minmax(0, 1fr))" },
                }}
              >
                {agentTypes.map((type) => (
                  <HostingCard
                    key={type.key}
                    title={hostingTitle(type.title)}
                    description={type.description}
                    // The connect-existing type runs outside; the runtime module's
                    // runs on the platform.
                    variant={type.pluginId === "external-agent" ? "external" : "platform"}
                    selected={type.key === agentType?.key}
                    onSelect={() => setAgentTypeKey(type.key)}
                  />
                ))}
                {showLockedHosting && (
                  <HostingCard
                    title="Platform-hosted agent"
                    description="Deploy and manage agents with full lifecycle support, including built-in CI/CD, scaling, observability, and governance."
                    variant="platform"
                    selected={false}
                    onLockedClick={() => setRuntimeDialogOpen(true)}
                    locked
                    lockedLabel="Agent runtime module"
                    onSelect={() => undefined}
                  />
                )}
              </Box>
            </Stack>
          </Collapse>

          <Collapse
            in={kind === "mcp"}
            timeout={prefersReducedMotion() ? 0 : "auto"}
            unmountOnExit
          >
            <Stack spacing={1.5} sx={{ pt: 2.5 }}>
              <Typography variant="caption" sx={sectionLabelSx}>
                Who manages the runtime?
              </Typography>
              <Box
                role="radiogroup"
                aria-label="Who manages the MCP server's runtime?"
                sx={{
                  display: "grid",
                  gap: 2,
                  gridTemplateColumns: { xs: "1fr", lg: "repeat(2, minmax(0, 1fr))" },
                }}
              >
                <HostingCard
                  title="External MCP server"
                  description="Register an MCP server running outside the platform and let your agents use its tools."
                  variant="external"
                  subject="mcp"
                  selected
                  onSelect={() => undefined}
                />
                <HostingCard
                  title="Platform-hosted MCP server"
                  description="Deploy and run MCP servers on the platform, with built-in scaling, observability, and governance."
                  variant="platform"
                  subject="mcp"
                  selected={false}
                  comingSoon
                  onSelect={() => undefined}
                />
              </Box>
            </Stack>
          </Collapse>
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
      </Dialog>
      {summaries.map((summary) => (
        <ResourceSummaryBoundary key={summary.key} summaryKey={summary.key} onFail={failSummary}>
          <ResourceSummaryProbe
            summaryKey={summary.key}
            useSummary={summary.useSummary}
            onReport={reportSummary}
          />
        </ResourceSummaryBoundary>
      ))}
      <Stack spacing={2.5} useFlexGap>
        <Stack spacing={0.5}>
          <Typography variant="h1" component="h1" sx={{ fontWeight: 600, lineHeight: 1.15 }}>
            Hello
            {userName && (
              <>
                {", "}
                <Box component="span" sx={{ color: "primary.main" }}>
                  {userName}
                </Box>
              </>
            )}
          </Typography>
          <Typography variant="body1" color="text.secondary">
            Deploy AI agents, connect them to models and tools, then observe them on one platform.
          </Typography>
        </Stack>

        <RecentResources orgId={orgId} mcp={!!mcp} llm={!!llm} />
        <Box
          sx={{
            display: "grid",
            gap: 2,
            gridTemplateColumns: { xs: "1fr", lg: "minmax(0, 2fr) minmax(0, 1fr)" },
          }}
        >
          <HomeHero
            onAdd={() => {
              setKind("agent");
              setChooserOpen(true);
            }}
          />
          <Stack spacing={2} sx={{ "& > *": { flex: 1 } }}>
            {sideCards.map((card, index) => (
              <ResourceCard
                key={card.title}
                card={card}
                index={index}
                leaving={false}
                onPause={noop}
                dense
              />
            ))}
          </Stack>
        </Box>
      </Stack>
    </PageContent>
  );
};

export default Home;
