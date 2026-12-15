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

import { render, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import type { GroupedScoresResponse } from "@agent-management-platform/types";
import ScoreBreakdownCard from "./ScoreBreakdownCard";

const WINDOW = { start: "2026-12-01T00:00:00Z", end: "2026-12-02T00:00:00Z" };

const renderCard = (data: GroupedScoresResponse | undefined) =>
  render(
    <ThemeProvider theme={createTheme()}>
      <ScoreBreakdownCard level="llm" data={data} isLoading={false} />
    </ThemeProvider>,
  );

describe("ScoreBreakdownCard", () => {
  it("shows each label's mean, and a dash where an evaluator scored nothing", () => {
    renderCard({
      monitorId: "m-1",
      level: "llm",
      timeRange: WINDOW,
      groups: [
        {
          label: "gpt-4o",
          evaluators: [
            { evaluatorName: "Tone", mean: 0.8, count: 4, skippedCount: 0 },
            { evaluatorName: "Faith", mean: null, count: 2, skippedCount: 2 },
          ],
        },
      ],
    });
    const row = screen.getByText("gpt-4o").closest("tr") as HTMLElement;
    const cells = within(row).getAllByRole("cell");
    expect(screen.getAllByRole("columnheader").map((h) => h.textContent)).toEqual([
      "Model",
      "Faith",
      "Tone",
      "Count",
    ]);
    expect(cells[1]).toHaveTextContent("–");
    expect(cells[2]).toHaveTextContent("80.0%");
    expect(cells[3]).toHaveTextContent("4");
  });

  it("says when there is no span data yet", () => {
    renderCard({ monitorId: "m-1", level: "llm", timeRange: WINDOW, groups: [] });
    expect(screen.getByText("No llm span data")).toBeInTheDocument();
  });
});
