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
import type { MCPProxyIssuerDocument } from "@agent-management-platform/types";
import { decodeMCPToken, evaluateMCPToken } from "./mcpTokenRules";
const issuer: MCPProxyIssuerDocument = {
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "MCPProxyIssuer",
  metadata: { name: "id" },
  spec: {
    issuer: "https://idp.example",
    tools: [
      {
        name: "restricted",
        claims: [
          { claim: "scope", values: ["read", "admin"] },
          { claim: "roles", values: ["reader"] },
        ],
      },
      {
        name: "both",
        claims: [
          { claim: "scope", values: ["read"] },
          { claim: "scp", values: ["write"] },
        ],
      },
    ],
  },
  status: { trusted: true },
};
const payload = {
  iss: issuer.spec.issuer,
  aud: "urn:mcp",
  exp: 200,
  scope: "read write",
  roles: ["reader"],
};
const run = (p: Record<string, unknown>, name = "restricted", key = "") =>
  evaluateMCPToken(p, issuer, [name], ["urn:mcp"], key, 100)[0];
describe("decoded MCP rule prediction", () => {
  it("uses AND rows, OR values, exact strings and no-rule open", () => {
    expect(run(payload).matches).toBe(true);
    expect(run({ ...payload, roles: "other" }).matches).toBe(false);
    expect(run({ ...payload, roles: "reader other" }).matches).toBe(false);
    expect(run({ ...payload, scope: "readonly" }).matches).toBe(false);
    expect(run({ ...payload, roles: undefined }, "open").matches).toBe(true);
    expect(run(payload, "both").matches).toBe(true);
    expect(run({ ...payload, scope: "read" }, "both").matches).toBe(false);
  });
  it("supports normalized permission aliases and explicit provider extraction", () => {
    expect(run({ ...payload, scope: undefined, scp: ["read"] }).matches).toBe(
      true,
    );
    expect(
      run({ ...payload, scope: "read", scp: ["other"] }, "restricted", "scp")
        .matches,
    ).toBe(false);
    expect(
      run(
        { ...payload, custom_permission: "read" },
        "restricted",
        "custom_permission",
      ).matches,
    ).toBe(true);
  });
  it.each([
    { iss: "https://other" },
    { aud: "other" },
    { exp: 99 },
    { exp: "200" },
    { nbf: 101 },
  ])("rejects invalid token metadata %j", (patch) =>
    expect(run({ ...payload, ...patch }, "open").matches).toBe(false),
  );
  it("accepts audience arrays, rejects missing audience and inherited claims", () => {
    expect(run({ ...payload, aud: ["other", "urn:mcp"] }).matches).toBe(true);
    expect(run({ ...payload, aud: undefined }).matches).toBe(false);
    const p = { ...payload };
    delete (p as { roles?: unknown }).roles;
    Object.setPrototypeOf(p, { roles: ["reader"] });
    expect(run(p).matches).toBe(false);
  });
  it("does not predict access with unconfirmed trust or non-finite times", () => {
    expect(
      evaluateMCPToken(
        payload,
        { ...issuer, status: undefined },
        ["open"],
        ["urn:mcp"],
        "",
        100,
      )[0].matches,
    ).toBe(false);
    expect(run({ ...payload, exp: Infinity }, "open").matches).toBe(false);
  });
  it("decodes bounded UTF8 JWTs and rejects malformed JSON", () => {
    const enc = (v: unknown) =>
      btoa(String.fromCharCode(...new TextEncoder().encode(JSON.stringify(v))))
        .replace(/=/g, "")
        .replace(/\+/g, "-")
        .replace(/\//g, "_");
    expect(
      decodeMCPToken(
        enc({ alg: "RS256" }) + "." + enc({ ...payload, sub: "🙂" }) + ".AA",
      ).sub,
    ).toBe("🙂");
    for (const t of [
      "x",
      "x.y.z",
      "A".repeat(16385),
      enc({}) + "." + enc([]) + ".AA",
    ])
      expect(() => decodeMCPToken(t)).toThrow();
  });
});
