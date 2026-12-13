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

// The LLM provider page is the core's; the AI Gateway adds its tabs, locked while the gateway
// is off. Checked against the modules the console ships.
import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { PLUGIN_PAGE_TABS } from "@agent-management-platform/types";
import { usePageTabs } from "@agent-management-platform/views";
import { PluginActivators, PluginProvider, usePluginNavItemsForLevel } from "./PluginProvider";
import { builtinModules } from "./builtinModules";

const config = vi.hoisted(() => ({
  current: { data: { modules: [] as string[] }, isError: false, isPending: false },
}));

vi.mock("@agent-management-platform/api-client", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  useRuntimeConfig: () => config.current,
}));

function Probe() {
  const tabs = usePageTabs(PLUGIN_PAGE_TABS.llmProvider);
  const nav = usePluginNavItemsForLevel("org");
  const item = (label: string) => nav.find((n) => n.label === label);
  return (
    <pre data-testid="probe">
      {JSON.stringify({
        tabs: tabs.map((t) => `${t.label}${t.requires ? " (locked)" : ""}`),
        llmProviders: item("LLM providers") ? (item("LLM providers")!.locked ? "locked" : "open") : "absent",
        mcpServers: item("MCP servers") ? (item("MCP servers")!.locked ? "locked" : "open") : "absent",
        mcpProxies: item("MCP proxies") ? (item("MCP proxies")!.locked ? "locked" : "open") : "absent",
      })}
    </pre>
  );
}

const renderShell = () =>
  render(
    <MemoryRouter initialEntries={["/org/acme/llm-providers/view/openai"]}>
      <PluginProvider modules={builtinModules}>
        <PluginActivators />
        <Probe />
      </PluginProvider>
    </MemoryRouter>,
  );

const probe = () => JSON.parse(screen.getByTestId("probe").textContent ?? "{}");

const GATEWAY_TABS = [
  "Deployment",
  "Access Control",
  "Security",
  "API Keys",
  "Rate Limiting",
  "Guardrails",
  "Consumers",
];

// Other plugins' hooks need providers this test leaves out; the host reports them as inactive.
beforeEach(() => {
  vi.spyOn(console, "error").mockImplementation(() => {});
  vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => vi.restoreAllMocks());

describe("LLM providers and MCP servers across modules", () => {
  it("runs the core pages with the gateway off, and locks the gateway's tabs", () => {
    config.current = { data: { modules: [] }, isError: false, isPending: false };
    renderShell();
    expect(probe()).toEqual({
      tabs: GATEWAY_TABS.map((label) => `${label} (locked)`),
      llmProviders: "open",
      mcpServers: "open",
      mcpProxies: "locked",
    });
  });

  it("opens the gateway's tabs when the gateway is on", () => {
    config.current = { data: { modules: ["ai-gateway"] }, isError: false, isPending: false };
    renderShell();
    expect(probe()).toEqual({
      tabs: GATEWAY_TABS,
      llmProviders: "open",
      mcpServers: "open",
      mcpProxies: "open",
    });
  });
});
