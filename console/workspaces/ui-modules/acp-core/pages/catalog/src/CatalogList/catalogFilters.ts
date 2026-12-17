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

import type { CatalogItem } from "@agent-management-platform/types";

// The Catalog's search and filters. They run in the browser over every item, as the
// other core lists do, and live in the URL so a filtered list can be shared.

/** The created-by filter's value for items whose creator is not known. */
export const UNKNOWN_CREATOR = "unknown";

export interface CatalogFilters {
  search: string;
  /** A project's handle; empty for every project. */
  project: string;
  /** A creator's subject, UNKNOWN_CREATOR, or empty for anyone. */
  createdBy: string;
  /** A `key:value` label; empty for any. */
  label: string;
}

export const NO_FILTERS: CatalogFilters = { search: "", project: "", createdBy: "", label: "" };

const PARAMS: Record<keyof CatalogFilters, string> = {
  search: "q",
  project: "project",
  createdBy: "createdBy",
  label: "label",
};

export function filtersFromSearchParams(params: URLSearchParams): CatalogFilters {
  return {
    search: params.get(PARAMS.search) ?? "",
    project: params.get(PARAMS.project) ?? "",
    createdBy: params.get(PARAMS.createdBy) ?? "",
    label: params.get(PARAMS.label) ?? "",
  };
}

/** The search params with the filters written in; other params (such as the tab) stay. */
export function filtersToSearchParams(
  filters: CatalogFilters,
  current: URLSearchParams,
): URLSearchParams {
  const next = new URLSearchParams(current);
  (Object.keys(PARAMS) as (keyof CatalogFilters)[]).forEach((key) => {
    if (filters[key]) next.set(PARAMS[key], filters[key]);
    else next.delete(PARAMS[key]);
  });
  return next;
}

export function isFiltered(filters: CatalogFilters): boolean {
  return Object.values(filters).some(Boolean);
}

/** The name to show for an item's creator, or undefined when it is not known. */
export function creatorName(item: CatalogItem): string | undefined {
  return item.createdBy ? (item.createdBy.displayName ?? item.createdBy.id) : undefined;
}

const labelKey = (key: string, value: string) => `${key}:${value}`;

export function filterItems(items: CatalogItem[], filters: CatalogFilters): CatalogItem[] {
  const term = filters.search.trim().toLowerCase();
  return items.filter((item) => {
    if (filters.project && item.project.name !== filters.project) return false;
    if (filters.createdBy) {
      const creator = item.createdBy?.id ?? UNKNOWN_CREATOR;
      if (creator !== filters.createdBy) return false;
    }
    if (filters.label) {
      const labels = Object.entries(item.labels ?? {}).map(([k, v]) => labelKey(k, v));
      if (!labels.includes(filters.label)) return false;
    }
    if (!term) return true;
    return [item.displayName, item.name, item.description ?? "", item.project.displayName]
      .some((text) => text.toLowerCase().includes(term));
  });
}

export interface FilterOption {
  value: string;
  label: string;
}

export interface CatalogFilterOptions {
  projects: FilterOption[];
  creators: FilterOption[];
  labels: FilterOption[];
}

const byLabel = (a: FilterOption, b: FilterOption) => a.label.localeCompare(b.label);

/** The choices each filter offers: the values the items have, sorted by name. */
export function buildFilterOptions(items: CatalogItem[]): CatalogFilterOptions {
  const projects = new Map<string, string>();
  const creators = new Map<string, string>();
  const labels = new Set<string>();
  let unknownCreator = false;
  items.forEach((item) => {
    projects.set(item.project.name, item.project.displayName || item.project.name);
    if (item.createdBy) creators.set(item.createdBy.id, creatorName(item) ?? item.createdBy.id);
    else unknownCreator = true;
    Object.entries(item.labels ?? {}).forEach(([k, v]) => labels.add(labelKey(k, v)));
  });
  const toOptions = (m: Map<string, string>) =>
    [...m].map(([value, label]) => ({ value, label })).sort(byLabel);
  return {
    projects: toOptions(projects),
    creators: [
      ...toOptions(creators),
      ...(unknownCreator ? [{ value: UNKNOWN_CREATOR, label: "Unknown" }] : []),
    ],
    labels: [...labels].sort().map((l) => ({ value: l, label: l })),
  };
}

/** The filters the Filters panel sets; search has its own box. */
export type PanelFilterKey = "project" | "createdBy" | "label";

export const PANEL_FILTER_KEYS: PanelFilterKey[] = ["project", "createdBy", "label"];

export type PanelFilters = Pick<CatalogFilters, PanelFilterKey>;

export const PANEL_FILTER_NAMES: Record<PanelFilterKey, string> = {
  project: "Project",
  createdBy: "Created by",
  label: "Label",
};

/** Each field's first choice, which clears it. */
export const ALL_LABELS: Record<PanelFilterKey, string> = {
  project: "All projects",
  createdBy: "Anyone",
  label: "Any label",
};

const OPTIONS_OF: Record<PanelFilterKey, keyof CatalogFilterOptions> = {
  project: "projects",
  createdBy: "creators",
  label: "labels",
};

/** The choices a panel field offers. */
export function optionsFor(options: CatalogFilterOptions, key: PanelFilterKey): FilterOption[] {
  return options[OPTIONS_OF[key]];
}

export function panelFiltersOf(filters: CatalogFilters): PanelFilters {
  return { project: filters.project, createdBy: filters.createdBy, label: filters.label };
}

/** An applied panel filter, shown as a chip under the search. */
export interface FilterChip {
  key: PanelFilterKey;
  name: string;
  value: string;
}

export function filterChips(filters: CatalogFilters, options: CatalogFilterOptions): FilterChip[] {
  return PANEL_FILTER_KEYS.filter((key) => filters[key]).map((key) => ({
    key,
    name: PANEL_FILTER_NAMES[key],
    // A value no item has any more (from an old link) still shows, as its raw value.
    value: optionsFor(options, key).find((o) => o.value === filters[key])?.label ?? filters[key],
  }));
}
