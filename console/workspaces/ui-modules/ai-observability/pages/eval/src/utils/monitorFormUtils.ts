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

/**
 * Shared helpers for monitor creation/editing forms.
 */

import type {
  MonitorEvaluator,
  MonitorType,
} from "@agent-management-platform/types";
import type { CreateMonitorFormValues } from "../form/schema";

/** A monitor's next run time, as the monitor list and page show it. */
export function formatNextRun(time: string): string {
  return new Date(time).toLocaleString(undefined, {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  });
}

/** A rule (0 to 1) as the percent the form shows. */
export function percentText(fraction: number): string {
  return String(Number((fraction * 100).toFixed(4)));
}

/** Splits a monitor's evaluators into the form's evaluators and its rules, by display name. */
export function splitAlertRules(evaluators: MonitorEvaluator[] = []): {
  evaluators: MonitorEvaluator[];
  alertBelow: Record<string, string>;
} {
  const alertBelow: Record<string, string> = {};
  const plain = evaluators.map(({ alertBelow: rule, ...evaluator }) => {
    if (rule !== undefined) {
      alertBelow[evaluator.displayName] = percentText(rule);
    }
    return evaluator;
  });
  return { evaluators: plain, alertBelow };
}

/** The form's evaluators with their rules, as the monitor API takes them. */
export function evaluatorsWithRules(
  values: Pick<CreateMonitorFormValues, "evaluators" | "alertBelow">,
): MonitorEvaluator[] {
  return values.evaluators.map((evaluator) => {
    const text = values.alertBelow[evaluator.displayName]?.trim();
    return text ? { ...evaluator, alertBelow: Number(text) / 100 } : evaluator;
  });
}

/** The rule percents with one changed, in the evaluators' order, without empty ones. */
export function withAlertRule(
  evaluators: MonitorEvaluator[],
  alertBelow: Record<string, string>,
  displayName: string,
  text: string,
): Record<string, string> {
  const next: Record<string, string> = {};
  for (const evaluator of evaluators) {
    const value =
      evaluator.displayName === displayName ? text : alertBelow[evaluator.displayName];
    if (value?.trim()) {
      next[evaluator.displayName] = value;
    }
  }
  return next;
}

/** Whether two channel lists name the same channels in the same order. */
export function sameChannels(a: string[], b: string[]): boolean {
  return a.length === b.length && a.every((name, i) => name === b[i]);
}

/**
 * Generates a slug friendly identifier from a free-form display name.
 */
export function slugifyMonitorName(value: string): string {
  return value
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 60);
}

/**
 * Decides whether the monitor name should be auto-updated based on the new display name.
 */
export function getAutoNameSuggestion(
  previousName: string | undefined,
  previousDisplayName: string | undefined,
  nextDisplayName: string,
): string | undefined {
  const nextSlug = slugifyMonitorName(nextDisplayName ?? "");
  const previousSlug = slugifyMonitorName(previousDisplayName ?? "");

  if (!previousName || previousName === previousSlug) {
    return nextSlug;
  }

  return undefined;
}

/**
 * Returns the default trace window for past monitors (last 24 hours).
 */
export function getDefaultPastRange() {
  const end = new Date();
  const start = new Date(end.getTime() - 24 * 60 * 60 * 1000);
  return { start, end };
}

/**
 * Provides the field patch that should be applied when switching between monitor types.
 */
export function getMonitorTypeFieldPatch(
  type: MonitorType,
): Partial<CreateMonitorFormValues> {
  if (type === "future") {
    return {
      traceStart: null,
      traceEnd: null,
      intervalMinutes: 10,
    };
  }

  const { start, end } = getDefaultPastRange();
  return {
    traceStart: start,
    traceEnd: end,
    intervalMinutes: undefined,
  };
}
