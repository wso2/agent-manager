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

import type { TraceFilters, TraceMissingField } from "@agent-management-platform/types";
import {
  DEFAULT_TRACE_TIME,
  type TraceTime,
  type TraceTimeDraft,
  sameTraceTime,
  timeDraftError,
  timeDraftFrom,
  traceTimeText,
} from "./traceTime";

export type TraceFilterKey = keyof TraceFilters;
type NumericFilterKey = "minDurationMs" | "minTokens" | "minSpanCount";
type TextFilterKey = "model" | "conversationId" | "tool" | "mcpServer" | "evaluator";

// URL param names match the API query params; this is also the chip order.
export const TRACE_FILTER_KEYS: TraceFilterKey[] = [
  "status",
  "minDurationMs",
  "minTokens",
  "minSpanCount",
  "model",
  "conversationId",
  "missing",
  "tool",
  "toolError",
  "mcpServer",
  "minScore",
  "maxScore",
  "evaluator",
  "scoreLevel",
];

const MISSING_FIELDS: TraceMissingField[] = ["conversationId"];

const NUMERIC_KEYS: NumericFilterKey[] = ["minDurationMs", "minTokens", "minSpanCount"];
const TEXT_KEYS: TextFilterKey[] = ["model", "conversationId", "tool", "mcpServer", "evaluator"];

// Score bounds the drawer offers, from 0 to 1.
export const MIN_SCORE_PRESETS = [0.5, 0.7, 0.9];
export const MAX_SCORE_PRESETS = [0.3, 0.5, 0.7];

/** A score bound as a percentage, e.g. 0.7 is 70%. */
export const formatScore = (score: number) => `${Math.round(score * 1000) / 10}%`;

/** A score bound from the URL: a plain decimal from 0 to 1. */
function parseScoreParam(raw: string | null): number | undefined {
  if (!raw || !/^(\d+\.?\d*|\.\d+)$/.test(raw)) return undefined;
  const n = Number(raw);
  return n >= 0 && n <= 1 ? n : undefined;
}

// The API rejects longer text filter values.
export const MAX_TEXT_FILTER_LENGTH = 256;

export const LATENCY_PRESETS_MS = [1000, 5000, 10000, 30000];
export const TOKEN_PRESETS = [1000, 5000, 10000, 50000];
export const STEP_PRESETS = [10, 20, 50];

/** Formats ms as seconds when whole, e.g. 5s or 1500ms. */
export const formatLatency = (ms: number) =>
  ms % 1000 === 0 ? `${ms / 1000}s` : `${ms}ms`;

/** Formats whole thousands as k, e.g. 5k. */
export const formatTokens = (n: number) =>
  n >= 1000 && n % 1000 === 0 ? `${n / 1000}k` : `${n}`;

/** Seconds as whole ms, e.g. "2.5" is 2500; undefined unless a plain non-negative decimal. */
export function parseLatencyInput(raw: string): number | undefined {
  const text = raw.trim();
  if (!/^(\d+\.?\d*|\.\d+)$/.test(text)) return undefined;
  const ms = Math.round(Number(text) * 1000);
  return Number.isSafeInteger(ms) ? ms : undefined;
}

/** A whole non-negative number, as the API takes for tokens and steps. */
export function parseCountInput(raw: string): number | undefined {
  const text = raw.trim();
  if (!/^\d+$/.test(text)) return undefined;
  const n = Number(text);
  return Number.isSafeInteger(n) ? n : undefined;
}

/** ms as seconds for a custom field, e.g. 2500 is "2.5". */
export const latencyInputValue = (ms: number) => String(ms / 1000);

// Reads filters from the URL, dropping anything the API would reject. Without readScores the
// score filter is dropped too, since the API refuses it to a user who may not read scores.
export function parseTraceFilters(searchParams: URLSearchParams, readScores = true): TraceFilters {
  const filters: TraceFilters = {};
  const status = searchParams.get("status");
  if (status === "error" || status === "ok") filters.status = status;
  for (const key of NUMERIC_KEYS) {
    const raw = searchParams.get(key) ?? "";
    // Non-negative integers only, as the API validates; parseInt would accept "5s".
    if (/^\d+$/.test(raw)) {
      const parsed = Number(raw);
      if (Number.isSafeInteger(parsed)) filters[key] = parsed;
    }
  }
  for (const key of TEXT_KEYS) {
    const raw = searchParams.get(key)?.trim();
    if (raw && raw.length <= MAX_TEXT_FILTER_LENGTH) filters[key] = raw;
  }
  if (searchParams.get("toolError") === "true") filters.toolError = true;
  const minScore = parseScoreParam(searchParams.get("minScore"));
  const maxScore = parseScoreParam(searchParams.get("maxScore"));
  if (minScore !== undefined) filters.minScore = minScore;
  // The API rejects a minimum above the maximum.
  if (maxScore !== undefined && (minScore === undefined || minScore <= maxScore)) {
    filters.maxScore = maxScore;
  }
  const scoreLevel = searchParams.get("scoreLevel");
  if (scoreLevel === "trace" || scoreLevel === "span") filters.scoreLevel = scoreLevel;
  if (!readScores) {
    delete filters.minScore;
    delete filters.maxScore;
    delete filters.evaluator;
    delete filters.scoreLevel;
  }
  const missingParam = searchParams.get("missing")?.split(",") ?? [];
  // The API rejects a field filtered both by value and as missing.
  const missing = MISSING_FIELDS.filter((field) => missingParam.includes(field) && !filters[field]);
  if (missing.length) filters.missing = missing;
  return filters;
}

