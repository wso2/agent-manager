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

import { describe, expect, it } from "vitest";
import type { Span } from "@agent-management-platform/types";
import {
  NO_SPAN_FILTER,
  buildSpanTree,
  kindCounts,
  summarizeDescendants,
  subtreeTokens,
  formatSpanDuration,
  timelineBar,
  timelineTicks,
  traceWindow,
  visibleRows,
} from "./spanTree";

const span = (
  spanId: string,
  parentSpanId: string | undefined,
  start: number,
  extra: Partial<Span> = {},
): Span => ({
  spanId,
  parentSpanId,
  name: spanId,
  startTime: new Date(start).toISOString(),
  durationInNanos: 1_000_000,
  ...extra,
});

// root ─┬─ chain ─┬─ llm
//       │         └─ tool (failed)
//       └─ late
const spans: Span[] = [
  span("late", "root", 5),
  span("tool", "chain", 3, { ampAttributes: { kind: "tool", status: { error: true } } }),
  span("root", undefined, 0, { ampAttributes: { kind: "agent" } }),
  span("chain", "root", 1, { ampAttributes: { kind: "chain" } }),
  span("llm", "chain", 2, { ampAttributes: { kind: "llm" } }),
];
const ids = (rows: { span: Span }[]) => rows.map((r) => r.span.spanId);

describe("buildSpanTree", () => {
  it("orders children by start time and treats a missing parent as a root", () => {
    const tree = buildSpanTree([...spans, span("orphan", "gone", 9)]);
    expect(tree.roots).toEqual(["root", "orphan"]);
    expect(tree.children.get("root")).toEqual(["chain", "late"]);
    expect(tree.children.get("chain")).toEqual(["llm", "tool"]);
    expect([...tree.orphanRoots]).toEqual(["orphan"]);
  });
});

describe("kindCounts", () => {
  it("counts each kind, unclassified spans as unknown, most common first", () => {
    expect(kindCounts(spans)).toEqual([
      ["agent", 1],
      ["chain", 1],
      ["llm", 1],
      ["tool", 1],
      ["unknown", 1],
    ]);
  });
});

describe("visibleRows", () => {
  const tree = buildSpanTree(spans);
  const all = new Set(spans.map((s) => s.spanId));

  it("walks the tree depth first with each row's depth", () => {
    const rows = visibleRows(tree, all, "", NO_SPAN_FILTER);
    expect(ids(rows)).toEqual(["root", "chain", "llm", "tool", "late"]);
    expect(rows.map((r) => r.depth)).toEqual([0, 1, 2, 2, 1]);
    expect(rows.every((r) => !r.context)).toBe(true);
  });

  it("hides the children of a collapsed span", () => {
    const expanded = new Set(all);
    expanded.delete("chain");
    expect(ids(visibleRows(tree, expanded, "", NO_SPAN_FILTER))).toEqual(["root", "chain", "late"]);
  });

  it("shows search matches with their ancestors as context, even when collapsed", () => {
    const rows = visibleRows(tree, new Set(), "LL", NO_SPAN_FILTER);
    expect(ids(rows)).toEqual(["root", "chain", "llm"]);
    expect(rows.map((r) => r.context)).toEqual([true, true, false]);
  });

  it("filters to failed spans or LLM spans", () => {
    expect(ids(visibleRows(tree, all, "", { status: "error", kinds: [] }))).toEqual(["root", "chain", "tool"]);
    expect(ids(visibleRows(tree, all, "", { status: "all", kinds: ["llm"] }))).toEqual([
      "root",
      "chain",
      "llm",
    ]);
    expect(ids(visibleRows(tree, all, "", { status: "ok", kinds: ["tool", "unknown"] }))).toEqual([
      "root",
      "late",
    ]);
    expect(visibleRows(tree, all, "nothing", NO_SPAN_FILTER)).toEqual([]);
  });
});

describe("formatSpanDuration", () => {
  it.each([
    [2_320_000_000, "2.32s"],
    [409_290_000, "409ms"],
    [1_750_000, "1.8ms"],
    [108_000, "108µs"],
    // Rounding up to the next unit takes that unit.
    [999_700_000, "1.00s"],
    [99_960_000, "100ms"],
    [100_000_000, "100ms"],
    [999_600, "1.0ms"],
    [999_400, "999µs"],
  ])("formats %d ns as %s", (nanos, text) => {
    expect(formatSpanDuration(nanos)).toBe(text);
  });
});

