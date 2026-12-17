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
import { beforeEach, describe, expect, it, vi } from "vitest";
import { MemoryRouter } from "react-router-dom";
const h = vi.hoisted(() => ({
  source: "trusted_idp",
  configs: {
    data: {
      configs: [
        {
          envMappings: {
            dev: { configuration: { proxyName: "ledger" } },
            prod: { configuration: { proxyName: "ledger" } },
          },
        },
      ],
    },
    isLoading: false,
    error: null as unknown,
    refetch: vi.fn(),
  },
  issuers: {
    data: { list: [] as unknown[] },
    isLoading: false,
    error: null as unknown,
    refetch: vi.fn(),
  },
}));
vi.mock("@agent-management-platform/api-client", () => ({
  useRouteAgent: () => ({
    data: { identity: { source: h.source, issuer: "https://idp.example" } },
  }),
  useListAllAgentMCPConfigs: () => h.configs,
  useListMCPProxyIssuers: () => h.issuers,
}));
import { AgentIdentityAccess } from "./AgentIdentityAccess";
const doc = {
  spec: {
    issuer: "https://idp.example",
    tools: [
      {
        name: "write",
        claims: [{ claim: "roles", values: ["writer", "admin"] }],
      },
    ],
  },
  status: {
    trusted: true,
    effectiveAudiences: [{ environment: "dev", audience: "urn:mcp" }],
    tools: [
      { name: "write", access: "restricted" },
      { name: "read", access: "open" },
    ],
  },
};
beforeEach(() => {
  vi.clearAllMocks();
  h.source = "trusted_idp";
  h.configs.isLoading = false;
  h.configs.error = null;
  h.configs.data.configs = [
    {
      envMappings: {
        dev: { configuration: { proxyName: "ledger" } },
        prod: { configuration: { proxyName: "ledger" } },
      },
    },
  ];
  h.issuers.data = { list: [doc] };
  h.issuers.isLoading = false;
  h.issuers.error = null;
});
const renderAccess = () =>
  render(
    <MemoryRouter>
      <AgentIdentityAccess />
    </MemoryRouter>,
  );
describe("Agent MCP access", () => {
  it("deduplicates connected proxies and shows AND/OR requirements or open tools", () => {
    renderAccess();
    expect(screen.getAllByText("ledger")).toHaveLength(1);
    expect(screen.getByText("roles: writer or admin")).toBeInTheDocument();
    expect(screen.getByText("Valid token")).toBeInTheDocument();
  });
  it("keeps tool and claim columns aligned across multiple MCPs", () => {
    h.configs.data.configs = [
      ...h.configs.data.configs,
      {
        envMappings: {
          dev: { configuration: { proxyName: "payments" } },
          prod: { configuration: { proxyName: "payments" } },
        },
      },
    ];
    renderAccess();
    expect(screen.getAllByRole("table")).toHaveLength(2);
    for (const table of screen.getAllByRole("table")) {
      expect(table).toHaveStyle({ tableLayout: "fixed", width: "100%" });
      expect(table.querySelectorAll("th")[0]).toHaveStyle({ width: "50%" });
      expect(table.querySelectorAll("th")[1]).toHaveStyle({ width: "50%" });
    }
  });
  it("handles missing trust and module-owned identities", () => {
    h.issuers.data = { list: [] };
    const view = renderAccess();
    expect(screen.getByText(/does not accept the agent/)).toBeInTheDocument();
    view.unmount();
    h.source = "acp_managed";
    renderAccess();
    expect(
      screen.queryByText("MCP access requirements"),
    ).not.toBeInTheDocument();
  });
  it("shows loading and retryable failures", () => {
    h.configs.isLoading = true;
    const view = renderAccess();
    expect(screen.getByLabelText("Loading connected MCPs")).toBeInTheDocument();
    view.unmount();
    h.configs.isLoading = false;
    h.issuers.error = new Error("offline");
    renderAccess();
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(h.issuers.refetch).toHaveBeenCalledOnce();
  });
  it("warns when gateway trust is unknown", () => {
    h.issuers.data = {
      list: [{ ...doc, status: { ...doc.status, trusted: undefined } }],
    };
    renderAccess();
    expect(
      screen.getByText("Gateway trust could not be confirmed."),
    ).toBeInTheDocument();
  });
});
