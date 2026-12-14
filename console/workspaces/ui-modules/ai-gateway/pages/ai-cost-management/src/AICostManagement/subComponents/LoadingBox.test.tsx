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

describe("LoadingBox", () => {
  it("is one named spinner", () => {
    show(<LoadingBox label="Loading cost" height={120} />);
    expect(screen.getByRole("progressbar", { name: "Loading cost" })).toBeInTheDocument();
  });

  it("is as tall as what it replaces, with the spinner centred", () => {
    show(<LoadingBox label="Loading cost" height={120} />);
    const box = screen.getByRole("progressbar").parentElement as HTMLElement;
    expect(box).toHaveStyle({ height: "120px", display: "flex", alignItems: "center", justifyContent: "center" });
  });

  it("takes the total height of several blocks, as one spinner", () => {
    show(<LoadingBox label="Loading cost" height={[104, 396]} />);
    expect(screen.getAllByRole("progressbar")).toHaveLength(1);
    // 104 + 396 and the 16px gap between the two blocks.
    expect(screen.getByRole("progressbar").parentElement).toHaveStyle({ height: "516px" });
  });
});