// Returns a copy of searchParams with the filter params replaced by filters.
export function withTraceFilters(
  searchParams: URLSearchParams,
  filters: TraceFilters,
): URLSearchParams {
  const next = new URLSearchParams(searchParams);
  for (const key of TRACE_FILTER_KEYS) {
    const value = filters[key];
    const empty = value === undefined || value === "" || value === false ||
      (Array.isArray(value) && value.length === 0);
    if (empty) next.delete(key);
    else next.set(key, String(value));
  }
  return next;
}

export interface TraceFilterChip {
  key: TraceFilterKey | "time";
  // The whole chip, e.g. "Latency ≥ 5s"; used for the title and the × label.
  label: string;
  // The filter's name and value, shown apart: "Latency" and "≥ 5s".
  name: string;
  value: string;
  // Other filters the chip's × clears with key.
  alsoClears?: TraceFilterKey[];
  // No ×: the time chip at the default window.
  fixed?: boolean;
}

// One human-readable chip per set filter, in TRACE_FILTER_KEYS order, with time after status.
export function traceFilterChips(filters: TraceFilters, time?: TraceTime): TraceFilterChip[] {
  const chips: TraceFilterChip[] = [];
  /** Adds a chip; label defaults to "name value". */
  const add = (key: TraceFilterKey, name: string, value: string, label = `${name} ${value}`) =>
    chips.push({ key, label, name, value });
  if (filters.status) {
    const status = filters.status === "error" ? "Error" : "Success";
    add("status", "Status", status, `Status: ${status}`);
  }
  if (time) {
    const value = traceTimeText(time);
    chips.push({
      key: "time",
      label: `Time: ${value}`,
      name: "Time",
      value,
      fixed: sameTraceTime(time, DEFAULT_TRACE_TIME),
    });
  }
  if (filters.minDurationMs !== undefined) {
    add("minDurationMs", "Latency", `≥ ${formatLatency(filters.minDurationMs)}`);
  }
  if (filters.minTokens !== undefined) {
    add("minTokens", "Tokens", `≥ ${formatTokens(filters.minTokens)}`);
  }
  if (filters.minSpanCount !== undefined) {
    add("minSpanCount", "Steps", `≥ ${filters.minSpanCount}`);
  }
  if (filters.model) add("model", "Model", filters.model, `Model: ${filters.model}`);
  if (filters.conversationId) {
    add("conversationId", "Conversation", filters.conversationId,
      `Conversation: ${filters.conversationId}`);
  }
  if (filters.missing?.includes("conversationId")) {
    add("missing", "Conversation", "none", "Conversation: none");
  }
  // tool with toolError means that tool failed, so they share one chip.
  if (filters.tool && filters.toolError) {
    chips.push({
      key: "tool",
      label: `${filters.tool} failed`,
      name: "Tool",
      value: `${filters.tool} failed`,
      alsoClears: ["toolError"],
    });
  } else if (filters.tool) {
    add("tool", "Tool", filters.tool, `Tool: ${filters.tool}`);
  } else if (filters.toolError) {
    add("toolError", "Tool", "any failed", "Tool failed");
  }
  if (filters.mcpServer) {
    add("mcpServer", "MCP server", filters.mcpServer, `MCP server: ${filters.mcpServer}`);
  }
  // The score fields share one chip.
  const { minScore, maxScore, evaluator, scoreLevel } = filters;
  if (minScore !== undefined || maxScore !== undefined || evaluator || scoreLevel) {
    const bounds =
      minScore !== undefined && maxScore !== undefined
        ? `${formatScore(minScore)} to ${formatScore(maxScore)}`
        : minScore !== undefined
          ? `≥ ${formatScore(minScore)}`
          : maxScore !== undefined
            ? `≤ ${formatScore(maxScore)}`
            : "any";
    const value = [bounds, evaluator, scoreLevel === "span" ? "any span" : undefined]
      .filter(Boolean)
      .join(", ");
    chips.push({
      key: "minScore",
      label: `Score: ${value}`,
      name: "Score",
      value,
      alsoClears: ["maxScore", "evaluator", "scoreLevel"],
    });
  }
  return chips;
}

