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

import {
  AGENT_IDENTITY_FORBIDDEN_CLAIMS,
  AGENT_IDENTITY_LIMITS,
  type AgentExternalIdentity,
} from "@agent-management-platform/types";

export const IDENTITY_TOKEN_LIMIT = 16 * 1024;
export const SUGGESTED_IDENTITY_CLAIMS = ["sub", "client_id", "azp", "oid", "tid"];
type IdentityClaim = AgentExternalIdentity["claims"][number];

export function isIdentifyingClaim(claim: string, value: unknown): value is string {
  return (
    /^[A-Za-z0-9_.:/-]+$/.test(claim) &&
    claim.length <= AGENT_IDENTITY_LIMITS.claimName &&
    !AGENT_IDENTITY_FORBIDDEN_CLAIMS.some((key) => key.toLowerCase() === claim.toLowerCase()) &&
    typeof value === "string" &&
    value.trim().length > 0 &&
    [...value.trim()].length <= AGENT_IDENTITY_LIMITS.value &&
    !/\p{Cf}/u.test(value) &&
    !/\p{Cc}/u.test(value.trim())
  );
}

export function validIdentityClaims(claims: IdentityClaim[]): boolean {
  return (
    claims.length > 0 &&
    claims.length <= AGENT_IDENTITY_LIMITS.claims &&
    new Set(claims.map((row) => row.claim)).size === claims.length &&
    claims.every((row) => isIdentifyingClaim(row.claim, row.value))
  );
}

/** Decodes for form assistance only. No signature verification or token persistence. */
export function decodeIdentityToken(token: string, issuer: string): IdentityClaim[] {
  if (token.length > IDENTITY_TOKEN_LIMIT) throw new Error("Token exceeds the 16 KiB limit.");
  const parts = token.trim().split(".");
  if (parts.length !== 3 || parts.some((part) => !/^[A-Za-z0-9_-]+$/.test(part))) {
    throw new Error("Enter a JWT with three base64url parts.");
  }
  const decode = (part: string): Record<string, unknown> => {
    const binary = atob(
      part.replace(/-/g, "+").replace(/_/g, "/") + "=".repeat((4 - (part.length % 4)) % 4),
    );
    const json: unknown = JSON.parse(
      new TextDecoder("utf-8", { fatal: true }).decode(
        Uint8Array.from(binary, (c) => c.charCodeAt(0)),
      ),
    );
    if (!json || typeof json !== "object" || Array.isArray(json)) throw new Error();
    return json as Record<string, unknown>;
  };
  let payload: Record<string, unknown>;
  try {
    decode(parts[0]);
    payload = decode(parts[1]);
  } catch {
    throw new Error("Token header and payload must be valid UTF-8 JSON objects.");
  }
  if (!issuer || payload.iss !== issuer)
    throw new Error("Token issuer must exactly match the selected identity provider.");
  return Object.entries(payload)
    .filter(([claim, value]) => isIdentifyingClaim(claim, value))
    .map(([claim, value]) => ({ claim, value: value as string }))
    .sort((a, b) => {
      const rank = (name: string) => {
        const index = SUGGESTED_IDENTITY_CLAIMS.indexOf(name);
        return index < 0 ? SUGGESTED_IDENTITY_CLAIMS.length : index;
      };
      return rank(a.claim) - rank(b.claim) || a.claim.localeCompare(b.claim);
    });
}
