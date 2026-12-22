/**
 * Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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

import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { EnvironmentSelector } from "@agent-management-platform/shared-component";
import {
  DrawerContent,
  DrawerHeader,
  DrawerWrapper,
  PageLayout,
  StateNotice,
  useTimeRangeParams,
} from "@agent-management-platform/views";
import { generatePath, useParams, useSearchParams } from "react-router-dom";
import {
  absoluteRouteMap,
  GetTraceListPathParams,
  TraceExportResponse,
  TraceFilters,
  TraceListTimeRange,
  getTimeRange,
} from "@agent-management-platform/types";
import {
  Workflow,
  RefreshCcw,
  Download,
  ServerCrash,
} from "@wso2/oxygen-ui-icons-react";
import {
  useTraceList,
  useExportTraces,
  useGetAgent,
  useGetOrganization,
  useListEnvironments,
  useListMonitors,
  type TraceListWithRange,
  ConsoleAction,
  useTrack,
} from "@agent-management-platform/api-client";
import {
  TraceColumnsMenu,
  TraceDetails,
  TraceFilterBar,
  TraceTitleMeta,
  TracesView,
} from "./subComponents";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import { parseTraceFilters, withTraceFilters } from "./traceFilters";
import { type TraceTime, sameTraceTime, withTraceTime } from "./traceTime";
import { type TraceColumn, parseTraceColumns, withTraceColumns } from "./traceColumns";
import { SharedPlaneOfflineAlert } from "./subComponents/SharedPlaneOfflineAlert";
import {
  Alert,
  Button,
  CircularProgress,
  IconButton,
  Snackbar,
  Tooltip,
} from "@wso2/oxygen-ui";

// Warning lines for an export file that may be partial, or null when it is complete.
const exportWarningLines = (resp: TraceExportResponse): string[] | null => {
  const lines: string[] = [];
  if (resp.spansTruncated) {
    lines.push(
      "Some traces have more than 1,000 spans. The file has the first 1,000 spans of each.",
    );
  }
  const failed = resp.failedTraceIds?.length ?? 0;
  if (failed === 1) {
    lines.push("1 trace couldn't be read, so the file may be missing it. Export again to retry.");
  } else if (failed > 1) {
    lines.push(
      `${failed} traces couldn't be read, so the file may be missing them. Export again to retry.`,
    );
  }
  return lines.length > 0 ? lines : null;
};

/** Traces page: filter bar, trace list and trace drawer, with state kept in the URL. */
export const TracesComponent: React.FC = () => {
  const { agentId, orgId, projectId, envId } = useParams();
  const [searchParams, setSearchParams] = useSearchParams();
  const { track } = useTrack();
  const { mutateAsync: exportTracesAsync, isPending: isExporting } =
    useExportTraces();

  const {
    data: orgData,
    isPending: isOrgPending,
    isSuccess: isOrgSuccess,
  } = useGetOrganization({ orgName: orgId ?? "" });
  const organization = orgData?.handle || orgData?.name;

  const {
    data: agentData,
    isPending: isAgentPending,
    isSuccess: isAgentSuccess,
  } = useGetAgent({
    orgName: orgId ?? "",
    projName: projectId ?? "",
    agentName: agentId ?? "",
  });
  const {
    data: environmentsData,
    isPending: isEnvPending,
    isSuccess: isEnvSuccess,
  } = useListEnvironments({
    orgName: orgId ?? "",
  });
  const matchedEnvironment = environmentsData?.find((e) => e.name === envId);
  const environmentName = matchedEnvironment?.name;
  const prereqsPending = isOrgPending || isAgentPending || isEnvPending;

  // Detect resolution mismatches only after queries have settled, so transient
  // "no data yet" states during loading aren't incorrectly shown as errors.
  const orgNotFound = isOrgSuccess && !organization;
  const agentNotFound = isAgentSuccess && !agentData?.uuid;
  const envNotFound =
    isEnvSuccess && environmentsData !== undefined && !environmentName;
  const [exportError, setExportError] = useState<string | null>(null);
  const [exportWarning, setExportWarning] = useState<string[] | null>(null);
  const [drawerFullscreen, setDrawerFullscreen] = useState(false);

  const { customStartTime, customEndTime, hasCustomRange } = useTimeRangeParams(
    searchParams,
    setSearchParams,
  );

  const timeRange = useMemo(
    () =>
      hasCustomRange
        ? undefined
        : (Object.values(TraceListTimeRange) as string[]).includes(
            searchParams.get("timeRange") ?? "",
          )
          ? (searchParams.get("timeRange") as TraceListTimeRange)
          : TraceListTimeRange.ONE_HOUR,
    [searchParams, hasCustomRange],
  );

  const time = useMemo<TraceTime>(
    () =>
      hasCustomRange
        ? { start: customStartTime!, end: customEndTime! }
        : { preset: timeRange ?? TraceListTimeRange.ONE_HOUR },
    [hasCustomRange, customStartTime, customEndTime, timeRange],
  );

  const limit = useMemo(() => {
    const parsed = parseInt(searchParams.get("limit") || "10", 10);
    return Number.isFinite(parsed) && parsed > 0 ? parsed : 10;
  }, [searchParams]);

  const sortOrder = useMemo(() => {
    const raw = searchParams.get("sortOrder");
    return (raw === "asc" || raw === "desc") ? raw : "desc" as GetTraceListPathParams["sortOrder"];
  }, [searchParams]);

  // Scores show only to users who may read them; the list asks for them only then.
  const canReadScores = useFeatureAccess("score_read");
  const filters = useMemo(
    () => parseTraceFilters(searchParams, canReadScores),
    [searchParams, canReadScores],
  );
  const hasActiveFilters = Object.keys(filters).length > 0;
  const [filtersOpen, setFiltersOpen] = useState(false);

  const visibleColumns = useMemo(() => parseTraceColumns(searchParams), [searchParams]);
  // The score filter offers the evaluators of the agent's monitors.
  const canReadMonitors = useFeatureAccess("monitor_read");
  const { data: monitorList } = useListMonitors({
    orgName: canReadScores && canReadMonitors ? organization : undefined,
    projName: projectId,
    agentName: agentId,
  });
  const scoreEvaluators = useMemo(
    () =>
      canReadScores
        ? [...new Set((monitorList?.monitors ?? []).flatMap((m) =>
            (m.evaluators ?? []).map((e) => e.displayName)))].sort()
        : undefined,
    [canReadScores, monitorList],
  );
  // Scores name their monitor only by ID.
  const monitorNames = useMemo(
    () => new Map((monitorList?.monitors ?? []).map((m) => [m.id, m.displayName || m.name])),
    [monitorList],
  );
  // With no monitor, nothing scores the agent's traces: the trace drawer says so, and
  // links to adding one for those who may.
  const canWriteMonitors = useFeatureAccess("monitor_write");
  const hasNoMonitors = canReadScores && monitorList?.monitors?.length === 0;
  const createMonitorPath = useMemo(
    () =>
      canWriteMonitors && orgId && projectId && agentId && envId
        ? generatePath(
            absoluteRouteMap.children.org.children.projects.children.agents.children
              .environment.children.evaluation.children.monitor.children.create.path,
            { orgId, projectId, agentId, envId },
          )
        : undefined,
    [canWriteMonitors, orgId, projectId, agentId, envId],
  );

  const {
    data: traceData,
    isLoading,
    refetch,
    isRefetching,
    loadMore,
    isLoadingMore,
    hasMore,
    loadError,
    error: listError,
  } = useTraceList(
    organization,
    projectId,
    agentId,
    environmentName,
    timeRange,
    limit,
    sortOrder,
    customStartTime,
    customEndTime,
    { filters, paged: true, includeScores: canReadScores },
  );

  // Resolved time range used by the TraceDetails drawer.
  // Prefer the concrete window captured during the last fetch (embedded in
  // traceData) so the drawer queries spans over the same bounds that produced
  // the selected trace, rather than recomputing from a relative preset.
  const resolvedTimeRange = useMemo(
    () => {
      const fetchedRange = (traceData as TraceListWithRange | undefined)?.fetchedRange;
      if (fetchedRange) return fetchedRange;
      if (hasCustomRange) return { startTime: customStartTime!, endTime: customEndTime! };
      return timeRange ? getTimeRange(timeRange) : undefined;
    },
    [traceData, hasCustomRange, customStartTime, customEndTime, timeRange],
  );

  const selectedTrace = useMemo(
    () => searchParams.get("selectedTrace"),
    [searchParams],
  );

  // The selected trace's row, for what the trace has as a whole: its conversation in
  // the drawer's title, and its time, size and tokens in the summary.
  const selectedTraceOverview = useMemo(
    () => traceData?.traces.find((t) => t.traceId === selectedTrace),
    [traceData, selectedTrace],
  );

  const handleTraceSelect = useCallback(
    (traceId: string) => {
      // Opening a trace is a read, so no API event records it — this is the
      // only signal that the trace explorer is being used at all. The trace id
      // is not reported: it identifies a customer's own request.
      track(ConsoleAction.TraceOpened, { source_page: "traces" });
      // Close the filters drawer, discarding its draft, so the two drawers never show together.
      setFiltersOpen(false);
      const next = new URLSearchParams(searchParams);
      next.set("selectedTrace", traceId);
      setSearchParams(next);
    },
    [searchParams, setSearchParams, track],
  );

  const handleCloseDrawer = useCallback(() => {
    const next = new URLSearchParams(searchParams);
    next.delete("selectedTrace");
    setSearchParams(next);
    setDrawerFullscreen(false);
  }, [searchParams, setSearchParams]);

  // Set on a filter or time change; holds the old list so the check waits for the new one.
  const selectionCheckRef = useRef<{ staleData: typeof traceData } | null>(null);

  /** Writes filters and window in one URL update; rechecks the open trace on the new list. */
  const handleFiltersChange = useCallback(
    (nextFilters: TraceFilters, nextTime: TraceTime = time) => {
      const timeChanged = !sameTraceTime(nextTime, time);
      let next = withTraceFilters(searchParams, nextFilters);
      if (timeChanged) next = withTraceTime(next, nextTime);
      else if (JSON.stringify(parseTraceFilters(next, canReadScores)) === JSON.stringify(filters)) {
        return;
      }
      selectionCheckRef.current = selectedTrace ? { staleData: traceData } : null;
      setSearchParams(next);
    },
    [searchParams, setSearchParams, filters, time, selectedTrace, traceData, canReadScores],
  );

  /** Filters the list to one conversation; closes the filters panel, whose draft lacks it. */
  const handleConversationSelect = useCallback(
    (conversationId: string) => {
      setFiltersOpen(false);
      handleFiltersChange({ ...filters, conversationId });
    },
    [handleFiltersChange, filters],
  );

  /** Writes the visible columns to the URL. */
  const handleColumnsChange = useCallback(
    (columns: TraceColumn[]) => setSearchParams(withTraceColumns(searchParams, columns)),
    [searchParams, setSearchParams],
  );

  // After a filter change, close the drawer only if its trace left the list.
  useEffect(() => {
    const pending = selectionCheckRef.current;
    if (!pending || isLoading || !traceData || traceData === pending.staleData) return;
    selectionCheckRef.current = null;
    if (selectedTrace && !traceData.traces.some((t) => t.traceId === selectedTrace)) {
      handleCloseDrawer();
    }
  }, [traceData, isLoading, selectedTrace, handleCloseDrawer]);

  /** Downloads the filtered traces and warns when the file may be partial. */
  const handleExportTraces = useCallback(async () => {
    setExportWarning(null);
    if (!organization || !projectId || !agentId || !environmentName) {
      setExportError("Missing required parameters for export");
      return;
    }

    try {
      setExportError(null);

      const range = hasCustomRange
        ? { startTime: customStartTime!, endTime: customEndTime! }
        : timeRange
          ? getTimeRange(timeRange)
          : null;
      if (!range) {
        setExportError("Invalid time range");
        return;
      }
      const { startTime, endTime } = range;

      const exportData = await exportTracesAsync({
        organization,
        project: projectId,
        component: agentId,
        startTime,
        endTime,
        sortOrder,
        limit,
        filters,
      });

      // Create a blob from the JSON data
      const blob = new Blob([JSON.stringify(exportData, null, 2)], {
        type: "application/json",
      });

      track(ConsoleAction.DownloadArtifact, { artifact_type: "traces-export" });
      // Create download link
      const url = window.URL.createObjectURL(blob);
      const link = document.createElement("a");
      link.href = url;
      link.download = `traces-export-${new Date().toISOString().replace(/[:.]/g, "-")}.json`;
      document.body.appendChild(link);
      link.click();

      // Cleanup
      document.body.removeChild(link);
      window.URL.revokeObjectURL(url);

      setExportWarning(exportWarningLines(exportData));
    } catch (error) {
      // eslint-disable-next-line no-console
      console.error("Export failed:", error);
      setExportError(
        error instanceof Error ? error.message : "Failed to export traces",
      );
    }
  }, [
    organization,
    projectId,
    agentId,
    environmentName,
    timeRange,
    sortOrder,
    limit,
    filters,
    hasActiveFilters,
    exportTracesAsync,
    hasCustomRange,
    customStartTime,
    customEndTime,
    track,
  ]);

  const handleSortOrderChange = useCallback(
    (newSortOrder: "asc" | "desc") => {
      const next = new URLSearchParams(searchParams);
      next.set("sortOrder", newSortOrder);
      setSearchParams(next);
    },
    [searchParams, setSearchParams],
  );

  const handleRefresh = useCallback(() => {
    refetch();
  }, [refetch]);

  if (orgNotFound || agentNotFound || envNotFound) {
    return (
      <PageLayout title="Traces" disableIcon>
        {orgNotFound && (
          <Alert severity="error" sx={{ mt: 2 }}>
            <strong>Organization not found.</strong> No organization named{" "}
            <code>{orgId}</code> exists, or it has no organization identifier.
          </Alert>
        )}
        {agentNotFound && (
          <Alert severity="error" sx={{ mt: 2 }}>
            <strong>Agent not found.</strong> No agent named{" "}
            <code>{agentId}</code> exists in this project.
          </Alert>
        )}
        {envNotFound && (
          <Alert severity="error" sx={{ mt: 2 }}>
            <strong>Environment not found.</strong> <code>{envId}</code> does
            not match any environment in this organisation. Check the URL or
            verify the environment name.
          </Alert>
        )}
      </PageLayout>
    );
  }

  return (
    <>
      <PageLayout
        title="Traces"
        disableIcon
        actions={<EnvironmentSelector />}
      >
        <SharedPlaneOfflineAlert />
        <TraceFilterBar
          filters={filters}
          time={time}
          onChange={handleFiltersChange}
          open={filtersOpen && !selectedTrace}
          onOpenChange={setFiltersOpen}
          onTraceSearch={handleTraceSelect}
          scoreEvaluators={scoreEvaluators}
          actions={
            <>
              <TraceColumnsMenu visibleColumns={visibleColumns} onChange={handleColumnsChange} />
              <Tooltip title="Refresh">
                <span>
                  <IconButton
                    size="small"
                    disabled={isRefetching}
                    onClick={handleRefresh}
                    aria-label="Refresh"
                  >
                    {isRefetching ? <CircularProgress size={16} /> : <RefreshCcw size={16} />}
                  </IconButton>
                </span>
              </Tooltip>
              <Tooltip title="Export">
                <span>
                  <IconButton
                    size="small"
                    aria-label="Export"
                    onClick={handleExportTraces}
                    disabled={
                      isExporting ||
                      prereqsPending ||
                      isLoading ||
                      (traceData?.traces ?? []).length === 0
                    }
                  >
                    {isExporting ? <CircularProgress size={16} /> : <Download size={16} />}
                  </IconButton>
                </span>
              </Tooltip>
            </>
          }
        >
          {/* A failed load is not an empty list; rows kept from an earlier load stay. */}
          {listError && !(traceData?.traces ?? []).length ? (
            <StateNotice
              icon={ServerCrash}
              tone="error"
              title="Couldn't load the traces"
              description={listError instanceof Error ? listError.message : "Retry in a moment."}
              actions={<Button onClick={handleRefresh}>Retry</Button>}
            />
          ) : (
            <TracesView
              traces={traceData?.traces ?? []}
              isLoading={prereqsPending || isLoading}
              selectedTrace={selectedTrace}
              isLoadingMore={isLoadingMore}
              hasMore={hasMore}
              hasActiveFilters={hasActiveFilters}
              loadError={loadError}
              visibleColumns={visibleColumns}
              onTraceSelect={handleTraceSelect}
              onLoadMore={loadMore}
              onConversationSelect={handleConversationSelect}
              sortOrder={sortOrder}
              onSortOrderChange={handleSortOrderChange}
              showScores={canReadScores}
            />
          )}
        </TraceFilterBar>
        <DrawerWrapper
          open={!!selectedTrace}
          disableScroll
          onClose={handleCloseDrawer}
          minWidth={"80vw"}
          fullscreen={drawerFullscreen}
        >
          <DrawerHeader
            title={selectedTrace ? "Trace Details:" : "Trace Details"}
            icon={<Workflow size={24} />}
            onClose={handleCloseDrawer}
            isFullscreen={drawerFullscreen}
            onToggleFullscreen={() => setDrawerFullscreen(v => !v)}
            meta={
              selectedTrace && (
                <TraceTitleMeta
                  traceId={selectedTrace}
                  conversationId={selectedTraceOverview?.conversationId}
                  onConversationSelect={handleConversationSelect}
                />
              )
            }
          />
          <DrawerContent>
            {selectedTrace &&
            resolvedTimeRange &&
            organization &&
            projectId &&
            agentId &&
            environmentName ? (
              <TraceDetails
                traceId={selectedTrace}
                organization={organization}
                project={projectId}
                component={agentId}
                environment={environmentName!}
                startTime={resolvedTimeRange.startTime}
                endTime={resolvedTimeRange.endTime}
                includeScores={canReadScores}
                overview={selectedTraceOverview}
                monitorNames={monitorNames}
                hasNoMonitors={hasNoMonitors}
                createMonitorPath={createMonitorPath}
              />
            ) : null}
          </DrawerContent>
        </DrawerWrapper>
      </PageLayout>
      <Snackbar
        open={!!exportError}
        autoHideDuration={6000}
        onClose={() => setExportError(null)}
        anchorOrigin={{ vertical: "bottom", horizontal: "center" }}
      >
        <Alert onClose={() => setExportError(null)} severity="error">
          {exportError}
        </Alert>
      </Snackbar>
      {/* Stays until closed: a click elsewhere on the page doesn't dismiss it. */}
      <Snackbar
        open={!!exportWarning}
        onClose={(_, reason) => {
          if (reason !== "clickaway") setExportWarning(null);
        }}
        anchorOrigin={{ vertical: "bottom", horizontal: "center" }}
      >
        <Alert onClose={() => setExportWarning(null)} severity="warning">
          {exportWarning?.map((line) => <div key={line}>{line}</div>)}
        </Alert>
      </Snackbar>
    </>
  );
};
