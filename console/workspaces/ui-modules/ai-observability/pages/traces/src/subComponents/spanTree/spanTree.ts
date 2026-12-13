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

import type { LLMTokenUsage, Span } from "@agent-management-platform/types";

export interface SpanFilter {
  status: "all" | "ok" | "error";
  /** Span kinds to keep; empty keeps every kind. */
  kinds: string[];
}

export const NO_SPAN_FILTER: SpanFilter = { status: "all", kinds: [] };

/** The span's kind, with spans the backend could not classify as "unknown". */
export const spanKindOf = (span: Span) => span.ampAttributes?.kind || "unknown";

export const isFiltering = (f: SpanFilter) => f.status !== "all" || f.kinds.length > 0;

/** The kinds in a trace with how many spans each has, most common first. */
export function kindCounts(spans: Span[]): [string, number][] {
  const counts = new Map<string, number>();
  for (const s of spans) counts.set(spanKindOf(s), (counts.get(spanKindOf(s)) ?? 0) + 1);
  return [...counts].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
}

export interface SpanTree {
  byId: Map<string, Span>;
  children: Map<string, string[]>;
  roots: string[];
  /** Each non-root span's parent in the tree. A root has none, even one cut from a loop. */
  parents: Map<string, string>;
  /** Roots whose parent span is missing from the trace, or whose parent links loop. */
  orphanRoots: Set<string>;
}

/** One visible row: a span at its depth in the tree. */
export interface SpanRow {
  span: Span;
  depth: number;
  hasChildren: boolean;
  /** Shown only because a descendant matches the search or filter. */
  context: boolean;
}

/**
 * A start time in milliseconds since the epoch, keeping the digits past the
 * millisecond that Date drops: "…00.000100Z" and "…00.000800Z" stay 0.7ms apart.
 * Exact to about a quarter of a microsecond, as far as a double holds an epoch time.
 * NaN when the time cannot be read.
 */
export function startMs(iso: string): number {
  const ms = Date.parse(iso);
  if (Number.isNaN(ms)) return ms;
  // Date reads three fraction digits and drops the rest, so add back what it dropped.
  const fraction = /\.(\d+)/.exec(iso)?.[1] ?? "";
  return fraction.length > 3 ? ms + Number(`0.${fraction.slice(3)}`) : ms;
}

/**
 * Children in start-time order. A span listed more than once counts once. A span whose
 * parent is missing becomes a root, and so does the earliest span of each loop of
 * parent links (a span its own parent, or two spans each other's), so every span is
 * reachable from a root.
 */
export function buildSpanTree(spans: Span[]): SpanTree {
  const byId = new Map<string, Span>();
  const ordered = [...spans].sort((a, b) => startMs(a.startTime) - startMs(b.startTime));
  for (const span of ordered) if (!byId.has(span.spanId)) byId.set(span.spanId, span);
  // In start-time order: a Map keeps the order its keys were first set in.
  const sorted = [...byId.values()];
  const children = new Map<string, string[]>();
  const roots: string[] = [];
  const parents = new Map<string, string>();
  const orphanRoots = new Set<string>();
  for (const span of sorted) {
    const parent = span.parentSpanId;
    if (parent && byId.has(parent)) {
      children.set(parent, [...(children.get(parent) ?? []), span.spanId]);
      parents.set(span.spanId, parent);
    } else {
      roots.push(span.spanId);
      if (parent) orphanRoots.add(span.spanId);
    }
  }

  // Spans no root reaches sit in a loop or under one; cut each loop at its earliest span.
  const reached = new Set<string>();
  const reach = (root: string) => {
    const stack = [root];
    while (stack.length) {
      const id = stack.pop()!;
      if (reached.has(id)) continue;
      reached.add(id);
      stack.push(...(children.get(id) ?? []));
    }
  };
  roots.forEach(reach);
  for (const span of sorted) {
    if (reached.has(span.spanId)) continue;
    const parent = span.parentSpanId!;
    children.set(parent, (children.get(parent) ?? []).filter((id) => id !== span.spanId));
    parents.delete(span.spanId);
    roots.push(span.spanId);
    orphanRoots.add(span.spanId);
    reach(span.spanId);
  }
  return { byId, children, roots, parents, orphanRoots };
}

export const isErrorSpan = (span: Span) => !!span.ampAttributes?.status?.error;

function matches(span: Span, query: string, filter: SpanFilter): boolean {
  if (filter.status === "error" && !isErrorSpan(span)) return false;
  if (filter.status === "ok" && isErrorSpan(span)) return false;
  if (filter.kinds.length > 0 && !filter.kinds.includes(spanKindOf(span))) return false;
  return !query || span.name.toLowerCase().includes(query);
}

