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

import { format } from "date-fns";
import { TraceListTimeRange, getTimeRange } from "@agent-management-platform/types";
import {
  MAX_CUSTOM_RANGE_MS,
  TIME_RANGE_OPTIONS,
  customTimeRangeError,
} from "@agent-management-platform/views";

// The trace list's Start Time format, in local time.
export const formatStartTime = (time: string) => format(new Date(time), "yyyy-MM-dd HH:mm:ss");

// The list's time window: a preset, or a custom start and end as ISO strings.
export type TraceTime = { preset: TraceListTimeRange } | { start: string; end: string };

// The panel's time window: a preset, or Custom with the pickers' values.
export type TraceTimeDraft =
  | { preset: TraceListTimeRange }
  | { start: Date | null; end: Date | null };

export const DEFAULT_TRACE_TIME: { preset: TraceListTimeRange } = {
  preset: TraceListTimeRange.ONE_HOUR,
};

/** Whether two windows are the same preset, or the same start and end instants. */
export function sameTraceTime(a: TraceTime, b: TraceTime): boolean {
  if ("preset" in a || "preset" in b) {
    return "preset" in a && "preset" in b && a.preset === b.preset;
  }
  return Date.parse(a.start) === Date.parse(b.start) && Date.parse(a.end) === Date.parse(b.end);
}

/** A copy of searchParams with the window in timeRange, or in startTime and endTime. */
export function withTraceTime(searchParams: URLSearchParams, time: TraceTime): URLSearchParams {
  const next = new URLSearchParams(searchParams);
  if ("preset" in time) {
    next.set("timeRange", time.preset);
    next.delete("startTime");
    next.delete("endTime");
  } else {
    next.set("startTime", time.start);
    next.set("endTime", time.end);
    next.delete("timeRange");
  }
  return next;
}

const UNIT_NAMES: Record<string, string> = { m: "minute", h: "hour", d: "day" };

/** The preset's label, e.g. "1 hour", or "30 days" for one the panel doesn't offer. */
export function timeRangeLabel(preset: string): string {
  const offered = TIME_RANGE_OPTIONS.find((o) => o.value === preset);
  if (offered) return offered.label;
  const match = /^(\d+)([mhd])$/.exec(preset);
  if (!match) return preset;
  const n = Number(match[1]);
  return `${n} ${UNIT_NAMES[match[2]]}${n === 1 ? "" : "s"}`;
}

/** The preset's length in ms; 0 for an unknown one. */
export function presetMs(preset: TraceListTimeRange): number {
  const range = getTimeRange(preset);
  return range ? Date.parse(range.endTime) - Date.parse(range.startTime) : 0;
}

const DAY_AND_TIME: Intl.DateTimeFormatOptions = {
  month: "short",
  day: "numeric",
  hour: "2-digit",
  minute: "2-digit",
};

/** A custom window, e.g. "Dec 3, 10:00 – 11:30"; the end drops its day when it is the start's,
 *  and a date outside this year shows its year. */
export function formatCustomRange(start: string, end: string): string {
  const from = new Date(start);
  const to = new Date(end);
  const thisYear = new Date().getFullYear();
  const dayAndTime = (d: Date): Intl.DateTimeFormatOptions =>
    d.getFullYear() === thisYear ? DAY_AND_TIME : { ...DAY_AND_TIME, year: "numeric" };
  const toText = from.toDateString() === to.toDateString()
    ? to.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" })
    : to.toLocaleString(undefined, dayAndTime(to));
  return `${from.toLocaleString(undefined, dayAndTime(from))} – ${toText}`;
}

/** The window as the chip shows it, e.g. "Last 1 hour". */
export const traceTimeText = (time: TraceTime) =>
  "preset" in time ? `Last ${timeRangeLabel(time.preset)}` : formatCustomRange(time.start, time.end);

/** The panel's draft of an applied window. */
export const timeDraftFrom = (time: TraceTime): TraceTimeDraft =>
  "preset" in time ? time : { start: new Date(time.start), end: new Date(time.end) };

/** Custom, prefilled with the draft's dates or its preset's window; the last hour for a preset
 *  longer than a custom window may be, such as 30 days. */
export function customTimeDraft(time: TraceTimeDraft): TraceTimeDraft {
  if (!("preset" in time)) return time;
  const end = new Date();
  const ms = presetMs(time.preset);
  const span = ms > 0 && ms <= MAX_CUSTOM_RANGE_MS ? ms : 60 * 60 * 1000;
  return { start: new Date(end.getTime() - span), end };
}

/** Whether the draft still holds the applied window, which Filter leaves as it is. */
export function isAppliedTime(time: TraceTimeDraft, applied: TraceTime): boolean {
  if ("preset" in time || "preset" in applied) {
    return "preset" in time && "preset" in applied && time.preset === applied.preset;
  }
  return time.start?.getTime() === Date.parse(applied.start) &&
    time.end?.getTime() === Date.parse(applied.end);
}

/** Why the draft's custom window can't apply; undefined for a preset, a valid window, or the
 *  applied window, which a shared link may have set past the 14 days. */
export const timeDraftError = (time: TraceTimeDraft, applied: TraceTime) =>
  "preset" in time || isAppliedTime(time, applied)
    ? undefined
    : customTimeRangeError(time.start, time.end);

/** The window Filter applies; call only when timeDraftError is undefined. */
export const appliedTime = (time: TraceTimeDraft): TraceTime =>
  "preset" in time ? time : { start: time.start!.toISOString(), end: time.end!.toISOString() };
