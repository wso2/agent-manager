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

const renderDetails = (includeScores?: boolean) =>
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

  it("shows the trace's scores, then the selected span's, when asked for scores", () => {
    mockScoredTrace();
    renderDetails(true);
    expect(vi.mocked(useTrace).mock.calls[0][7]).toBe(true);
    expect(screen.getByText("Trace scores")).toBeInTheDocument();
    expect(screen.getByText("Helpfulness")).toBeInTheDocument();
    expect(screen.queryByText("Latency")).not.toBeInTheDocument();
    fireEvent.click(treeRow("external_processing.process"));
    expect(screen.getByText("Span scores")).toBeInTheDocument();
    expect(screen.getByText("Latency")).toBeInTheDocument();
  });

  it("neither asks for nor shows scores without the permission to read them", () => {
    mockScoredTrace();
    renderDetails();
    expect(vi.mocked(useTrace).mock.calls[0][7]).toBe(false);
    expect(screen.queryByText("Trace scores")).not.toBeInTheDocument();
  });
});
