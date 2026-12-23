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

import type { Budget, BudgetPeriod } from "@agent-management-platform/types";

export const PERIOD_LABELS: Record<BudgetPeriod, string> = {
  day: "Daily",
  week: "Weekly",
  month: "Monthly",
};

/** When each period resets: periods are calendar ones, not counted from the budget's creation. */
export const PERIOD_RESETS: Record<BudgetPeriod, string> = {
  day: "Resets every day at 00:00 UTC.",
  week: "Resets every Monday at 00:00 UTC.",
  month: "Resets on the 1st of each month at 00:00 UTC.",
};

/** A filter on a type with no one value: "All projects", "All LLM providers", "All API keys". */
export function allOfKind(label: string): string {
  return `All ${inSentence(label)}s`;
}

/** A label as it reads mid-sentence: lowercase, except acronyms ("API key", "LLM providers"). */
export function inSentence(label: string): string {
  return label
    .split(" ")
    .map((w) => (/^[A-Z]{2,}s?$/.test(w) ? w : w.toLowerCase()))
    .join(" ");
}

/** The gateways that still hold an imported budget, by name; empty for any other budget. */
export function liveGateways(budget: Budget): string[] {
  return (budget.status?.gateways ?? [])
    .filter((g) => !g.removed)
    .map((g) => g.name);
}
