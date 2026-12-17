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

import { replaceEqualDeep } from "@tanstack/react-query";

/**
 * How deeply an Agent Card may nest objects and arrays for the console to work with it. A card
 * is written by whoever runs the agent; one nested deeper than this is never stringified or
 * compared deeply (that recursion would overflow the call stack), and isn't saved or published.
 */
export const MAX_AGENT_CARD_DEPTH = 64;

/**
 * Whether a value nests objects and arrays more than `max` levels deep. It walks the value with
 * its own stack, not by recursion, and stops at the first branch that is too deep.
 */
export function isNestedTooDeeply(value: unknown, max: number = MAX_AGENT_CARD_DEPTH): boolean {
  const work: [unknown, number][] = [[value, 0]];
  while (work.length > 0) {
    const [item, depth] = work.pop()!;
    if (item === null || typeof item !== "object") continue;
    if (depth + 1 > max) return true;
    for (const child of Object.values(item as Record<string, unknown>)) {
      if (child !== null && typeof child === "object") work.push([child, depth + 1]);
    }
  }
  return false;
}

/** The thrown error's message when a card nested too deeply would be sent. */
export const CARD_TOO_DEEP_MESSAGE = "The Agent Card is nested too deeply to publish.";

/**
 * React Query's structural sharing, except for answers nested too deeply: those are taken as
 * they are, since the sharing compares them by recursion.
 */
export function depthSafeSharing(previous: unknown, next: unknown): unknown {
  return isNestedTooDeeply(next) ? next : replaceEqualDeep(previous, next);
}
