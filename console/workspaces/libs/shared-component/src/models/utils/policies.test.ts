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
import type { GuardrailDefinition } from "@agent-management-platform/api-client";
import {
  durationLabel,
  filterModelGuardrailPolicies,
  filterModelPolicies,
  filterModelRateLimitPolicies,
  policyLabel,
  rateLimitSummary,
} from "./policies";

// The Model policy catalog as the service sends it (GET /llm-providers/policies?for=model): the
// guardrails and the Model rate limits. Auth, cost and routing policies never reach the console.
const catalog = [
  "token-based-ratelimit",
  "basic-ratelimit",
  "content-length-guardrail",
].map((name) => ({ name, version: "v1.0.0" }) as GuardrailDefinition);

const names = (list: GuardrailDefinition[]) => list.map((p) => p.name);

describe("Model policy catalog slices", () => {
  it("offers token and request limits as rate limits", () => {
    expect(names(filterModelRateLimitPolicies(catalog))).toEqual([
      "token-based-ratelimit",
      "basic-ratelimit",
    ]);
  });

  it("offers guardrails without the rate limits", () => {
    expect(names(filterModelGuardrailPolicies(catalog))).toEqual(["content-length-guardrail"]);
  });

  it("lets a row of either kind be edited", () => {
    expect(names(filterModelPolicies(catalog))).toEqual([
      "token-based-ratelimit",
      "basic-ratelimit",
      "content-length-guardrail",
    ]);
  });
});

describe("durationLabel", () => {
  it.each([
    ["1h", "hour"],
    ["1m", "minute"],
    ["30m", "30 minutes"],
    ["24h", "day"],
    ["48h", "2 days"],
    ["168h", "week"],
    ["500ms", "500ms"],
  ])("%s → %s", (input, expected) => {
    expect(durationLabel(input)).toBe(expected);
  });
});

describe("rateLimitSummary", () => {
  it("describes token limits", () => {
    expect(
      rateLimitSummary({
        name: "token-based-ratelimit",
        version: "v1",
        settings: {
          totalTokenLimits: [{ count: 100000, duration: "1h" }],
          promptTokenLimits: [{ count: 5000, duration: "1m" }],
        },
      }),
    ).toBe("100,000 total tokens per hour · 5,000 prompt tokens per minute");
  });

  it("describes request limits", () => {
    expect(
      rateLimitSummary({
        name: "basic-ratelimit",
        version: "v1",
        settings: { limits: [{ requests: 60, duration: "1m" }] },
      }),
    ).toBe("60 requests per minute");
  });

  it("has nothing to say for other policies or empty settings", () => {
    expect(rateLimitSummary({ name: "content-length-guardrail", version: "v1" })).toBeUndefined();
    expect(rateLimitSummary({ name: "token-based-ratelimit", version: "v1" })).toBeUndefined();
  });
});

describe("policyLabel", () => {
  it("names rate limits as the design does", () => {
    expect(policyLabel({ name: "token-based-ratelimit" })).toBe("Token-based rate limit");
    expect(policyLabel({ name: "basic-ratelimit" })).toBe("Request rate limit");
    expect(policyLabel({ name: "content-length-guardrail" })).toBe("Content length guardrail");
  });
});
