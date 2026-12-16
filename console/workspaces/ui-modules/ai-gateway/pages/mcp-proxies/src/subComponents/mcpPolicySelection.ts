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
  normalizePolicyVersionToMajor,
  type MCPPoliciesCatalogResponse,
} from "@agent-management-platform/api-client";
import type { MCPProxyPolicy } from "@agent-management-platform/types";
import type { PolicySelection } from "@agent-management-platform/shared-component";

/**
 * Applies an add or edit from the picker. An edit carries the exact version the
 * row was saved under, and an add the exact catalog version. The saved entry
 * with that exact name and version is replaced in place. Failing that, the one
 * entry saved under that name and major is (stored entries may hold a full
 * version such as "v1.0.2"). A replaced entry keeps its stored version, so
 * successive edits keep targeting that row only and two rows sharing a major
 * never collapse into one. When none matches, or several share the major and
 * none matches exactly, the policy is appended under its major (e.g. "v1"),
 * the version the proxy stores, rather than overwriting a row it may not
 * belong to.
 */
export function applyPolicySelection(
  policies: MCPProxyPolicy[],
  selection: PolicySelection,
): MCPProxyPolicy[] {
  const major = normalizePolicyVersionToMajor(selection.version);
  let index = policies.findIndex(
    (policy) =>
      policy.name === selection.name && policy.version === selection.version,
  );
  if (index < 0) {
    const sameMajor = policies.flatMap((policy, i) =>
      policy.name === selection.name &&
      normalizePolicyVersionToMajor(policy.version) === major
        ? [i]
        : [],
    );
    if (sameMajor.length === 1) index = sameMajor[0];
  }
  const next: MCPProxyPolicy = {
    name: selection.name,
    version: index < 0 ? major : policies[index].version,
    displayName: selection.displayName,
    params: selection.settings,
  };
  if (index < 0) return [...policies, next];
  const result = [...policies];
  result[index] = next;
  return result;
}

export interface RequiredMCPPolicy {
  /** Version to store on the proxy policy. */
  version: string;
  displayName?: string;
}

/**
 * Finds the policy a tab needs (mcp-rewrite, mcp-acl-list) in the catalog.
 * Normally it must be installed on the gateway. While availability is unknown
 * (no gateway has reported yet) installation is not checked: the catalog entry
 * of that name is used whatever its status, else the version already saved on
 * the proxy. Returns undefined when saving must stay disabled.
 */
export function resolveRequiredMCPPolicy(
  catalog: MCPPoliciesCatalogResponse | undefined,
  name: string,
  saved: MCPProxyPolicy[] | undefined,
): RequiredMCPPolicy | undefined {
  const entries = (catalog?.data ?? []).filter((p) => p.name === name);
  const availabilityKnown = catalog?.availabilityKnown ?? true;
  const found = availabilityKnown
    ? entries.find((p) => p.status === "installed")
    : (entries.find((p) => p.status === "installed") ?? entries[0]);
  if (found) {
    return { version: found.savedVersion, displayName: found.displayName };
  }
  if (!catalog || availabilityKnown) return undefined;
  const existing = (saved ?? []).find((p) => p.name === name);
  return existing
    ? {
        version: normalizePolicyVersionToMajor(existing.version),
        displayName: existing.displayName,
      }
    : undefined;
}
