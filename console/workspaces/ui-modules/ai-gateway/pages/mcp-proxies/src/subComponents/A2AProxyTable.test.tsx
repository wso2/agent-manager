/**
 * Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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

import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";

vi.setConfig({ testTimeout: 30000 });

const hoisted = vi.hoisted(() => ({
  access: true,
  denied: [] as string[],
  list: { data: undefined as unknown, isLoading: false, error: null as unknown },
  listProxies: vi.fn(),
  deleteProxy: vi.fn(),
  addConfirmation: vi.fn(),
}));

vi.mock("@agent-management-platform/api-client", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useListA2AProxies: (params: unknown) => {
    hoisted.listProxies(params);
    return hoisted.list;
  },
  useDeleteA2AProxy: () => ({ mutate: hoisted.deleteProxy }),
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureAccess: (key: string) => hoisted.access && !hoisted.denied.includes(key),
}));
vi.mock("@agent-management-platform/shared-component", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useConfirmationDialog: () => ({ addConfirmation: hoisted.addConfirmation }),
}));

import { A2AProxiesOrganization } from "../A2AProxies.Organization";

const Location = () => {
  const { pathname, search } = useLocation();
  return <div>{`at ${pathname}${search}`}</div>;
};

const renderPage = () =>
  render(
    <ThemeProvider theme={createTheme()}>
      <MemoryRouter
        initialEntries={["/org/acme/project/web/a2a-proxies"]}
        future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
      >
        <Routes>
          <Route
            path="/org/:orgId/project/:projectId/a2a-proxies"
            element={<A2AProxiesOrganization />}
          />
          <Route path="*" element={<Location />} />
        </Routes>
      </MemoryRouter>
    </ThemeProvider>,
  );

const proxy = (agent: string, displayName: string | undefined, status: object) => ({
  metadata: { name: agent },
  spec: { agent, displayName },
  status,
});
const row = (name: string) => screen.getByText(name).closest("tr") as HTMLElement;

beforeEach(() => {
  vi.clearAllMocks();
  hoisted.access = true;
  hoisted.denied = [];
  hoisted.list = {
    data: [
      proxy("triage-bot", "Triage Bot", {
        state: "DEPLOYED",
        gatewayUrl: "https://gw.example/web/triage-bot",
        updateTimestamp: new Date().toISOString(),
      }),
      proxy("billing", undefined, { state: "FAILED", reason: "CARD_UNREACHABLE" }),
    ],
    isLoading: false,
    error: null,
  };
});

describe("A2AProxyTable", () => {
  it("lists the project's proxies with their state and gateway URL, under the Proxies tabs", () => {
    renderPage();
    expect(hoisted.listProxies).toHaveBeenCalledWith({ orgName: "acme", projName: "web" });
    expect(within(row("Triage Bot")).getByText("Deployed")).toBeInTheDocument();
    expect(within(row("Triage Bot")).getByText("https://gw.example/web/triage-bot")).toBeInTheDocument();
    // Named after its agent without a display name; the reason is on the state.
    expect(within(row("billing")).getByText("Failed")).toBeInTheDocument();
    expect(screen.getByLabelText("CARD_UNREACHABLE")).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "A2A proxies" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("tab", { name: "MCP proxies" })).toHaveAttribute(
      "href",
      "/org/acme/project/web/mcp-proxies",
    );
  });

  it("says when a deployed proxy still serves its previous configuration", () => {
    hoisted.list.data = [proxy("bot", "Bot", { state: "DEPLOYED", reason: "DEPLOYMENT_TIMEOUT" })];
    renderPage();
    expect(
      screen.getByLabelText("Serving the previous configuration: DEPLOYMENT_TIMEOUT"),
    ).toBeInTheDocument();
  });

  it("opens the agent's A2A settings from a row", () => {
    renderPage();
    fireEvent.click(screen.getByText("Triage Bot"));
    expect(
      screen.getByText("at /org/acme/project/web/agents/triage-bot/configure?tab=a2a"),
    ).toBeInTheDocument();
  });

  it("filters by name", () => {
    renderPage();
    fireEvent.change(screen.getByPlaceholderText("Search A2A proxies"), { target: { value: "triage" } });
    expect(screen.getByText("Triage Bot")).toBeInTheDocument();
    expect(screen.queryByText("billing")).not.toBeInTheDocument();
  });

  it("deletes a proxy once confirmed, without opening it", async () => {
    renderPage();
    fireEvent.click(within(row("Triage Bot")).getByRole("button", { name: "Delete" }));
    expect(screen.queryByText(/^at /)).not.toBeInTheDocument();
    expect(hoisted.deleteProxy).not.toHaveBeenCalled();
    hoisted.addConfirmation.mock.calls[0][0].onConfirm();
    await waitFor(() =>
      expect(hoisted.deleteProxy).toHaveBeenCalledWith({
        orgName: "acme", projName: "web", agentName: "triage-bot", envId: "default",
      }),
    );
  });

  it("offers no Delete without the permission", () => {
    hoisted.access = false;
    renderPage();
    expect(screen.queryByRole("button", { name: "Delete", hidden: true })).not.toBeInTheDocument();
  });

  it("points to the project's agents when there are no proxies", () => {
    hoisted.list.data = [];
    renderPage();
    expect(screen.getByText("No A2A proxies yet")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "View agents" })).toHaveAttribute(
      "href",
      "/org/acme/project/web/agents",
    );
  });

  it("shows a spinner while the proxies load", () => {
    hoisted.list = { data: undefined, isLoading: true, error: null };
    renderPage();
    expect(screen.getByRole("progressbar", { name: "Loading A2A proxies" })).toBeInTheDocument();
  });

  it("leaves out the MCP tab for users who can read only A2A proxies", () => {
    hoisted.denied = ["mcp_proxy_read"];
    renderPage();
    expect(screen.getByRole("tab", { name: "A2A proxies" })).toBeInTheDocument();
    expect(screen.queryByRole("tab", { name: "MCP proxies" })).not.toBeInTheDocument();
  });

  it("shows a load error, not an empty list", () => {
    hoisted.list = { data: undefined, isLoading: false, error: new Error("backend unavailable") };
    renderPage();
    expect(screen.getByText(/backend unavailable/)).toBeInTheDocument();
    expect(screen.queryByText("No A2A proxies yet")).not.toBeInTheDocument();
  });
});
