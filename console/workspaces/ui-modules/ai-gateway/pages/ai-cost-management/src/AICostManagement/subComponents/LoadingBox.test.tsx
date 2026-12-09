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
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import { describe, expect, it } from "vitest";
import { LoadingBox } from "./LoadingBox";

const show = (ui: React.ReactElement) =>
  render(<ThemeProvider theme={createTheme()}>{ui}</ThemeProvider>);

const blocks = (container: HTMLElement) =>
  Array.from(container.querySelectorAll(".MuiSkeleton-root")) as HTMLElement[];

describe("LoadingBox", () => {
  it("is one named loading region and no spinner", () => {
    show(<LoadingBox label="Loading cost" height={120} />);
    expect(screen.getByRole("status", { name: "Loading cost" })).toBeInTheDocument();
    expect(screen.queryByRole("progressbar")).toBeNull();
  });

  it("is a grey block as tall as what it replaces", () => {
    const { container } = show(<LoadingBox label="Loading cost" height={120} />);
    expect(blocks(container)).toHaveLength(1);
    expect(blocks(container)[0]).toHaveStyle({ height: "120px" });
  });

  it("stacks several blocks in one region, announced once", () => {
    const { container } = show(<LoadingBox label="Loading cost" height={[104, 396]} />);
    expect(screen.getAllByRole("status")).toHaveLength(1);
    expect(blocks(container).map((b) => b.style.height)).toEqual(["104px", "396px"]);
  });
});
