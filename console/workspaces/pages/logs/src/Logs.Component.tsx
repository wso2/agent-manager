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
import { EnvironmentSelector, isListEmpty } from "@agent-management-platform/shared-component";
import {
  filterToggleGroupSx,
  LogsPanel,
  PageLayout,
  TIME_RANGE_OPTIONS,
  TimeRangeSelector,
  useTimeRangeParams,
} from "@agent-management-platform/views";
import { useParams, useSearchParams } from "react-router-dom";
import {
  TraceListTimeRange,
  type LogLevel,
} from "@agent-management-platform/types";
import { debounce } from "lodash";
import { useAgentRuntimeLogs, isObserverConfigured,
  ConsoleAction,
  useTrack,
} from "@agent-management-platform/api-client";
import {
  Alert,
  Box,
  CircularProgress,
  IconButton,
  SearchBar,
  Stack,
  ToggleButton,
  ToggleButtonGroup,
} from "@wso2/oxygen-ui";
import { RefreshCcw } from "@wso2/oxygen-ui-icons-react";

const LOG_LEVEL_OPTIONS: { value: LogLevel; label: string }[] = [
  { value: "ERROR", label: "Error" },
  { value: "WARN", label: "Warn" },
  { value: "INFO", label: "Info" },
  { value: "DEBUG", label: "Debug" },
];
const ALL_LEVELS = "ALL";

interface LogLevelToggleProps {
  value: LogLevel[];
  onChange: (levels: LogLevel[]) => void;
}

/**
 * All, or any mix of levels; applies straight away. Styled like the status toggle on
 * Traces. No level picked means All, so picking All clears the others.
 */
const LogLevelToggle: React.FC<LogLevelToggleProps> = ({ value, onChange }) => {
  const isAll = value.length === 0;
  return (
    <ToggleButtonGroup
      size="small"
      value={isAll ? [ALL_LEVELS] : value}
      aria-label="Log level"
      onChange={(_, next: string[]) => {
        if (!isAll && next.includes(ALL_LEVELS)) {
          onChange([]);
          return;
        }
        onChange(next.filter((level) => level !== ALL_LEVELS) as LogLevel[]);
      }}
      sx={filterToggleGroupSx}
    >
      <ToggleButton value={ALL_LEVELS}>All</ToggleButton>
      {LOG_LEVEL_OPTIONS.map(({ value: level, label }) => (
        <ToggleButton key={level} value={level}>
          {label}
        </ToggleButton>
      ))}
    </ToggleButtonGroup>
  );
};

const DEFAULT_PAGE_SIZE = 300;
const DEBOUNCE_TIME = 2000;
type SortOrder = "asc" | "desc";

