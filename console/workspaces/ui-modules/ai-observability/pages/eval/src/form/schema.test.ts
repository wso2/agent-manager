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
import { createMonitorSchema, type CreateMonitorFormValues } from "./schema";

const VALUES: CreateMonitorFormValues = {
  displayName: "Quality",
  name: "quality",
  description: "",
  type: "future",
  intervalMinutes: 60,
  samplingRate: 100,
  evaluators: [
    { identifier: "tone", displayName: "Tone" },
    { identifier: "accuracy", displayName: "Accuracy" },
  ],
  alertChannels: [],
  alertBelow: {},
};

describe("createMonitorSchema", () => {
  it("accepts evaluators with different display names", () => {
    expect(createMonitorSchema.safeParse(VALUES).success).toBe(true);
  });

  it("refuses two evaluators with one display name, naming it", () => {
    const result = createMonitorSchema.safeParse({
      ...VALUES,
      evaluators: [...VALUES.evaluators, { identifier: "custom-tone", displayName: " Tone " }],
    });
    expect(result.success).toBe(false);
    expect(result.error?.issues).toEqual([
      expect.objectContaining({
        path: ["evaluators"],
        message: 'More than one selected evaluator is named "Tone": choose only one of them',
      }),
    ]);
  });
});
