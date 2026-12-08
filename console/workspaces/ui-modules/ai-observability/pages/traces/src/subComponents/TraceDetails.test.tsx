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
import type {
  LLMTokenUsage,
  Span,
  TraceSpanSummary,
} from "@agent-management-platform/types";

// api-client crashes at import time outside a configured app shell.
vi.mock("@agent-management-platform/api-client", () => ({
  useTrace: vi.fn(),
  useSpanDetail: vi.fn(),
}));

import { useSpanDetail, useTrace } from "@agent-management-platform/api-client";
import { TraceDetails } from "./TraceDetails";

const tokens = (inputTokens: number, outputTokens: number): LLMTokenUsage => ({
  inputTokens,
  outputTokens,
  totalTokens: inputTokens + outputTokens,
});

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

const detail = (s: TraceSpanSummary, ampAttributes: Span["ampAttributes"]): Span => ({
  spanId: s.spanId,
  parentSpanId: s.parentSpanId,
  name: s.spanName,
  startTime: s.startTime,
  durationInNanos: s.durationNs,
  ampAttributes,
});

const ROOT = summary("root", "invoke_agent bot", { spanKind: "agent" });
const TOOL = summary("tool", "execute_tool search", {
  parentSpanId: "root",
  spanKind: "tool",
});
const CHAT = summary("chat", "openai.chat", { parentSpanId: "root", spanKind: "llm" });
const RESPONSE = summary("response", "openai.response", {
  parentSpanId: "root",
  spanKind: "unknown",
});

const DETAILS: Span[] = [
  detail(ROOT, { kind: "agent" }),
  detail(TOOL, { kind: "tool" }),
  detail(CHAT, { kind: "llm", data: { tokenUsage: tokens(30, 12) } }),
  detail(RESPONSE, { kind: "llm", data: { tokenUsage: tokens(7, 5) } }),
];

function renderDetails(spans: TraceSpanSummary[]) {
  vi.mocked(useTrace).mockReturnValue({
    data: { spans, totalCount: spans.length },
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
      />
    </ThemeProvider>,
  );
}

/** The trace tree's row for a span name. */
const treeRow = (name: string) => {
  const row = screen.getByText(name, { selector: "p" }).closest("button");
  expect(row).not.toBeNull();
  return within(row as HTMLElement);
};

const select = (name: string) =>
  fireEvent.click(screen.getByText(name, { selector: "p" }));

describe("TraceDetails token counts", () => {
  beforeEach(() => vi.clearAllMocks());

  it("shows each span's count before any span is clicked", () => {
    renderDetails([
      ROOT,
      TOOL,
      { ...CHAT, tokenUsage: tokens(30, 12) },
      { ...RESPONSE, tokenUsage: tokens(7, 5) },
    ]);
    expect(treeRow("openai.chat").getByText("42")).toBeInTheDocument();
    expect(treeRow("openai.response").getByText("12")).toBeInTheDocument();
    expect(treeRow("execute_tool search").queryByText(/^\d+$/)).not.toBeInTheDocument();
  });

  it("keeps a span's count after it and another span are clicked", () => {
    renderDetails([
      ROOT,
      { ...TOOL, tokenUsage: tokens(2, 1) },
      { ...CHAT, tokenUsage: tokens(30, 12) },
    ]);
    select("execute_tool search");
    expect(treeRow("execute_tool search").getByText("3")).toBeInTheDocument();
    select("openai.chat");
    expect(treeRow("execute_tool search").getByText("3")).toBeInTheDocument();
    expect(treeRow("openai.chat").getByText("42")).toBeInTheDocument();
  });

  it("falls back to a clicked span's details when the list has no count", () => {
    renderDetails([ROOT, RESPONSE]);
    expect(treeRow("openai.response").queryByText("12")).not.toBeInTheDocument();
    select("openai.response");
    expect(treeRow("openai.response").getByText("12")).toBeInTheDocument();
  });
});
