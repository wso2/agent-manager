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

import React, { useMemo } from "react";
import {
  NESTED_CARD_SX,
  DonutIcon,
  DonutColor,
  getDonutColorForPercent,
  SectionHeader,
  useAgentSetupState,
} from "@agent-management-platform/shared-component";
import {
  Box,
  Card,
  Divider,
  Skeleton,
  Stack,
  Typography,
  useTheme,
} from "@wso2/oxygen-ui";
import { AreaChart } from "@wso2/oxygen-ui-charts-react";
import {
  useListAgentDeployments,
  useRuntimeConfig,
  useTraceList,
} from "@agent-management-platform/api-client";
import {
  absoluteRouteMap,
  TraceListTimeRange,
} from "@agent-management-platform/types";
import { format } from "date-fns";
import { generatePath } from "react-router-dom";

interface EnvObservabilitySectionProps {
  orgId: string;
  projectId: string;
  agentId: string;
  envId: string;
  external?: boolean;
}

// The dividers between the metrics run vertically side by side and horizontally once stacked.
const METRIC_DIVIDER_SX = {
  borderRightWidth: { xs: 0, md: 1 },
  borderBottomWidth: { xs: 1, md: 0 },
};

const formatTokens = (n: number): string =>
  n >= 1000 ? `${(n / 1000).toFixed(1)}k` : `${n}`;

const formatDuration = (nanos: number): string => {
  const ms = nanos / 1_000_000;
  if (ms < 1000) return `${Math.round(ms)}ms`;
  return `${(ms / 1000).toFixed(1)}s`;
};

// One metric of the Traces card: its label over the value, with a chart beside them.
const Metric: React.FC<{
  label: string;
  value: string;
  isLoading?: boolean;
  chart: React.ReactNode;
}> = ({ label, value, isLoading, chart }) => (
  <Box
    sx={{
      flex: 1,
      minWidth: 0,
      display: "flex",
      alignItems: "center",
      justifyContent: "space-between",
      gap: 1,
    }}
  >
    <Box>
      <Typography variant="body2" color="text.secondary">
        {label}
      </Typography>
      {isLoading ? (
        <Skeleton variant="text" width={56} height={30} />
      ) : (
        <Typography variant="h6" lineHeight={1.25}>
          {value}
        </Typography>
      )}
    </Box>
    {chart}
  </Box>
);

const Sparkline: React.FC<{
  points: Array<{ time: string; value: number }>;
  color?: string;
  isLoading?: boolean;
}> = ({ points, color = "currentColor", isLoading }) =>
  isLoading ? (
    <Skeleton variant="rounded" width={120} height={40} />
  ) : (
    <AreaChart
      data={points}
      xAxisDataKey="time"
      height={40}
      width={120}
      xAxis={{ show: false }}
      yAxis={{ show: false }}
      grid={{ show: false }}
      tooltip={{ show: false }}
      legend={{ show: false }}
      margin={{ top: 4, right: 0, bottom: 0, left: 0 }}
      areas={[
        {
          dataKey: "value",
          stroke: color,
          fill: color,
          fillOpacity: 0.15,
          dot: false,
          activeDot: false,
          connectNulls: true,
          isAnimationActive: false,
          type: "monotone",
        },
      ]}
    />
  );

// The Traces card's width, so a notice and the card it gives way to line up.
const NOTICE_CARD_SX = {
  ...NESTED_CARD_SX,
  width: { xs: "100%", lg: "75%" },
  mb: 1.5,
  px: 2.5,
  py: 1.75,
  display: "flex",
  alignItems: "center",
  gap: 2,
};

// The notice's "View all" link to the trace history, sized like the Traces card's.
const NOTICE_LINK_SX = { py: 0.25, flexShrink: 0 };

interface TracesNoticeProps {
  tracesHref: string;
}

