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

import React, { useCallback, useMemo, useState } from "react";
import {
  formatTraceWindow,
  MONITOR_TIME_RANGE_OPTIONS,
  PageLayout,
  StateNotice,
  TimeRangeSelector,
  useTimeRangeParams,
} from "@agent-management-platform/views";
import {
  Alert,
  Button,
  Chip,
  CircularProgress,
  Grid,
  IconButton,
  Menu,
  MenuItem,
  Skeleton,
  Stack,
  Typography,
  useTheme,
} from "@wso2/oxygen-ui";
import {
  Lock,
  ChevronDown,
  Clock,
  GitCompare,
  RefreshCcw,
  Timer,
} from "@wso2/oxygen-ui-icons-react";
import {
  generatePath,
  Route,
  Routes,
  useNavigate,
  useParams,
  useSearchParams,
} from "react-router-dom";
import {
  absoluteRouteMap,
  relativeRouteMap,
  type EvaluationLevel,
  type MonitorReadParams,
  TraceListTimeRange,
} from "@agent-management-platform/types";
import AgentPerformanceCard, {
  RadarDefinition,
} from "./subComponents/AgentPerformanceCard";
import EvaluationSummaryCard, {
  type LevelSummary,
} from "./subComponents/EvaluationSummaryCard";
import RunSummaryCard from "./subComponents/RunSummaryCard";
import AlertRulesCard from "./subComponents/AlertRulesCard";
import { formatNextRun } from "./utils/monitorFormUtils";
import PerformanceByEvaluatorCard from "./subComponents/PerformanceByEvaluatorCard";
import ScoreBreakdownCard from "./subComponents/ScoreBreakdownCard";
import {
  isControllerUnreachable,
  useGetMonitor,
  useGroupedScores,
  useListMonitorRuns,
  useEventsEnabled,
  useListMonitors,
  useMonitorScores,
} from "@agent-management-platform/api-client";
import { useQueryClient } from "@tanstack/react-query";
import MonitorRunList from "./subComponents/MonitorRunList";
import { PlaneUnavailableNotice } from "./subComponents/PlaneUnavailableNotice";
import { useScoreAccess } from "./hooks/useScoreAccess";
import {
  computeAverageScore,
  unscoredEvaluators,
  computeLevelSummaries,
  getMean,
} from "./utils/monitorScoreUtils";

