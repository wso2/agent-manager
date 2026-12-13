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

import { render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import { SpanFilterChips } from "./SpanFilters";
import { NO_SPAN_FILTER, type SpanFilter } from "./spanTree";

describe("SpanFilterChips", () => {
  it("keeps the chips on screen while they leave, but takes no clicks on them", () => {
    const onChange = vi.fn();
    const chips = (value: SpanFilter) => (
      <ThemeProvider theme={createTheme()}>
        <SpanFilterChips value={value} onChange={onChange} onOpenChange={() => {}} />
      </ThemeProvider>
    );
    const { rerender } = render(chips({ status: "error", kinds: ["tool"] }));
    expect(screen.getByRole("button", { name: "Remove Status Errors" })).toBeEnabled();

    // Clear all: the chips the row still shows hold the old filter, so they must not act.
    rerender(chips(NO_SPAN_FILTER));
    for (const name of ["Remove Status Errors", "Remove Kind Tool", "Clear all"]) {
      expect(screen.getByRole("button", { name })).toBeDisabled();
    }
    expect(onChange).not.toHaveBeenCalled();
  });
});
