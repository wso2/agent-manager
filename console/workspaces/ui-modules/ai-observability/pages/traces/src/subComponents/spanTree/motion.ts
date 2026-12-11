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

/** How long a row or indicator takes to appear or leave. */
export const MOTION_MS = 160;

/** True when the viewer asked the system for less motion. */
export function prefersReducedMotion(): boolean {
  return (
    typeof window !== "undefined" &&
    typeof window.matchMedia === "function" &&
    window.matchMedia("(prefers-reduced-motion: reduce)").matches
  );
}

const reduced = { "@media (prefers-reduced-motion: reduce)": { animation: "none" } };

/** Fades and slides in from just above when the element mounts. */
export const enterSx = {
  "@keyframes spanEnter": {
    from: { opacity: 0, transform: "translateY(-4px)" },
    to: { opacity: 1, transform: "none" },
  },
  animation: `spanEnter ${MOTION_MS}ms ease-out`,
  ...reduced,
} as const;

/** Fades and slides out upwards; the element is removed once it ends. */
export const leaveSx = {
  "@keyframes spanLeave": {
    from: { opacity: 1, transform: "none" },
    to: { opacity: 0, transform: "translateY(-4px)" },
  },
  animation: `spanLeave ${MOTION_MS}ms ease-in forwards`,
  pointerEvents: "none",
  ...reduced,
} as const;

/** Fades in when the element mounts, without moving it. */
export const fadeInSx = {
  "@keyframes spanFadeIn": { from: { opacity: 0 }, to: { opacity: 1 } },
  animation: `spanFadeIn ${MOTION_MS}ms ease-out`,
  ...reduced,
} as const;
