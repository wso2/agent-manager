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
import { HostingCard } from "./Home";

describe("HostingCard", () => {
  it("is a radio that reports its selection", () => {
    const onSelect = vi.fn();
    render(
      <HostingCard
        title="Externally hosted agent"
        description="Connect an existing agent."
        variant="external"
        selected={false}
        onSelect={onSelect}
      />,
    );
    fireEvent.click(screen.getByRole("radio"));
    expect(onSelect).toHaveBeenCalledTimes(1);
    // The diagram: the agent and the control plane it connects to.
    expect(screen.getByText("Agent")).toBeInTheDocument();
    expect(screen.getByText("Control plane")).toBeInTheDocument();
  });

  it("can't be selected while its module isn't installed: choosing it explains instead", () => {
    const onSelect = vi.fn();
    const onLockedClick = vi.fn();
    render(
      <HostingCard
        title="Platform-hosted agent"
        description="Deploy and manage agents."
        variant="platform"
        selected={false}
        locked
        lockedLabel="Agent runtime module"
        onSelect={onSelect}
        onLockedClick={onLockedClick}
      />,
    );
    const radio = screen.getByRole("radio");
    expect(radio).toHaveAttribute("aria-checked", "false");
    expect(radio).toHaveAttribute("aria-haspopup", "dialog");
    fireEvent.click(radio);
    expect(onSelect).not.toHaveBeenCalled();
    expect(onLockedClick).toHaveBeenCalledTimes(1);
    expect(screen.getByText("Agent runtime module")).toBeInTheDocument();
  });

  it("shows a coming-soon card that can't be selected", () => {
    const onSelect = vi.fn();
    render(
      <HostingCard
        title="Platform-hosted MCP server"
        description="Run MCP servers on the platform."
        variant="platform"
        subject="mcp"
        selected={false}
        comingSoon
        onSelect={onSelect}
      />,
    );
    const radio = screen.getByRole("radio");
    expect(radio).toHaveAttribute("aria-disabled", "true");
    fireEvent.click(radio);
    expect(onSelect).not.toHaveBeenCalled();
    expect(screen.getByText("Coming soon")).toBeInTheDocument();
    expect(screen.getByText("MCP server")).toBeInTheDocument();
  });
});
