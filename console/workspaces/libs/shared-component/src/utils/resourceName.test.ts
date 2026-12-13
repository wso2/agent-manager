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
import { deriveResourceName } from "./resourceName";

describe("deriveResourceName", () => {
  it.each([
    ["My Agent", 50, "my-agent"],
    ["  Hello   World  ", 50, "hello-world"],
    ["Café & Bar_v2!", 50, "caf-barv2"],
    ["a -- b", 50, "a-b"],
    ["---x---", 50, "x"],
    ["abc def", 4, "abc"],
    ["!!!", 10, ""],
  ])("%j (max %d) -> %j", (displayName, max, expected) => {
    expect(deriveResourceName(displayName, max)).toBe(expected);
  });
});