// Shown in place of the Traces card when the last 24 hours have no trace: a pulse that
// keeps drawing itself, with expanding rings, while the agent waits for a request. The
// window is only a day, so it doesn't claim the agent never handled one, and it keeps
// the link to the full trace history.
const NoRecentTraces: React.FC<TracesNoticeProps> = ({ tracesHref }) => (
  <Card
    variant="outlined"
    sx={{
      ...NOTICE_CARD_SX,
      "@keyframes waitRing": {
        "0%": { transform: "scale(1)", opacity: 0.55 },
        "100%": { transform: "scale(1.9)", opacity: 0 },
      },
      "@keyframes waitTrace": {
        "0%": { strokeDashoffset: 48 },
        "45%, 60%": { strokeDashoffset: 0 },
        "100%": { strokeDashoffset: -48 },
      },
      "& .wait-ring": {
        position: "absolute",
        inset: 0,
        borderRadius: "50%",
        border: 1,
        borderColor: "primary.main",
        opacity: 0.55,
        animation: "waitRing 2.4s cubic-bezier(0.4, 0, 0.2, 1) infinite",
      },
      "& .wait-ring--delay": { animationDelay: "1.2s" },
      "& .wait-trace": {
        strokeDasharray: 48,
        animation: "waitTrace 2.4s ease-in-out infinite",
      },
      "@media (prefers-reduced-motion: reduce)": {
        "& .wait-ring": { animation: "none", opacity: 0 },
        "& .wait-trace": { animation: "none", strokeDashoffset: 0 },
      },
    }}
  >
    <Box
      aria-hidden
      sx={{ position: "relative", width: 36, height: 36, flexShrink: 0 }}
    >
      <span className="wait-ring" />
      <span className="wait-ring wait-ring--delay" />
      <Box
        sx={(theme) => ({
          position: "absolute",
          inset: 0,
          borderRadius: "50%",
          display: "flex",
          alignItems: "center",
          justifyContent: "center",
          bgcolor: `rgba(${theme.vars?.palette.primary.mainChannel} / 0.12)`,
          color: "primary.main",
        })}
      >
        <svg
          width={18}
          height={18}
          viewBox="0 0 24 24"
          fill="none"
          strokeWidth={2}
          strokeLinecap="round"
          strokeLinejoin="round"
        >
          <path
            d="M3 12h4l3-8 4 16 3-8h4"
            stroke="currentColor"
            strokeOpacity={0.25}
          />
          <path
            className="wait-trace"
            d="M3 12h4l3-8 4 16 3-8h4"
            stroke="currentColor"
            pathLength={48}
          />
        </svg>
      </Box>
    </Box>
    <Box
      sx={{
        display: "flex",
        flexDirection: "column",
        gap: 0.25,
        minWidth: 0,
        flex: 1,
      }}
    >
      <Typography variant="body2" color="text.primary">
        No traces in the last 24 hours
      </Typography>
      <Typography variant="caption" color="text.secondary">
        Tokens, success rate and latency appear here once the agent handles a
        request.
      </Typography>
    </Box>
    <SectionHeader
      viewAllHref={tracesHref}
      viewAllSx={NOTICE_LINK_SX}
      mt={0}
      mb={0}
    />
  </Card>
);

// Shown in place of the Traces card when the traces could not be loaded, so a failed
// request doesn't read as an agent with no traffic.
const TracesLoadError: React.FC<TracesNoticeProps> = ({ tracesHref }) => (
  <Card variant="outlined" role="alert" sx={NOTICE_CARD_SX}>
    <Box
      sx={{
        display: "flex",
        flexDirection: "column",
        gap: 0.25,
        minWidth: 0,
        flex: 1,
      }}
    >
      <Typography variant="body2" color="error.main">
        Couldn&apos;t load traces
      </Typography>
      <Typography variant="caption" color="text.secondary">
        Tokens, success rate and latency can&apos;t be shown right now. They
        load again on the next refresh.
      </Typography>
    </Box>
    <SectionHeader
      viewAllHref={tracesHref}
      viewAllSx={NOTICE_LINK_SX}
      mt={0}
      mb={0}
    />
  </Card>
);

export const EnvObservabilitySection: React.FC<
  EnvObservabilitySectionProps
