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

import { useCallback, useEffect, useMemo, useState } from "react";
import { useSearchParams } from "react-router-dom";
import {
  ListingTable,
  Chip,
  Stack,
  Typography,
  Tooltip,
  Skeleton,
  Alert,
  TablePagination,
  useTheme,
  CircularProgress,
  IconButton,
} from "@wso2/oxygen-ui";
import {
  Activity,
  AlertTriangle,
  CheckCircle,
  CircleAlert,
  RefreshCcw,
  Repeat,
} from "@wso2/oxygen-ui-icons-react";
import {
  isControllerUnreachable,
  useGetMonitorRun,
  useListMonitorRuns,
  useRerunMonitor,
} from "@agent-management-platform/api-client";
import {
  type EvaluatorScoreSummary,
  type MonitorPathParams,
  type MonitorReadParams,
  type MonitorRunResponse,
} from "@agent-management-platform/types";
import { DrawerWrapper } from "@agent-management-platform/views";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import { useScoreAccess } from "../hooks/useScoreAccess";
import { MonitorRunDrawer } from "./MonitorRunDrawer";
import { PlaneUnavailableNotice } from "./PlaneUnavailableNotice";
import ScoreChip from "./ScoreChip";

const getRunAvgScore = (scores?: EvaluatorScoreSummary[]) => {
  if (!scores || scores.length === 0) return null;
  const scored = scores.filter((e) => e.aggregations?.["mean"] != null);
  if (scored.length === 0) return null;
  const total = scored.reduce(
    (acc, e) => acc + (e.aggregations["mean"] as number),
    0,
  );
  return total / scored.length;
};

const getScoreTooltip = (scores?: EvaluatorScoreSummary[]) => {
  if (!scores || scores.length === 0) return undefined;
  return scores
    .map((e) => {
      const mean = e.aggregations?.["mean"] as number | null;
      return mean != null
        ? `${e.evaluatorName}: ${(mean * 100).toFixed(1)}%`
        : `${e.evaluatorName}: N/A`;
    })
    .join("\n");
};

const formatDuration = (startedAt?: string, completedAt?: string) => {
  if (!startedAt) {
    return "-";
  }
  const startTime = Date.parse(startedAt);
  const endTime = completedAt ? Date.parse(completedAt) : Date.now();
  if (Number.isNaN(startTime) || Number.isNaN(endTime)) {
    return "-";
  }
  const diffMs = Math.max(endTime - startTime, 0);
  const totalSeconds = Math.floor(diffMs / 1000);
  const hours = Math.floor(totalSeconds / 3600);
  const minutes = Math.floor((totalSeconds % 3600) / 60);
  const seconds = totalSeconds % 60;
  const parts: string[] = [];
  if (hours) {
    parts.push(`${hours}h`);
  }
  if (minutes || hours) {
    parts.push(`${minutes}m`);
  }
  parts.push(`${seconds}s`);
  return parts.join(" ");
};

const formatWithFormatter = (
  formatter: Intl.DateTimeFormat,
  value?: string,
) => {
  if (!value) {
    return undefined;
  }
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) {
    return undefined;
  }
  return formatter.format(date);
};

const formatTraceWindow = (
  formatter: Intl.DateTimeFormat,
  traceStart?: string,
  traceEnd?: string,
) => {
  const startLabel = formatWithFormatter(formatter, traceStart);
  const endLabel = formatWithFormatter(formatter, traceEnd);
  if (!startLabel && !endLabel) {
    return "-";
  }
  return `${startLabel ?? "-"} → ${endLabel ?? "-"}`;
};

const partitionEvaluators = (evaluators?: MonitorRunResponse["evaluators"]) => {
  const list = evaluators ?? [];
  const visible = list.slice(0, 3);
  const extraLabels = list
    .slice(3)
    .map((evaluator) => evaluator.displayName ?? evaluator.identifier)
    .filter((name): name is string => Boolean(name));
  return { visible, extraLabels };
};

interface MonitorRunListProps {
  /** The monitor, by the IDs its runs are read with. */
  monitor: MonitorReadParams;
  /** The monitor by name, as Agent Manager reruns its runs. */
  monitorPath: MonitorPathParams;
}

