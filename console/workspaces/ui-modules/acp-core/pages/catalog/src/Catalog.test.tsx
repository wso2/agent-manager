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

import { fireEvent, screen, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { PageTabOption } from "@agent-management-platform/views";

vi.setConfig({ testTimeout: 30000 });

type Query = { data?: unknown; isLoading: boolean; error: unknown };
const api = vi.hoisted(() => ({
  list: { isLoading: false, error: null } as Query,
  agent: { isLoading: false, error: null } as Query,
  useListAllCatalogItems: vi.fn(),
  useGetCatalogAgent: vi.fn(),
}));
vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: {},
  useTrack: () => ({ track: vi.fn() }),
  useListAllCatalogItems: (p: unknown) => {
    api.useListAllCatalogItems(p);
    return api.list;
  },
  useGetCatalogAgent: (p: unknown) => {
    api.useGetCatalogAgent(p);
    return api.agent;
  },
}));

import { catalogAgent, catalogItem } from "./__test__/fixtures";
import { renderAt } from "./__test__/render";
import { Catalog } from "./Catalog";

const PAGE = "/org/acme/catalog";
const bot = catalogItem();
const writer = catalogItem({
  name: "writer",
  displayName: "Writer",
  description: undefined,
  project: { name: "marketing", displayName: "Marketing" },
  labels: undefined,
  createdBy: undefined,
});
const listOf = (...list: unknown[]) => ({ count: list.length, list });

// A tab another module adds, such as unmanaged agents: open, or locked while the module is off.
const unmanagedTab = (on: boolean): PageTabOption => ({
  key: "discovery:unmanaged",
  pluginId: "discovery",
  type: "page-tab",
  id: "unmanaged",
  page: "catalog-agents",
  label: "Unmanaged",
  order: 10,
  ...(on
    ? { Component: (p: Record<string, unknown>) => <div>{`Unmanaged of ${String(p.orgName)}`}</div> }
    : { requires: { type: "config-module" as const, module: "Discovery" } }),
});

beforeEach(() => {
  vi.clearAllMocks();
  api.list = { data: listOf(bot, writer), isLoading: false, error: null };
  api.agent = { data: catalogAgent(), isLoading: false, error: null };
});

