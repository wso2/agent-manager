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

import type { ShadowFindingSummary } from "@agent-management-platform/types";
import { providerLabel } from "../ShadowAIDiscovery/shadowUi";

/** The Unmanaged tab's filters. An empty value means "all". */
export interface UnmanagedFilters {
  search: string;
  /** A platform: the agents found on it. */
  foundOn: string;
  /** A connector's ID: the agents it found. */
  connection: string;
}

export const NO_UNMANAGED_FILTERS: UnmanagedFilters = { search: "", foundOn: "", connection: "" };

// The URL keys. foundOn is also what Shadow AI Discovery's "View agents" links set.
const PARAMS: Record<keyof UnmanagedFilters, string> = {
  search: "q",
  foundOn: "foundOn",
  connection: "connection",
};

export function filtersFromSearchParams(params: URLSearchParams): UnmanagedFilters {
  return {
    search: params.get(PARAMS.search) ?? "",
    foundOn: params.get(PARAMS.foundOn) ?? "",
    connection: params.get(PARAMS.connection) ?? "",
  };
}

/** The URL with these filters set, and the other parameters (such as the tab) kept. */
export function filtersToSearchParams(
  filters: UnmanagedFilters,
  current: URLSearchParams,
): URLSearchParams {
  const next = new URLSearchParams(current);
  (Object.keys(PARAMS) as (keyof UnmanagedFilters)[]).forEach((key) => {
    if (filters[key]) next.set(PARAMS[key], filters[key]);
    else next.delete(PARAMS[key]);
  });
  return next;
}

/** A filter choice: its value and what the menu shows. */
export interface FilterOption {
  value: string;
  label: string;
}

/** The platforms and connectors the agents were found by, each sorted by its label. */
export function filterOptions(findings: ShadowFindingSummary[]): {
  platforms: FilterOption[];
  connections: FilterOption[];
} {
  const platforms = new Map<string, string>();
  const connections = new Map<string, string>();
  for (const f of findings) {
    platforms.set(f.provider, providerLabel(f.provider));
    for (const s of f.foundBy) connections.set(s.connectionId, s.connectionName);
  }
  const sorted = (m: Map<string, string>) =>
    [...m]
      .map(([value, label]) => ({ value, label }))
      .sort((a, b) => a.label.localeCompare(b.label));
  return { platforms: sorted(platforms), connections: sorted(connections) };
}

/**
 * The agents to list: still found and not onboarded, and matching every filter. The search
 * looks in the name, the platform, where the agent lives and the connectors that found it.
 */
export function filterFindings(
  findings: ShadowFindingSummary[],
  filters: UnmanagedFilters,
): ShadowFindingSummary[] {
  const term = filters.search.trim().toLowerCase();
  return findings.filter((f) => {
    if (!f.present || f.onboarded) return false;
    const searchable = [
      f.displayName,
      providerLabel(f.provider),
      f.scope,
      ...f.foundBy.map((s) => s.connectionName),
    ];
    return (
      (!term || searchable.some((text) => text.toLowerCase().includes(term))) &&
      (!filters.foundOn || f.provider === filters.foundOn) &&
      (!filters.connection || f.foundBy.some((s) => s.connectionId === filters.connection))
    );
  });
}