export default function MonitorRunList({ monitor, monitorPath }: MonitorRunListProps) {
  const [page, setPage] = useState(0);
  const [rowsPerPage, setRowsPerPage] = useState(5);
  const [drawerFullscreen, setDrawerFullscreen] = useState(false);
  const theme = useTheme();
  const [searchParams, setSearchParams] = useSearchParams();
  const { mutate: rerunMonitor, isPending: isRerunning } = useRerunMonitor();
  const canExecute = useFeatureAccess("monitor_execute");
  // A run's means are scores, shown only to users who may read them.
  const canReadScores = useScoreAccess();

  const dateFormatter = useMemo(
    () =>
      new Intl.DateTimeFormat(undefined, {
        dateStyle: "medium",
        timeStyle: "short",
      }),
    [],
  );

  const paginationParams = useMemo(
    () => ({
      limit: rowsPerPage,
      offset: page * rowsPerPage,
    }),
    [page, rowsPerPage],
  );

  const {
    data,
    isLoading: isRunsLoading,
    error,
    refetch,
    isRefetching,
  } = useListMonitorRuns(monitor, paginationParams);
  // Until the page has the monitor, its runs can't be asked for yet.
  const isLoading = isRunsLoading || !monitor.monitorId;

  const runs = useMemo(() => data?.runs ?? [], [data]);
  const totalCount = data?.total ?? 0;

  const selectedRunId = searchParams.get("runId");
  // The open run is read on its own, so a link to a run on another page opens too.
  const { data: openedRun } = useGetMonitorRun({
    ...monitor,
    runId: selectedRunId ?? undefined,
  });

  const selectedRun = useMemo(() => {
    if (!selectedRunId) {
      return null;
    }
    if (openedRun?.id === selectedRunId) {
      return openedRun;
    }
    return runs.find((run) => run.id === selectedRunId) ?? null;
  }, [runs, selectedRunId, openedRun]);

  const handleRowClick = useCallback(
    (run: MonitorRunResponse) => {
      const next = new URLSearchParams(searchParams);
      next.set("runId", run.id);
      setSearchParams(next, { replace: true });
    },
    [searchParams, setSearchParams],
  );

  const handleDrawerClose = useCallback(() => {
    const next = new URLSearchParams(searchParams);
    next.delete("runId");
    setSearchParams(next, { replace: true });
  }, [searchParams, setSearchParams]);

  const drawerOpen = Boolean(selectedRun);

  useEffect(() => {
    if (page !== 0 && totalCount > 0 && page * rowsPerPage >= totalCount) {
      setPage(0);
    }
  }, [totalCount, page, rowsPerPage]);

  const formatDateTime = (value?: string) =>
    formatWithFormatter(dateFormatter, value) ?? "-";

  const toolbar = (
    <ListingTable.Toolbar
      actions={
        <IconButton
          color="primary"
          aria-label="Refresh monitor runs"
          onClick={() => {
            if (!isRefetching) {
              refetch();
            }
          }}
          disabled={isLoading || isRefetching}
        >
          {isRefetching ? (
            <CircularProgress size={20} />
          ) : (
            <RefreshCcw size={20} />
          )}
        </IconButton>
      }
    />
  );

  const palette = theme.vars?.palette;
  const statusIcons = useMemo(
    () => ({
      failed: <CircleAlert size={20} color={palette?.error.main} />,
      success: <CheckCircle size={20} color={palette?.success.main} />,
      running: <Activity size={20} color={palette?.warning.main} />,
      pending: <CircularProgress size={20} />,
    }),
    [palette?.error.main, palette?.success.main, palette?.warning.main],
  );

  if (isControllerUnreachable(error)) {
    return (
      <ListingTable.Container>
        <PlaneUnavailableNotice compact onRetry={() => void refetch()} />
      </ListingTable.Container>
    );
  }

  if (error) {
    return (
      <ListingTable.Container>
        {toolbar}
        <Alert
          severity="error"
          icon={<AlertTriangle size={18} />}
          sx={{ alignSelf: "stretch" }}
        >
          {error instanceof Error
            ? error.message
            : "Failed to load monitor runs. Please try again."}
        </Alert>
      </ListingTable.Container>
    );
  }

  if (isLoading) {
    return (
      <ListingTable.Container>
        {toolbar}
        <Stack spacing={1} m={2}>
          <Skeleton variant="rounded" height={60} />
          <Skeleton variant="rounded" height={60} />
          <Skeleton variant="rounded" height={60} />
          <Skeleton variant="rounded" height={60} />
        </Stack>
      </ListingTable.Container>
    );
  }

  if (!runs.length) {
    return (
      <ListingTable.Container>
        {toolbar}
        <ListingTable.EmptyState
          illustration={<Activity size={64} />}
          title="No runs yet"
          description="Run this monitor to see evaluation history."
        />
      </ListingTable.Container>
    );
  }

  return (
    <>
      <ListingTable.Container>
        {toolbar}
        <ListingTable>
          <ListingTable.Head>
            <ListingTable.Row>
              <ListingTable.Cell align="center">Status</ListingTable.Cell>
              <ListingTable.Cell>Trace Window</ListingTable.Cell>
              <ListingTable.Cell>Evaluators</ListingTable.Cell>
              {canReadScores && <ListingTable.Cell align="center">Score</ListingTable.Cell>}
              <ListingTable.Cell>Started</ListingTable.Cell>
              <ListingTable.Cell align="right">Duration</ListingTable.Cell>
              <ListingTable.Cell align="center">Actions</ListingTable.Cell>
            </ListingTable.Row>
          </ListingTable.Head>
          <ListingTable.Body>
            {runs.map((run: MonitorRunResponse) => {
              const { visible, extraLabels } = partitionEvaluators(
                run.evaluators,
              );
              return (
                <ListingTable.Row
                  key={run.id}
                  hover
                  clickable
                  onClick={() => handleRowClick(run)}
                >
                  <ListingTable.Cell align="center">
                    {statusIcons[run.status as keyof typeof statusIcons] ??
                      null}
                  </ListingTable.Cell>
                  <ListingTable.Cell>
                    {formatTraceWindow(
                      dateFormatter,
                      run.traceStart,
                      run.traceEnd,
                    )}
                  </ListingTable.Cell>
                  <ListingTable.Cell>
                    <Stack direction="row" spacing={1} flexWrap="wrap">
                      {visible.map((evaluator, index) => {
                        const label =
                          evaluator.displayName ??
                          evaluator.identifier ??
                          `Evaluator ${index + 1}`;
                        return (
                          <Chip
                            key={`${run.id}-${label}-${index}`}
                            size="small"
                            label={label}
                          />
                        );
                      })}
                      {extraLabels.length > 0 && (
                        <Tooltip title={extraLabels.join(", ")}>
                          <Typography variant="caption" color="text.secondary">
                            {`+${extraLabels.length} more`}
                          </Typography>
                        </Tooltip>
                      )}
                    </Stack>
                  </ListingTable.Cell>
                  {canReadScores && (
                    <ListingTable.Cell align="center">
                      {run.status === "running" || run.status === "pending" ? (
                        <Typography variant="caption" color="text.secondary">
                          --
                        </Typography>
                      ) : (
                        (() => {
                          const avg = getRunAvgScore(run.scores);
                          const tip = getScoreTooltip(run.scores);
                          return avg != null ? (
                            <Tooltip
                              title={
                                <span style={{ whiteSpace: "pre-line" }}>
                                  {tip}
                                </span>
                              }
                            >
                              <span>
                                <ScoreChip score={avg} variant="text" />
                              </span>
                            </Tooltip>
                          ) : (
                            <Typography variant="caption" color="text.secondary">
                              N/A
                            </Typography>
                          );
                        })()
                      )}
                    </ListingTable.Cell>
                  )}
                  <ListingTable.Cell>
                    {formatDateTime(run.startedAt)}
                  </ListingTable.Cell>
                  <ListingTable.Cell align="right">
                    {formatDuration(run.startedAt, run.completedAt)}
                  </ListingTable.Cell>
                  <ListingTable.Cell
                    align="center"
                    onClick={(e) => e.stopPropagation()}
                  >
                    {canExecute && (
                    <Tooltip title="Re-run">
                      <span>
                        <IconButton
                          size="small"
                          aria-label="Re-run this evaluation"
                          disabled={
                            isRerunning ||
                            run.status === "running" ||
                            run.status === "pending"
                          }
                          onClick={() =>
                            rerunMonitor({ ...monitorPath, runId: run.id })
                          }
                        >
                          <Repeat size={16} />
                        </IconButton>
                      </span>
                    </Tooltip>
                    )}
                  </ListingTable.Cell>
                </ListingTable.Row>
              );
            })}
          </ListingTable.Body>
        </ListingTable>
        {totalCount > 5 && (
          <TablePagination
            component="div"
            count={totalCount}
            page={page}
            rowsPerPage={rowsPerPage}
            onPageChange={(_event, newPage) => setPage(newPage)}
            onRowsPerPageChange={(event) => {
              setRowsPerPage(parseInt(event.target.value, 10));
              setPage(0);
            }}
            rowsPerPageOptions={[5, 10, 25]}
          />
        )}
      </ListingTable.Container>
      <DrawerWrapper
        open={drawerOpen}
        onClose={handleDrawerClose}
        maxWidth={420}
        fullscreen={drawerFullscreen}
      >
        {selectedRun && (
          <MonitorRunDrawer
            run={selectedRun}
            onClose={handleDrawerClose}
            onFullscreenChange={setDrawerFullscreen}
            traceWindowLabel={formatTraceWindow(
              dateFormatter,
              selectedRun.traceStart,
              selectedRun.traceEnd,
            )}
            durationLabel={formatDuration(
              selectedRun.startedAt,
              selectedRun.completedAt,
            )}
          />
        )}
      </DrawerWrapper>
    </>
  );
}
