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

import {
  Box,
  Card,
  CardActionArea,
  CircularProgress,
  Stack,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { useTrace, useSpanDetail } from "@agent-management-platform/api-client";
import { FadeIn, NoDataFound } from "@agent-management-platform/views";
import { Span, TraceOverview, TraceSpanSummary } from "@agent-management-platform/types";
import { PanelRightOpen, Workflow } from "@wso2/oxygen-ui-icons-react";
import { useCallback, useEffect, useMemo, useState } from "react";
import { SpanDetailsPanel } from "./SpanDetailsPanel";
import { fadeInSx } from "./spanTree/motion";
import { SpanTreeTable } from "./spanTree/SpanTreeTable";
import { ScoreCards, spanScoreSummaries, spanScoreValues, traceScoreValues } from "./TraceScores";
import { TraceSummary } from "./TraceSummary";

/** A centred spinner filling the space it stands in for (UX_GUIDELINES.md §3). */
function Loading({ label }: { label: string }) {
  return (
    <Box
      sx={{
        flex: 1,
        minHeight: 0,
        height: "100%",
        display: "flex",
        alignItems: "center",
        justifyContent: "center",
      }}
    >
      <CircularProgress size={32} aria-label={label} />
    </Box>
  );
}

// The span details panel's widest, so a maximized drawer gives the rest to the tree.
const SPAN_DETAILS_MAX_PX = 720;

// The collapsed details' rail, with its gap to the tree.
const RAIL_PX = 56;
// How long the details take to collapse or open.
const PANEL_MS = 240;
// What fades waits for the width to settle before it appears.
const FADE_MS = 120;

const reducedMotion = {
  "@media (prefers-reduced-motion: reduce)": { transition: "none" },
} as const;

/** Fades a layer of the details card: it leaves at once, and arrives once the card has
 *  changed width, so neither shows squeezed. */
function crossFade(shown: boolean) {
  return {
    opacity: shown ? 1 : 0,
    visibility: shown ? "visible" : "hidden",
    transition: shown
      ? `opacity ${FADE_MS}ms ease-out ${PANEL_MS - FADE_MS}ms, visibility 0s ${PANEL_MS - FADE_MS}ms`
      : `opacity ${FADE_MS}ms ease-in, visibility 0s ${FADE_MS}ms`,
    ...reducedMotion,
  } as const;
}

/** Adapts a list-summary to the Span shape SpanTreeTable reads.
 *  Field names differ between the two backend endpoints:
 *  spanName → name, durationNs → durationInNanos.
 *  spanKind (name-based detection) is mapped into ampAttributes.kind so the
 *  SpanIcon renders an icon before full span details are fetched. */
function traceSpanSummaryToSpan(s: TraceSpanSummary): Span {
  const ampAttributes =
    s.spanKind || s.error
      ? {
          kind: s.spanKind ?? "",
          ...(s.error
            ? { status: { error: true, message: s.statusMessage } }
            : {}),
        }
      : undefined;
  return {
    spanId: s.spanId,
    parentSpanId: s.parentSpanId?.trim() || undefined,
    name: s.spanName,
    startTime: s.startTime,
    endTime: s.endTime,
    durationInNanos: s.durationNs,
    ampAttributes,
    tokenUsage: s.tokenUsage,
    source: s.source,
  };
}

interface TraceDetailsProps {
  traceId: string;
  organization: string;
  project: string;
  component: string;
  environment: string;
  startTime: string;
  endTime: string;
  // Reads and shows the trace's scores; needs the permission to read them.
  includeScores?: boolean;
  /** The trace's row in the list, for what the trace has as a whole. */
  overview?: TraceOverview;
  /** The agent's monitors' names by ID; a score whose monitor isn't here shows the ID. */
  monitorNames?: ReadonlyMap<string, string>;
  /** The agent has no monitor, so nothing scores its traces. */
  hasNoMonitors?: boolean;
  /** Where a monitor is added; omit when the viewer may not add one. */
  createMonitorPath?: string;
}
export function TraceDetails({
  traceId,
  organization,
  project,
  component,
  environment,
  startTime,
  endTime,
  includeScores = false,
  overview,
  monitorNames,
  hasNoMonitors = false,
  createMonitorPath,
}: TraceDetailsProps) {
  const {
    data: traceDetails,
    isPending: isTracePending,
    isError: isTraceError,
    isTruncated,
  } = useTrace(
    organization,
    project,
    component,
    environment,
    traceId,
    startTime,
    endTime,
    includeScores,
  );

  const [selectedSpanId, setSelectedSpanId] = useState<string | null>(null);
  // Collapsed, the span details shrink to a rail and the tree takes the width.
  const [detailsOpen, setDetailsOpen] = useState(true);

  // Choosing a span asks for its details, so a collapsed panel opens again.
  const handleOpenAttributesClick = useCallback((span: Span) => {
    setSelectedSpanId(span.spanId);
    setDetailsOpen(true);
  }, []);

  const spanKey = useMemo(
    () => traceDetails?.spans?.map((s) => s.spanId).join(",") ?? "",
    [traceDetails?.spans],
  );

  useEffect(() => {
    const spans = traceDetails?.spans;
    if (!spans?.length) {
      setSelectedSpanId(null);
      return;
    }
    setSelectedSpanId((current) => {
      if (current && spans.some((s) => s.spanId === current)) {
        return current;
      }
      const root = spans.find((s) => !s.parentSpanId?.trim()) ?? spans[0];
      return root?.spanId ?? null;
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [traceId, spanKey]);

  const {
    data: spanDetail,
    isPending: isSpanDetailPending,
    isError: isSpanDetailError,
  } = useSpanDetail(
    { organization, project, agent: component },
    traceId,
    selectedSpanId,
    !!traceDetails?.spans?.length && !!selectedSpanId,
  );

  const panelSpan =
    spanDetail && spanDetail.spanId === selectedSpanId ? spanDetail : null;

  // The tree reads only the span summaries, which carry each span's kind, status
  // and tokens, so opening a span's details never changes its row.
  const spansForExplorer = useMemo(
    () => (traceDetails?.spans ?? []).map(traceSpanSummaryToSpan),
    [traceDetails?.spans],
  );

  // The span table's score columns, only when the viewer may read scores.
  const spanScores = useMemo(
    () => (includeScores ? spanScoreSummaries(traceDetails?.scores) : undefined),
    [includeScores, traceDetails?.scores],
  );
  const traceScores = useMemo(
    () => (includeScores ? traceScoreValues(traceDetails?.scores, monitorNames) : []),
    [includeScores, traceDetails?.scores, monitorNames],
  );
  const selectedSpanScores = useMemo(
    () =>
      includeScores ? spanScoreValues(traceDetails?.scores, selectedSpanId, monitorNames) : [],
    [includeScores, traceDetails?.scores, selectedSpanId, monitorNames],
  );

  const displaySelectedSpan = useMemo(() => {
    if (!selectedSpanId) return null;
    return spansForExplorer.find((s) => s.spanId === selectedSpanId) ?? null;
  }, [spansForExplorer, selectedSpanId]);

  const showSpanDetailLoading =
    !!selectedSpanId &&
    !isSpanDetailError &&
    (isSpanDetailPending || spanDetail?.spanId !== selectedSpanId);

  if (isTracePending) {
    return <Loading label="Loading trace" />;
  }

  if (isTraceError) {
    return (
      <FadeIn>
        <Box sx={{ p: 2 }}>
          <Typography color="error">
            Failed to load trace details. Try again later.
          </Typography>
        </Box>
      </FadeIn>
    );
  }

  if (traceDetails?.spans?.length == 0) {
    return (
      <FadeIn>
        <NoDataFound
          message="No spans found"
          iconElement={Workflow}
          disableBackground
          subtitle="Try changing the time range"
        />
      </FadeIn>
    );
  }

  // Fills the drawer body exactly, so the drawer never scrolls: the trace's summary sits
  // on top, and the span table and the span's details each scroll inside their own card.
  return (
    <Stack spacing={2} sx={{ flex: 1, minHeight: 0, height: "100%", ...fadeInSx }}>
      <TraceSummary
        overview={overview?.traceId === traceId ? overview : undefined}
        scores={traceScores}
        hasNoMonitors={includeScores && hasNoMonitors}
        createMonitorPath={createMonitorPath}
      />
      <Stack direction="row" sx={{ flex: 1, minHeight: 0 }}>
        {/* The tree takes what the details leave, so a maximized drawer widens the tree. */}
        <Box
          sx={{
            flex: 1,
            minWidth: 0,
            pr: 1,
            minHeight: 0,
            display: "flex",
            flexDirection: "column",
          }}
        >
          {traceId && (
            <SpanTreeTable
              key={traceId}
              onSelect={handleOpenAttributesClick}
              selectedSpanId={displaySelectedSpan?.spanId ?? null}
              spans={spansForExplorer}
              totalSpans={isTruncated ? traceDetails?.totalCount : undefined}
              spanScores={spanScores}
            />
          )}
        </Box>
        {/* The span's details sit in a card, like the span table beside them. Their share
          stops growing past a readable width. Collapsing narrows the card to a rail: the
          details fade out before it narrows, and fade back in once it has widened. */}
        <Box
          sx={{
            width: detailsOpen ? "55%" : RAIL_PX,
            maxWidth: SPAN_DETAILS_MAX_PX,
            flexShrink: 0,
            pl: 1,
            minHeight: 0,
            transition: `width ${PANEL_MS}ms ease-in-out`,
            ...reducedMotion,
          }}
        >
          <Card
            sx={{
              height: "100%",
              position: "relative",
              display: "flex",
              flexDirection: "column",
              overflow: "hidden",
            }}
          >
            {/* Kept mounted while collapsed, so the chosen tab survives; hidden from
              readers and the keyboard meanwhile. */}
            <Box
              aria-hidden={!detailsOpen}
              inert={!detailsOpen}
              sx={{
                flex: 1,
                minHeight: 0,
                display: "flex",
                flexDirection: "column",
                ...crossFade(detailsOpen),
              }}
            >
              {/* Scores come with the trace, so they show even while the span's details
                load or when they fail; SpanDetailsPanel shows them itself after that. */}
              {(showSpanDetailLoading || isSpanDetailError) && selectedSpanScores.length > 0 && (
                <Box sx={{ flexShrink: 0, px: 2.5, pt: 2 }}>
                  <ScoreCards label="Span scores" values={selectedSpanScores} />
                </Box>
              )}
              {showSpanDetailLoading ? (
                <Loading label="Loading span" />
              ) : isSpanDetailError ? (
                <Box sx={{ p: 2 }}>
                  <Typography color="error">
                    Failed to load span details. Try again later.
                  </Typography>
                </Box>
              ) : (
                <SpanDetailsPanel
                  span={panelSpan}
                  tokens={displaySelectedSpan?.tokenUsage}
                  scores={selectedSpanScores}
                  onCollapse={() => setDetailsOpen(false)}
                />
              )}
            </Box>
            {/* The whole rail opens the details, so it reads as one big target, and it
              names the span they show. */}
            <Box
              aria-hidden={detailsOpen}
              inert={detailsOpen}
              sx={{ position: "absolute", inset: 0, ...crossFade(!detailsOpen) }}
            >
              <Tooltip title="Show span details" placement="left">
                <CardActionArea
                  onClick={() => setDetailsOpen(true)}
                  aria-label="Show span details"
                  sx={{ height: "100%" }}
                >
                  <Stack
                    spacing={1.5}
                    alignItems="center"
                    sx={{ height: "100%", py: 1.5, overflow: "hidden" }}
                  >
                    <Box sx={{ display: "flex", color: "primary.main" }}>
                      <PanelRightOpen size={20} />
                    </Box>
                    <Typography
                      variant="body2"
                      fontWeight={600}
                      sx={{ writingMode: "vertical-rl", whiteSpace: "nowrap" }}
                    >
                      Span details
                    </Typography>
                    {displaySelectedSpan && (
                      <Typography
                        variant="caption"
                        color="text.secondary"
                        sx={{
                          writingMode: "vertical-rl",
                          whiteSpace: "nowrap",
                          overflow: "hidden",
                          textOverflow: "ellipsis",
                          minHeight: 0,
                        }}
                      >
                        {displaySelectedSpan.name}
                      </Typography>
                    )}
                  </Stack>
                </CardActionArea>
              </Tooltip>
            </Box>
          </Card>
        </Box>
      </Stack>
    </Stack>
  );
}
