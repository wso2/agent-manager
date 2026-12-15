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

import { describe, expect, it } from "vitest";
import { MAX_CUSTOM_RANGE_MS, customTimeRangeError } from "./customTimeRange";

describe("customTimeRangeError", () => {
    const now = new Date("2026-12-03T12:00:00Z");
    const ago = (ms: number) => new Date(now.getTime() - ms);
    const HOUR = 60 * 60 * 1000;

    it("accepts a window inside the last 14 days that ends by now", () => {
        expect(customTimeRangeError(ago(HOUR), now, now)).toBeUndefined();
        expect(customTimeRangeError(ago(MAX_CUSTOM_RANGE_MS), now, now)).toBeUndefined();
    });

    it("names the rule a window breaks", () => {
        expect(customTimeRangeError(null, now, now)).toBe("Enter a start and an end time");
        expect(customTimeRangeError(ago(HOUR), new Date(NaN), now)).toBe(
            "Enter a start and an end time",
        );
        expect(customTimeRangeError(ago(MAX_CUSTOM_RANGE_MS + 1), now, now)).toBe(
            "Start within the last 14 days",
        );
        expect(customTimeRangeError(ago(HOUR), new Date(now.getTime() + 1), now)).toBe(
            "End can't be in the future",
        );
        expect(customTimeRangeError(now, now, now)).toBe("Start must be before end");
    });
});
