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

const DEFAULT_PROXY_VERSION = "1.0.0";
export const SEMVER_PATTERN =
  /^\d+\.\d+\.\d+(?:-[0-9A-Za-z-.]+)?(?:\+[0-9A-Za-z-.]+)?$/;

/** "v1.2.0" → "1.2.0"; anything that is not a semantic version falls back to 1.0.0. */
export function proxyVersion(serverVersion?: unknown): string {
  const v = typeof serverVersion === "string" ? serverVersion.trim().replace(/^v/i, "") : "";
  return SEMVER_PATTERN.test(v) ? v : DEFAULT_PROXY_VERSION;
}

/** Lowercase letters, digits and single hyphens, as the API takes handles. */
export function toHandle(value: string): string {
  return value
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");
}

const SUFFIX_LENGTH = 5;
// The gateway artifact is named "<proxy>-<endpoint>-<environment UUID>", at most 100 characters.
const MAX_SERVER_NAME_LENGTH = 40;

/** Five random lowercase letters. */
export function randomNameSuffix(): string {
  const bytes = crypto.getRandomValues(new Uint8Array(SUFFIX_LENGTH));
  return Array.from(bytes, (b) => String.fromCharCode(97 + (b % 26))).join("");
}

/** The name a new proxy gets: "<MCP server name>-proxy-<suffix>"; empty without a server name. */
export function generatedProxyName(serverName: string, suffix: string): string {
  const base = serverName.trim().slice(0, MAX_SERVER_NAME_LENGTH).trim();
  return base && `${base}-proxy-${suffix}`;
}
