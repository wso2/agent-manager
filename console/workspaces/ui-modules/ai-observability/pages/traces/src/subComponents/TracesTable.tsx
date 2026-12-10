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

import React, { useCallback, useEffect, useRef, useState } from "react";
import {
  Typography,
  Tooltip,
  ListingTable,
  Box,
  Button,
  CircularProgress,
  IconButton,
  Link,
  Stack,
} from "@wso2/oxygen-ui";
import { FadeIn } from "@agent-management-platform/views";
import { copyToClipboard } from "@agent-management-platform/shared-component";
import type {
  TraceOverview,
  TraceScoreSummary,
} from "@agent-management-platform/types";
import {
  ArrowDown,
  CircleCheck,
  CircleX,
  Copy,
  Workflow,
} from "@wso2/oxygen-ui-icons-react";
import { DEFAULT_TRACE_COLUMNS, type TraceColumn } from "../traceColumns";
import { formatStartTime } from "../traceTime";

interface TracesTableProps {
  traces: TraceOverview[];
  onTraceSelect?: (traceId: string) => void;
  selectedTrace: string | null;
  isLoading?: boolean;
  isLoadingMore?: boolean;
  hasMore?: boolean;
  hasActiveFilters?: boolean;
  // Optional columns to show; the rest are always shown.
  visibleColumns?: TraceColumn[];
  // The last loadMore failed; auto-loading stops until Retry.
  loadError?: Error | null;
  // Resolves to whether the page added rows, or undefined if the list moved on.
  onLoadMore?: () => Promise<boolean | undefined>;
  onConversationSelect?: (conversationId: string) => void;
  sortOrder?: "asc" | "desc";
  onSortOrderChange?: (sortOrder: "asc" | "desc") => void;
  // Shows each trace's mean score; the list must have been read with scores.
  showScores?: boolean;
}

// How far below the visible area the end of the list is when the next page starts loading.
// The page scrolls inside PageContent, which clips the sentinel, so a viewport rootMargin
// would have no effect; the sentinel is this tall instead.
const PRELOAD_DISTANCE_PX = 200;

const toNStoSeconds = (ns: number) => {
  return ns / 1000_000_000;
};

const ellipsisSx = {
  display: "block",
  textOverflow: "ellipsis",
  overflow: "hidden",
  whiteSpace: "nowrap",
  maxWidth: "100%",
} as const;

// Numbers line up digit by digit down a column.
const numericSx = { fontVariantNumeric: "tabular-nums", whiteSpace: "nowrap" } as const;

// Shown in a cell that has no value, so blank cells don't read as a broken row.
function EmptyValue() {
  return (
    <Typography variant="body2" component="span" color="text.disabled">
      —
    </Typography>
  );
}

// One line of text, cut with an ellipsis; a dash when empty.
function TextCell({ text, tooltip }: { text?: string; tooltip: string }) {
  if (!text) return <EmptyValue />;
  return (
    <Tooltip title={tooltip}>
      <Typography variant="body2" component="span" sx={ellipsisSx}>
        {text}
      </Typography>
    </Tooltip>
  );
}

// Header label, width and alignment per column, in display order.
const COLUMNS: {
  field: string;
  headerName: string;
  width: number;
  align: "left" | "center" | "right";
  optional?: TraceColumn;
}[] = [
  { field: "status", headerName: "Status", width: 5, align: "center" },
  { field: "traceId", headerName: "Trace ID", width: 11, align: "left", optional: "traceId" },
  { field: "conversation", headerName: "Conversation", width: 11, align: "left", optional: "conversation" },
  { field: "input", headerName: "Input", width: 21, align: "left", optional: "input" },
  { field: "output", headerName: "Output", width: 21, align: "left", optional: "output" },
  { field: "models", headerName: "Models", width: 10, align: "left", optional: "models" },
  { field: "tools", headerName: "Tools", width: 10, align: "left", optional: "tools" },
  { field: "mcpServers", headerName: "MCP servers", width: 10, align: "left", optional: "mcpServers" },
  { field: "startTime", headerName: "Start time", width: 10, align: "left" },
  { field: "duration", headerName: "Duration", width: 6, align: "right" },
  { field: "tokens", headerName: "Tokens", width: 6, align: "right" },
  { field: "spans", headerName: "Spans", width: 5, align: "right" },
  { field: "scores", headerName: "Score", width: 6, align: "right" },
];

/** A trace's mean score, with each evaluator's mean in the tooltip. */
function ScoreCell({ scores }: { scores?: TraceScoreSummary }) {
  if (!scores || scores.count === 0) {
    return (
      <Typography variant="caption" component="span" color="text.secondary">
        -
      </Typography>
    );
  }
  const percent = (mean: number | null) =>
    mean === null ? "skipped" : `${(mean * 100).toFixed(0)}%`;
  const title = scores.evaluators
    .map((e) => `${e.evaluatorName}: ${percent(e.mean)}`)
    .join("\n");
  return (
    <Tooltip title={<span style={{ whiteSpace: "pre-line" }}>{title}</span>}>
      <Typography variant="caption" component="span">
        {percent(scores.mean)}
      </Typography>
    </Tooltip>
  );
}