> = ({ orgId, projectId, agentId, envId, external = false }) => {
  const theme = useTheme();
  const { data: deployments } = useListAgentDeployments(
    { orgName: orgId, projName: projectId, agentName: agentId },
    { enabled: !external },
  );
  const deploymentStatus = deployments?.[envId]?.status;

  // Observability is only meaningful once a deployment exists in a running,
  // failed, or suspended state — there are no metrics or traces to show while
  // an internal agent is not-deployed or still deploying. External agents have
  // no deployment lifecycle, so they are always observable.
  const hasObservableDeployment =
    deploymentStatus === "active" ||
    deploymentStatus === "error" ||
    deploymentStatus === "failed" ||
    deploymentStatus === "suspended";
  const hideObservability = !external && !hasObservableDeployment;

  const {
    traceList,
    isLoading: isTracesLoading,
    isError: isTracesError,
  } = useTraceList(
    orgId,
    projectId,
    agentId,
    envId,
    TraceListTimeRange.ONE_DAY,
    10,
    "desc",
    undefined,
    undefined,
    { enableAutoRefresh: true, enabled: !hideObservability },
  );

  const traces = useMemo(() => traceList?.traces ?? [], [traceList]);
  const { status: setupStatus } = useAgentSetupState(
    orgId,
    projectId,
    agentId,
    envId,
  );
  // The setup checklist is an AI Gateway panel; without the module it never shows.
  const { data: runtimeConfig } = useRuntimeConfig();
  const hasChecklist = Boolean(runtimeConfig?.modules?.includes("ai-gateway"));
  // Lays the card out under the checklist only once it shows: while the setup state
  // loads, the agent map's placeholder sits below this card and needs its gap.
  const checklistShown = hasChecklist && setupStatus === "needed";
  // Still may show: the empty-traces notice waits, so it doesn't flash and give way.
  const checklistMayShow = hasChecklist && setupStatus !== "done";

  const latencyPoints = useMemo(
    () =>
      [...traces].reverse().map((t) => ({
        time: format(new Date(t.startTime), "HH:mm"),
        value: Math.round(t.durationInNanos / 1_000_000),
      })),
    [traces],
  );

  const avgLatencyNanos = traces.length
    ? traces.reduce((sum, t) => sum + t.durationInNanos, 0) / traces.length
    : null;

  const tokenPoints = useMemo(
    () =>
      [...traces]
        .reverse()
        .filter((t) => t.tokenUsage?.totalTokens != null)
        .map((t) => ({
          time: format(new Date(t.startTime), "HH:mm"),
          value: t.tokenUsage!.totalTokens!,
        })),
    [traces],
  );

  const avgTokens = (() => {
    const withTokens = traces.filter((t) => t.tokenUsage?.totalTokens != null);
    return withTokens.length
      ? Math.round(
          withTokens.reduce(
            (sum, t) => sum + (t.tokenUsage?.totalTokens ?? 0),
            0,
          ) / withTokens.length,
        )
      : null;
  })();

  // Over the traces that report a status; none do on a trace store without one.
  const withStatus = traces.filter((t) => t.status != null);
  const successRate = withStatus.length
    ? (withStatus.filter((t) => t.status!.errorCount === 0).length /
        withStatus.length) *
      100
    : null;
  const successRateColor: DonutColor = getDonutColorForPercent(successRate);

  // The list is capped at 10 (see the useTraceList call below) — once the
  // environment has more than that in the last 24h, the tooltip should say
  // so instead of implying these stats cover everything in the window.
  const isTraceListTruncated = (traceList?.totalCount ?? 0) > traces.length;
  const tracesInfoTooltip = isTraceListTruncated
    ? "Showing the last 10 traces from the last 24 hours."
    : "Showing traces from the last 24 hours.";

  const tracesHref = generatePath(
    absoluteRouteMap.children.org.children.projects.children.agents.children
      .environment.children.observability.children.traces.path,
    { orgId, projectId, agentId, envId },
  );

  // Nothing to surface for a not-deployed / deploying internal environment.
  if (hideObservability) {
    return null;
  }

  if (!isTracesLoading && traces.length === 0) {
    // While the agent still shows its setup checklist, the checklist is the next step:
    // waiting for a request it can't serve yet would only add noise.
    if (checklistMayShow) {
      return null;
    }
    // A failed request is not an empty window; traces already on screen stay through
    // a failed refresh.
    return isTracesError ? (
      <TracesLoadError tracesHref={tracesHref} />
    ) : (
      <NoRecentTraces tracesHref={tracesHref} />
    );
  }

  return (
    <>
      {checklistShown && <Divider sx={{ my: 2 }} />}
      <Box sx={{ width: { xs: "100%", lg: "75%" } }}>
        <Card
          variant="outlined"
          sx={{
            ...NESTED_CARD_SX,
            width: "100%",
            mb: checklistShown ? 0 : 1.5,
            px: 2.5,
            pt: 1,
            pb: 1.5,
          }}
        >
          <SectionHeader
            title="Traces"
            titleInfo={tracesInfoTooltip}
            viewAllHref={tracesHref}
            titleSx={{
              fontSize: "0.875rem",
              fontWeight: 700,
              textTransform: "none",
              letterSpacing: 0,
            }}
            viewAllSx={{ py: 0.25 }}
            mt={0}
            mb={0}
          />
          <Stack
            direction={{ xs: "column", md: "row" }}
            spacing={3}
            divider={
              <Divider flexItem orientation="vertical" sx={METRIC_DIVIDER_SX} />
            }
          >
            <Metric
              label="Average tokens"
              value={avgTokens !== null ? formatTokens(avgTokens) : "—"}
              isLoading={isTracesLoading}
              chart={
                <Sparkline
                  points={tokenPoints}
                  color={theme.vars?.palette?.warning?.main}
                  isLoading={isTracesLoading}
                />
              }
            />
            <Metric
              label="Success rate"
              value={successRate !== null ? `${successRate.toFixed(1)}%` : "—"}
              isLoading={isTracesLoading}
              chart={
                isTracesLoading ? (
                  <Skeleton variant="circular" width={40} height={40} />
                ) : (
                  <DonutIcon
                    percent={successRate ?? 0}
                    color={successRateColor}
                    size={40}
                  />
                )
              }
            />
            <Metric
              label="Average latency"
              value={
                avgLatencyNanos !== null ? formatDuration(avgLatencyNanos) : "—"
              }
              isLoading={isTracesLoading}
              chart={
                <Sparkline
                  points={latencyPoints}
                  color={theme.vars?.palette?.info?.main}
                  isLoading={isTracesLoading}
                />
              }
            />
          </Stack>
        </Card>
      </Box>
    </>
  );
};
