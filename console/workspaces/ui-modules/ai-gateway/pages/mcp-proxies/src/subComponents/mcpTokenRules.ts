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

import type { MCPProxyIssuerDocument } from "@agent-management-platform/types";
export const MCP_TOKEN_LIMIT = 16 * 1024;
export function decodeMCPToken(token: string): Record<string, unknown> {
  if (token.length > MCP_TOKEN_LIMIT)
    throw new Error("Token exceeds the 16 KiB limit");
  const parts = token.trim().split(".");
  if (parts.length !== 3 || parts.some((p) => !/^[A-Za-z0-9_-]+$/.test(p)))
    throw new Error("Enter a JWT with three base64url parts");
  try {
    const decode = (p: string) => {
      const raw = atob(
        p.replace(/-/g, "+").replace(/_/g, "/") +
          "=".repeat((4 - (p.length % 4)) % 4),
      );
      const v: unknown = JSON.parse(
        new TextDecoder("utf-8", { fatal: true }).decode(
          Uint8Array.from(raw, (c) => c.charCodeAt(0)),
        ),
      );
      if (!v || typeof v !== "object" || Array.isArray(v)) throw new Error();
      return v as Record<string, unknown>;
    };
    decode(parts[0]);
    return decode(parts[1]);
  } catch {
    throw new Error("Token header and payload must be UTF-8 JSON objects");
  }
}
const values = (v: unknown): string[] =>
  typeof v === "string"
    ? [v]
    : Array.isArray(v)
      ? v.filter((x): x is string => typeof x === "string")
      : [];
export function evaluateMCPToken(
  payload: Record<string, unknown>,
  issuer: MCPProxyIssuerDocument,
  tools: string[],
  audiences: string[],
  permissionClaim = "",
  now = Date.now() / 1000,
) {
  let reason = "";
  if (payload.iss !== issuer.spec.issuer) reason = "Issuer does not match";
  else if (issuer.status?.trusted !== true)
    reason = "Issuer trust is not confirmed";
  else if (!audiences.length) reason = "No effective audience is available";
  else if (!values(payload.aud).some((a) => audiences.includes(a)))
    reason = "Audience does not match";
  else if (
    payload.exp !== undefined &&
    (typeof payload.exp !== "number" ||
      !Number.isFinite(payload.exp) ||
      payload.exp <= now)
  )
    reason = "Token is expired or expiry is invalid";
  else if (
    payload.nbf !== undefined &&
    (typeof payload.nbf !== "number" ||
      !Number.isFinite(payload.nbf) ||
      payload.nbf > now)
  )
    reason = "Token is not valid yet";
  const permissionKeys = permissionClaim ? [permissionClaim] : ["scope", "scp"];
  const permissions = permissionKeys.flatMap((key) => {
    const value = Object.prototype.hasOwnProperty.call(payload, key)
      ? payload[key]
      : undefined;
    return typeof value === "string"
      ? value.split(/\s+/u).filter(Boolean)
      : values(value);
  });
  return tools.map((name) => {
    const rule = issuer.spec.tools?.find((t) => t.name === name);
    const missing = rule?.claims.find(
      (row) =>
        !row.values.some((v) =>
          (row.claim === "scope" || row.claim === "scp"
            ? permissions
            : values(
                Object.prototype.hasOwnProperty.call(payload, row.claim)
                  ? payload[row.claim]
                  : undefined,
              )
          ).includes(v),
        ),
    );
    return {
      name,
      matches: !reason && !missing,
      reason:
        reason ||
        (missing
          ? `Missing required ${missing.claim} claim`
          : rule?.claims.length
            ? "All claim requirements match"
            : "Open: any valid token from this issuer"),
    };
  });
}
