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
import { beforeEach, describe, expect, it, vi } from "vitest";

const hoisted = vi.hoisted(() => ({ copy: vi.fn(), track: vi.fn() }));

vi.mock("../utils/clipboard", () => ({ copyToClipboard: hoisted.copy }));
vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: { CopySnippet: "copy-snippet" },
  useTrack: () => ({ track: hoisted.track }),
}));

import { CommandBlock } from "./CommandBlock";

beforeEach(() => {
  vi.clearAllMocks();
  hoisted.copy.mockResolvedValue(true);
});

describe("CommandBlock", () => {
  it("shows the command under its language, and copies it", async () => {
    render(<CommandBlock display="docker compose up" copyLabel="start command" />);
    expect(screen.getByText("bash")).toBeInTheDocument();
    expect(screen.getByText("docker compose up")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Copy start command" }));

    expect(hoisted.copy).toHaveBeenCalledWith("docker compose up");
    expect(await screen.findByText("Copied")).toBeInTheDocument();
  });

  it("hides the Copy button when asked, still showing the command", () => {
    render(
      <CommandBlock display="scan --id <scan-id>" copyLabel="scan command" showCopyButton={false} />,
    );
    expect(screen.getByText("scan --id <scan-id>")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Copy scan command" })).not.toBeInTheDocument();
  });

  it("copies the real value while showing a placeholder", () => {
    render(
      <CommandBlock
        display="TOKEN=<your-token>"
        copyValue="TOKEN=secret"
        copyLabel="configure command"
      />,
    );
    expect(screen.queryByText(/secret/)).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Copy configure command" }));

    expect(hoisted.copy).toHaveBeenCalledWith("TOKEN=secret");
  });

  it("does not claim a copy that failed, nor track it", async () => {
    hoisted.copy.mockResolvedValue(false);
    render(<CommandBlock display="ls" copyLabel="list" analyticsId="list" />);

    fireEvent.click(screen.getByRole("button", { name: "Copy list" }));

    await vi.waitFor(() => expect(hoisted.copy).toHaveBeenCalled());
    expect(screen.queryByText("Copied")).not.toBeInTheDocument();
    expect(hoisted.track).not.toHaveBeenCalled();
  });

  it("tracks a copy by its analytics label and language, never its contents", async () => {
    render(
      <CommandBlock display="ey.secret" copyLabel="API key" language="text" analyticsId="api-key" />,
    );
    expect(screen.getByText("text")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Copy API key" }));

    await vi.waitFor(() =>
      expect(hoisted.track).toHaveBeenCalledWith("copy-snippet", {
        snippet_type: "api-key",
        language: "text",
      }),
    );
  });

  it("tracks nothing without an analytics label", async () => {
    render(<CommandBlock display="ls" copyLabel="list" />);
    fireEvent.click(screen.getByRole("button", { name: "Copy list" }));
    expect(await screen.findByText("Copied")).toBeInTheDocument();
    expect(hoisted.track).not.toHaveBeenCalled();
  });
});
