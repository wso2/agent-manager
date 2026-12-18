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

import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

const state = vi.hoisted(() => ({
  key: undefined as { data?: { token: string }; error?: unknown } | undefined,
  refetch: vi.fn(),
  enabled: [] as boolean[],
  observability: true as boolean | undefined,
}));

vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: {},
  useTrack: () => ({ track: vi.fn() }),
  isSpanKeyNoAnswer: (error: unknown) => (error as { status?: number } | null)?.status === 503,
  extractServerErrorMessage: (error: unknown) => (error as { message?: string } | null)?.message,
  useSpanKey: (_params: unknown, _body: unknown, enabled: boolean) => {
    state.enabled.push(enabled);
    return {
      data: state.key?.data,
      error: state.key?.error ?? null,
      isFetching: false,
      refetch: state.refetch,
    };
  },
}));

vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureAccess: () => true,
}));

vi.mock("@agent-management-platform/views", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  useIsUIModuleInstalled: () => state.observability,
}));

import { TokenGenerationStep } from "./TokenGenerationStep";

const step = () => (
  <TokenGenerationStep stepNumber={1} orgName="org" projName="proj" agentName="agent" environment="default" />
);

const lastEnabled = () => state.enabled[state.enabled.length - 1];

afterEach(() => {
  state.key = undefined;
  state.refetch.mockReset();
  state.enabled = [];
  state.observability = true;
  sessionStorage.clear();
});

describe("TokenGenerationStep", () => {
  it("asks for the span key on Generate and shows it", () => {
    const { rerender } = render(step());
    expect(lastEnabled()).toBe(false);

    fireEvent.click(screen.getByRole("button", { name: "Generate" }));
    expect(lastEnabled()).toBe(true);

    state.key = { data: { token: "signed-by-the-plane" } };
    rerender(step());
    expect(screen.getByText("signed-by-the-plane")).toBeInTheDocument();
    expect(screen.getByText(/Token generated successfully/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Try again" })).not.toBeInTheDocument();
  });

  it("says the data plane didn't answer and tries again", () => {
    state.key = { error: Object.assign(new Error("the observability data plane didn't answer"), { status: 503 }) };
    render(step());
    fireEvent.click(screen.getByRole("button", { name: "Generate" }));

    const noAnswer = /data plane didn't answer\. Check that observability-controller is running/;
    expect(screen.getByText(noAnswer)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(state.refetch).toHaveBeenCalledTimes(1);
  });

  it("shows the server's reason for another failure", () => {
    state.key = { error: Object.assign(new Error("too many span keys are waiting; try again"), { status: 429 }) };
    render(step());
    expect(screen.getByText("too many span keys are waiting; try again")).toBeInTheDocument();
    expect(screen.queryByText(/didn't answer/)).not.toBeInTheDocument();
  });

  it("offers no key while observability is off, and asks for none", () => {
    state.observability = false;
    render(
      <TokenGenerationStep stepNumber={1} orgName="org" projName="proj" agentName="agent" environment="default" autoGenerate />,
    );
    expect(screen.getByText(/Observability is off/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Generate" })).not.toBeInTheDocument();
    expect(state.enabled.every((e) => !e)).toBe(true);
  });

  it("asks for the key only once observability is known to be on", () => {
    state.observability = undefined;
    const { rerender } = render(step());
    fireEvent.click(screen.getByRole("button", { name: "Generate" }));
    expect(lastEnabled()).toBe(false);

    state.observability = true;
    rerender(step());
    expect(lastEnabled()).toBe(true);
  });
});