// Line-style sort arrow matching the console's other icons; MUI rotates it for asc.
function SortArrow({ className }: { className?: string }) {
  return <ArrowDown size={14} className={className} />;
}

// Trace ID, truncated, with a button that copies it.
function TraceIdCell({ traceId }: { traceId: string }) {
  const [copied, setCopied] = useState(false);
  const timerRef = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useEffect(() => () => clearTimeout(timerRef.current), []);
  /** Copies the ID and shows "Copied!" briefly. */
  const copy = async (e: React.MouseEvent) => {
    // The row opens the trace drawer; this click only copies.
    e.stopPropagation();
    if (!(await copyToClipboard(traceId))) return;
    setCopied(true);
    clearTimeout(timerRef.current);
    timerRef.current = setTimeout(() => setCopied(false), 1500);
  };
  return (
    <Stack direction="row" alignItems="center" spacing={0.5}>
      <Tooltip title={traceId}>
        <Typography
          variant="body2"
          component="span"
          sx={{ ...ellipsisSx, fontFamily: "monospace", fontSize: "0.8125rem" }}
        >
          {traceId}
        </Typography>
      </Tooltip>
      <Tooltip title={copied ? "Copied!" : "Copy trace ID"}>
        <IconButton size="small" aria-label={`Copy trace ID ${traceId}`} onClick={copy}>
          <Copy size={14} />
        </IconButton>
      </Tooltip>
    </Stack>
  );
}

// Conversation ID, truncated, that sets the conversation filter on click.
function ConversationCell({
  conversationId,
  onSelect,
}: {
  conversationId?: string;
  onSelect?: (conversationId: string) => void;
}) {
  if (!conversationId) return <EmptyValue />;
  return (
    <Tooltip title={conversationId}>
      {onSelect ? (
        <Link
          component="button"
          variant="body2"
          underline="hover"
          aria-label={`Filter by conversation ${conversationId}`}
          onClick={(e: React.MouseEvent) => {
            // The row opens the trace drawer; this click filters instead.
            e.stopPropagation();
            onSelect(conversationId);
          }}
          sx={{ ...ellipsisSx, textAlign: "left" }}
        >
          {conversationId}
        </Link>
      ) : (
        <Typography variant="body2" component="span" sx={ellipsisSx}>
          {conversationId}
        </Typography>
      )}
    </Tooltip>
  );
}
// Names on one truncated line, with all of them in a tooltip; failed names are marked.
function NamesCell({ names, failed }: { names?: string[]; failed?: string[] }) {
  if (!names?.length) return <EmptyValue />;
  const isFailed = (name: string) => !!failed?.includes(name);
  return (
    <Tooltip title={names.map((n) => (isFailed(n) ? `${n} (failed)` : n)).join(", ")}>
      <Typography variant="body2" component="span" sx={ellipsisSx}>
        {names.map((n, i) => (
          <React.Fragment key={n}>
            {i > 0 && ", "}
            {isFailed(n) ? (
              <Box component="span" sx={{ color: "error.main" }}>
                {n}
              </Box>
            ) : (
              n
            )}
          </React.Fragment>
        ))}
      </Typography>
    </Tooltip>
  );
}