export const LogsComponent: React.FC = () => {
  const { agentId, orgId, projectId, envId } = useParams();
  const [searchParams, setSearchParams] = useSearchParams();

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

  const sortOrder = useMemo(
    () => (searchParams.get("sortOrder") as SortOrder) || "desc",
    [searchParams],
  );

  const search = useMemo(
    () => searchParams.get("search") || "",
    [searchParams],
  );

  const selectedLogLevels = useMemo((): LogLevel[] => {
    const raw = searchParams.get("logLevels");
    if (!raw) return [];
    return raw.split(",").filter(Boolean) as LogLevel[];
  }, [searchParams]);

  const handleLogLevelChange = useCallback(
    (levels: LogLevel[]) => {
      const next = new URLSearchParams(searchParams);
      if (levels.length === 0) {
        next.delete("logLevels");
      } else {
        next.set("logLevels", levels.join(","));
      }
      setSearchParams(next);
    },
    [searchParams, setSearchParams],
  );
  const { track } = useTrack();
  const [searchPhrase, setSearchPhrase] = useState(search);

  // One action per settled query rather than per keystroke: searchPhrase is
  // already debounced above, and the level filter changes discretely. The
  // phrase is never reported — users grep their own logs for their own data.
  // Keyed on a string rather than the array: selectedLogLevels is rebuilt by
  // useMemo on every searchParams change, so depending on it would re-report a
  // query when only the sort order or an unrelated param moved.
  const logLevelKey = selectedLogLevels.join(",");
  // The phrase itself goes into the key so that changing one search to another
  // (timeout → connection refused) counts as a new query. That is safe because
  // the key never leaves the browser: it is only compared against
  // lastReportedQuery below. What is reported is filter_count, which records
  // only whether a phrase is present.
  const logQueryKey = [
    hasCustomRange ? "custom" : (timeRange ?? "unspecified"),
    logLevelKey,
    searchPhrase,
  ].join("|");

  // Seeded with the query the page opens on, so the first effect run reports
  // nothing: arriving at Logs is a page view, not a query, and counting it as
  // one would make this metric a copy of page views. Seeding (rather than a
  // "first run" flag) also survives StrictMode's double-invoke in dev, where a
  // flag would let the second run through.
  const lastReportedQuery = useRef(logQueryKey);
  useEffect(() => {
    if (lastReportedQuery.current === logQueryKey) {
      return;
    }
    lastReportedQuery.current = logQueryKey;
    track(ConsoleAction.LogQuery, {
      time_range: hasCustomRange ? "custom" : (timeRange ?? "unspecified"),
      filter_count:
        (logLevelKey ? logLevelKey.split(",").length : 0) + (searchPhrase ? 1 : 0),
    });
  }, [track, timeRange, hasCustomRange, logLevelKey, searchPhrase, logQueryKey]);
  const setDebouncedSearch = useMemo(
    () => debounce((searchValue: string) => setSearchPhrase(searchValue), DEBOUNCE_TIME),
    [setSearchPhrase],
  );

  useEffect(() => {
    setDebouncedSearch(search);
  }, [setDebouncedSearch, search]);

  const logFilterRequest = useMemo(
    () => ({
      environmentName: envId ?? "",
      timeRange: timeRange,
      startTime: hasCustomRange ? customStartTime : undefined,
      endTime: hasCustomRange ? customEndTime : undefined,
      sortOrder: sortOrder,
      searchPhrase,
      logLevels: selectedLogLevels.length > 0 ? selectedLogLevels : undefined,
    }),
    [
      envId, timeRange, hasCustomRange, customStartTime, customEndTime, sortOrder, searchPhrase,
      selectedLogLevels,
    ],
  );

  const logParams = useMemo(
    () => ({ agentName: agentId, orgName: orgId, projName: projectId }),
    [agentId, orgId, projectId],
  );

  const {
    logs,
    error,
    isLoading,
    isRefetching,
    refetch,
    isLoadingOlder,
    isLoadingNewer,
    loadOlder,
    loadNewer,
    hasMoreOlder,
    hasMoreNewer,
  } = useAgentRuntimeLogs(
    logParams,
    logFilterRequest,
    {
      refetchInterval: false,
      pageSize: DEFAULT_PAGE_SIZE,
    },
  );

  const handleRefresh = useCallback(() => {
    refetch();
  }, [refetch]);

  const handleSearch = useCallback(
    (searchValue: string) => {
      const next = new URLSearchParams(searchParams);
      next.set("search", searchValue);
      setSearchParams(next);
    },
    [searchParams, setSearchParams],
  );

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

  // Nothing to search or filter: hide the toolbar, per the "no items" rule. A search
  // or level filter with no matches keeps it, so the filter can be changed back. The
  // request uses searchPhrase, which trails the field by the debounce, so a search
  // still pending counts as a filter: clearing the field must not unmount it mid-edit.
  const hideToolbar =
    !error &&
    isListEmpty({
      isLoading,
      count: logs?.length ?? 0,
      isFiltered:
        search.trim() !== "" || searchPhrase.trim() !== "" || selectedLogLevels.length > 0,
    });

  // Mirror Traces.Component: without a configured observer the request fails
  // as an opaque "Failed to fetch" snackbar, so surface an actionable empty
  // state instead.
  if (!isObserverConfigured()) {
    return (
      <PageLayout title="Runtime Logs" disableIcon>
        <Alert severity="error" sx={{ mt: 2 }}>
          <strong>Observer not configured.</strong> Ask your platform
          administrator to set <code>AM_OBSERVER_PUBLIC_URL</code> on the
          agent-manager service.
        </Alert>
      </PageLayout>
    );
  }

  return (
    <PageLayout
      title="Runtime Logs"
      disableIcon
      actions={
        <Stack direction="row" spacing={2} alignItems="center" flexWrap="wrap">
          <EnvironmentSelector />
          <TimeRangeSelector
            preset={timeRange}
            customStart={customStartTime}
            customEnd={customEndTime}
            options={TIME_RANGE_OPTIONS}
            onPresetChange={handleTimeRangeChange}
            onCustomRangeApply={handleCustomRangeApply}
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
        </Stack>
      }
    >
      {/* The same toolbar row as Traces: search on the left, the level toggle on the right. */}
      {!hideToolbar && (
        <Stack
          direction="row"
          alignItems="center"
          justifyContent="space-between"
          flexWrap="wrap"
          useFlexGap
          gap={2}
          mb={2}
        >
          <SearchBar
            placeholder="Search logs"
            size="small"
            value={search}
            onChange={(event: React.ChangeEvent<HTMLInputElement>) =>
              handleSearch(event.target.value)}
            sx={{ width: 300, maxWidth: "100%" }}
          />
          {/* Pushed right, so it stays on the right even when a narrow row wraps it below. */}
          <Box sx={{ ml: "auto" }}>
            <LogLevelToggle value={selectedLogLevels} onChange={handleLogLevelChange} />
          </Box>
        </Stack>
      )}
      <LogsPanel
        logs={logs}
        isLoading={isLoading}
        error={error}
        isLoadingUp={sortOrder === "asc" ? isLoadingNewer : isLoadingOlder}
        isLoadingDown={sortOrder === "asc" ? isLoadingOlder : isLoadingNewer}
        hasMoreUp={sortOrder === "asc" ? hasMoreNewer : hasMoreOlder}
        hasMoreDown={sortOrder === "asc" ? hasMoreOlder : hasMoreNewer}
        onLoadUp={sortOrder === "asc" ? loadNewer : loadOlder}
        onLoadDown={sortOrder === "asc" ? loadOlder : loadNewer}
        sortOrder={sortOrder}
        onSortOrderChange={handleSortOrderChange}
      />
    </PageLayout>
  );
};

export default LogsComponent;
