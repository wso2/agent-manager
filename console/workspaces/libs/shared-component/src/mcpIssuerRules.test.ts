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
import { mcpIssuerSpecSchema } from "./mcpIssuerRules";
const spec = {
  audience: null,
  tools: [{ name: "read", claims: [{ claim: "scope", values: [" read "] }] }],
};
describe("MCP issuer rule validation", () => {
  it("allows open tools, default audience, arbitrary safe keys and normalized values", () => {
    expect(mcpIssuerSpecSchema.parse(spec).tools![0].claims[0].values).toEqual([
      "read",
    ]);
    expect(
      mcpIssuerSpecSchema.safeParse({
        tools: [{ name: "open", claims: [] }],
        audience: "urn:mcp:ledger",
      }).success,
    ).toBe(true);
  });
  it.each(["iss", "aud", "exp", "nbf", "iat", "jti"])(
    "refuses reserved %s",
    (claim) =>
      expect(
        mcpIssuerSpecSchema.safeParse({
          tools: [{ name: "read", claims: [{ claim, values: ["v"] }] }],
        }).success,
      ).toBe(false),
  );
  it("refuses duplicates and unsafe or excessive values", () => {
    for (const bad of [
      { tools: [spec.tools[0], spec.tools[0]] },
      {
        tools: [
          {
            name: "read",
            claims: [spec.tools[0].claims[0], spec.tools[0].claims[0]],
          },
        ],
      },
      { audience: "relative" },
      { audience: "https://a b" },
      { audience: "urn:" + "x".repeat(513) },
      { tools: [{ name: "read", claims: [{ claim: "roles", values: [] }] }] },
      {
        tools: [
          { name: "read", claims: [{ claim: "roles", values: ["a\nb"] }] },
        ],
      },
    ])
      expect(mcpIssuerSpecSchema.safeParse(bad).success).toBe(false);
  });
  it("accepts 256 Unicode code points and rejects 257", () => {
    for (const n of [256, 257])
      expect(
        mcpIssuerSpecSchema.safeParse({
          tools: [
            {
              name: "read",
              claims: [{ claim: "scp", values: ["🙂".repeat(n)] }],
            },
          ],
        }).success,
      ).toBe(n === 256);
  });
});
