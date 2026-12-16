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
import { agentExternalIdentitySchema, isAgentIdentityIssuer } from "./schema";
import { buildAgentCreationPayload } from "./buildAgentPayload";
const identity = { source: "trusted_idp" as const, issuer: "https://idp.example.com/", claims: [{ claim: "sub", value: "agent-42" }] };
describe("external identity validation", () => {
  it("keeps issuer bytes and normalizes identifiers before creating", () => {
    const edited = { ...identity, claims: [{ claim: "sub", value: " agent-42 " }] };
    expect(agentExternalIdentitySchema.parse(edited)).toEqual(identity);
    expect(buildAgentCreationPayload({ name: "a", displayName: "Agent", identity: edited }, { orgName: "o", projName: "p" }).body.identity).toEqual(identity);
  });
  it.each(["http://idp.example.com", "https://u:p@idp.example.com", "https://idp.example.com?", "https://idp.example.com#", "https://idp.example.com/a b", "https://idp.example.com/\u200b"])("rejects unsafe issuer %s", issuer => expect(isAgentIdentityIssuer(issuer)).toBe(false));
  it.each(["scope", "scp", "Roles", "groups", "permissions", "aud", "exp"])("rejects access/time claim %s", claim => expect(agentExternalIdentitySchema.safeParse({ ...identity, claims: [{ claim, value: "id" }] }).success).toBe(false));
  it("rejects duplicate, empty and excessive claims and unsafe values", () => {
    for (const claims of [[], Array(11).fill(identity.claims[0]), [identity.claims[0], identity.claims[0]], [{ claim: "sub", value: "\u200bid" }], [{ claim: "sub", value: "a\nb" }], [{ claim: "bad key", value: "id" }], [{ claim: "sub", value: " " }]]) {
      expect(agentExternalIdentitySchema.safeParse({ ...identity, claims }).success).toBe(false);
    }
  });
  it("counts Unicode values like the backend", () => {
    expect(agentExternalIdentitySchema.safeParse({ ...identity, claims: [{ claim: "sub", value: "🙂".repeat(256) }] }).success).toBe(true);
    expect(agentExternalIdentitySchema.safeParse({ ...identity, claims: [{ claim: "sub", value: "🙂".repeat(257) }] }).success).toBe(false);
  });
  it.each(["acp_managed", "identity_only"])("refuses unsupported source %s", source => expect(agentExternalIdentitySchema.safeParse({ ...identity, source }).success).toBe(false));
});
