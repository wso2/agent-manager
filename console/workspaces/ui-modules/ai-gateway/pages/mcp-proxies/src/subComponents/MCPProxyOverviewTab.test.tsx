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
import type { MCPEndpointConfig, MCPProxy } from "@agent-management-platform/types";
import { MCPProxyOverviewTab } from "./MCPProxyOverviewTab";

vi.setConfig({ testTimeout: 30000 });

const proxy = { id: "github", name: "GitHub", version: "1.0.0" } as MCPProxy;

const config = {
  id: "primary",
  security: { enabled: true, apiKey: { enabled: true, key: "X-API-Key", in: "header" } },
  capabilities: {
    tools: [
      { name: "search", description: "Search repositories" },
      { name: "delete_repo" },
      { name: "  " },
    ],
    resources: [{ uri: "file:///readme" }],
    prompts: [],
  },
  policies: [
    {
      name: "mcp-acl-list",
      version: "v1",
      params: { tools: { mode: "allow", exceptions: ["delete_repo"] } },
    },
  ],
} as unknown as MCPEndpointConfig;

describe("MCPProxyOverviewTab", () => {
  it("offers the invoke and upstream URLs to copy, not the context", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText } });
    const url = "https://gw.example.com/default/github/mcp";
    render(
      <MCPProxyOverviewTab
        proxy={{ ...proxy, context: "/default/github" }}
        config={{ ...config, upstream: { main: { url: "https://up.example.com/mcp" } } }}
        envChips={[{ id: "gw", label: "Gateway", status: "Deployed", url }]}
      />,
    );
    expect(screen.getByLabelText("Invoke URL - Gateway")).toHaveValue(url);
    expect(screen.getByLabelText("Upstream MCP URL")).toHaveValue("https://up.example.com/mcp");
    expect(screen.queryByText("Context")).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Copy Invoke URL - Gateway" }));
    expect(writeText).toHaveBeenCalledWith(url);
    expect(await screen.findByRole("button", { name: "Copied!" })).toBeInTheDocument();
    vi.unstubAllGlobals();
  });

  it("names the gateway of each URL when there are several", () => {
    render(
      <MCPProxyOverviewTab
        proxy={proxy}
        config={config}
        envChips={[
          { id: "a", label: "Dev", status: "Deployed", url: "https://dev.example.com/mcp" },
          { id: "b", label: "Prod", status: "Deployed", url: "https://prod.example.com/mcp" },
        ]}
      />,
    );
    expect(screen.getByText("Invoke URL - Dev")).toBeInTheDocument();
    expect(screen.getByText("Invoke URL - Prod")).toBeInTheDocument();
  });

  it("summarises auth, tool access and deployment", () => {
    render(
      <MCPProxyOverviewTab
        proxy={proxy}
        config={config}
        envChips={[
          { id: "env-dev", label: "Development", status: "Deployed" },
          { id: "env-prod", label: "Production" },
        ]}
      />,
    );

    expect(screen.getByText("API Key")).toBeInTheDocument();
    // The unnamed tool counts as neither allowed nor disabled.
    expect(screen.getByText("2 allowed · 1 disabled")).toBeInTheDocument();
    expect(screen.getByText("Development · Deployed")).toBeInTheDocument();
    expect(screen.getByText("Production")).toBeInTheDocument();
  });

  it("marks blocked tools as denied in the capability list", () => {
    render(<MCPProxyOverviewTab proxy={proxy} config={config} />);

    expect(screen.getByText("Total: 3")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /^Tools/ }));
    expect(screen.getByText("Allowed")).toBeInTheDocument();
    expect(screen.getByText("Denied")).toBeInTheDocument();
    // An unnamed capability gets a positional name.
    expect(screen.getByText("Tool 3")).toBeInTheDocument();

    fireEvent.click(screen.getByText("search"));
    expect(screen.getByText("Search repositories")).toBeInTheDocument();
  });

  it("shows a resource's URI and empty sections", () => {
    render(<MCPProxyOverviewTab proxy={proxy} config={config} />);

    fireEvent.click(screen.getByText("Resources"));
    fireEvent.click(screen.getAllByText("file:///readme")[0]);
    expect(screen.getAllByText("file:///readme")).toHaveLength(2);

    fireEvent.click(screen.getByText("Prompts"));
    expect(screen.getByText("No prompts found.")).toBeInTheDocument();
  });

  it("reports no tools and no deployment", () => {
    render(
      <MCPProxyOverviewTab
        proxy={proxy}
        config={{ id: "primary", capabilities: {} } as unknown as MCPEndpointConfig}
      />,
    );

    expect(screen.getByText("No tools")).toBeInTheDocument();
    expect(screen.getByText("Not deployed")).toBeInTheDocument();
    expect(screen.getByText("None")).toBeInTheDocument();
  });

  it("renders nothing without a proxy and only placeholders while loading", () => {
    const { container, rerender } = render(
      <MCPProxyOverviewTab proxy={undefined} config={config} />,
    );
    expect(container).toBeEmptyDOMElement();

    rerender(<MCPProxyOverviewTab proxy={proxy} config={config} isLoading />);
    expect(screen.queryByText("Authentication")).not.toBeInTheDocument();
  });
});
