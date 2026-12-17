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
import {
  CARD_TOO_DEEP_MESSAGE,
  depthSafeSharing,
  isNestedTooDeeply,
  MAX_AGENT_CARD_DEPTH,
} from "./card-depth";
import { replaceAgentPublicationDraftCard } from "./apis/api-portals";

/** An object nested `levels` deep, each level one object or array. */
function nested(levels: number): Record<string, unknown> {
  let v: unknown = "leaf";
  for (let i = 0; i < levels - 1; i++) v = i % 2 ? { x: v } : [v];
  return { root: v };
}

describe("isNestedTooDeeply", () => {
  it("takes a card up to the limit, and not one level more", () => {
    expect(isNestedTooDeeply(nested(MAX_AGENT_CARD_DEPTH))).toBe(false);
    expect(isNestedTooDeeply(nested(MAX_AGENT_CARD_DEPTH + 1))).toBe(true);
    expect(isNestedTooDeeply({ a: 1, b: [1, 2], c: { d: null } })).toBe(false);
    expect(isNestedTooDeeply(null)).toBe(false);
    expect(isNestedTooDeeply("text")).toBe(false);
  });

  it("checks 10,000 levels without recursion", () => {
    expect(isNestedTooDeeply(nested(10_000))).toBe(true);
  });
});

describe("depthSafeSharing", () => {
  it("shares what didn't change, as React Query does", () => {
    const before = { list: [{ a: 1 }], cardStatus: "READY" };
    const after = { list: [{ a: 1 }], cardStatus: "READY" };
    expect(depthSafeSharing(before, after)).toBe(before);
  });

  it("takes an answer nested too deeply as it is", () => {
    const deep = nested(10_000);
    expect(depthSafeSharing(nested(10_000), deep)).toBe(deep);
  });
});

describe("replaceAgentPublicationDraftCard", () => {
  it("refuses a card nested too deeply before sending it", async () => {
    await expect(
      replaceAgentPublicationDraftCard(
        { orgName: "acme", portalHandle: "p", projectName: "f", agentName: "a" },
        nested(10_000),
      ),
    ).rejects.toThrow(CARD_TOO_DEEP_MESSAGE);
  });
});
