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

import { useState } from "react";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { CatalogLLMProviderEntry, LLMRoutingConfig } from "@agent-management-platform/types";

const state = vi.hoisted(() => ({
  // Models each provider serves, by provider handle.
  models: {} as Record<string, string[]>,
  // The provider handle each details query was last given.
  queried: [] as (string | undefined)[],
}));

vi.mock("@agent-management-platform/api-client", () => ({
  useGetLLMProvider: ({ providerId }: { providerId?: string }) => {
    state.queried.push(providerId);
    const models = providerId ? state.models[providerId] : undefined;
    // A model two of the provider's upstreams serve is suggested once.
    const modelProviders = models && [
      { models: models.map((id) => ({ id })) },
      { models: [{ id: models[0] }] },
    ];
    return { data: modelProviders ? { modelProviders } : undefined };
  },
}));

import { RoutingSection } from "./RoutingSection";

const provider = (handle: string, name: string, template: string): CatalogLLMProviderEntry =>
  ({ uuid: `uuid-${handle}`, handle, name, template }) as CatalogLLMProviderEntry;

const openai = provider("openai-prov", "OpenAI Prov", "openai");
const anthropic = provider("anthropic-prov", "Anthropic Prov", "anthropic");
const azure = provider("azure-prov", "Azure Prov", "azure-openai");

const templateNames = (t?: string) => ({ openai: "OpenAI", anthropic: "Anthropic" })[t ?? ""];

function Harness({
  initial,
  primary = openai,
  onChange,
  disabled,
}: {
  initial: LLMRoutingConfig | null;
  primary?: CatalogLLMProviderEntry;
  onChange: (v: LLMRoutingConfig | null) => void;
  disabled?: boolean;
}) {
  const [value, setValue] = useState(initial);
  return (
    <RoutingSection
      orgId="o"
      primary={primary}
      candidates={[openai, anthropic, azure]}
      templateNames={templateNames}
      value={value}
      disabled={disabled}
      onChange={(next) => {
        onChange(next);
        setValue(next);
      }}
    />
  );
}

const toggle = () => screen.getByRole("checkbox", { name: "Route requests across multiple providers" });
const last = (fn: ReturnType<typeof vi.fn>) => fn.mock.calls[fn.mock.calls.length - 1][0];

const twoTargets = (over: Partial<LLMRoutingConfig> = {}): LLMRoutingConfig => ({
  strategy: "weighted",
  suspendDuration: 30,
  targets: [
    { providerName: "openai-prov", model: "gpt-4o", weight: 3 },
    { providerName: "anthropic-prov", model: "claude-sonnet-4-5", weight: 1 },
  ],
  ...over,
});

beforeEach(() => {
  state.models = {
    "openai-prov": ["gpt-4o", "gpt-4o-mini"],
    "anthropic-prov": ["claude-sonnet-4-5"],
  };
  state.queried = [];
});

