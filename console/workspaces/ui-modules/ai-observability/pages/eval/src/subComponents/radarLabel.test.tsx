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
import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { RadarAxisTick, radarLabelLines } from "./radarLabel";

describe("radarLabelLines", () => {
  it("keeps a short label on one line", () => {
    expect(radarLabelLines("Latency")).toEqual(["Latency"]);
  });

  it("wraps a long label at a space", () => {
    expect(radarLabelLines("Length Compliance")).toEqual(["Length", "Compliance"]);
    expect(radarLabelLines("Tool Call Accuracy")).toEqual(["Tool Call", "Accuracy"]);
  });

  it("keeps a trailing status on its own line, shortening the name", () => {
    expect(radarLabelLines("Answer Relevancy (no scores)")).toEqual(["Answer Rele…", "(no scores)"]);
    expect(radarLabelLines("Latency (no scores)")).toEqual(["Latency", "(no scores)"]);
  });

  it("ends a second line that is still too long in an ellipsis", () => {
    expect(radarLabelLines("Answer Relevancy Against Retrieved Context")).toEqual([
      "Answer",
      "Relevancy Ag…",
    ]);
  });
});

describe("RadarAxisTick", () => {
  it("draws each line and keeps the full label as its title", () => {
    const { container } = render(
      <svg>
        <RadarAxisTick x={10} y={20} payload={{ value: "Length Compliance" }} fill="#555" />
      </svg>,
    );
    expect([...container.querySelectorAll("tspan")].map((t) => t.textContent)).toEqual(["Length", "Compliance"]);
    expect(container.querySelector("title")?.textContent).toBe("Length Compliance");
  });
});
