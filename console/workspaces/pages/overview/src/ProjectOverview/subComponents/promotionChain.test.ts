/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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
import type { PromotionPath } from "@agent-management-platform/types";
import { buildPromotionStages } from "./promotionChain";

const path = (source: string, ...targets: string[]): PromotionPath => ({
  sourceEnvironmentRef: source,
  targetEnvironmentRefs: targets.map((name) => ({ name })) as PromotionPath["targetEnvironmentRefs"],
});

describe("buildPromotionStages", () => {
  it("lists a straight pipeline one environment per stage", () => {
    expect(buildPromotionStages([path("dev", "staging"), path("staging", "prod")])).toEqual([
      ["dev"],
      ["staging"],
      ["prod"],
    ]);
  });

  it("puts a branch's environments in one stage, not after the last one", () => {
    expect(buildPromotionStages([path("dev", "staging", "qa"), path("staging", "prod")])).toEqual([
      ["dev"],
      ["staging", "qa"],
      ["prod"],
    ]);
  });

  it("keeps every target of a source listed in more than one path", () => {
    expect(buildPromotionStages([path("dev", "staging"), path("dev", "prod")])).toEqual([
      ["dev"],
      ["staging", "prod"],
    ]);
  });

  it("puts an environment after the last of its sources, so a shortcut keeps every step", () => {
    expect(
      buildPromotionStages([path("dev", "staging", "prod"), path("staging", "prod")]),
    ).toEqual([["dev"], ["staging"], ["prod"]]);
  });

  it("still lists environments in a loop with no start", () => {
    expect(buildPromotionStages([path("a", "b"), path("b", "a")])).toEqual([["a"], ["b"]]);
  });

  it("has no stages for a pipeline with no paths", () => {
    expect(buildPromotionStages([])).toEqual([]);
  });
});
