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

import type { ReactNode } from "react";
import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { APIPortal, MCPProxyPublicationSummary } from "@agent-management-platform/types";
import { PortalsPublishCard, type PortalsPublishCardProps } from "./PortalsPublishCard";

const state = vi.hoisted(() => ({
  portals: [] as Partial<APIPortal>[],
  portalsLoading: false,
}));

vi.mock("@agent-management-platform/api-client", () => ({
  useListAPIPortals: () => ({
    data: { portals: state.portals },
    isLoading: state.portalsLoading,
    error: null,
  }),
}));
vi.mock("@agent-management-platform/views", () => ({
  StateNotice: ({ title, description }: { title: string; description: ReactNode }) => (
    <div>
      <p>{title}</p>
      <p>{description}</p>
    </div>
  ),
}));
vi.mock("@agent-management-platform/shared-component", () => ({
  formatRelativeTime: (at: string) => `at ${at}`,
  getErrorMessage: (err: unknown) => (err instanceof Error ? err.message : String(err)),
}));

const listing = (over: Partial<MCPProxyPublicationSummary> = {}): MCPProxyPublicationSummary => ({
  portalHandle: "alpha",
  portalName: "Alpha",
  state: "PUBLISHED",
  hasDraft: false,
  displayName: "Weather",
  version: "1.0.0",
  viewUrl: "https://portal.example/alpha",
  updatedAt: "2026-12-01",
  ...over,
});

function renderCard(over: Partial<PortalsPublishCardProps> = {}) {
  const props: PortalsPublishCardProps = {
    orgName: "acme",
    itemNoun: "agent",
    listings: [],
    listingsLoading: false,
    listingsError: null,
    canPublish: true,
    canReadPortals: true,
    onOpenListing: vi.fn(),
    ...over,
  };
  render(<PortalsPublishCard {...props} />);
  return props;
}

describe("PortalsPublishCard", () => {
  beforeEach(() => {
    state.portals = [
      { handle: "alpha", name: "Alpha", status: "active", description: "Where agents get published" },
      { handle: "beta", name: "Beta", status: "active" },
      { handle: "off", name: "Off", status: "failed" },
    ];
    state.portalsLoading = false;
  });

  it("names the item and counts the portals it is listed on", () => {
    renderCard({ listings: [listing()] });
    expect(screen.getByText("Publish to AI Hubs")).toBeInTheDocument();
    expect(screen.getByText(/Where developers can find this agent\./)).toBeInTheDocument();
    expect(screen.getByText("Published to 1 of 2 AI Hubs")).toBeInTheDocument();
    expect(screen.queryByText("Off")).not.toBeInTheDocument();
    // As the API Control Plane's card: description and status with its time; no version row.
    expect(screen.getByText("Where agents get published")).toBeInTheDocument();
    expect(screen.getByText("AI Hub")).toBeInTheDocument();
    expect(screen.getByText("at 2026-12-01")).toBeInTheDocument();
    expect(screen.queryByText("1.0.0")).not.toBeInTheDocument();
  });

  it("opens the listing page to publish (Configure & publish); no one-click Publish yet", () => {
    const onOpenListing = vi.fn();
    renderCard({ listings: [listing({ hasDraft: true })], onOpenListing });
    expect(screen.queryByText("Unpublished changes")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Publish" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /More publish options/ })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Configure & publish on Beta" }));
    expect(onOpenListing).toHaveBeenCalledWith("beta");
  });

  it("shows View listing without the publish permission", () => {
    const onOpenListing = vi.fn();
    renderCard({ canPublish: false, listings: [listing()], onOpenListing });
    expect(screen.getByRole("button", { name: "View listing on Beta" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "View listing on Alpha" }));
    expect(onOpenListing).toHaveBeenCalledWith("alpha");
  });

  it("filters with search whenever there are portals", () => {
    state.portals = [{ handle: "a", name: "Portal a", status: "active" }];
    renderCard();
    fireEvent.change(screen.getByPlaceholderText("Search AI Hubs"), { target: { value: "zzz" } });
    expect(screen.getByText("No matching AI Hubs")).toBeInTheDocument();
  });

  it("says Not published while only a draft is saved, with no time", () => {
    renderCard({ listings: [listing({ state: "DRAFT", hasDraft: true })] });
    expect(screen.getAllByText("Not published")).toHaveLength(2);
    expect(screen.queryByText("at 2026-12-01")).not.toBeInTheDocument();
  });

  it("searches what a card shows: its name and its description", () => {
    renderCard();
    fireEvent.change(screen.getByPlaceholderText("Search AI Hubs"), { target: { value: "Agents get" } });
    expect(screen.getByText("Alpha")).toBeInTheDocument();
    expect(screen.queryByText("Beta")).not.toBeInTheDocument();
  });

  it("says when there is no portal, in the item's words", () => {
    state.portals = [];
    renderCard({ itemNoun: "MCP server" });
    expect(screen.getByText("No AI Hub to publish to")).toBeInTheDocument();
    expect(screen.getByText(/this MCP server can be published to it/)).toBeInTheDocument();
  });

  it("says when nothing is listed and portals can't be read", () => {
    state.portals = [];
    renderCard({ canReadPortals: false });
    expect(screen.getByText("Not listed on any AI Hub yet")).toBeInTheDocument();
  });

  it("shows a load error instead of the portals, and reads them again on request", () => {
    const onRetryListings = vi.fn();
    // The error shows alone, also while the portals are still being read.
    state.portalsLoading = true;
    renderCard({ listingsError: new Error("boom"), onRetryListings });
    expect(screen.getByText("boom")).toBeInTheDocument();
    expect(screen.queryByLabelText("Loading the AI Hubs")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(onRetryListings).toHaveBeenCalled();
    expect(screen.queryByText("Alpha")).not.toBeInTheDocument();
  });
});
