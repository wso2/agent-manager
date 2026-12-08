/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied. See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

function parseHttpUrl(value: string | undefined): URL | null {
  const trimmed = value?.trim();
  if (!trimmed) return null;
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
      return null;
    }
    return parsed;
  } catch {
    return null;
  }
}

/**
 * Returns true when the input parses as an http or https URL.
 */
export function isValidHttpUrl(value: string | undefined): boolean {
  return parseHttpUrl(value) !== null;
}

/**
 * Returns true when both inputs parse as http/https URLs sharing the same
 * origin (scheme + hostname + default-port-normalized port).
 * Returns false if either URL is empty, invalid, or uses a non-http(s) scheme.
 */
export function hasSameOrigin(
  a: string | undefined,
  b: string | undefined,
): boolean {
  const urlA = parseHttpUrl(a);
  const urlB = parseHttpUrl(b);
  if (!urlA || !urlB) return false;
  return urlA.origin === urlB.origin;
}
