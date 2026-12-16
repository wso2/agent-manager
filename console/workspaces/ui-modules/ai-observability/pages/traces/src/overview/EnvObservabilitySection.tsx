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
  getDonutColorForPercent,
  OverviewCardHeader,
  useAgentSetupState,
} from "@agent-management-platform/shared-component";
import { Box, Skeleton, Typography, useTheme } from "@wso2/oxygen-ui";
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

const formatTokens = (n: number): string =>
  n >= 1000 ? `${(n / 1000).toFixed(1)}k` : `${n}`;

const formatDuration = (nanos: number): string => {
  const ms = nanos / 1_000_000;
  if (ms < 1000) return `${Math.round(ms)}ms`;
  return `${(ms / 1000).toFixed(1)}s`;
};

// The height of what sits under each metric's value: a sparkline or a bar.
const CHART_HEIGHT = 28;

// One metric of the Traces section: its label, the value, and a chart under them.
const Metric: React.FC<{
  label: string;
  value: string;
  valueColor?: string;
  isLoading?: boolean;
  chart: React.ReactNode;
}> = ({ label, value, valueColor = "text.primary", isLoading, chart }) => (
  <Box sx={{ flex: 1, minWidth: 0 }}>
    <Typography variant="body2" color="text.secondary" noWrap>
      {label}
    </Typography>
    {isLoading ? (
      <Skeleton variant="text" width={56} height={32} />
    ) : (
      <Typography
        variant="h6"
        fontWeight={700}
        lineHeight={1.4}
        color={valueColor}
        sx={{ fontVariantNumeric: "tabular-nums" }}
      >
        {value}
      </Typography>
    )}
    <Box mt={0.5} height={CHART_HEIGHT} display="flex" alignItems="center">
      {chart}
    </Box>
  </Box>
);

const Sparkline: React.FC<{
  points: Array<{ time: string; value: number }>;
  color?: string;
  isLoading?: boolean;
}> = ({ points, color = "currentColor", isLoading }) =>
  isLoading ? (
    <Skeleton variant="rounded" width="100%" height={CHART_HEIGHT} />
  ) : (
    <AreaChart
      data={points}
      xAxisDataKey="time"
      height={CHART_HEIGHT}
      width="100%"
      xAxis={{ show: false }}
      yAxis={{ show: false }}
      grid={{ show: false }}
      tooltip={{ show: false }}
      legend={{ show: false }}
      margin={{ top: 2, right: 0, bottom: 2, left: 0 }}
      areas={[
        {
          dataKey: "value",
          stroke: color,
          fill: color,
          fillOpacity: 0.08,
          dot: false,
          activeDot: false,
          connectNulls: true,
          isAnimationActive: false,
          type: "monotone",
        },
      ]}
    />
  );

// The success rate as a bar, filled in the rate's colour.
const RateBar: React.FC<{ percent: number | null; color: string; isLoading?: boolean }> = ({
  percent,
  color,
  isLoading,
}) =>
  isLoading ? (
    <Skeleton variant="rounded" width="100%" height={6} />
  ) : (
    <Box
      role="presentation"
      sx={{ width: "100%", height: 6, borderRadius: 3, bgcolor: "action.selected", overflow: "hidden" }}
    >
      <Box sx={{ width: `${percent ?? 0}%`, height: "100%", borderRadius: 3, bgcolor: color }} />
    </Box>
  );

interface TracesNoticeProps {
  tracesHref: string;
}

// The Traces header with its link to the trace history, over every state of the section.
const TracesHeader: React.FC<TracesNoticeProps & { info?: string }> = ({ tracesHref, info }) => (
  <OverviewCardHeader
    title="Traces"
    titleInfo={info}
    actionHref={tracesHref}
    actionLabel="View all"
  />
);

// Shown in place of the metrics when the last 24 hours have no trace: a pulse that
// keeps drawing itself, with expanding rings, while the agent waits for a request. The
// window is only a day, so it doesn't claim the agent never handled one, and it keeps
// the link to the full trace history.
const NoRecentTraces: React.FC<TracesNoticeProps> = ({ tracesHref }) => (
  <Box>
    <TracesHeader tracesHref={tracesHref} />
    <Box
      sx={{
        mt: 1,
        display: "flex",
        alignItems: "center",
        gap: 2,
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
      <Box aria-hidden sx={{ position: "relative", width: 36, height: 36, flexShrink: 0 }}>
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
            <path d="M3 12h4l3-8 4 16 3-8h4" stroke="currentColor" strokeOpacity={0.25} />
            <path
              className="wait-trace"
              d="M3 12h4l3-8 4 16 3-8h4"
              stroke="currentColor"
              pathLength={48}
            />
          </svg>
        </Box>
      </Box>
      <Box sx={{ display: "flex", flexDirection: "column", gap: 0.25, minWidth: 0, flex: 1 }}>
        <Typography variant="body2" color="text.primary">
          No traces in the last 24 hours
        </Typography>
        <Typography variant="caption" color="text.secondary">
          Tokens, success rate and latency appear here once the agent handles a request.
        </Typography>
      </Box>
    </Box>
  </Box>
);

// Shown in place of the metrics when the traces could not be loaded, so a failed
// request doesn't read as an agent with no traffic.
const TracesLoadError: React.FC<TracesNoticeProps> = ({ tracesHref }) => (
  <Box role="alert">
    <TracesHeader tracesHref={tracesHref} />
    <Box sx={{ mt: 1, display: "flex", flexDirection: "column", gap: 0.25 }}>
      <Typography variant="body2" color="error.main">
        Couldn&apos;t load traces
      </Typography>
      <Typography variant="caption" color="text.secondary">
        Tokens, success rate and latency can&apos;t be shown right now. They load again on
        the next refresh.
      </Typography>
    </Box>
  </Box>
);

/**
 * The agent's recent traces: a section of the overview's side card, below Evaluations.
 * Average tokens, success rate and average latency over the last 24 hours, each with a
 * sparkline or bar.
 */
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
  const successColor = `${getDonutColorForPercent(successRate)}.main`;

  // The list is capped at 10 (see the useTraceList call above) — once the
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
    <Box>
      <TracesHeader tracesHref={tracesHref} info={tracesInfoTooltip} />
      <Box display="flex" gap={2.5} mt={0.5}>
        <Metric
          label="Avg tokens"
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
          label="Success"
          value={successRate !== null ? `${Math.round(successRate)}%` : "—"}
          valueColor={successRate !== null ? successColor : undefined}
          isLoading={isTracesLoading}
          chart={
            <RateBar percent={successRate} color={successColor} isLoading={isTracesLoading} />
          }
        />
        <Metric
          label="Avg latency"
          value={avgLatencyNanos !== null ? formatDuration(avgLatencyNanos) : "—"}
          isLoading={isTracesLoading}
          chart={
            <Sparkline
              points={latencyPoints}
              color={theme.vars?.palette?.text?.secondary}
              isLoading={isTracesLoading}
            />
          }
        />
      </Box>
    </Box>
  );
};
