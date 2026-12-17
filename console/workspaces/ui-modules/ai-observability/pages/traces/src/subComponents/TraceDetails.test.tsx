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

import { fireEvent, render, screen, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import type { Span, TraceSpanSummary } from "@agent-management-platform/types";

// api-client crashes at import time outside a configured app shell.
vi.mock("@agent-management-platform/api-client", () => ({
  useTrace: vi.fn(),
  useSpanDetail: vi.fn(),
}));

import { useSpanDetail, useTrace } from "@agent-management-platform/api-client";
import { TraceDetails } from "./TraceDetails";

const summary = (
  spanId: string,
  spanName: string,
  extra: Partial<TraceSpanSummary> = {},
): TraceSpanSummary => ({
  spanId,
  spanName,
  startTime: "2026-11-01T12:00:00Z",
  endTime: "2026-11-01T12:00:01Z",
  durationNs: 1_000_000_000,
  ...extra,
});

const SPANS = [
  summary("root", "invoke_agent bot", { spanKind: "agent", source: "agent" }),
  summary("gw", "external_processing.process", { parentSpanId: "root", source: "gateway" }),
];

const DETAILS: Span[] = SPANS.map((s) => ({
  spanId: s.spanId,
  parentSpanId: s.parentSpanId,
  name: s.spanName,
  startTime: s.startTime,
  durationInNanos: s.durationNs,
  source: s.source,
}));

/** Shows the trace's spans, each with its detail. */
function mockTrace() {
  vi.mocked(useTrace).mockReturnValue({
    data: { spans: SPANS, totalCount: SPANS.length },
    isPending: false,
    isError: false,
  } as unknown as ReturnType<typeof useTrace>);
  vi.mocked(useSpanDetail).mockImplementation(
    (_scope, _traceId, spanId) =>
      ({
        data: DETAILS.find((d) => d.spanId === spanId),
        isPending: false,
        isError: false,
      }) as unknown as ReturnType<typeof useSpanDetail>,
  );
}

const renderDetails = (
  includeScores?: boolean,
  extra: Partial<React.ComponentProps<typeof TraceDetails>> = {},
) =>
  render(
    <ThemeProvider theme={createTheme()}>
      <TraceDetails
        traceId="t"
        organization="o"
        project="p"
        component="a"
        environment="dev"
        startTime="2026-11-01T00:00:00Z"
        endTime="2026-11-02T00:00:00Z"
        includeScores={includeScores}
        {...extra}
      />
    </ThemeProvider>,
  );

/** One evaluator's score of the trace or of a span. */
const value = (evaluatorName: string, score: number) => ({
  evaluatorName,
  level: "trace" as const,
  score,
  runId: "r-1",
  createdAt: "2026-11-01T12:00:00Z",
});

/** The trace has a trace score and a score on its gateway span. */
function mockScoredTrace() {
  vi.mocked(useTrace).mockReturnValue({
    data: {
      spans: SPANS,
      totalCount: SPANS.length,
      scores: {
        traceId: "t",
        monitors: [
          {
            monitorId: "m-1",
            evaluators: [value("Helpfulness", 0.8)],
            spans: [{ spanId: "gw", evaluators: [value("Latency", 0.4)] }],
          },
        ],
      },
    },
    isPending: false,
    isError: false,
  } as unknown as ReturnType<typeof useTrace>);
}

/** The span tree's row for a span name. */
const treeRow = (name: string) => {
  const row = screen.getAllByRole("row").find((r) => within(r).queryByText(name));
  expect(row).toBeDefined();
  return row as HTMLElement;
};

describe("TraceDetails", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockTrace();
  });

  it("shows a Gateway chip on the gateway span in the trace tree only", () => {
    renderDetails();
    expect(within(treeRow("external_processing.process")).getByText("Gateway")).toBeInTheDocument();
    expect(within(treeRow("invoke_agent bot")).queryByText("Gateway")).not.toBeInTheDocument();
    // The root agent span is selected, so its details show no chip either.
    expect(screen.getAllByText("Gateway")).toHaveLength(1);
  });

  it("shows a Gateway chip in a gateway span's details", () => {
    renderDetails();
    fireEvent.click(treeRow("external_processing.process"));
    const heading = screen.getByRole("heading", { name: "external_processing.process" });
    expect(within(heading.parentElement as HTMLElement).getByText("Gateway")).toBeInTheDocument();
  });

  it("collapses the span details to a rail, and opens them again on a span", () => {
    renderDetails();
    expect(screen.getByRole("heading", { name: "invoke_agent bot" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Hide span details" }));
    expect(screen.queryByRole("heading", { name: "invoke_agent bot" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Show span details" }));
    expect(screen.getByRole("heading", { name: "invoke_agent bot" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Hide span details" }));
    fireEvent.click(treeRow("external_processing.process"));
    expect(
      screen.getByRole("heading", { name: "external_processing.process" }),
    ).toBeInTheDocument();
  });

  it("shows the trace's scores above the spans, and a span's under its name", () => {
    mockScoredTrace();
    renderDetails(true);
    expect(vi.mocked(useTrace).mock.calls[0][7]).toBe(true);
    const traceScores = screen.getByText("Trace scores");
    const table = screen.getByRole("table", { name: "Spans" });
    expect(traceScores.compareDocumentPosition(table)).toBe(
      Node.DOCUMENT_POSITION_FOLLOWING,
    );
    expect(screen.getByText("Helpfulness")).toBeInTheDocument();
    expect(screen.queryByText("Span scores")).not.toBeInTheDocument();
    fireEvent.click(treeRow("external_processing.process"));
    const heading = screen.getByRole("heading", { name: "external_processing.process" });
    const spanScores = screen.getByText("Span scores");
    expect(heading.compareDocumentPosition(spanScores)).toBe(
      Node.DOCUMENT_POSITION_FOLLOWING,
    );
    expect(screen.getByText("Latency")).toBeInTheDocument();
  });

  it.each([
    ["load", { data: undefined, isPending: true, isError: false }, "Loading span"],
    ["fail to load", { data: undefined, isPending: false, isError: true }, undefined],
  ])("shows a span's scores while its details %s", (_when, detail, spinner) => {
    mockScoredTrace();
    vi.mocked(useSpanDetail).mockReturnValue(
      detail as unknown as ReturnType<typeof useSpanDetail>,
    );
    renderDetails(true);
    fireEvent.click(treeRow("external_processing.process"));
    expect(screen.getByRole("list", { name: "Span scores" })).toHaveTextContent("40%Latency");
    if (spinner) expect(screen.getByLabelText(spinner)).toBeInTheDocument();
    else expect(screen.getByText(/Failed to load span details/)).toBeInTheDocument();
  });

  it("sums the trace up from its row, leaving its IDs to the drawer's title", () => {
    renderDetails(false, {
      overview: {
        traceId: "t",
        rootSpanId: "root",
        rootSpanName: "invoke_agent bot",
        startTime: "2026-11-01T12:00:00Z",
        endTime: "2026-11-01T12:00:01Z",
        durationInNanos: 1_000_000_000,
        spanCount: 2,
        conversationId: "conv-42",
      },
    });
    const summaryCard = screen.getByRole("region", { name: "Trace summary" });
    expect(within(summaryCard).getByText("Started")).toBeInTheDocument();
    expect(within(summaryCard).getByText("Spans")).toBeInTheDocument();
    expect(within(summaryCard).queryByText("Trace ID")).not.toBeInTheDocument();
    expect(screen.queryByText("conv-42")).not.toBeInTheDocument();
  });

  it("shows the trace's tokens with their input and output split", () => {
    renderDetails(false, {
      overview: {
        traceId: "t",
        rootSpanId: "root",
        rootSpanName: "invoke_agent bot",
        startTime: "2026-11-01T12:00:00Z",
        endTime: "2026-11-01T12:00:01Z",
        durationInNanos: 1_000_000_000,
        spanCount: 2,
        tokenUsage: { inputTokens: 20_100, outputTokens: 6_127, totalTokens: 26_227 },
      },
    });
    expect(screen.getByText("26,227")).toBeInTheDocument();
    expect(screen.getByText("20,100 in · 6,127 out")).toBeInTheDocument();
  });

  it("shows no summary from another trace's row", () => {
    renderDetails(false, {
      overview: {
        traceId: "other",
        rootSpanId: "r",
        rootSpanName: "x",
        startTime: "2026-11-01T12:00:00Z",
        endTime: "2026-11-01T12:00:01Z",
        durationInNanos: 1,
        spanCount: 1,
        conversationId: "conv-42",
      },
    });
    expect(screen.queryByRole("region", { name: "Trace summary" })).not.toBeInTheDocument();
  });

  it("neither asks for nor shows scores without the permission to read them", () => {
    mockScoredTrace();
    renderDetails();
    expect(vi.mocked(useTrace).mock.calls[0][7]).toBe(false);
    expect(screen.queryByText("Trace scores")).not.toBeInTheDocument();
  });
});
