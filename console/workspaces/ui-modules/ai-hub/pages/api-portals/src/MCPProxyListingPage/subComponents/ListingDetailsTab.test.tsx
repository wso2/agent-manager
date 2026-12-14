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
import { ListingDetailsTab } from "./ListingDetailsTab";
import type { ListingDetails } from "../listing";

const value: ListingDetails = {
  displayName: "Trip planner",
  version: "v1",
  description: "",
  agentVisible: true,
  productionUrl: "",
  sandboxUrl: "",
};
const gateway = "https://gw.example.com/trip";

function renderTab(props: Partial<React.ComponentProps<typeof ListingDetailsTab>> = {}) {
  const onChange = vi.fn();
  render(
    <ListingDetailsTab
      value={value}
      onChange={onChange}
      errors={{}}
      gatewayUrl={gateway}
      thumbnail={null}
      disabled={false}
      {...props}
    />,
  );
  return onChange;
}

describe("ListingDetailsTab", () => {
  it("takes a production URL typed or picked from the gateway URL, and a sandbox URL", () => {
    const onChange = renderTab();
    const production = screen.getByLabelText("Production URL (optional)");
    // Only the Production URL offers the gateway URL; the Sandbox URL is typed.
    expect(
      screen.queryByRole("button", { name: "Show gateway URLs for Sandbox URL (optional)" }),
    ).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Show gateway URLs for Production URL (optional)" }));
    expect(screen.getByText("Gateway")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("option", { name: new RegExp(gateway) }));
    expect(onChange).toHaveBeenLastCalledWith({ ...value, productionUrl: gateway });

    fireEvent.change(production, { target: { value: "https://api.example.com" } });
    expect(onChange).toHaveBeenLastCalledWith({ ...value, productionUrl: "https://api.example.com" });

    fireEvent.change(screen.getByLabelText("Sandbox URL (optional)"), {
      target: { value: "https://sandbox.example.com" },
    });
    expect(onChange).toHaveBeenLastCalledWith({ ...value, sandboxUrl: "https://sandbox.example.com" });
  });

  it("clears a URL, and shows why one can't be saved", () => {
    const onChange = renderTab({
      value: { ...value, sandboxUrl: "ftp://x" },
      errors: { sandboxUrl: "Enter a full URL, for example https://mcp.example.com" },
    });
    expect(screen.getByText("Enter a full URL, for example https://mcp.example.com")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Clear Sandbox URL (optional)" }));
    expect(onChange).toHaveBeenLastCalledWith({ ...value, sandboxUrl: "" });
  });

  it("names what is listed, and turns agent discovery on and off on one line", () => {
    const onChange = renderTab({ itemNoun: "agent", });
    expect(screen.getByPlaceholderText("e.g. GitHub MCP server")).toBeInTheDocument();
    expect(screen.queryByText(/MCP server/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByLabelText("Make this agent discoverable by AI agents"));
    expect(onChange).toHaveBeenLastCalledWith({ ...value, agentVisible: false });
  });

  it("puts the thumbnail in the name row, with change and remove on it", () => {
    const onThumbnailPick = vi.fn();
    const onThumbnailRemove = vi.fn();
    // jsdom has no object URLs.
    URL.createObjectURL = vi.fn(() => "blob:thumb");
    URL.revokeObjectURL = vi.fn();
    renderTab({ thumbnail: new Blob(["x"], { type: "image/png" }), onThumbnailPick, onThumbnailRemove });
    expect(screen.getByLabelText("Name")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Change thumbnail" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Remove thumbnail" }));
    expect(onThumbnailRemove).toHaveBeenCalled();
  });

  it("is read-only when disabled: no clear or pick buttons", () => {
    renderTab({ value: { ...value, productionUrl: "https://api.example.com" }, disabled: true });
    expect(screen.getByLabelText("Production URL (optional)")).toBeDisabled();
    expect(screen.queryByRole("button", { name: /Clear|Show gateway URLs/ })).not.toBeInTheDocument();
  });

  it("offers nothing to pick before the gateway URL is known", () => {
    renderTab({ gatewayUrl: undefined });
    expect(screen.getByPlaceholderText("e.g. https://api.example.com")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Show gateway URLs/ })).not.toBeInTheDocument();
  });
});
