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
import { describe, expect, it } from "vitest";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import EvaluationSummaryCard, { type LevelSummary } from "./EvaluationSummaryCard";

const LEVELS: LevelSummary[] = [
  { level: "trace", evaluatorCount: 2, uniqueCount: 3, totalEvaluations: 6, skippedCount: 3 },
];

const renderCard = (unscored?: string[]) =>
  render(
    <ThemeProvider theme={createTheme()}>
      <EvaluationSummaryCard levels={LEVELS} averageScore={1} unscoredEvaluators={unscored} />
    </ThemeProvider>,
  );

describe("EvaluationSummaryCard", () => {
  it("warns that the average leaves out an evaluator with no scores, and where to look", () => {
    renderCard(["Accuracy"]);
    expect(screen.getByText("100.00%")).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent(
      "Accuracy produced no scores: every evaluation was skipped, so the average leaves it out.",
    );
    expect(screen.getByRole("alert")).toHaveTextContent("judge connection");
  });

  it("names several evaluators with no scores", () => {
    renderCard(["Accuracy", "Clarity"]);
    expect(screen.getByRole("alert")).toHaveTextContent("Accuracy, Clarity produced no scores");
    expect(screen.getByRole("alert")).toHaveTextContent("leaves them out");
  });

  it("says nothing when every evaluator scored", () => {
    renderCard([]);
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });
});
