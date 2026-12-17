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
    data: { identity: { source: h.source, issuer: "https://idp.example.com" } },
  }),
  useListAllAgentMCPConfigs: () => h.configs,
  useListMCPProxyIssuers: () => h.issuers,
}));
import { ExternalIssuerConnectNotice } from "./ExternalIssuerConnectNotice";
const doc = {
  spec: {
    issuer: "https://idp.example.com",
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
  h.issuers.data = { list: [doc] };
  h.issuers.isLoading = false;
  h.issuers.error = null;
});
describe("External issuer connect notice", () => {
  const show = () =>
    render(
      <ExternalIssuerConnectNotice
        orgName="o"
        proxyId="p"
        issuer="https://idp.example.com"
      />,
    );
  it("explains audience and that no-rule tools are open", () => {
    show();
    expect(screen.getByDisplayValue("urn:mcp")).toBeInTheDocument();
    expect(screen.getByText(/Tools without rules/)).toBeInTheDocument();
  });
  it("warns when connecting cannot add issuer trust", () => {
    h.issuers.data = { list: [] };
    show();
    expect(screen.getByText(/Issuer not accepted/)).toBeInTheDocument();
  });
  it("handles loading, errors, retry and lost trust", () => {
    h.issuers.isLoading = true;
    const view = show();
    expect(screen.getByLabelText("Checking MCP issuer")).toBeInTheDocument();
    view.unmount();
    h.issuers.isLoading = false;
    h.issuers.error = new Error("offline");
    const failed = show();
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(h.issuers.refetch).toHaveBeenCalledOnce();
    failed.unmount();
    h.issuers.error = null;
    h.issuers.data = {
      list: [{ ...doc, status: { ...doc.status, trusted: false } }],
    };
    show();
    expect(
      screen.getByText(/trust could not be confirmed/),
    ).toBeInTheDocument();
  });
  it("does not report unconfirmed gateway trust as available", () => {
    h.issuers.data = {
      list: [{ ...doc, status: { ...doc.status, trusted: undefined } }],
    };
    show();
    expect(
      screen.getByText("Gateway trust could not be confirmed."),
    ).toBeInTheDocument();
  });
});