describe("RoutingSection", { timeout: 30000 }, () => {
  it("is off by default and starts with one round-robin target on the primary", () => {
    const onChange = vi.fn();
    render(<Harness initial={null} onChange={onChange} />);
    expect(toggle()).not.toBeChecked();
    expect(screen.queryByRole("button", { name: "Add target" })).not.toBeInTheDocument();

    fireEvent.click(toggle());
    expect(onChange).toHaveBeenCalledWith({
      strategy: "roundRobin",
      suspendDuration: 30,
      targets: [{ providerName: "openai-prov", model: "", weight: 1 }],
    });
    expect(screen.getByRole("button", { name: "Round robin" })).toHaveAttribute("aria-pressed", "true");
    // One target: it cannot be removed, and it takes every request.
    expect(screen.getByRole("button", { name: "Remove target 1" })).toBeDisabled();
    expect(screen.getByText("100%")).toBeInTheDocument();
    // Its model is still to choose, so the routing cannot be saved yet.
    expect(screen.getByRole("alert")).toHaveTextContent("Enter a model for every target.");
  });

  it("turns routing off", () => {
    const onChange = vi.fn();
    render(<Harness initial={twoTargets()} onChange={onChange} />);
    fireEvent.click(toggle());
    expect(onChange).toHaveBeenLastCalledWith(null);
    expect(screen.queryByRole("group", { name: "Routing strategy" })).not.toBeInTheDocument();
  });

  it("explains why a provider that is not OpenAI-compatible cannot lead a routing", () => {
    render(<Harness initial={null} primary={anthropic} onChange={vi.fn()} />);
    expect(toggle()).toBeDisabled();
    expect(screen.getByText(/routing needs an OpenAI-compatible primary provider/))
      .toBeInTheDocument();
  });

  it("does not suggest a provider routing cannot use as a target", () => {
    render(<Harness initial={null} primary={azure} onChange={vi.fn()} />);
    expect(screen.getByText(/Routing does not support this provider/)).toBeInTheDocument();
    expect(screen.queryByText(/add this provider as a target/)).not.toBeInTheDocument();
  });

  it("lets such a primary turn an existing routing off", () => {
    const onChange = vi.fn();
    render(<Harness initial={twoTargets()} primary={anthropic} onChange={onChange} />);
    expect(toggle()).toBeEnabled();
    fireEvent.click(toggle());
    expect(onChange).toHaveBeenLastCalledWith(null);
  });

  it("shows each weighted target's weight and share, and drops weights for round robin", () => {
    const onChange = vi.fn();
    render(<Harness initial={twoTargets()} onChange={onChange} />);
    expect(screen.getByLabelText("Target 1 weight")).toHaveValue(3);
    expect(screen.getByText("75%")).toBeInTheDocument();
    expect(screen.getByText("25%")).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("Target 2 weight"), { target: { value: "3" } });
    expect(last(onChange).targets[1]).toEqual({
      providerName: "anthropic-prov",
      model: "claude-sonnet-4-5",
      weight: 3,
    });
    expect(screen.getAllByText("50%")).toHaveLength(2);

    fireEvent.change(screen.getByLabelText("Target 2 weight"), { target: { value: "" } });
    expect(last(onChange).targets[1].weight).toBeUndefined();

    fireEvent.click(screen.getByRole("button", { name: "Round robin" }));
    expect(last(onChange).strategy).toBe("roundRobin");
    expect(screen.queryByLabelText("Target 1 weight")).not.toBeInTheDocument();
  });

  it("keeps the strategy when the selected one is clicked again", () => {
    const onChange = vi.fn();
    render(<Harness initial={twoTargets()} onChange={onChange} />);
    fireEvent.click(screen.getByRole("button", { name: "Weighted" }));
    expect(onChange).not.toHaveBeenCalled();
  });

  it("warns about a weight out of range", () => {
    render(<Harness initial={twoTargets()} onChange={vi.fn()} />);
    fireEvent.change(screen.getByLabelText("Target 1 weight"), { target: { value: "0" } });
    expect(screen.getByRole("alert")).toHaveTextContent("Every weight must be a whole number from 1 to 1000.");
  });

  it("offers only providers a routing can target, named with their template", () => {
    const onChange = vi.fn();
    render(<Harness initial={twoTargets()} onChange={onChange} />);
    fireEvent.mouseDown(screen.getByRole("combobox", { name: "Target 1 provider" }));
    const options = within(screen.getByRole("listbox")).getAllByRole("option");
    expect(options.map((o) => o.textContent)).toEqual([
      "OpenAI Prov (OpenAI)",
      "Anthropic Prov (Anthropic)",
    ]);

    // Another provider serves other models: the model is left to choose.
    fireEvent.click(screen.getByRole("option", { name: "Anthropic Prov (Anthropic)" }));
    expect(last(onChange).targets[0]).toEqual({
      providerName: "anthropic-prov",
      model: "",
      weight: 3,
    });
    expect(screen.getByRole("alert")).toHaveTextContent("Enter a model for every target.");
  });

  it("suggests the provider's models once each and takes one typed in", () => {
    const onChange = vi.fn();
    render(<Harness initial={twoTargets()} onChange={onChange} />);
    expect(state.queried).toEqual(expect.arrayContaining(["openai-prov", "anthropic-prov"]));

    // The first target's model field, labelled by its "Model" form label.
    const [model] = screen.getAllByRole("combobox", { name: "Model" });
    expect(model).toHaveValue("gpt-4o");
    fireEvent.change(model, { target: { value: "gpt" } });
    expect(last(onChange).targets[0].model).toBe("gpt");
    const options = within(screen.getByRole("listbox")).getAllByRole("option");
    expect(options.map((o) => o.textContent)).toEqual(["gpt-4o", "gpt-4o-mini"]);
    fireEvent.click(screen.getByRole("option", { name: "gpt-4o-mini" }));
    expect(last(onChange).targets[0].model).toBe("gpt-4o-mini");

    fireEvent.change(model, { target: { value: "my-fine-tune" } });
    expect(last(onChange).targets[0].model).toBe("my-fine-tune");
  });

  it("warns when a provider's model is listed twice", () => {
    render(
      <Harness
        initial={twoTargets({
          targets: [
            { providerName: "openai-prov", model: "gpt-4o", weight: 1 },
            { providerName: "openai-prov", model: "gpt-4o", weight: 1 },
          ],
        })}
        onChange={vi.fn()}
      />,
    );
    expect(screen.getByRole("alert")).toHaveTextContent("Model gpt-4o of openai-prov is listed twice.");
  });

  it("adds a target on the primary and removes one", () => {
    const onChange = vi.fn();
    render(<Harness initial={twoTargets()} onChange={onChange} />);
    fireEvent.click(screen.getByRole("button", { name: "Add target" }));
    expect(last(onChange).targets).toEqual([
      { providerName: "openai-prov", model: "gpt-4o", weight: 3 },
      { providerName: "anthropic-prov", model: "claude-sonnet-4-5", weight: 1 },
      { providerName: "openai-prov", model: "", weight: 1 },
    ]);
    expect(screen.getByRole("combobox", { name: "Target 3 provider" })).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Remove target 1" }));
    expect(last(onChange).targets).toEqual([
      { providerName: "anthropic-prov", model: "claude-sonnet-4-5", weight: 1 },
      { providerName: "openai-prov", model: "", weight: 1 },
    ]);
    expect(screen.queryByRole("combobox", { name: "Target 3 provider" })).not.toBeInTheDocument();
  });

  it("stops adding targets at the most a routing takes", () => {
    const targets = Array.from({ length: 20 }, (_, i) => ({
      providerName: "openai-prov",
      model: `m${i}`,
      weight: 1,
    }));
    render(<Harness initial={{ strategy: "roundRobin", targets }} onChange={vi.fn()} />);
    expect(screen.getByRole("button", { name: "Add target" })).toBeDisabled();
  });

  it("sets how long a failed model is skipped", () => {
    const onChange = vi.fn();
    render(<Harness initial={twoTargets()} onChange={onChange} />);
    const suspend = screen.getByLabelText("Skip a failed model for (seconds)");
    expect(suspend).toHaveValue(30);

    fireEvent.change(suspend, { target: { value: "0" } });
    expect(last(onChange).suspendDuration).toBe(0);

    fireEvent.change(suspend, { target: { value: "" } });
    expect(last(onChange).suspendDuration).toBeUndefined();
    expect(suspend).toHaveValue(null);

    fireEvent.change(suspend, { target: { value: "90000" } });
    expect(screen.getByRole("alert")).toHaveTextContent(
      "Suspend duration must be between 0 and 86400 seconds.",
    );
  });

  it("locks every control while disabled", () => {
    render(<Harness initial={twoTargets()} onChange={vi.fn()} disabled />);
    expect(toggle()).toBeDisabled();
    expect(screen.getByRole("button", { name: "Weighted" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Add target" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Remove target 2" })).toBeDisabled();
    expect(screen.getByLabelText("Target 1 weight")).toBeDisabled();
    expect(screen.getByLabelText("Skip a failed model for (seconds)")).toBeDisabled();
  });
});
