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
import { describe, expect, it, vi } from "vitest";
import { ResourceChoiceCard, type ResourceOption } from "./Home";

const option = (extra: Partial<ResourceOption> = {}): ResourceOption => ({
  kind: "agent",
  title: "Agent",
  description: "Build or register an agent.",
  icon: <svg />,
  accent: "primary",
  count: 6,
  ...extra,
});

const renderCard = (extra?: Partial<ResourceOption>, selected = false, onSelect = vi.fn()) =>
  render(<ResourceChoiceCard option={option(extra)} selected={selected} onSelect={onSelect} />);

describe("ResourceChoiceCard", () => {
  it("shows the title, a divider and the count", () => {
    renderCard();
    expect(screen.getByRole("heading", { name: "Agent" })).toBeInTheDocument();
    expect(screen.getByLabelText("6 in your organization")).toHaveTextContent("6");
    expect(document.querySelector(".MuiDivider-vertical")).not.toBeNull();
  });

  it("shows no divider or count when there are none", () => {
    renderCard({ count: 0 });
    expect(screen.queryByLabelText(/in your organization/)).not.toBeInTheDocument();
    expect(document.querySelector(".MuiDivider-vertical")).toBeNull();
  });

  it("shows a placeholder while the count loads", () => {
    renderCard({ count: undefined });
    expect(document.querySelector(".MuiSkeleton-root")).not.toBeNull();
    expect(document.querySelector(".MuiDivider-vertical")).toBeNull();
  });

  it("marks the suggested option", () => {
    renderCard({ suggested: true });
    expect(screen.getByText("Suggested")).toBeInTheDocument();
  });

  it("is a radio that reports its selection", () => {
    const onSelect = vi.fn();
    renderCard({}, true, onSelect);
    const radio = screen.getByRole("radio");
    expect(radio).toHaveAttribute("aria-checked", "true");
    fireEvent.click(radio);
    expect(onSelect).toHaveBeenCalledTimes(1);
  });
});
