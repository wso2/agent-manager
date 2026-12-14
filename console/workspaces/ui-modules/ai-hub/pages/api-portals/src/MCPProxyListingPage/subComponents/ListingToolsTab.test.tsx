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
import type { MCPProxyDefinition } from "@agent-management-platform/types";
import { ListingToolsTab } from "./ListingToolsTab";
import { serverChanges, isNewEntrySet } from "../listing";

vi.mock("@agent-management-platform/views", () => ({
  StateNotice: ({ title }: { title: string }) => <p>{title}</p>,
}));

const def = (...names: string[]): MCPProxyDefinition => ({
  tools: names.map((name) => ({ name })),
  resources: [],
  prompts: [],
});

function renderTab(
  listed: MCPProxyDefinition,
  synced: MCPProxyDefinition | undefined,
  server: MCPProxyDefinition,
) {
  const handlers = { onSync: vi.fn(), onReplace: vi.fn(), onChange: vi.fn() };
  render(
    <ListingToolsTab
      definition={listed}
      onChange={handlers.onChange}
      syncedDefinition={synced}
      serverDefinition={synced ? server : undefined}
      changes={synced ? serverChanges(listed, synced, server) : []}
      newEntrySet={!!synced && isNewEntrySet(synced, server)}
      onSync={handlers.onSync}
      onReplace={handlers.onReplace}
      onLoadFromServer={vi.fn()}
      disabled={false}
    />,
  );
  return handlers;
}

describe("ListingToolsTab", () => {
  it("lists what was synced, and shows a new tool only among the changes until synced", () => {
    const { onSync } = renderTab(def("ask"), def("ask", "read_wiki"), def("ask", "read_wiki", "search"));
    expect(screen.getByRole("checkbox", { name: "List ask" })).toBeChecked();
    expect(screen.getByRole("checkbox", { name: "List read_wiki" })).not.toBeChecked();
    expect(screen.queryByRole("checkbox", { name: "List search" })).not.toBeInTheDocument();
    expect(screen.getByText("New tool: search")).toBeInTheDocument();
    expect(screen.queryByText(/read_wiki/, { selector: ".MuiChip-label" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Sync" }));
    expect(onSync).toHaveBeenCalled();
  });

  it("says nothing when only the user left tools out", () => {
    renderTab(def("ask"), def("ask", "read_wiki"), def("ask", "read_wiki"));
    expect(screen.queryByRole("button", { name: "Sync" })).not.toBeInTheDocument();
    expect(screen.queryByText(/changed since/)).not.toBeInTheDocument();
  });

  it("offers to replace, not sync, an entirely different set", () => {
    const { onReplace } = renderTab(def("ask"), def("ask", "read_wiki"), def("list_issues"));
    expect(screen.getByText("The MCP server offers a completely different set")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Sync" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Replace…" }));
    expect(onReplace).toHaveBeenCalled();
  });

  it("shows the published listing's own tools only", () => {
    renderTab(def("ask"), undefined, def("ask", "search"));
    expect(screen.getByText("ask")).toBeInTheDocument();
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Sync" })).not.toBeInTheDocument();
  });

  it("clears the server's tools with Select all while one it dropped is still unticked", () => {
    const { onChange } = renderTab(def("ask"), def("ask", "removed"), def("ask"));
    const all = screen.getByRole("checkbox", { name: "Select all tools" });
    expect(all).toBeChecked();
    fireEvent.click(all);
    expect(onChange).toHaveBeenCalledWith(def());
  });

  it("unticks one of two resources that share a name", () => {
    const a = { name: "readme", uri: "docs://a" };
    const b = { name: "readme", uri: "docs://b" };
    const both = { tools: [], resources: [a, b], prompts: [] };
    const { onChange } = renderTab(both, both, both);
    expect(screen.getByText("docs://a")).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole("checkbox", { name: "List readme" })[1]);
    expect(onChange).toHaveBeenCalledWith({ ...both, resources: [a] });
  });
});
