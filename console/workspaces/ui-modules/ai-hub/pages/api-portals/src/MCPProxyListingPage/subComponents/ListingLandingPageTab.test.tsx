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
import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { ListingLandingPageTab } from "./ListingLandingPageTab";

vi.mock("@agent-management-platform/views", () => ({
  MarkdownView: ({ content }: { content: string }) => <div>{content}</div>,
  StateNotice: ({
    title,
    description,
    actions,
  }: {
    title: string;
    description: string;
    actions?: React.ReactNode;
  }) => (
    <div>
      <p>{title}</p>
      <p>{description}</p>
      {actions}
    </div>
  ),
}));

/** The tab with its page held, as the listing page holds it. */
type EditableProps = { starter: string; itemNoun?: string; partNoun?: string };
function Editable({ starter, itemNoun, partNoun }: EditableProps) {
  const [value, setValue] = useState("");
  return (
    <ListingLandingPageTab
      value={value}
      onChange={setValue}
      onCreateFromDetails={() => setValue(starter)}
      disabled={false}
      itemNoun={itemNoun}
      partNoun={partNoun}
    />
  );
}

describe("ListingLandingPageTab", () => {
  it("starts empty, with one action that creates the page from the MCP server's details", () => {
    render(<Editable starter={"# Starter\n"} />);
    expect(screen.getByText("No landing page")).toBeInTheDocument();
    expect(screen.queryByLabelText("Landing page (Markdown)")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Create from MCP proxy details" }));
    const editor = screen.getByLabelText("Landing page (Markdown)");
    expect(editor).toHaveValue("# Starter\n");
    expect(editor).toHaveAttribute("placeholder", expect.stringContaining("what each tool is for"));
    // Editor and preview side by side, and a note that the page was generated.
    expect(screen.getByRole("region", { name: "Preview" })).toHaveTextContent("# Starter");
    expect(screen.getByText(/Copied from the MCP proxy details when created/)).toBeInTheDocument();
  });

  it("keeps the editor for a page that arrived later, once it is cleared", () => {
    const tab = (value: string) => (
      <ListingLandingPageTab value={value} onChange={vi.fn()} disabled={false} />
    );
    const { rerender } = render(tab(""));
    expect(screen.getByText("No landing page")).toBeInTheDocument();
    rerender(tab("# Theirs"));
    rerender(tab(""));
    expect(screen.getByLabelText("Landing page (Markdown)")).toBeInTheDocument();
  });

  it("keeps the editor once the page is cleared, and says a blank page isn't published", () => {
    render(<Editable starter="# Starter" />);
    fireEvent.click(screen.getByRole("button", { name: "Create from MCP proxy details" }));
    fireEvent.change(screen.getByLabelText("Landing page (Markdown)"), { target: { value: "# Mine" } });
    expect(screen.queryByText(/Copied from/)).not.toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Landing page (Markdown)"), { target: { value: "" } });
    expect(screen.getByLabelText("Landing page (Markdown)")).toBeInTheDocument();
    expect(screen.getByText("A blank landing page is not published.")).toBeInTheDocument();
  });

  it("speaks of the agent on an agent listing", () => {
    render(<Editable starter="# Agent" itemNoun="agent" partNoun="skill" />);
    fireEvent.click(screen.getByRole("button", { name: "Create from agent details" }));
    expect(screen.getByLabelText("Landing page (Markdown)")).toHaveAttribute(
      "placeholder",
      expect.stringContaining("what each skill is for"),
    );
    expect(screen.queryByText(/MCP/)).not.toBeInTheDocument();
  });

  it("shows the published page read only, or names the item when there is none", () => {
    const { unmount } = render(<ListingLandingPageTab value="# Live" disabled />);
    expect(screen.getByRole("region", { name: "Published page" })).toHaveTextContent("# Live");
    expect(screen.queryByLabelText("Landing page (Markdown)")).not.toBeInTheDocument();
    unmount();
    render(<ListingLandingPageTab value="" disabled itemNoun="agent" />);
    expect(screen.getByText("The AI Hub shows its default overview of the agent.")).toBeInTheDocument();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });
});
