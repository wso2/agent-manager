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

import { Box, Card, CircularProgress, Stack, Typography } from "@wso2/oxygen-ui";
import { useTrace, useSpanDetail } from "@agent-management-platform/api-client";
import { FadeIn, NoDataFound } from "@agent-management-platform/views";
import { Span, TraceSpanSummary } from "@agent-management-platform/types";
import { Workflow } from "@wso2/oxygen-ui-icons-react";
import { useCallback, useEffect, useMemo, useState } from "react";
import { SpanDetailsPanel } from "./SpanDetailsPanel";
import { fadeInSx } from "./spanTree/motion";
import { SpanTreeTable } from "./spanTree/SpanTreeTable";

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

/** Adapts a list-summary to the Span shape expected by TraceExplorer.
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
}
export function TraceDetails({
  traceId,
  organization,
  project,
  component,
  environment,
  startTime,
  endTime,
}: TraceDetailsProps) {
  const {
    data: traceDetails,
    isPending: isTracePending,
    isError: isTraceError,
  } = useTrace(
    organization,
    project,
    component,
    environment,
    traceId,
    startTime,
    endTime,
  );

  const [selectedSpanId, setSelectedSpanId] = useState<string | null>(null);

  const handleOpenAttributesClick = useCallback(
    (span: Span) => setSelectedSpanId(span.spanId),
    [],
  );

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
    { organization, project, agent: component, environment },
    traceId,
    selectedSpanId,
    !!traceDetails?.spans?.length && !!selectedSpanId,
  );

  const panelSpan =
    spanDetail && spanDetail.spanId === selectedSpanId ? spanDetail : null;

  // Span details arrive one selection at a time, but the summaries the tree falls
  // back to carry no token usage. Without this the token chip of an already-loaded
  // span disappears as soon as another span is selected.
  const [loadedSpans, setLoadedSpans] = useState<Record<string, Span>>({});

  useEffect(() => setLoadedSpans({}), [traceId]);

  useEffect(() => {
    if (!panelSpan) return;
    setLoadedSpans((prev) =>
      prev[panelSpan.spanId] === panelSpan
        ? prev
        : { ...prev, [panelSpan.spanId]: panelSpan },
    );
  }, [panelSpan]);

  const spansForExplorer = useMemo(() => {
    if (!traceDetails?.spans?.length) return [];
    return traceDetails.spans.map((s) => {
      const base = loadedSpans[s.spanId] ?? traceSpanSummaryToSpan(s);
      // The tree's kind always comes from the summary, unclassified ("unknown")
      // included, so loading a span's details never changes its icon, its kind
      // count or whether a kind filter keeps it.
      // Tokens also come from the summary, which loaded details don't carry.
      return {
        ...base,
        ampAttributes: { ...base.ampAttributes, kind: s.spanKind ?? "" },
        tokenUsage: s.tokenUsage,
      };
    });
  }, [traceDetails?.spans, loadedSpans]);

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

  // Fills the drawer body exactly, so the drawer never scrolls: the span table and
  // the span's details each scroll inside their own card.
  return (
    <Stack
      direction="row"
      sx={{ flex: 1, minHeight: 0, height: "100%", ...fadeInSx }}
    >
      <Box
        sx={{
          width: "45%",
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
          />
        )}
      </Box>
      {/* The span's details sit in a card, like the span table beside them. */}
      <Box sx={{ width: "55%", pl: 1, minHeight: 0 }}>
        <Card
          sx={{
            height: "100%",
            display: "flex",
            flexDirection: "column",
            overflow: "hidden",
          }}
        >
          {showSpanDetailLoading ? (
            <Loading label="Loading span" />
          ) : isSpanDetailError ? (
            <Box sx={{ p: 2 }}>
              <Typography color="error">
                Failed to load span details. Try again later.
              </Typography>
            </Box>
          ) : (
            <SpanDetailsPanel span={panelSpan} />
          )}
        </Card>
      </Box>
    </Stack>
  );
}