/** Trace list table with optional columns; loads the next page as its end scrolls into view. */
export function TracesTable({
  traces,
  onTraceSelect,
  selectedTrace,
  isLoading = false,
  isLoadingMore = false,
  hasMore = false,
  hasActiveFilters = false,
  visibleColumns = DEFAULT_TRACE_COLUMNS,
  loadError,
  onLoadMore,
  onConversationSelect,
  sortOrder = "desc",
  onSortOrderChange,
  showScores = false,
}: TracesTableProps) {
  const columns = COLUMNS.filter(
    (c) =>
      (!c.optional || visibleColumns.includes(c.optional)) &&
      (c.field !== "scores" || showScores),
  );
  const showTraceId = visibleColumns.includes("traceId");
  const showConversation = visibleColumns.includes("conversation");
  const showInput = visibleColumns.includes("input");
  const showOutput = visibleColumns.includes("output");
  const showModels = visibleColumns.includes("models");
  const showTools = visibleColumns.includes("tools");
  const showMCPServers = visibleColumns.includes("mcpServers");

  const [sentinel, setSentinel] = useState<HTMLElement | null>(null);
  // Set when a load added no rows; auto-loading waits for a click.
  const [paused, setPaused] = useState(false);
  // A new object per load result, so the render that brings the load's rows can be told apart.
  const [loadResult, setLoadResult] = useState<{ added: boolean } | null>(null);
  const prevResultRef = useRef(loadResult);
  const prevTracesRef = useRef(traces);

  // A load from a list that has since been reset resolves undefined and is ignored.
  const loadMore = useCallback(async () => {
    const added = await onLoadMore?.();
    if (added !== undefined) setLoadResult({ added });
  }, [onLoadMore]);

  // Pause when a finished load added no rows, resume when one did, and reset on a new list.
  useEffect(() => {
    if (loadResult !== prevResultRef.current) {
      setPaused(!loadResult?.added);
    } else if (traces !== prevTracesRef.current && !isLoadingMore) {
      setPaused(false);
    }
    prevResultRef.current = loadResult;
    prevTracesRef.current = traces;
  }, [traces, isLoadingMore, loadResult]);

  const autoLoad = hasMore && !isLoadingMore && !paused && !loadError;

  // Loads once when the sentinel is in view. A new observer after each load checks again.
  useEffect(() => {
    if (!sentinel || !autoLoad) return;
    const observer = new IntersectionObserver(([entry]) => {
      if (!entry?.isIntersecting) return;
      observer.disconnect();
      loadMore();
    });
    observer.observe(sentinel);
    return () => observer.disconnect();
  }, [sentinel, autoLoad, loadMore]);

  const showMoreRow = hasMore || isLoadingMore;

  // Spinner, Retry after an error, or a Load More button when auto-loading is off.
  const moreStatus = (manual: boolean) => (
    <Stack direction="row" spacing={1} alignItems="center" justifyContent="center" minHeight={32}>
      {isLoadingMore ? (
        <CircularProgress size={16} />
      ) : loadError && hasMore ? (
        <>
          <Typography variant="caption" color="error">
            Couldn&apos;t load more traces.
          </Typography>
          <Button size="small" variant="text" onClick={loadMore}>
            Retry
          </Button>
        </>
      ) : manual && hasMore ? (
        <Button size="small" variant="text" onClick={loadMore} startIcon={<ArrowDown size={16} />}>
          Load more traces
        </Button>
      ) : null}
    </Stack>
  );

  // Start Time sorts the list; clicking it flips the order.
  const head = (
    <ListingTable.Head>
      <ListingTable.Row>
        {columns.map((c) => (
          <ListingTable.Cell
            key={c.field}
            align={c.align}
            width={`${c.width}%`}
            sx={{ whiteSpace: "nowrap" }}
          >
            {c.field === "startTime" ? (
              <ListingTable.SortLabel
                active
                direction={sortOrder}
                IconComponent={SortArrow}
                onClick={() => onSortOrderChange?.(sortOrder === "desc" ? "asc" : "desc")}
              >
                {c.headerName}
              </ListingTable.SortLabel>
            ) : (
              c.headerName
            )}
          </ListingTable.Cell>
        ))}
      </ListingTable.Row>
    </ListingTable.Head>
  );

  return (
    <FadeIn>
      {isLoading ? (
        <ListingTable.Container>
          <ListingTable density="standard">{head}</ListingTable>
          <Box sx={{ display: "flex", alignItems: "center", justifyContent: "center", height: 320 }}>
            <CircularProgress aria-label="Loading traces" />
          </Box>
        </ListingTable.Container>
      ) : traces.length > 0 ? (
        <ListingTable.Container>
          <ListingTable density="standard">
            {head}
            <ListingTable.Body>
              {traces.map((trace) => (
                <ListingTable.Row
                  key={trace.traceId}
                  hover
                  selected={selectedTrace === trace.traceId}
                  clickable
                  onClick={() => onTraceSelect?.(trace.traceId)}
                >
                  <ListingTable.Cell
                    align="center"
                    sx={{
                      color: (theme) =>
                        (trace.status?.errorCount ?? 0) > 0
                          ? theme.palette.error.main
                          : theme.palette.success.main,
                      maxWidth: 20,
                    }}
                  >
                    {/* Empty when the trace store reports no status. */}
                    {trace.status && (
                      <Tooltip
                        title={
                          trace.status.errorCount > 0
                            ? `${trace.status.errorCount} errors found`
                            : "No errors"
                        }
                      >
                        <Box component="span" sx={{ display: "inline-flex", verticalAlign: "middle" }}>
                          {trace.status.errorCount > 0 ? (
                            <CircleX size={16} aria-label="Errors" />
                          ) : (
                            <CircleCheck size={16} aria-label="No errors" />
                          )}
                        </Box>
                      </Tooltip>
                    )}
                  </ListingTable.Cell>
                  {showTraceId && (
                    <ListingTable.Cell align="left" sx={{ maxWidth: 160 }}>
                      <TraceIdCell traceId={trace.traceId} />
                    </ListingTable.Cell>
                  )}
                  {showConversation && (
                    <ListingTable.Cell align="left" sx={{ maxWidth: 160 }}>
                      <ConversationCell
                        conversationId={trace.conversationId}
                        onSelect={onConversationSelect}
                      />
                    </ListingTable.Cell>
                  )}
                  {showInput && (
                    <ListingTable.Cell align="left" sx={{ maxWidth: 200 }}>
                      <TextCell
                        text={trace.input}
                        tooltip="Preview only. Open the trace for the full input."
                      />
                    </ListingTable.Cell>
                  )}
                  {showOutput && (
                    <ListingTable.Cell align="left" sx={{ maxWidth: 200 }}>
                      <TextCell
                        text={trace.output}
                        tooltip="Preview only. Open the trace for the full output."
                      />
                    </ListingTable.Cell>
                  )}
                  {showModels && (
                    <ListingTable.Cell align="left" sx={{ maxWidth: 160 }}>
                      <NamesCell names={trace.models} />
                    </ListingTable.Cell>
                  )}
                  {showTools && (
                    <ListingTable.Cell align="left" sx={{ maxWidth: 160 }}>
                      <NamesCell names={trace.tools} failed={trace.failedTools} />
                    </ListingTable.Cell>
                  )}
                  {showMCPServers && (
                    <ListingTable.Cell align="left" sx={{ maxWidth: 160 }}>
                      <NamesCell names={trace.mcpServers} />
                    </ListingTable.Cell>
                  )}
                  <ListingTable.Cell align="left">
                    <Typography
                      variant="body2"
                      component="span"
                      color="text.secondary"
                      sx={{ ...ellipsisSx, ...numericSx }}
                    >
                      {formatStartTime(trace.startTime)}
                    </Typography>
                  </ListingTable.Cell>
                  <ListingTable.Cell align="right">
                    <Typography variant="body2" component="span" sx={numericSx}>
                      {toNStoSeconds(trace.durationInNanos).toFixed(2)}s
                    </Typography>
                  </ListingTable.Cell>
                  <ListingTable.Cell align="right">
                    {(() => {
                      const tu = trace.tokenUsage;
                      // null-check rather than truthy: a legitimate 0-token
                      // trace (e.g. error path) should still render "0", not "-".
                      const hasTotal = tu?.totalTokens != null;
                      // partial=true means the trace had more LLM leaves than
                      // the list view aggregates; render an approximate marker
                      // and an explanatory tooltip.
                      const tooltip = hasTotal
                        ? tu?.partial
                          ? "Approximate total. This trace has more LLM spans than the list view aggregates. Open the trace for the exact total."
                          : `${tu?.inputTokens} input tokens, ${tu?.outputTokens} output tokens`
                        : "";
                      if (!hasTotal) return <EmptyValue />;
                      return (
                        <Tooltip title={tooltip}>
                          <Typography variant="body2" component="span" sx={numericSx}>
                            {tu?.totalTokens}
                            {tu?.partial ? "+" : null}
                          </Typography>
                        </Tooltip>
                      );
                    })()}
                  </ListingTable.Cell>
                  <ListingTable.Cell align="right">
                    <Typography variant="body2" component="span" sx={numericSx}>
                      {trace.spanCount}
                    </Typography>
                  </ListingTable.Cell>
                  {showScores && (
                    <ListingTable.Cell align="right">
                      <ScoreCell scores={trace.scores} />
                    </ListingTable.Cell>
                  )}
                </ListingTable.Row>
              ))}
              {showMoreRow && (
                <ListingTable.Row>
                  <ListingTable.Cell
                    colSpan={columns.length}
                    align="center"
                    sx={{ position: "relative" }}
                  >
                    <Box
                      ref={setSentinel}
                      data-testid="traces-sentinel"
                      aria-hidden
                      sx={{
                        position: "absolute",
                        left: 0,
                        right: 0,
                        bottom: 0,
                        height: PRELOAD_DISTANCE_PX,
                        pointerEvents: "none",
                      }}
                    />
                    {moreStatus(paused)}
                  </ListingTable.Cell>
                </ListingTable.Row>
              )}
            </ListingTable.Body>
          </ListingTable>
        </ListingTable.Container>
      ) : (
        <ListingTable.Container>
          {/* The header stays so the sort order can still change. */}
          <ListingTable density="standard">{head}</ListingTable>
          <ListingTable.EmptyState
            illustration={<Workflow size={64} />}
            title="No traces found!"
            description={
              hasActiveFilters
                ? "Try changing the filters or the time range"
                : "Try changing the time range"
            }
          />
          {/* A filtered page can be empty while later pages hold matches; load those on click. */}
          {showMoreRow && <Box sx={{ pb: 2 }}>{moreStatus(true)}</Box>}
        </ListingTable.Container>
      )}
    </FadeIn>
  );
}
