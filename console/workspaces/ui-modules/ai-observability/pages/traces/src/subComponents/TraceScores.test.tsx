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
import type { ScoreValue, TraceScoresResponse } from "@agent-management-platform/types";
import { TraceScores } from "./TraceScores";

const value = (extra: Partial<ScoreValue>): ScoreValue => ({
  evaluatorName: "Helpfulness",
  level: "trace",
  runId: "r-1",
  createdAt: "2026-11-01T12:00:00Z",
  ...extra,
});

const scores = (evaluators: ScoreValue[]): TraceScoresResponse => ({
  traceId: "t",
  monitors: [{ monitorId: "m-1", evaluators, spans: [] }],
});

const renderScores = (s?: TraceScoresResponse) =>
  render(
    <ThemeProvider theme={createTheme()}>
      <TraceScores scores={s} spanId={null} />
    </ThemeProvider>,
  );

describe("TraceScores", () => {
  it("shows a score as a percentage, with its explanation", () => {
    renderScores(scores([value({ score: 0.756, explanation: "Mostly helpful" })]));
    expect(screen.getByText("76%")).toBeInTheDocument();
    expect(screen.getByText("Mostly helpful")).toBeInTheDocument();
  });

  it("shows an explanation with HTML or a script tag as text", () => {
    const html = '<img src=x onerror="alert(1)"><script>alert(2)</script>';
    const { container } = renderScores(scores([value({ score: 0.5, explanation: html })]));
    expect(screen.getByText(html)).toBeInTheDocument();
    expect(container.querySelector("script")).toBeNull();
    expect(container.querySelector("img")).toBeNull();
  });

  it("shows a skipped score with its reason", () => {
    renderScores(scores([value({ skipReason: "no LLM span" })]));
    expect(screen.getByText("Skipped")).toBeInTheDocument();
    expect(screen.getByText("no LLM span")).toBeInTheDocument();
  });

  it("shows nothing when the trace has no scores", () => {
    const { container } = renderScores({ traceId: "t", monitors: [] });
    expect(container).toBeEmptyDOMElement();
  });
});
