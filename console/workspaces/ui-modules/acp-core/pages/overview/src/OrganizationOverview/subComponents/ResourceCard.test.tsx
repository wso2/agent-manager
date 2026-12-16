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
import { MemoryRouter } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import { ResourceCard, type ResourceCardData } from "./ResourceCard";

const card: ResourceCardData = {
  icon: null,
  title: "MCP servers",
  count: 3,
  description: "Govern the MCP tools your agents can call.",
  actionLabel: "Add an MCP server",
  to: "/org/acme/mcp-servers/add",
};

const renderCard = (data: ResourceCardData) =>
  render(
    <MemoryRouter>
      <ResourceCard card={data} index={0} leaving={false} onPause={() => undefined} dense />
    </MemoryRouter>,
  );

describe("ResourceCard", () => {
  it("links to its page by default", () => {
    renderCard(card);
    expect(screen.getByRole("link", { name: "Add an MCP server" })).toHaveAttribute(
      "href",
      "/org/acme/mcp-servers/add",
    );
  });

  it("runs its action instead of linking when given one", () => {
    const onAction = vi.fn();
    renderCard({ ...card, onAction });
    expect(screen.queryByRole("link")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Add an MCP server" }));
    expect(onAction).toHaveBeenCalledTimes(1);
  });
});
