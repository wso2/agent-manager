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

import { useState } from "react";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { ListFilterBar } from "./ListFilterBar";
import type { ListFilterField, ListFilterValues } from "./ListFiltersPanel";

// A chip is found by its title, "<name>: <value>", which shows on hover.
const FIELDS: ListFilterField[] = [
  {
    key: "project",
    name: "Project",
    allLabel: "All projects",
    options: [{ value: "marketing", label: "Marketing" }],
  },
  { key: "label", name: "Label", allLabel: "Any label", options: [] },
];

/** The bar over values kept in state, as a page keeps them in its URL. */
function Bar({
  initial = { project: "", label: "" },
  onClearAll = vi.fn(),
  counts = true,
}: {
  initial?: ListFilterValues;
  onClearAll?: () => void;
  counts?: boolean;
}) {
  const [values, setValues] = useState(initial);
  return (
    <ListFilterBar
      searchPlaceholder="Search"
      search=""
      onSearchChange={vi.fn()}
      fields={FIELDS}
      panelHeading="Ownership"
      values={values}
      onValuesChange={setValues}
      onClearAll={() => {
        onClearAll();
        setValues({ project: "", label: "" });
      }}
      shownCount={counts ? 1 : undefined}
      totalCount={counts ? 2 : undefined}
    />
  );
}

describe("ListFilterBar", () => {
  it("names each applied filter by its option's label, and a value no item has as it is", () => {
    render(<Bar initial={{ project: "marketing", label: "gone:x" }} />);
    expect(screen.getByTitle("Project: Marketing")).toBeInTheDocument();
    expect(screen.getByTitle("Label: gone:x")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Filters (2)" })).toBeInTheDocument();
    expect(screen.getByText("Showing 1 of 2 agents")).toBeInTheDocument();
  });

  it("applies the panel's fields under its heading only on Filter", () => {
    render(<Bar />);
    fireEvent.click(screen.getByRole("button", { name: "Filters" }));
    const panel = screen.getByRole("complementary", { name: "Filters" });
    expect(within(panel).getByRole("heading", { name: "Ownership" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Filters" })).toHaveAttribute(
      "aria-controls",
      panel.id,
    );
    fireEvent.mouseDown(within(panel).getAllByRole("combobox")[0]);
    fireEvent.click(screen.getByRole("option", { name: "Marketing" }));
    expect(screen.queryByTitle("Project: Marketing")).not.toBeInTheDocument();
    fireEvent.click(within(panel).getByRole("button", { name: "Filter" }));
    expect(screen.getByTitle("Project: Marketing")).toBeInTheDocument();
  });

  it("removes one filter with its ×, and all with Clear all", () => {
    const onClearAll = vi.fn();
    render(<Bar initial={{ project: "marketing", label: "a:b" }} onClearAll={onClearAll} />);
    fireEvent.click(screen.getByRole("button", { name: "Remove Project filter" }));
    expect(screen.queryByTitle("Project: Marketing")).not.toBeInTheDocument();
    expect(screen.getByTitle("Label: a:b")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Clear all" }));
    expect(onClearAll).toHaveBeenCalled();
    expect(screen.queryByRole("button", { name: "Clear all" })).not.toBeInTheDocument();
  });

  it("leaves out the count while there is none, such as while loading", () => {
    render(<Bar initial={{ project: "marketing", label: "" }} counts={false} />);
    expect(screen.getByRole("button", { name: "Clear all" })).toBeInTheDocument();
    expect(screen.queryByText(/Showing/)).not.toBeInTheDocument();
  });
});
