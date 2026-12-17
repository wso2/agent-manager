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

import type { APIKeyInfo } from "@agent-management-platform/types";

/** The gateway drops keys whose name is shorter than this. */
export const MIN_KEY_NAME_LENGTH = 3;
export const KEY_NAME_MAX = 63;
const KEY_NAME_PATTERN = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/;

export interface KeyNameCheck {
  error?: string;
  /** Set when the name replaces an existing key of the user's. */
  replaces?: string;
}

/** Checks a name for a new endpoint key against the endpoint's keys. */
export function checkKeyName(name: string, keys: APIKeyInfo[]): KeyNameCheck {
  const value = name.trim();
  if (!value) return { error: "Enter a name." };
  if (value.length < MIN_KEY_NAME_LENGTH) {
    return { error: `Use at least ${MIN_KEY_NAME_LENGTH} characters.` };
  }
  if (!KEY_NAME_PATTERN.test(value)) {
    return {
      error: "Use lowercase letters, numbers and hyphens; start and end with a letter or number.",
    };
  }
  const existing = keys.find((k) => k.name === value);
  if (existing?.managedBy) {
    return {
      error:
        "That name belongs to an agent's key, which is managed from the agent's model configuration.",
    };
  }
  return existing ? { replaces: existing.name } : {};
}

/** End of the picked day in local time, as RFC 3339. */
export function endOfDayIso(date: Date): string {
  const d = new Date(date);
  d.setHours(23, 59, 59, 999);
  return d.toISOString();
}

/**
 * Why an expiry can't be used, or undefined when it can: no expiry, or a valid day whose end is
 * still ahead of `now` (checked when the key is generated, as the day may have passed since).
 */
export function checkExpiry(date: Date | null, now: Date = new Date()): string | undefined {
  if (!date) return undefined;
  if (Number.isNaN(date.getTime())) return "Enter a valid date.";
  if (new Date(endOfDayIso(date)).getTime() <= now.getTime()) {
    return "Choose today or a later day.";
  }
  return undefined;
}
