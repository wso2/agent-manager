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
import type { LLMRoutingConfig } from "@agent-management-platform/types";
import { RoutingSummary } from "./RoutingSummary";

const rows = () =>
  screen
    .getAllByRole("row")
    .slice(1)
    .map((row) => within(row).getAllByRole("cell").map((c) => c.textContent));

describe("RoutingSummary", () => {
  it("lists a round-robin routing's targets with equal shares and no weights", () => {
    const routing: LLMRoutingConfig = {
      strategy: "roundRobin",
      targets: [
        { providerName: "openai-prov", model: "gpt-4o", weight: 5 },
        { providerName: "anthropic-prov", model: "claude-sonnet-4-5" },
      ],
    };
    render(
      <RoutingSummary
        routing={routing}
        providerName={(h) => (h === "openai-prov" ? "OpenAI Prov" : undefined)}
      />,
    );
    expect(screen.getByText("Round robin")).toBeInTheDocument();
    // No suspend duration set: the gateway's default applies.
    expect(screen.getByText(/skips one that fails for 30 seconds\./)).toBeInTheDocument();
    expect(screen.queryByRole("columnheader", { name: "Weight" })).not.toBeInTheDocument();
    // A provider without a display name shows its handle.
    expect(rows()).toEqual([
      ["OpenAI Prov", "gpt-4o", "50%"],
      ["anthropic-prov", "claude-sonnet-4-5", "50%"],
    ]);
  });

  it("shows each weighted target's weight and share", () => {
    render(
      <RoutingSummary
        routing={{
          strategy: "weighted",
          suspendDuration: 120,
          targets: [
            { providerName: "a", model: "m1", weight: 3 },
            { providerName: "b", model: "m2" },
          ],
        }}
      />,
    );
    expect(screen.getByText("Weighted")).toBeInTheDocument();
    expect(screen.getByText(/skips one that fails for 120 seconds\./)).toBeInTheDocument();
    expect(screen.getByRole("columnheader", { name: "Weight" })).toBeInTheDocument();
    expect(rows()).toEqual([
      ["a", "m1", "3", "75%"],
      ["b", "m2", "1", "25%"],
    ]);
  });

  it("does not mention skipping when failed models are never skipped", () => {
    render(
      <RoutingSummary
        routing={{ strategy: "roundRobin", suspendDuration: 0, targets: [{ providerName: "a", model: "m" }] }}
      />,
    );
    expect(screen.getByText(/across these models\.$/)).toBeInTheDocument();
    expect(screen.queryByText(/skips one/)).not.toBeInTheDocument();
  });
});