/** The connector lines one row draws to tie it to its parent and siblings. */
export interface TreeGuide {
  /** Per ancestor depth 0..depth-2: whether that ancestor's line runs past this row. */
  through: boolean[];
  /** Whether this is its parent's last child shown, so its elbow ends here (└, not ├). */
  last: boolean;
  /** Whether the next row is this row's child, so a line starts down from it. */
  opensBelow: boolean;
}

/** Guide lines for rows listed depth first, from their depths alone. */
export function treeGuides(depths: number[]): TreeGuide[] {
  const out: TreeGuide[] = new Array(depths.length);
  // seen[k]: a row of depth k comes later, before any shallower row.
  const seen: boolean[] = [];
  for (let i = depths.length - 1; i >= 0; i--) {
    const d = depths[i];
    out[i] = {
      through: Array.from({ length: Math.max(d - 1, 0) }, (_, a) => !!seen[a + 1]),
      last: !seen[d],
      opensBelow: (depths[i + 1] ?? -1) > d,
    };
    seen[d] = true;
    seen.length = d + 1;
  }
  return out;
}

/**
 * The rows to show, depth first. With no search or filter, collapsed spans hide
 * their children. Otherwise every match shows with its ancestors, expanded, and
 * the ancestors are marked as context.
 */
export function visibleRows(
  tree: SpanTree,
  expanded: Set<string>,
  search: string,
  filter: SpanFilter,
): SpanRow[] {
  const query = search.trim().toLowerCase();
  const filtering = query !== "" || isFiltering(filter);
  const keep = new Set<string>();
  const matched = new Set<string>();
  if (filtering) {
    for (const span of tree.byId.values()) {
      if (!matches(span, query, filter)) continue;
      matched.add(span.spanId);
      let id: string | undefined = span.spanId;
      while (id && !keep.has(id)) {
        keep.add(id);
        id = tree.parents.get(id);
      }
    }
  }

  const rows: SpanRow[] = [];
  const walk = (id: string, depth: number) => {
    const span = tree.byId.get(id);
    if (!span || (filtering && !keep.has(id))) return;
    const kids = tree.children.get(id) ?? [];
    rows.push({
      span,
      depth,
      hasChildren: kids.length > 0,
      context: filtering && !matched.has(id),
    });
    if (filtering || expanded.has(id)) kids.forEach((k) => walk(k, depth + 1));
  };
  tree.roots.forEach((r) => walk(r, 0));
  return rows;
}

/**
 * A duration in the largest unit it fills. The unit is picked after rounding, so
 * 999.7ms reads "1.00s" and 99.96ms reads "100ms", not "1000ms" and "100.0ms".
 */
export function formatSpanDuration(nanos: number): string {
  const ms = nanos / 1e6;
  if (ms >= 999.5) return `${(nanos / 1e9).toFixed(2)}s`;
  if (ms >= 99.95) return `${ms.toFixed(0)}ms`;
  if (nanos >= 999.5e3) return `${ms.toFixed(1)}ms`;
  return `${Math.round(nanos / 1e3)}µs`;
}

/** Where the trace starts and how long it runs, in milliseconds, for the timeline. */
export interface TraceWindow {
  startMs: number;
  totalMs: number;
}

export function traceWindow(spans: Span[]): TraceWindow {
  let start = Infinity;
  let end = -Infinity;
  for (const s of spans) {
    const t = startMs(s.startTime);
    if (Number.isNaN(t)) continue;
    start = Math.min(start, t);
    end = Math.max(end, t + s.durationInNanos / 1e6);
  }
  if (!Number.isFinite(start)) return { startMs: 0, totalMs: 1 };
  return { startMs: start, totalMs: Math.max(end - start, 0.001) };
}

/** A span's bar in the timeline, as percentages of the trace's length. */
export function timelineBar(span: Span, win: TraceWindow): { offset: number; width: number } {
  const t = startMs(span.startTime);
  const offset = Number.isNaN(t) ? 0 : ((t - win.startMs) / win.totalMs) * 100;
  const width = (span.durationInNanos / 1e6 / win.totalMs) * 100;
  const clampedOffset = Math.min(Math.max(offset, 0), 99.25);
  // A very short span still gets a sliver, so it stays visible.
  return { offset: clampedOffset, width: Math.min(Math.max(width, 0.75), 100 - clampedOffset) };
}

/** What a span's descendants are: kinds with counts, most common first, and failures. */
export interface DescendantSummary {
  kinds: [string, number][];
  total: number;
  errors: number;
  /** Tokens of the span and everything below it, counted once; absent when none report any. */
  tokens?: LLMTokenUsage;
}

const addTokens = (a: LLMTokenUsage | undefined, b: LLMTokenUsage | undefined) =>
  !a ? b : !b ? a : {
    inputTokens: a.inputTokens + b.inputTokens,
    outputTokens: a.outputTokens + b.outputTokens,
    totalTokens: a.totalTokens + b.totalTokens,
  };