describe("timeline", () => {
  // root runs 0–10 ms; child starts at 5 ms and runs 2 ms.
  const root = span("root", undefined, 0, { durationInNanos: 10_000_000 });
  const child = span("child", "root", 5, { durationInNanos: 2_000_000 });
  const blip = span("blip", "root", 9, { durationInNanos: 1 });

  it("spans from the earliest start to the latest end", () => {
    expect(traceWindow([child, root])).toEqual({ startMs: 0, totalMs: 10 });
    expect(traceWindow([])).toEqual({ startMs: 0, totalMs: 1 });
  });

  it("places each bar by its start and length, and keeps short spans visible", () => {
    const win = traceWindow([root, child, blip]);
    expect(timelineBar(root, win)).toEqual({ offset: 0, width: 100 });
    expect(timelineBar(child, win)).toEqual({ offset: 50, width: 20 });
    expect(timelineBar(blip, win)).toEqual({ offset: 90, width: 0.75 });
  });
});

describe("summarizeDescendants", () => {
  it("counts every span below each span by kind, with failures", () => {
    const summary = summarizeDescendants(buildSpanTree(spans));
    expect(summary.get("root")).toEqual({
      kinds: [
        ["chain", 1],
        ["llm", 1],
        ["tool", 1],
        ["unknown", 1],
      ],
      total: 4,
      errors: 1,
    });
    expect(summary.get("chain")).toEqual({
      kinds: [
        ["llm", 1],
        ["tool", 1],
      ],
      total: 2,
      errors: 1,
    });
    expect(summary.get("llm")).toEqual({ kinds: [], total: 0, errors: 0 });
  });
});

describe("subtreeTokens", () => {
  const usage = (input: number, output: number) => ({
    inputTokens: input,
    outputTokens: output,
    totalTokens: input + output,
  });

  it("adds up the LLM calls below a span, each counted once", () => {
    // agent (reports its own total) ─┬─ chain ─┬─ llm a ── llm nested
    //                                │         └─ tool
    //                                └─ llm b
    const tree = buildSpanTree([
      span("agent", undefined, 0, { ampAttributes: { kind: "agent" }, tokenUsage: usage(999, 999) }),
      span("chain", "agent", 1, { ampAttributes: { kind: "chain" } }),
      span("a", "chain", 2, { ampAttributes: { kind: "llm" }, tokenUsage: usage(100, 20) }),
      span("nested", "a", 3, { ampAttributes: { kind: "llm" }, tokenUsage: usage(100, 20) }),
      span("tool", "chain", 4, { ampAttributes: { kind: "tool" } }),
      span("b", "agent", 5, { ampAttributes: { kind: "llm" }, tokenUsage: usage(30, 5) }),
    ]);
    const tokens = subtreeTokens(tree);
    // The agent's own 999/999 is the total of its calls, so it isn't added again.
    expect(tokens.get("agent")).toEqual(usage(130, 25));
    expect(tokens.get("chain")).toEqual(usage(100, 20));
    expect(tokens.get("a")).toEqual(usage(100, 20));
    expect(tokens.get("tool")).toBeUndefined();
    expect(summarizeDescendants(tree).get("agent")?.tokens).toEqual(usage(130, 25));
  });

  it("uses a span's own tokens when nothing below it reports any", () => {
    const tree = buildSpanTree([
      span("agent", undefined, 0, { ampAttributes: { kind: "agent" }, tokenUsage: usage(40, 2) }),
      span("tool", "agent", 1, { ampAttributes: { kind: "tool" } }),
    ]);
    expect(subtreeTokens(tree).get("agent")).toEqual(usage(40, 2));
  });
});

describe("timelineTicks", () => {
  const labels = (totalMs: number) => timelineTicks(totalMs).map((t) => t.label);

  it("marks round times across the trace in one unit, at most five steps", () => {
    expect(labels(2240)).toEqual(["0", "0.5s", "1s", "1.5s", "2s"]);
    expect(labels(12)).toEqual(["0", "2.5ms", "5ms", "7.5ms", "10ms"]);
    expect(labels(0.4)).toEqual(["0", "100µs", "200µs", "300µs", "400µs"]);
  });

  it("takes fewer, coarser marks when fewer fit", () => {
    expect(timelineTicks(1410, 4).map((t) => t.label)).toEqual(["0", "0.5s", "1s"]);
    expect(timelineTicks(1410, 2).map((t) => t.label)).toEqual(["0", "1s"]);
  });

  it("places each mark by its share of the trace", () => {
    expect(timelineTicks(2000).map((t) => t.pct)).toEqual([0, 25, 50, 75, 100]);
    expect(timelineTicks(0)).toEqual([{ pct: 0, label: "0" }]);
  });
});
