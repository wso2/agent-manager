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
import { MemoryRouter } from "react-router-dom";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import { PageLayout } from "@agent-management-platform/views";
import { describe, expect, it } from "vitest";
import {
  FitPageHeader,
  HEADER_ROW,
  LEFT_COLUMN,
  TITLE_COLUMN,
} from "./pageHeaderFit";

const LONG_NAME = "x".repeat(63);

const renderHeader = (fit = true) => {
  const page = (
    <PageLayout
      title={LONG_NAME}
      description={"y".repeat(1000)}
      actions={<button>Edit</button>}
    >
      <p>content</p>
    </PageLayout>
  );
  return render(
    <ThemeProvider theme={createTheme()}>
      <MemoryRouter>
        {fit ? <FitPageHeader>{page}</FitPageHeader> : page}
      </MemoryRouter>
    </ThemeProvider>,
  );
};

// jsdom lays nothing out and applies a style sheet's rules in order, ignoring specificity,
// so the rules are read from the style sheet, and the selectors checked against the real
// header. The layout itself is checked in a production build.
const compact = (css: string) => css.replace(/\s*>\s*/g, ">");
const rule = (selector: string) =>
  compact(
    [...document.querySelectorAll("style")]
      .map((s) => s.textContent ?? "")
      .join("\n"),
  )
    .split("}")
    .filter((r) => r.includes(compact(selector)))
    .join("}");

describe("FitPageHeader", () => {
  it("finds the header by its structure, not by class names a build may drop", () => {
    const { container } = renderHeader();
    const title = container.querySelector("h1")!;
    const column = title.parentElement!;
    expect(column.matches(TITLE_COLUMN)).toBe(true);
    expect(column.parentElement!.matches(LEFT_COLUMN)).toBe(true);
    expect(column.parentElement!.parentElement!.matches(HEADER_ROW)).toBe(true);
    // The actions sit in that row, outside the left column.
    const edit = screen.getByRole("button", { name: "Edit" });
    expect(column.parentElement!.parentElement!.contains(edit)).toBe(true);
    expect(column.parentElement!.contains(edit)).toBe(false);
    expect(rule(LEFT_COLUMN)).not.toContain("MuiPageTitle");
  });

  it("lets the header columns shrink, so a long name cannot push the actions away", () => {
    renderHeader();
    expect(rule(LEFT_COLUMN)).toContain("min-width:0");
    expect(rule(TITLE_COLUMN)).toContain("min-width:0");
  });

  it("wraps the title at any character instead of keeping it on one line", () => {
    renderHeader();
    const title = rule("h1>span>span:first-of-type");
    expect(title).toContain("white-space:normal");
    expect(title).toContain("overflow-wrap:anywhere");
    expect(title).toContain("max-width:none");
    expect(
      screen.getByText(LONG_NAME).matches("h1 > span > span:first-of-type"),
    ).toBe(true);
  });

  it("lets the chips drop below a title that leaves them no room", () => {
    renderHeader();
    expect(rule("h1>span{")).toContain("flex-wrap:wrap");
  });

  it("lets the actions drop below a narrow title instead of squeezing it", () => {
    renderHeader();
    expect(rule(HEADER_ROW)).toContain("flex-wrap:wrap");
  });

  it("keeps the actions in the page", () => {
    renderHeader();
    expect(screen.getByRole("button", { name: "Edit" })).toBeInTheDocument();
  });
});