/**
 * Whether a span name is a leaf LLM call, as the backend's store.IsLLMLeaf reads it:
 * "chat", "chat {model}", "{vendor}.chat" or "openclaw.model.call".
 */
export function isLLMLeafName(name: string): boolean {
  const lower = name.trim().toLowerCase();
  return (
    lower.endsWith(".chat") ||
    lower === "chat" ||
    lower.startsWith("chat ") ||
    lower === "openclaw.model.call"
  );
}

const reportsLeafTokens = (span: Span | undefined) =>
  !!span && isLLMLeafName(span.name) && (span.tokenUsage?.totalTokens ?? 0) > 0;

/**
 * A subtree's tokens, counted as the trace list counts a trace's: the leaf LLM calls
 * that report tokens, each once (one nested in another such call is left out). With
 * none below, the span's own tokens, as the list falls back to the root's. So a
 * collapsed root shows the trace list's total.
 */
export function subtreeTokens(tree: SpanTree): Map<string, LLMTokenUsage | undefined> {
  const out = new Map<string, LLMTokenUsage | undefined>();
  const counted = (span: Span) =>
    reportsLeafTokens(span) &&
    !reportsLeafTokens(tree.byId.get(tree.parents.get(span.spanId) ?? ""));
  // Sums the counted calls in a subtree; the map gets the total or the fallback. A call
  // left out for nesting in its parent's is still the top call of its own subtree, so its
  // entry adds its tokens back; the sum it returns upward leaves them out.
  const visit = (id: string): LLMTokenUsage | undefined => {
    const span = tree.byId.get(id);
    let sum = span && counted(span) ? span.tokenUsage : undefined;
    for (const child of tree.children.get(id) ?? []) sum = addTokens(sum, visit(child));
    const own = span && reportsLeafTokens(span) && !counted(span) ? span.tokenUsage : undefined;
    out.set(id, addTokens(sum, own) ?? span?.tokenUsage);
    return sum;
  };
  tree.roots.forEach(visit);
  return out;
}

/** Summarizes every span's descendants in one pass, for collapsed rows to show what they hide. */
export function summarizeDescendants(tree: SpanTree): Map<string, DescendantSummary> {
  const counts = new Map<string, { kinds: Map<string, number>; errors: number }>();
  const visit = (id: string): { kinds: Map<string, number>; errors: number } => {
    const acc = { kinds: new Map<string, number>(), errors: 0 };
    for (const child of tree.children.get(id) ?? []) {
      const span = tree.byId.get(child);
      if (!span) continue;
      const kind = spanKindOf(span);
      acc.kinds.set(kind, (acc.kinds.get(kind) ?? 0) + 1);
      if (isErrorSpan(span)) acc.errors += 1;
      const below = visit(child);
      below.kinds.forEach((n, k) => acc.kinds.set(k, (acc.kinds.get(k) ?? 0) + n));
      acc.errors += below.errors;
    }
    counts.set(id, acc);
    return acc;
  };
  tree.roots.forEach(visit);
  const tokens = subtreeTokens(tree);

  const out = new Map<string, DescendantSummary>();
  counts.forEach(({ kinds, errors }, id) => {
    const sorted = [...kinds].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
    out.set(id, {
      kinds: sorted,
      total: sorted.reduce((n, [, c]) => n + c, 0),
      errors,
      tokens: tokens.get(id),
    });
  });
  return out;
}

export interface TimelineTick {
  /** Where the tick sits, as a percentage of the trace's length. */
  pct: number;
  label: string;
}

// One unit for every mark, picked by the trace's length: 0, 0.5s, 1s, not 500ms, 1s.
function tickLabel(ms: number, totalMs: number): string {
  if (ms === 0) return "0";
  if (totalMs >= 1000) return `${+(ms / 1000).toFixed(2)}s`;
  if (totalMs >= 1) return `${+ms.toFixed(2)}ms`;
  return `${+(ms * 1000).toFixed(2)}µs`;
}

/**
 * Round time marks across the trace for the timeline header: steps of 1, 2, 2.5
 * or 5 times a power of ten, the finest that gives at most `maxSteps` steps.
 */
export function timelineTicks(totalMs: number, maxSteps = 5): TimelineTick[] {
  if (!(totalMs > 0)) return [{ pct: 0, label: "0" }];
  const raw = totalMs / Math.max(maxSteps, 1);
  const magnitude = 10 ** Math.floor(Math.log10(raw));
  const step = [1, 2, 2.5, 5, 10].map((m) => m * magnitude).find((s) => s >= raw) ?? raw;
  const ticks: TimelineTick[] = [];
  for (let ms = 0; ms <= totalMs + step * 1e-9; ms += step) {
    ticks.push({ pct: (ms / totalMs) * 100, label: tickLabel(ms, totalMs) });
  }
  return ticks;
}