describe("the Catalog list", () => {
  it("shows every agent of the org as a card, with no tab bar when Managed is the only tab", () => {
    renderAt(<Catalog />, PAGE);
    expect(screen.getByRole("heading", { name: "Catalog" })).toBeInTheDocument();
    expect(screen.queryByRole("tablist")).not.toBeInTheDocument();
    expect(api.useListAllCatalogItems).toHaveBeenCalledWith({ orgName: "acme" });
    expect(screen.getByText("Support Bot")).toBeInTheDocument();
    expect(screen.getByText("Writer")).toBeInTheDocument();
    expect(screen.getByText("Answers support tickets")).toBeInTheDocument();
    expect(screen.getAllByText("Agent")).toHaveLength(2);
    // Each card's footer names its project; a card without a description says so.
    expect(screen.getByText("Marketing")).toBeInTheDocument();
    expect(screen.getAllByText("No description")).toHaveLength(1);
  });

  it("shows a card's Markdown description as plain text", () => {
    api.list = {
      data: listOf(catalogItem({ description: "# Support\n\nAnswers **tickets**." })),
      isLoading: false,
      error: null,
    };
    renderAt(<Catalog />, PAGE);
    expect(screen.getByText("Support Answers tickets.")).toBeInTheDocument();
  });

  it("searches and filters from the URL, and says when nothing matches", () => {
    const { unmount } = renderAt(<Catalog />, `${PAGE}?project=marketing`);
    expect(screen.queryByText("Support Bot")).not.toBeInTheDocument();
    expect(screen.getByText("Writer")).toBeInTheDocument();
    unmount();

    renderAt(<Catalog />, PAGE);
    fireEvent.change(screen.getByPlaceholderText("Search agents"), {
      target: { value: "nothing like it" },
    });
    expect(screen.getByText("No agents match")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Clear all" }));
    expect(screen.getByText("Support Bot")).toBeInTheDocument();
  });

  it("filters from the Filters panel, and shows each applied filter as a removable chip", () => {
    renderAt(<Catalog />, PAGE);
    fireEvent.click(screen.getByRole("button", { name: "Filters" }));
    const panel = screen.getByRole("complementary", { name: "Filters" });
    // Project is the panel's first field.
    fireEvent.mouseDown(within(panel).getAllByRole("combobox")[0]);
    fireEvent.click(screen.getByRole("option", { name: "Marketing" }));
    fireEvent.click(within(panel).getByRole("button", { name: "Filter" }));

    expect(screen.queryByText("Support Bot")).not.toBeInTheDocument();
    expect(screen.getByText("Writer")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Filters (1)" })).toBeInTheDocument();
    expect(screen.getByText("Showing 1 of 2 agents")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Remove Project filter" }));
    expect(screen.getByText("Support Bot")).toBeInTheDocument();
    expect(screen.queryByText(/Showing/)).not.toBeInTheDocument();
  });

  it("says when the org has no agents yet, without the filters", () => {
    api.list = { data: listOf(), isLoading: false, error: null };
    renderAt(<Catalog />, PAGE);
    expect(screen.getByText("No agents yet")).toBeInTheDocument();
    expect(screen.queryByPlaceholderText("Search agents")).not.toBeInTheDocument();
  });

  it("shows a spinner while loading and the error when the list fails", () => {
    api.list = { isLoading: true, error: null };
    const { unmount } = renderAt(<Catalog />, PAGE);
    expect(screen.getByLabelText("Loading agents")).toBeInTheDocument();
    unmount();

    api.list = { isLoading: false, error: new Error("catalog is down") };
    renderAt(<Catalog />, PAGE);
    expect(screen.getByText("catalog is down")).toBeInTheDocument();
  });

  it("opens an agent's overview from its card", () => {
    renderAt(<Catalog />, PAGE);
    fireEvent.click(screen.getByText("Support Bot"));
    expect(api.useGetCatalogAgent).toHaveBeenCalledWith({
      orgName: "acme",
      projName: "default",
      agentName: "support-bot",
    });
    expect(screen.getByRole("link", { name: /Open in project/ })).toHaveAttribute(
      "href",
      "/org/acme/project/default/agents/support-bot",
    );
  });

  it("shows the tabs other modules add after Managed, locked while their module is off", () => {
    const { unmount } = renderAt(<Catalog />, PAGE, { pageTabs: [unmanagedTab(true)] });
    // Beside the Unmanaged tab, Managed's search says which agents it searches.
    expect(screen.getByPlaceholderText("Search managed agents")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Unmanaged" }));
    expect(screen.getByText("Unmanaged of acme")).toBeInTheDocument();
    unmount();

    renderAt(<Catalog />, `${PAGE}?tab=unmanaged`, { pageTabs: [unmanagedTab(false)] });
    expect(screen.getByRole("tab", { name: "Unmanaged" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getAllByText(/Discovery/).length).toBeGreaterThan(0);
  });

  it("falls back to Managed for a tab that isn't there, and sends unknown paths to the list", () => {
    const { unmount } = renderAt(<Catalog />, `${PAGE}?tab=unmanaged`);
    expect(screen.queryByRole("tablist")).not.toBeInTheDocument();
    expect(screen.getByText("Support Bot")).toBeInTheDocument();
    unmount();
    renderAt(<Catalog />, `${PAGE}/nowhere`);
    expect(screen.getByRole("heading", { name: "Catalog" })).toBeInTheDocument();
  });
});

describe("an agent's overview", () => {
  const AGENT = `${PAGE}/projects/default/agents/support-bot`;

  it("shows its description, details, labels and identity", () => {
    api.agent = {
      data: catalogAgent({
        identity: {
          source: "trusted_idp",
          issuer: "https://idp.example",
          claims: [{ claim: "sub", value: "bot-1" }],
        },
      }),
      isLoading: false,
      error: null,
    };
    renderAt(<Catalog />, AGENT);
    expect(screen.getByRole("heading", { name: "Support Bot" })).toBeInTheDocument();
    expect(screen.getByText("Agent in Default")).toBeInTheDocument();
    expect(screen.getByText("Answers support tickets")).toBeInTheDocument();
    const sidebar = screen.getByRole("complementary", { name: "Properties" });
    expect(within(sidebar).getByText("Default")).toBeInTheDocument();
    expect(within(sidebar).getByText("alice")).toBeInTheDocument();
    // LabelChips also renders a hidden copy of each chip to measure the row.
    expect(within(sidebar).getAllByText("team: care").length).toBeGreaterThan(0);
    expect(screen.getByText("https://idp.example")).toBeInTheDocument();
    expect(screen.getByText("bot-1")).toBeInTheDocument();
  });

  it("says what is missing rather than leaving gaps", () => {
    api.agent = {
      data: catalogAgent({ description: undefined, labels: undefined, createdBy: undefined }),
      isLoading: false,
      error: null,
    };
    renderAt(<Catalog />, AGENT);
    expect(screen.getByText("No description")).toBeInTheDocument();
    expect(screen.getByText("No trusted identity")).toBeInTheDocument();
    expect(screen.getByText("Unknown")).toBeInTheDocument();
    expect(screen.getByText("None")).toBeInTheDocument();
  });

  it("says No description for a description of only Markdown marks", () => {
    api.agent = { data: catalogAgent({ description: "---" }), isLoading: false, error: null };
    renderAt(<Catalog />, AGENT);
    expect(screen.getByText("No description")).toBeInTheDocument();
  });

  it("shows a spinner while loading, and a notice when it is missing or fails", () => {
    api.agent = { isLoading: true, error: null };
    const { unmount } = renderAt(<Catalog />, AGENT);
    expect(screen.getByLabelText("Loading agent")).toBeInTheDocument();
    unmount();

    api.agent = { data: undefined, isLoading: false, error: null };
    const second = renderAt(<Catalog />, AGENT);
    expect(
      screen.getByText(/There is no agent "support-bot" in project "default"/),
    ).toBeInTheDocument();
    second.unmount();

    api.agent = { isLoading: false, error: new Error("boom") };
    renderAt(<Catalog />, AGENT);
    expect(screen.getByText("Couldn't load the agent")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Go to catalog" })).toHaveAttribute("href", PAGE);
  });
});
