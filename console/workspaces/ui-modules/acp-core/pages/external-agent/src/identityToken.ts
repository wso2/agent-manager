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
