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

import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router-dom";
import type { ShadowFindingSummary } from "@agent-management-platform/types";

const hoisted = vi.hoisted(() => ({
  findings: [] as ShadowFindingSummary[],
  isLoading: false,
  error: null as unknown,
}));

vi.mock("@agent-management-platform/api-client", () => ({
  useUnmanagedShadowFindings: () => ({
    data: hoisted.findings,
    isLoading: hoisted.isLoading,
    error: hoisted.error,
  }),
  // The list shell reports searches and empty states.
  useTrack: () => ({ track: vi.fn() }),
  ConsoleAction: {},
}));

import { UnmanagedAgents } from "./UnmanagedAgents";

/** An agent OpenAI lists, found by one connector. */
const finding = (over: Partial<ShadowFindingSummary> = {}): ShadowFindingSummary => ({
  id: "f1",
  connectionId: "c1",
  connectionName: "OpenAI prod",
  provider: "openai",
  kind: "platform_agent",
  externalId: "agent_abc",
  displayName: "Support Bot",
  scope: "proj_1",
  state: "active",
  ownerHint: { email: "ana@example.com" },
  firstSeenAt: "2026-11-01T00:00:00Z",
  lastSeenAt: "2026-11-10T00:00:00Z",
  present: true,
  foundBy: [{ findingId: "f1", connectionId: "c1", connectionName: "OpenAI prod", present: true }],
  onboarded: false,
  ...over,
});

/** An agent in a repository, found by the source code scan's connector. */
const codeAgent = finding({
  id: "f2",
  connectionId: "c2",
  connectionName: "GitHub connector",
  provider: "github",
  kind: "code_agent",
  externalId: "acme/billing@agent.py",
  displayName: "Billing Agent",
  scope: "acme/billing",
  ownerHint: {},
  foundBy: [{ findingId: "f2", connectionId: "c2", connectionName: "GitHub connector", present: true }],
});

function ShowLocation() {
  const l = useLocation();
  return <div data-testid="location">{`${l.pathname}${l.search}`}</div>;
}

const renderTab = (path = "/org/acme/catalog?tab=unmanaged") =>
  render(
    <MemoryRouter
      initialEntries={[path]}
      future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
    >
      <UnmanagedAgents orgName="acme" />
      <ShowLocation />
    </MemoryRouter>,
  );

/** The names on the cards shown, in order. */
const cardNames = () =>
  [...document.querySelectorAll(".MuiCardActionArea-root h6")].map((h) => h.textContent);

beforeEach(() => {
  hoisted.findings = [];
  hoisted.isLoading = false;
  hoisted.error = null;
});

describe("UnmanagedAgents", () => {
  it("shows a card per agent still found and not onboarded", () => {
    hoisted.findings = [
      finding(),
      codeAgent,
      finding({ id: "f3", displayName: "Gone Bot", present: false }),
      finding({ id: "f4", displayName: "Managed Bot", onboarded: true }),
    ];
    renderTab();
    expect(cardNames()).toEqual(["Support Bot", "Billing Agent"]);
    expect(screen.getByText("OpenAI · proj_1")).toBeInTheDocument();
    expect(screen.getByText("Created by ana@example.com")).toBeInTheDocument();
    expect(screen.getByText("Creator not reported")).toBeInTheDocument();
    expect(screen.getByText("GitHub connector")).toBeInTheDocument();
  });

  it("opens the agent's page from its card", () => {
    hoisted.findings = [finding()];
    renderTab();
    fireEvent.click(screen.getByRole("button", { name: /Support Bot/ }));
    expect(screen.getByTestId("location")).toHaveTextContent("/org/acme/catalog/unmanaged/f1");
  });

  it("filters by the platform a View agents link sets, and clears it", () => {
    hoisted.findings = [finding(), codeAgent];
    renderTab("/org/acme/catalog?tab=unmanaged&foundOn=github");
    expect(cardNames()).toEqual(["Billing Agent"]);
    expect(screen.getByText("Showing 1 of 2 agents")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Clear all" }));
    expect(cardNames()).toEqual(["Support Bot", "Billing Agent"]);
    expect(screen.getByTestId("location")).toHaveTextContent("/org/acme/catalog?tab=unmanaged");
  });

  it("filters by connector from the Filters panel, as the Managed tab filters", () => {
    hoisted.findings = [finding(), codeAgent];
    renderTab();
    fireEvent.click(screen.getByRole("button", { name: "Filters" }));
    const panel = screen.getByRole("complementary", { name: "Filters" });
    expect(within(panel).getByRole("heading", { name: "Discovery" })).toBeInTheDocument();
    // Connector is the panel's second field, after Found on.
    fireEvent.mouseDown(within(panel).getAllByRole("combobox")[1]);
    fireEvent.click(screen.getByRole("option", { name: "GitHub connector" }));
    fireEvent.click(within(panel).getByRole("button", { name: "Filter" }));
    expect(cardNames()).toEqual(["Billing Agent"]);
    expect(screen.getByTitle("Connector: GitHub connector")).toBeInTheDocument();
    expect(screen.getByTestId("location")).toHaveTextContent("connection=c2");
  });

  it("searches the name, platform, location and connectors, and keeps the tab in the URL", () => {
    hoisted.findings = [finding(), codeAgent];
    renderTab();
    fireEvent.change(screen.getByPlaceholderText("Search unmanaged agents"), {
      target: { value: "acme/billing" },
    });
    expect(cardNames()).toEqual(["Billing Agent"]);
    expect(screen.getByTestId("location")).toHaveTextContent("tab=unmanaged");
    expect(screen.getByTestId("location")).toHaveTextContent("q=acme%2Fbilling");
  });

  it("says no agents match a filter that leaves none", () => {
    hoisted.findings = [finding()];
    renderTab("/org/acme/catalog?tab=unmanaged&connection=c9");
    expect(screen.getByText("No agents match")).toBeInTheDocument();
  });

  it("points to Shadow AI Discovery when there are no unmanaged agents", () => {
    hoisted.findings = [finding({ onboarded: true })];
    renderTab();
    expect(screen.getByText("No unmanaged agents")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Discover agents" })).toHaveAttribute(
      "href",
      "/org/acme/shadow-ai-discovery",
    );
  });
});
