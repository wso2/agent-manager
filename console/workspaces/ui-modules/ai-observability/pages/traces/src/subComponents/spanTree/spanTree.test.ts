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
  startMs,
  summarizeDescendants,
  subtreeTokens,
  treeGuides,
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

describe("buildSpanTree with repeated spans", () => {
  it("counts a span listed twice once, in the tree and its summaries", () => {
    const tree = buildSpanTree([...spans, ...spans]);
    expect(tree.roots).toEqual(["root"]);
    expect(tree.children.get("root")).toEqual(["chain", "late"]);
    expect(tree.children.get("chain")).toEqual(["llm", "tool"]);
    expect(summarizeDescendants(tree).get("root")).toMatchObject({ total: 4, errors: 1 });
    expect(kindCounts([...tree.byId.values()])).toEqual(kindCounts(spans));
  });
});

describe("startMs", () => {
  // To within a microsecond: a double holds an epoch time to about a quarter of one.
  it("keeps the digits past the millisecond", () => {
    const base = Date.parse("2026-12-04T12:00:00.000Z");
    expect(startMs("2026-12-04T12:00:00.000100Z") - base).toBeCloseTo(0.1, 3);
    expect(startMs("2026-12-04T12:00:00.000800123Z") - base).toBeCloseTo(0.800123, 3);
    expect(startMs("2026-12-04T12:00:00.25Z") - base).toBe(250);
    expect(startMs("not a time")).toBeNaN();
  });

  it("orders and places spans that start within the same millisecond", () => {
    const at = (spanId: string, parentSpanId: string | undefined, startTime: string): Span => ({
      spanId,
      parentSpanId,
      name: spanId,
      startTime,
      durationInNanos: 100_000,
    });
    const sub = [
      at("b", "root", "2026-12-04T12:00:00.000800Z"),
      at("a", "root", "2026-12-04T12:00:00.000400Z"),
      at("root", undefined, "2026-12-04T12:00:00.000100Z"),
    ];
    expect(buildSpanTree(sub).children.get("root")).toEqual(["a", "b"]);
    const win = traceWindow(sub);
    expect(win.totalMs).toBeCloseTo(0.8, 3);
    // b starts 0.7ms into a 0.8ms trace.
    expect(timelineBar(sub[0], win).offset).toBeCloseTo(87.5, 1);
  });
});

describe("buildSpanTree with looping parents", () => {
  it("makes a span that is its own parent a root, with what hangs under it", () => {
    const tree = buildSpanTree([span("self", "self", 0), span("child", "self", 1)]);
    expect(tree.roots).toEqual(["self"]);
    expect(tree.children.get("self")).toEqual(["child"]);
    expect([...tree.orphanRoots]).toEqual(["self"]);
    expect(ids(visibleRows(tree, new Set(["self"]), "", NO_SPAN_FILTER))).toEqual(["self", "child"]);
  });

  it("cuts a loop of two spans at the earlier one", () => {
    const tree = buildSpanTree([span("late", "early", 1), span("early", "late", 0)]);
    expect(tree.roots).toEqual(["early"]);
    expect(tree.children.get("early")).toEqual(["late"]);
    expect(tree.children.get("late")).toEqual([]);
    expect(tree.parents.get("early")).toBeUndefined();
  });

  it("keeps a matching root of a cut loop without its old parent as context", () => {
    const tree = buildSpanTree([
      span("late", "early", 1),
      span("early", "late", 0, { ampAttributes: { kind: "tool", status: { error: true } } }),
    ]);
    const rows = visibleRows(tree, new Set(), "", { status: "error", kinds: [] });
    expect(ids(rows)).toEqual(["early"]);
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
  const named = (
    id: string,
    parent: string | undefined,
    at: number,
    name: string,
    tokens?: [number, number],
  ) => span(id, parent, at, { name, tokenUsage: tokens && usage(...tokens) });

  it("adds up the leaf LLM calls below a span, each counted once, as the trace list does", () => {
    // agent (own total) ─┬─ chain ─┬─ openai.chat ── chat nested
    //                    │         └─ tool
    //                    └─ litellm.completion ── openai.chat
    const tree = buildSpanTree([
      named("agent", undefined, 0, "invoke_agent", [999, 999]),
      named("chain", "agent", 1, "LangGraph.workflow"),
      named("a", "chain", 2, "openai.chat", [100, 20]),
      named("nested", "a", 3, "chat gpt-4o", [100, 20]),
      named("tool", "chain", 4, "execute_tool lookup"),
      named("wrap", "agent", 5, "litellm.completion", [500, 0]),
      named("b", "wrap", 6, "openai.chat", [30, 5]),
    ]);
    const tokens = subtreeTokens(tree);
    // Neither the agent's own total nor the completion wrapper is added: only leaf calls.
    expect(tokens.get("agent")).toEqual(usage(130, 25));
    expect(tokens.get("chain")).toEqual(usage(100, 20));
    expect(tokens.get("a")).toEqual(usage(100, 20));
    expect(tokens.get("wrap")).toEqual(usage(30, 5));
    expect(tokens.get("tool")).toBeUndefined();
    expect(summarizeDescendants(tree).get("agent")?.tokens).toEqual(usage(130, 25));
  });

  it("counts a nested call's own tokens in its subtree but not again in its parent's", () => {
    // a (chat) ── b (chat, nested) ── tool ── c (chat)
    const tree = buildSpanTree([
      named("a", undefined, 0, "openai.chat", [30, 0]),
      named("b", "a", 1, "chat gpt-4o", [30, 0]),
      named("tool", "b", 2, "execute_tool lookup"),
      named("c", "tool", 3, "openai.chat", [100, 0]),
    ]);
    const tokens = subtreeTokens(tree);
    expect(tokens.get("b")).toEqual(usage(130, 0));
    expect(tokens.get("a")).toEqual(usage(130, 0));
    expect(tokens.get("c")).toEqual(usage(100, 0));
  });

  it("falls back to a span's own tokens when no leaf call below reports any", () => {
    const tree = buildSpanTree([
      named("agent", undefined, 0, "invoke_agent", [40, 2]),
      named("tool", "agent", 1, "execute_tool lookup"),
    ]);
    expect(subtreeTokens(tree).get("agent")).toEqual(usage(40, 2));
  });
});

describe("treeGuides", () => {
  it("draws elbows, through lines and lines down to children from the rows' depths", () => {
    // 0 root
    // 1 ├─ a
    // 2 │  ├─ a1
    // 2 │  └─ a2
    // 1 └─ b
    // 2    └─ b1
    const g = treeGuides([0, 1, 2, 2, 1, 2]);
    expect(g.map((r) => r.last)).toEqual([true, false, false, true, true, true]);
    expect(g.map((r) => r.opensBelow)).toEqual([true, true, false, false, true, false]);
    // Root's line runs past a's children to reach b, but not past b's.
    expect(g[2].through).toEqual([true]);
    expect(g[3].through).toEqual([true]);
    expect(g[5].through).toEqual([false]);
    expect(g[0].through).toEqual([]);
    expect(g[1].through).toEqual([]);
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
