/**
 * Copyright (c) 2025, WSO2 LLC. (https://www.wso2.com).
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

import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { EnvironmentSelector } from "@agent-management-platform/shared-component";
import {
  DrawerContent,
  DrawerHeader,
  DrawerWrapper,
  PageLayout,
  TIME_RANGE_OPTIONS,
  TimeRangeSelector,
  useTimeRangeParams,
} from "@agent-management-platform/views";
import { useParams, useSearchParams } from "react-router-dom";
import {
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
} from "@wso2/oxygen-ui-icons-react";
import {
  useTraceList,
  useExportTraces,
  useGetAgent,
  useGetOrganization,
  useListEnvironments,
  isObserverConfigured,
  type TraceListWithRange,
  ConsoleAction,
  useTrack,
} from "@agent-management-platform/api-client";
import {
  TraceColumnsMenu,
  TraceDetails,
  TraceFilterBar,
  TracesView,
} from "./subComponents";
import { parseTraceFilters, withTraceFilters } from "./traceFilters";
import { type TraceColumn, parseTraceColumns, withTraceColumns } from "./traceColumns";
import { formatStartTime } from "./traceTime";
import {
  Alert,
  Button,
  CircularProgress,
  IconButton,
  Snackbar,
  Stack,
} from "@wso2/oxygen-ui";

// The error for an export where every selected trace failed, or null when there
// is something to download. Without a filter, the API answers 200 with no traces
// only when each one lacks a root span, which no retry fixes. With a filter, the
// failures may also be traces it couldn't read, so it says less.
const exportNothingError = (
  resp: TraceExportResponse,
  filtered: boolean,
): string | null => {
  const failed = resp.failedTraceIds?.length ?? 0;
  if (failed === 0 || resp.traces.length > 0) return null;
  const traces = failed === 1 ? "1 trace" : `${failed} traces`;
  if (filtered) return `${traces} couldn't be exported, so no file was downloaded.`;
  return `${traces} can't be exported because ${failed === 1 ? "it has" : "they have"} no root span, so no file was downloaded.`;
};

// Warning lines for an export file that may be partial, or null when it is complete.
const exportWarningLines = (
  resp: TraceExportResponse,
  filtered: boolean,
): string[] | null => {
  const searchedTo = resp.lookedBackTo ? formatStartTime(resp.lookedBackTo) : undefined;
  const lines: string[] = [];
  if (resp.spansTruncated) {
    lines.push(
      "Some traces have more than 1,000 spans. The file has the first 1,000 spans of each.",
    );
  }
  if (resp.tracesOmitted) {
    lines.push(
      "The export holds at most 50,000 spans, so some traces were left out. Narrow the time range to export the rest.",
    );
  }
  if (resp.spansTruncated || resp.tracesOmitted) {
    if (filtered && searchedTo) {
      lines.push(`The search may also have stopped early: it searched as far as ${searchedTo}.`);
    }
  } else if (resp.truncated) {
    lines.push(
      [
        "The export stopped before the end of the time range.",
        searchedTo && `It searched as far as ${searchedTo}.`,
        "Narrow the time range to export the rest.",
      ]
        .filter(Boolean)
        .join(" "),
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
  const organization = orgData?.namespace;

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

  const {
    customStartTime,
    customEndTime,
    hasCustomRange,
    handleCustomRangeApply,
  } = useTimeRangeParams(searchParams, setSearchParams);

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

  const limit = useMemo(() => {
    const parsed = parseInt(searchParams.get("limit") || "10", 10);
    return Number.isFinite(parsed) && parsed > 0 ? parsed : 10;
  }, [searchParams]);

  const sortOrder = useMemo(() => {
    const raw = searchParams.get("sortOrder");
    return (raw === "asc" || raw === "desc") ? raw : "desc" as GetTraceListPathParams["sortOrder"];
  }, [searchParams]);

  const filters = useMemo(() => parseTraceFilters(searchParams), [searchParams]);
  const hasActiveFilters = Object.keys(filters).length > 0;
  const [filtersOpen, setFiltersOpen] = useState(false);

  const visibleColumns = useMemo(() => parseTraceColumns(searchParams), [searchParams]);

  const {
    data: traceData,
    isLoading,
    refetch,
    isRefetching,
    loadMore,
    isLoadingMore,
    hasMore,
    truncated,
    lookedBackTo,
    loadError,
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
    { filters, paged: true },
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

  // Set on a filter change; holds the list shown before it so the check waits for the new one.
  const selectionCheckRef = useRef<{ staleData: typeof traceData } | null>(null);

  /** Writes the filters to the URL and rechecks the open trace once the new list loads. */
  const handleFiltersChange = useCallback(
    (nextFilters: TraceFilters) => {
      const next = withTraceFilters(searchParams, nextFilters);
      const applied = parseTraceFilters(next);
      if (JSON.stringify(applied) === JSON.stringify(filters)) return;
      for (const key of Object.keys(applied) as (keyof TraceFilters)[]) {
        if (JSON.stringify(applied[key]) !== JSON.stringify(filters[key])) {
          track(ConsoleAction.FilterApplied, { page: "traces", filter: key });
        }
      }
      selectionCheckRef.current = selectedTrace ? { staleData: traceData } : null;
      setSearchParams(next);
    },
    [searchParams, setSearchParams, filters, selectedTrace, traceData, track],
  );

  /** Filters the list to one conversation. */
  const handleConversationSelect = useCallback(
    (conversationId: string) => handleFiltersChange({ ...filters, conversationId }),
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
        environment: environmentName,
        startTime,
        endTime,
        sortOrder,
        limit,
        filters,
      });

      const nothingError = exportNothingError(exportData, hasActiveFilters);
      if (nothingError) {
        setExportError(nothingError);
        return;
      }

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

      setExportWarning(exportWarningLines(exportData, hasActiveFilters));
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

  const handleTimeRangeChange = useCallback(
    (newTimeRange: string) => {
      const next = new URLSearchParams(searchParams);
      next.set("timeRange", newTimeRange as TraceListTimeRange);
      next.delete("startTime");
      next.delete("endTime");
      setSearchParams(next);
    },
    [searchParams, setSearchParams],
  );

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

  const obsUrlMissing = !isObserverConfigured();

  if (obsUrlMissing) {
    return (
      <PageLayout title="Traces" disableIcon>
        <Alert severity="error" sx={{ mt: 2 }}>
          <strong>Observer not configured.</strong> Ask your platform
          administrator to set <code>AM_OBSERVER_PUBLIC_URL</code> on the
          agent-manager service.
        </Alert>
      </PageLayout>
    );
  }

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
        actions={
          <Stack
            direction="row"
            spacing={2}
            alignItems="center"
            flexWrap="wrap"
          >
            <EnvironmentSelector />
            <TimeRangeSelector
              preset={timeRange}
              customStart={customStartTime}
              customEnd={customEndTime}
              options={TIME_RANGE_OPTIONS}
              onPresetChange={handleTimeRangeChange}
              onCustomRangeApply={handleCustomRangeApply}
            />

            <TraceColumnsMenu
              visibleColumns={visibleColumns}
              onChange={handleColumnsChange}
            />

            {/* Refresh Button */}
            <IconButton
              size="small"
              disabled={isRefetching}
              onClick={handleRefresh}
              aria-label="Refresh"
            >
              {isRefetching ? (
                <CircularProgress size={16} />
              ) : (
                <RefreshCcw size={16} />
              )}
            </IconButton>

            {/* Export Button */}
            <Button
              size="small"
              variant="outlined"
              startIcon={
                isExporting ? (
                  <CircularProgress size={16} />
                ) : (
                  <Download size={16} />
                )
              }
              onClick={handleExportTraces}
              disabled={
                isExporting ||
                prereqsPending ||
                isLoading ||
                (traceData?.traces ?? []).length === 0
              }
            >
              Export
            </Button>
          </Stack>
        }
      >
        <TraceFilterBar
          filters={filters}
          onChange={handleFiltersChange}
          open={filtersOpen && !selectedTrace}
          onOpenChange={setFiltersOpen}
          onTraceSearch={handleTraceSelect}
        >
          <TracesView
            traces={traceData?.traces ?? []}
            isLoading={prereqsPending || isLoading}
            selectedTrace={selectedTrace}
            isLoadingMore={isLoadingMore}
            hasMore={hasMore}
            hasActiveFilters={hasActiveFilters}
            truncated={truncated}
            lookedBackTo={lookedBackTo}
            loadError={loadError}
            visibleColumns={visibleColumns}
            onTraceSelect={handleTraceSelect}
            onLoadMore={loadMore}
            onConversationSelect={handleConversationSelect}
            sortOrder={sortOrder}
            onSortOrderChange={handleSortOrderChange}
          />
        </TraceFilterBar>
        <DrawerWrapper
          open={!!selectedTrace}
          disableScroll
          onClose={handleCloseDrawer}
          minWidth={"80vw"}
          fullscreen={drawerFullscreen}
          // A solid surface: the panel's translucent glass let the traces table show through
          // behind the span tree, which reads as clutter in light mode. The page background
          // also sets off the white span and message cards.
          sx={{
            // Same opaque recipe as TraceFiltersDrawer.
            "& .MuiDrawer-paper": {
              bgcolor: "background.default",
              backgroundImage: "none",
              backdropFilter: "none",
            },
          }}
        >
          <DrawerHeader
            title="Trace Details"
            icon={<Workflow size={24} />}
            onClose={handleCloseDrawer}
            isFullscreen={drawerFullscreen}
            onToggleFullscreen={() => setDrawerFullscreen(v => !v)}
          />
          <DrawerContent fill>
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
