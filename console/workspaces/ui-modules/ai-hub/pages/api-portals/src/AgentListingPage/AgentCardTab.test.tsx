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
import { describe, expect, it } from "vitest";
import { AgentCardTab } from "./AgentCardTab";

const card = {
  name: "Invoice triage",
  version: "v2.1.0",
  description: "Sorts invoices.",
  provider: { organization: "Acme" },
  capabilities: { streaming: true, pushNotifications: true },
  supportedInterfaces: [{ url: "https://gw/a2a/triage", protocolBinding: "JSONRPC" }],
  skills: [
    { id: "sort", name: "Sort invoices", description: "Sorts them", tags: ["finance", "ops"] },
    { id: "flag" },
  ],
};

describe("AgentCardTab", () => {
  it("previews what the AI Hub shows from the card", () => {
    render(<AgentCardTab card={card} source="draft" portalName="Partners" />);
    expect(
      screen.getByText(/The Agent Card the next Publish sends to Partners\./),
    ).toBeInTheDocument();
    expect(screen.getByText(/through the AI Gateway's URLs/)).toBeInTheDocument();
    expect(screen.getByText("Invoice triage")).toBeInTheDocument();
    // The version is shown once, with one "v".
    expect(screen.getByText("v2.1.0")).toBeInTheDocument();
    expect(screen.getByText("· by Acme")).toBeInTheDocument();
    expect(screen.getByText("Streaming")).toBeInTheDocument();
    expect(screen.getByText("Push notifications")).toBeInTheDocument();
    expect(screen.getByText("JSONRPC")).toBeInTheDocument();
    expect(screen.getByDisplayValue("https://gw/a2a/triage")).toBeInTheDocument();
    expect(screen.getByText("Sort invoices")).toBeInTheDocument();
    expect(screen.getByText("ops")).toBeInTheDocument();
    // A skill with no name goes by its id.
    expect(screen.getByText("flag")).toBeInTheDocument();
  });

  it("shows the card's JSON exactly as it is sent", () => {
    const { container } = render(<AgentCardTab card={card} source="draft" portalName="Partners" />);
    fireEvent.click(screen.getByRole("button", { name: "JSON" }));
    // Highlighted token by token: read the whole text.
    expect(container.textContent).toContain('"organization": "Acme"');
    expect(screen.queryByText("Sort invoices")).not.toBeInTheDocument();
    // Clicking the chosen view again keeps it.
    fireEvent.click(screen.getByRole("button", { name: "JSON" }));
    expect(container.textContent).toContain('"organization": "Acme"');
    fireEvent.click(screen.getByRole("button", { name: "Preview" }));
    expect(screen.getByText("Sort invoices")).toBeInTheDocument();
  });

  it("says what the published card is, and where a direct agent is reached", () => {
    render(<AgentCardTab card={{ name: "x" }} source="publication" portalName="Partners" direct />);
    expect(screen.getByText(/The Agent Card Partners has now\./)).toBeInTheDocument();
    expect(screen.getByText(/at its own URLs/)).toBeInTheDocument();
    expect(screen.getByText("The card lists no skills.")).toBeInTheDocument();
  });

  it("names a card with no name, and says when there is no card", () => {
    const { rerender } = render(
      <AgentCardTab card={{ skills: [] }} source="draft" portalName="Partners" />,
    );
    expect(screen.getByText("Unnamed agent")).toBeInTheDocument();
    rerender(<AgentCardTab card={null} source="draft" portalName="Partners" />);
    expect(screen.getByText(/No Agent Card yet/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "JSON" })).not.toBeInTheDocument();
  });
});
