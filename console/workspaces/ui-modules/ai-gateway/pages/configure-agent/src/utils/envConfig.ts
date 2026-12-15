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

import type { EnvVarKey } from "@agent-management-platform/shared-component";
import { INPUT_LIMITS } from "@agent-management-platform/types";

// The key list itself now lives in shared-component alongside resolveMCPEnvVarSpec,
// which decides which of these keys a given endpoint's security actually needs.
// Re-exported here so the LLM-provider and MCP pages keep their existing imports.
export {
  ENV_VAR_KEYS,
  type EnvVarKey,
} from "@agent-management-platform/shared-component";

export function generateEnvVarNames(prefix: string): Record<EnvVarKey, string> {
  let sanitized = prefix.replace(/[^A-Za-z0-9_]/g, "_").toUpperCase();
  if (sanitized.length > 0 && sanitized[0] >= "0" && sanitized[0] <= "9") {
    sanitized = "_" + sanitized;
  }
  return {
    url: sanitized ? `${sanitized}_URL` : "URL",
    apikey: sanitized ? `${sanitized}_API_KEY` : "API_KEY",
  };
}

const SUFFIX_LETTERS = "abcdefghijklmnopqrstuvwxyz";

/** Four random lowercase letters, the tail of a generated configuration name. */
export function randomNameSuffix(random: () => number = Math.random): string {
  let suffix = "";
  for (let i = 0; i < 4; i++) {
    suffix += SUFFIX_LETTERS[Math.floor(random() * SUFFIX_LETTERS.length)];
  }
  return suffix;
}

/**
 * A configuration name for a provider or MCP server: its name as a handle, then
 * a random four-letter suffix, e.g. "openai-kxqe". A suffix the agent already
 * uses is drawn again. The name never exceeds INPUT_LIMITS.NAME.
 */
export function generateConfigName(
  identifier: string,
  fallback: string,
  suffix: string,
  existingNames: string[],
): string {
  // Trimmed so the name with its "-xxxx" suffix fits the name field's limit: the
  // field is read-only until unlocked, so an over-long name could not be fixed.
  const base =
    (identifier || fallback)
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, "-")
      .slice(0, INPUT_LIMITS.NAME - 5)
      .replace(/^-+|-+$/g, "") || fallback;
  let name = `${base}-${suffix}`;
  while (existingNames.includes(name)) {
    name = `${base}-${randomNameSuffix()}`;
  }
  return name;
}
