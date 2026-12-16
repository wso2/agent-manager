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
import { catalogItem } from "../__test__/fixtures";
import {
  buildFilterOptions,
  filterChips,
  filterItems,
  filtersFromSearchParams,
  filtersToSearchParams,
  isFiltered,
  NO_FILTERS,
  UNKNOWN_CREATOR,
} from "./catalogFilters";

const bot = catalogItem();
const writer = catalogItem({
  name: "writer",
  displayName: "Writer",
  description: undefined,
  project: { name: "marketing", displayName: "Marketing" },
  labels: undefined,
  createdBy: undefined,
});
const items = [bot, writer];

describe("filterItems", () => {
  it("returns everything without filters", () => {
    expect(filterItems(items, NO_FILTERS)).toEqual(items);
  });

  it.each([
    ["display name, any case", "support"],
    ["handle", "writer"],
    ["description", "tickets"],
    ["project name", "MARKET"],
  ])("searches the %s", (_what, search) => {
    expect(filterItems(items, { ...NO_FILTERS, search })).toHaveLength(1);
  });

  it("filters by project, creator, unknown creator and label", () => {
    expect(filterItems(items, { ...NO_FILTERS, project: "marketing" })).toEqual([writer]);
    expect(filterItems(items, { ...NO_FILTERS, createdBy: "u1" })).toEqual([bot]);
    expect(filterItems(items, { ...NO_FILTERS, createdBy: UNKNOWN_CREATOR })).toEqual([writer]);
    expect(filterItems(items, { ...NO_FILTERS, label: "team:care" })).toEqual([bot]);
    expect(filterItems(items, { ...NO_FILTERS, label: "team:other" })).toEqual([]);
  });
});

describe("buildFilterOptions", () => {
  it("offers the values the items have, sorted, with Unknown for missing creators", () => {
    expect(buildFilterOptions(items)).toEqual({
      projects: [
        { value: "default", label: "Default" },
        { value: "marketing", label: "Marketing" },
      ],
      creators: [
        { value: "u1", label: "alice" },
        { value: UNKNOWN_CREATOR, label: "Unknown" },
      ],
      labels: [{ value: "team:care", label: "team:care" }],
    });
  });

  it("names a creator by subject when the name could not be found", () => {
    const anon = catalogItem({ createdBy: { id: "u9" } });
    expect(buildFilterOptions([anon]).creators).toEqual([{ value: "u9", label: "u9" }]);
  });
});

describe("the URL", () => {
  it("round-trips the filters and keeps other params", () => {
    const filters = { search: "bot", project: "p", createdBy: "u1", label: "a:b" };
    const params = filtersToSearchParams(filters, new URLSearchParams("tab=managed&q=old"));
    expect(params.get("tab")).toBe("managed");
    expect(filtersFromSearchParams(params)).toEqual(filters);
    expect(isFiltered(filters)).toBe(true);
  });

  it("drops cleared filters", () => {
    const params = filtersToSearchParams(NO_FILTERS, new URLSearchParams("q=x&project=p"));
    expect(params.toString()).toBe("");
    expect(isFiltered(filtersFromSearchParams(params))).toBe(false);
  });
});

describe("filterChips", () => {
  it("names each applied panel filter by its option's label", () => {
    const options = buildFilterOptions(items);
    expect(
      filterChips({ ...NO_FILTERS, search: "x", project: "marketing", createdBy: "u1" }, options),
    ).toEqual([
      { key: "project", name: "Project", value: "Marketing" },
      { key: "createdBy", name: "Created by", value: "alice" },
    ]);
  });

  it("shows a value no item has any more as it is", () => {
    expect(filterChips({ ...NO_FILTERS, label: "gone:x" }, buildFilterOptions(items))).toEqual([
      { key: "label", name: "Label", value: "gone:x" },
    ]);
  });
});