export const ViewMonitorComponent: React.FC = () => {
  const { orgId, projectId, agentId, envId, monitorId } = useParams();
  const theme = useTheme();
  const palette = theme.vars?.palette;
  const queryClient = useQueryClient();
  const navigate = useNavigate();

  const [searchParams, setSearchParams] = useSearchParams();

  // ── Compare button / monitor picker ───────────────────────────────────
  const [compareAnchorEl, setCompareAnchorEl] =
    useState<HTMLElement | null>(null);
  const { data: compareCandidates } = useListMonitors(
    { orgName: orgId ?? "", projName: projectId ?? "", agentName: agentId ?? "" },
  );
  const otherMonitors = useMemo(
    () => (compareCandidates?.monitors ?? []).filter((m) => m.name !== monitorId),
    [compareCandidates, monitorId],
  );
  const handleOpenCompareMenu = useCallback(
    (event: React.MouseEvent<HTMLElement>) => {
      setCompareAnchorEl(event.currentTarget);
    },
    [],
  );
  const handleCloseCompareMenu = useCallback(() => {
    setCompareAnchorEl(null);
  }, []);
  const handleCompareWith = useCallback(
    (targetMonitorName: string) => {
      handleCloseCompareMenu();
      if (!orgId || !projectId || !agentId || !envId || !monitorId) {
        return;
      }
      navigate({
        pathname: generatePath(
          absoluteRouteMap.children.org.children.projects.children.agents
            .children.environment.children.evaluation.children.monitor.children
            .compare.path,
          { orgId, projectId, agentId, envId, monitorId },
        ),
        search: `?with=${encodeURIComponent(targetMonitorName)}`,
      });
    },
    [agentId, envId, handleCloseCompareMenu, monitorId, navigate, orgId, projectId],
  );

  const {
    customStartTime,
    customEndTime,
    hasCustomRange,
    handleCustomRangeApply,
  } = useTimeRangeParams(searchParams, setSearchParams);

  const timeRange = useMemo(
    () =>
      (searchParams.get("timeRange") as TraceListTimeRange) ||
      TraceListTimeRange.SEVEN_DAYS,
    [searchParams],
  );

  const handleTimeRangeChange = React.useCallback(
    (value: string) => {
      const next = new URLSearchParams(searchParams);
      next.set("timeRange", value);
      next.delete("startTime");
      next.delete("endTime");
      setSearchParams(next, { replace: true });
    },
    [searchParams, setSearchParams],
  );
  const timeRangeLabel = useMemo(
    () =>
      hasCustomRange && customStartTime && customEndTime
        ? formatTraceWindow(customStartTime, customEndTime)
        : (MONITOR_TIME_RANGE_OPTIONS.find((o) => o.value === timeRange)?.label ??
          "Selected period"),
    [hasCustomRange, customStartTime, customEndTime, timeRange],
  );
  const commonParams = useMemo(
    () => ({
      monitorName: monitorId ?? "",
      orgName: orgId ?? "",
      projName: projectId ?? "",
      agentName: agentId ?? "",
    }),
    [monitorId, orgId, projectId, agentId],
  );
  const canReadScores = useScoreAccess();

  const {
    data: monitorData,
    refetch: refetchMonitor,
    isLoading: isMonitorLoading,
    isRefetching: isMonitorRefetching,
  } = useGetMonitor(commonParams);

  // Runs and scores are read by the IDs the monitor carries.
  const readParams = useMemo<MonitorReadParams>(
    () => ({
      orgName: orgId ?? "",
      projName: projectId ?? "",
      agentId: monitorData?.agentId,
      monitorId: monitorData?.id,
    }),
    [orgId, projectId, monitorData?.agentId, monitorData?.id],
  );

  const isPastMonitor = monitorData?.type === "past";

  const scoreQueryParams = useMemo(() => {
    if (isPastMonitor && monitorData?.traceStart && monitorData?.traceEnd) {
      return { startTime: monitorData.traceStart, endTime: monitorData.traceEnd };
    }
    if (hasCustomRange && customStartTime && customEndTime) {
      return { startTime: customStartTime, endTime: customEndTime };
    }
    return { timeRange };
  }, [
    isPastMonitor,
    monitorData?.traceStart,
    monitorData?.traceEnd,
    hasCustomRange,
    customStartTime,
    customEndTime,
    timeRange,
  ]);

  const {
    data: scoresMain,
    error: scoresError,
    refetch: refetchMain,
    isLoading: isScoresMainLoading,
    isRefetching: isScoresMainRefetching,
  } = useMonitorScores(readParams, scoreQueryParams, { enabled: canReadScores });

  // Same query as the run summary's, so it adds no request.
  const { error: runsError } = useListMonitorRuns(readParams, { limit: 3 });
  const planeAway = isControllerUnreachable(scoresError) || isControllerUnreachable(runsError);

  // The last ended run, as ACP holds it.
  const latestFailure =
    monitorData?.latestRun?.status === "failed" ? monitorData.latestRun.errorMessage : undefined;

  // Alert rules come from ACP, so they show while observability-controller is away.
  const eventsEnabled = useEventsEnabled();
  const hasAlertRules =
    monitorData?.evaluators?.some((e) => e.alertBelow !== undefined) ?? false;

  const isLoading = isMonitorLoading || isScoresMainLoading;
  const isRefetching = isMonitorRefetching || isScoresMainRefetching;

  // ── raw evaluator arrays ─────────────────────────────────────────────────
  const evaluators = useMemo(() => scoresMain?.evaluators ?? [], [scoresMain]);

  // ── Determine which levels are present ────────────────────────────────────
  const levelsPresent = useMemo(() => {
    const s = new Set<EvaluationLevel>();
    evaluators.forEach((e) => s.add(e.level));
    return s;
  }, [evaluators]);

  const hasAgentLevel = levelsPresent.has("agent");
  const hasLlmLevel = levelsPresent.has("llm");

  // ── EvaluationSummaryCard — per-level breakdown ───────────────────────────
  const levelSummaries = useMemo<LevelSummary[]>(
    () => computeLevelSummaries(evaluators),
    [evaluators],
  );

  const averageScore = useMemo(
    () => computeAverageScore(evaluators),
    [evaluators],
  );

  const unscored = useMemo(() => unscoredEvaluators(evaluators), [evaluators]);

  // ── PerformanceByEvaluatorCard ───────────────────────────────────────────
  const evaluatorInfoList = useMemo(
    () => evaluators.map((e) => ({ name: e.evaluatorName, level: e.level })),
    [evaluators],
  );

  const traceWindowLabel = useMemo(() => {
    if (!isPastMonitor || !monitorData?.traceStart || !monitorData?.traceEnd)
      return null;
    return formatTraceWindow(monitorData.traceStart, monitorData.traceEnd);
  }, [isPastMonitor, monitorData?.traceStart, monitorData?.traceEnd]);

  // ── AgentPerformanceCard (radar) ─────────────────────────────────────────
  const radarChartData = useMemo(
    () =>
      evaluators.map((e) => {
        const mean = getMean(e);
        const scoredCount = e.count - e.skippedCount;
        // An evaluator with no score is left off the shape rather than drawn at 0, which
        // would read as a failing score; its axis says so instead.
        return {
          metric: mean === null ? `${e.evaluatorName} (no scores)` : e.evaluatorName,
          current: mean === null ? null : mean * 100,
          _isNoData: mean === null,
          _scoredCount: scoredCount,
          _totalCount: e.count,
          _level: e.level,
        };
      }),
    [evaluators],
  );

  const radars = useMemo<RadarDefinition[]>(
    () => [
      {
        dataKey: "current",
        name: `Current (${isPastMonitor && traceWindowLabel ? traceWindowLabel : timeRangeLabel})`,
        stroke: palette?.primary.main,
        fill: palette?.primary.main,
        fillOpacity: 0.2,
        strokeWidth: 2,
        connectNulls: true,
        dot: (props: {
          cx?: number;
          cy?: number;
          payload?: { _isNoData?: boolean };
        }) => {
          const { cx = 0, cy = 0, payload } = props;
          if (payload?._isNoData) {
            return (
              <circle
                cx={cx}
                cy={cy}
                r={5}
                fill={palette?.background.paper}
                stroke={palette?.action.disabled}
                strokeWidth={1.5}
                strokeDasharray="3 2"
              />
            );
          }
          return (
            <circle
              cx={cx}
              cy={cy}
              r={4}
              fill={palette?.background.paper}
              stroke={palette?.action.disabled}
              strokeWidth={1.5}
            />
          );
        },
        activeDot: (props: { cx?: number; cy?: number }) => {
          const { cx = 0, cy = 0 } = props;
          return (
            <circle
              cx={cx}
              cy={cy}
              r={6}
              fill={palette?.primary.main}
              stroke={palette?.background.paper}
              strokeWidth={2}
              style={{
                filter: `drop-shadow(0 0 2px ${palette?.primary.main})`,
              }}
            />
          );
        },
      },
    ],
    [isPastMonitor, traceWindowLabel, timeRangeLabel, palette],
  );

  // ── Grouped scores for breakdown tables ──────────────────────────────────
  const {
    data: agentGrouped,
    isLoading: isAgentGroupedLoading,
    refetch: refetchAgentGrouped,
  } = useGroupedScores(
    readParams,
    { level: "agent", ...scoreQueryParams },
    { enabled: canReadScores && hasAgentLevel },
  );

  const {
    data: llmGrouped,
    isLoading: isLlmGroupedLoading,
    refetch: refetchLlmGrouped,
  } = useGroupedScores(
    readParams,
    { level: "llm", ...scoreQueryParams },
    { enabled: canReadScores && hasLlmLevel },
  );

  // refetch() runs even a disabled query, so a score query is asked again only while enabled.
  const handleRefresh = useCallback(() => {
    void refetchMonitor();
    if (canReadScores) void refetchMain();
    if (canReadScores && hasAgentLevel) void refetchAgentGrouped();
    if (canReadScores && hasLlmLevel) void refetchLlmGrouped();
    void queryClient.invalidateQueries({ queryKey: ["monitor-runs"] });
    void queryClient.invalidateQueries({
      queryKey: ["monitor-scores-timeseries-batch"],
    });
  }, [
    refetchMonitor,
    refetchMain,
    refetchAgentGrouped,
    refetchLlmGrouped,
    queryClient,
    canReadScores,
    hasAgentLevel,
    hasLlmLevel,
  ]);

  const isFutureMonitor = monitorData?.type === "future";
  const hasNoData = evaluators.length === 0 && !monitorData?.latestRun;

  return (
    <Routes>
      <Route
        path={
          relativeRouteMap.children.org.children.projects.children.agents
            .children.environment.children.evaluation.children.monitor.children
            .view.children.runs.path
        }
        element={
          <PageLayout
            title={`Run History ${monitorData?.displayName ? `(${monitorData.displayName})` : ""}`}
            disableIcon
            backLabel={`Back to ${monitorData?.displayName ?? "monitor"}`}
            backHref={generatePath(
              absoluteRouteMap.children.org.children.projects.children.agents
                .children.environment.children.evaluation.children.monitor
                .children.view.path,
              {
                orgId: orgId,
                projectId: projectId,
                monitorId: monitorId,
                agentId: agentId,
                envId: envId,
              },
            )}
          >
            <MonitorRunList monitor={readParams} monitorPath={commonParams} />
          </PageLayout>
        }
      />
      <Route
        index
        element={
          <PageLayout
            title={
              monitorData?.displayName ?? monitorData?.name ?? "Monitor Details"
            }
            titleTail={
              monitorData?.type ? (
                <Stack direction="row" spacing={1} alignItems="center">
                  <Chip
                    label={isPastMonitor ? "Historical" : "Continuous"}
                    color="default"
                    size="small"
                    variant="outlined"
                  />
                  {isPastMonitor && (
                    <Typography variant="body2" color="text.secondary">
                      Based on latest run
                    </Typography>
                  )}
                  {monitorData.nextRunTime && (
                    <Typography variant="body2" color="text.secondary">
                      Next run {formatNextRun(monitorData.nextRunTime)}
                    </Typography>
                  )}
                </Stack>
              ) : undefined
            }
            disableIcon
            backLabel="Back to monitors"
            backHref={generatePath(
              absoluteRouteMap.children.org.children.projects.children.agents
                .children.environment.children.evaluation.children.monitor.path,
              {
                orgId: orgId,
                projectId: projectId,
                agentId: agentId,
                envId: envId,
              },
            )}
            actions={
              <Stack direction="row" spacing={1} alignItems="center">
                {isPastMonitor ? (
                  traceWindowLabel && (
                    <Stack direction="row" spacing={0.5} alignItems="center">
                      <Clock size={16} />
                      <Typography variant="caption" color="text.secondary">
                        {traceWindowLabel}
                      </Typography>
                    </Stack>
                  )
                ) : (
                  <TimeRangeSelector
                    preset={timeRange}
                    customStart={customStartTime}
                    customEnd={customEndTime}
                    options={MONITOR_TIME_RANGE_OPTIONS}
                    onPresetChange={handleTimeRangeChange}
                    onCustomRangeApply={handleCustomRangeApply}
                  />
                )}
                {canReadScores && (
                  <>
                    <Button
                      size="small"
                      variant="outlined"
                      startIcon={<GitCompare size={16} />}
                      endIcon={<ChevronDown size={14} />}
                      onClick={handleOpenCompareMenu}
                    >
                      Compare
                    </Button>
                    <Menu
                      anchorEl={compareAnchorEl}
                      open={!!compareAnchorEl}
                      onClose={handleCloseCompareMenu}
                    >
                      {otherMonitors.length === 0 ? (
                        <MenuItem disabled>
                          No other monitors for this agent
                        </MenuItem>
                      ) : (
                        otherMonitors.map((m) => (
                          <MenuItem
                            key={m.name}
                            onClick={() => handleCompareWith(m.name)}
                          >
                            {m.displayName ?? m.name}
                          </MenuItem>
                        ))
                      )}
                    </Menu>
                  </>
                )}
                {/* While observability-controller is away, the notice's Try again refreshes. */}
                {!planeAway && (
                  <IconButton
                    size="small"
                    onClick={handleRefresh}
                    aria-label="Refresh"
                    disabled={isRefetching}
                  >
                    {isRefetching ? (
                      <CircularProgress size={16} />
                    ) : (
                      <RefreshCcw size={16} />
                    )}
                  </IconButton>
                )}
              </Stack>
            }
          >
            <Stack spacing={3}>
              {latestFailure && (
                <Alert severity="error">The latest run failed: {latestFailure}</Alert>
              )}
              {planeAway ? (
                <PlaneUnavailableNotice onRetry={handleRefresh} />
              ) : !canReadScores ? (
                <>
                  <StateNotice
                    icon={Lock}
                    title="Scores are hidden"
                    description="Seeing this monitor's scores needs the permissions to read scores and traces."
                  />
                  <RunSummaryCard monitor={readParams} />
                </>
              ) : isLoading ? (
                <>
                  <Grid container spacing={3}>
                    <Grid size={{ xs: 12, md: 6 }}>
                      <Skeleton variant="rounded" height={480} />
                    </Grid>
                    <Grid size={{ xs: 12, md: 6 }}>
                      <Stack spacing={2}>
                        <Skeleton variant="rounded" height={280} />
                        <Skeleton variant="rounded" height={180} />
                      </Stack>
                    </Grid>
                  </Grid>
                  <Skeleton variant="rounded" height={360} />
                </>
              ) : hasNoData ? (
                <Stack
                  alignItems="center"
                  justifyContent="center"
                  spacing={2}
                  sx={{
                    py: 10,
                    px: 4,
                    border: `1px solid ${palette?.divider}`,
                    borderRadius: 2,
                    backgroundColor: palette?.background.paper,
                  }}
                >
                  <Timer size={48} color={palette?.text.secondary} />
                  <Typography variant="h6" fontWeight={600}>
                    {isFutureMonitor
                      ? "Your monitor is scheduled"
                      : "No evaluation data yet"}
                  </Typography>
                  <Typography
                    variant="body2"
                    color="text.secondary"
                    textAlign="center"
                    maxWidth={480}
                  >
                    {isFutureMonitor
                      ? "This monitor will automatically start evaluating incoming traces. The first run will begin shortly."
                      : "Evaluation results, performance trends and score breakdowns show here when its first run ends."}
                  </Typography>
                  <IconButton
                    size="small"
                    onClick={handleRefresh}
                    aria-label="Refresh"
                    disabled={isRefetching}
                    sx={{ mt: 1 }}
                  >
                    {isRefetching ? (
                      <CircularProgress size={16} />
                    ) : (
                      <RefreshCcw size={16} />
                    )}
                  </IconButton>
                </Stack>
              ) : (
                <>
                  <Grid container spacing={3} sx={{ alignItems: "stretch" }}>
                    <Grid size={{ xs: 12, md: 6 }} sx={{ display: "flex" }}>
                      <AgentPerformanceCard
                        radarChartData={radarChartData}
                        radars={radars}
                      />
                    </Grid>
                    <Grid size={{ xs: 12, md: 6 }}>
                      <Stack spacing={2} height="100%">
                        <EvaluationSummaryCard
                          levels={levelSummaries}
                          averageScore={averageScore}
                          unscoredEvaluators={unscored}
                        />
                        <RunSummaryCard monitor={readParams} />
                      </Stack>
                    </Grid>
                  </Grid>
                  <PerformanceByEvaluatorCard
                    monitor={readParams}
                    evaluators={evaluatorInfoList}
                    timeRange={timeRange}
                    traceStart={
                      isPastMonitor
                        ? monitorData?.traceStart
                        : hasCustomRange
                          ? customStartTime
                          : undefined
                    }
                    traceEnd={
                      isPastMonitor
                        ? monitorData?.traceEnd
                        : hasCustomRange
                          ? customEndTime
                          : undefined
                    }
                  />
                  {(hasAgentLevel || hasLlmLevel) && (
                    <Grid container spacing={3}>
                      {hasAgentLevel && (
                        <Grid size={{ xs: 12, md: hasLlmLevel ? 6 : 12 }}>
                          <ScoreBreakdownCard
                            level="agent"
                            data={agentGrouped}
                            isLoading={isAgentGroupedLoading}
                          />
                        </Grid>
                      )}
                      {hasLlmLevel && (
                        <Grid size={{ xs: 12, md: hasAgentLevel ? 6 : 12 }}>
                          <ScoreBreakdownCard
                            level="llm"
                            data={llmGrouped}
                            isLoading={isLlmGroupedLoading}
                          />
                        </Grid>
                      )}
                    </Grid>
                  )}
                </>
              )}
              {eventsEnabled && hasAlertRules && monitorData && (
                <AlertRulesCard
                  evaluators={monitorData.evaluators}
                  channels={monitorData.alertChannels ?? []}
                  latestRun={monitorData.latestRun}
                  showMeans={canReadScores}
                />
              )}
            </Stack>
          </PageLayout>
        }
      />
    </Routes>
  );
};

export default ViewMonitorComponent;
