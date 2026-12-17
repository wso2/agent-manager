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
 * Where an evaluation score (0–1) turns from one colour to the next, everywhere a
 * score is shown: monitors, trace scores and the agent overview. At or above
 * SCORE_GOOD is good; below SCORE_FAIR fails.
 */
export const SCORE_GOOD = 0.8;
export const SCORE_FAIR = 0.6;

/** A score's band: the palette colour it is drawn in. */
export type ScoreBand = "success" | "warning" | "error";

/** The band of a score between 0 and 1. */
export function scoreBand(score: number): ScoreBand {
  if (score >= SCORE_GOOD) return "success";
  if (score >= SCORE_FAIR) return "warning";
  return "error";
}

const BAND_HEX: Record<ScoreBand, string> = {
  success: "#22c55e",
  warning: "#f59e0b",
  error: "#ef4444",
};

/**
 * Returns a color based on score thresholds (see SCORE_GOOD, SCORE_FAIR):
 *   >= 0.8 → green, >= 0.6 → amber, < 0.6 → red
 */
export function scoreColor(score: number): string {
  return BAND_HEX[scoreBand(score)];
}
