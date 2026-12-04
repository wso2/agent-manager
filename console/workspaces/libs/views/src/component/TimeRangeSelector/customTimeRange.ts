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

import { isValid } from "date-fns";

/** How far back a custom range may start: 14 days. */
export const MAX_CUSTOM_RANGE_MS = 14 * 24 * 60 * 60 * 1000;

const isValidDate = (d: Date | null): d is Date => isValid(d);

/** Why a custom range can't apply, by TimeRangeSelector's rules; undefined when it can. */
export function customTimeRangeError(
    start: Date | null,
    end: Date | null,
    now = new Date(),
): string | undefined {
    if (!isValidDate(start) || !isValidDate(end)) return "Enter a start and an end time";
    if (start.getTime() < now.getTime() - MAX_CUSTOM_RANGE_MS) {
        return "Start within the last 14 days";
    }
    if (end > now) return "End can't be in the future";
    if (start >= end) return "Start must be before end";
    return undefined;
}