// Thresholds the drawer edits as pills with a custom value.
export type ThresholdKey = NumericFilterKey;

export interface ThresholdSpec {
  label: string;
  presets: number[];
  // Pill text for a value.
  format: (n: number) => string;
  // Reads a custom field; undefined when invalid.
  parse: (raw: string) => number | undefined;
  // Prefills the custom field from a value.
  inputValue: (n: number) => string;
  unit?: string;
  invalidHint: string;
}

export const THRESHOLDS: Record<ThresholdKey, ThresholdSpec> = {
  minDurationMs: {
    label: "Latency at least",
    presets: LATENCY_PRESETS_MS,
    format: formatLatency,
    parse: parseLatencyInput,
    inputValue: latencyInputValue,
    unit: "s",
    invalidHint: "Enter seconds, like 2.5",
  },
  minTokens: {
    label: "Tokens at least",
    presets: TOKEN_PRESETS,
    format: formatTokens,
    parse: parseCountInput,
    inputValue: String,
    invalidHint: "Enter a whole number",
  },
  minSpanCount: {
    label: "Steps at least",
    presets: STEP_PRESETS,
    format: String,
    parse: parseCountInput,
    inputValue: String,
    invalidHint: "Enter a whole number",
  },
};

// The drawer's edits, applied together by Filter.
export interface TraceFilterDraft {
  // Every filter, status included; text stays untrimmed until applied.
  filters: TraceFilters;
  // Raw text of each threshold set to Custom.
  custom: Partial<Record<ThresholdKey, string>>;
  time: TraceTimeDraft;
}

// All statuses over the last hour, with no other filter.
export const EMPTY_DRAFT: TraceFilterDraft = { filters: {}, custom: {}, time: DEFAULT_TRACE_TIME };

/** A draft of the applied filters and time window. */
export const draftFrom = (filters: TraceFilters, time: TraceTime): TraceFilterDraft => ({
  filters: { ...filters },
  custom: {},
  time: timeDraftFrom(time),
});

/** The draft without keys, in its filters and its custom values. */
export function draftWithout(draft: TraceFilterDraft, keys: TraceFilterKey[]): TraceFilterDraft {
  const filters = { ...draft.filters };
  const custom = { ...draft.custom };
  for (const key of keys) {
    delete filters[key];
    delete custom[key as ThresholdKey];
  }
  return { ...draft, filters, custom };
}

/** The threshold's value in the draft: its parsed custom value when set to Custom. */
export function draftThreshold(draft: TraceFilterDraft, key: ThresholdKey): number | undefined {
  const raw = draft.custom[key];
  return raw === undefined ? draft.filters[key] : THRESHOLDS[key].parse(raw);
}

/** Why the threshold's custom value can't apply; undefined when it can or isn't custom. */
export function customError(draft: TraceFilterDraft, key: ThresholdKey): string | undefined {
  const raw = draft.custom[key];
  if (raw === undefined || THRESHOLDS[key].parse(raw) !== undefined) return undefined;
  return THRESHOLDS[key].invalidHint;
}

/** Why the draft's score bounds can't apply; undefined when they can. */
export function scoreBoundsError(draft: TraceFilterDraft): string | undefined {
  const { minScore, maxScore } = draft.filters;
  return minScore !== undefined && maxScore !== undefined && minScore > maxScore
    ? "The lowest score is above the highest"
    : undefined;
}

/** Whether every custom value, the score bounds and the window (unless applied) can apply. */
export const isDraftValid = (draft: TraceFilterDraft, applied: TraceTime) =>
  (Object.keys(draft.custom) as ThresholdKey[]).every((key) => !customError(draft, key)) &&
  !scoreBoundsError(draft) &&
  !timeDraftError(draft.time, applied);

/** The filters Filter applies: the draft's, with custom values parsed and text trimmed. */
export function appliedFilters(draft: TraceFilterDraft): TraceFilters {
  const next: TraceFilters = { ...draft.filters };
  for (const key of Object.keys(draft.custom) as ThresholdKey[]) {
    next[key] = draftThreshold(draft, key);
  }
  for (const key of TEXT_KEYS) next[key] = draft.filters[key]?.trim() || undefined;
  if (!next.toolError) delete next.toolError;
  // A field missing has no value filter.
  for (const field of next.missing ?? []) delete next[field];
  if (!next.missing?.length) delete next.missing;
  for (const key of TRACE_FILTER_KEYS) if (next[key] === undefined) delete next[key];
  return next;
}
