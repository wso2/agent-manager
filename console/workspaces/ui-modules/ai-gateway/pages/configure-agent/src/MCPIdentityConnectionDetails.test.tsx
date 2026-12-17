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
import { MCPIdentityConnectionDetails } from "./MCPIdentityConnectionDetails";
import type { MCPProxyIssuerDocument } from "@agent-management-platform/types";
vi.mock("@agent-management-platform/shared-component", () => ({
  CommandBlock: ({ display, analyticsId }: { display: string; analyticsId: string }) => (
    <div data-testid={analyticsId}>
      <pre>{display}</pre>
      <button aria-label={`Copy ${analyticsId}`}>Copy</button>
    </div>
  ),
}));
const entry: MCPProxyIssuerDocument = {
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "MCPProxyIssuer",
  metadata: { name: "corp" },
  spec: { issuer: "https://idp.example" },
  status: {
    trusted: true,
    effectiveAudiences: [
      { environment: "dev", audience: "urn:dev" },
      { environment: "prod", audience: "urn:prod" },
    ],
  },
};
const props = {
  issuer: "https://idp.example",
  entry,
  environment: "prod",
  loading: false,
  error: false,
  onRetry: vi.fn(),
};
describe("MCP identity connection details", () => {
  it("shows only the selected environment audience with copy controls", () => {
    render(<MCPIdentityConnectionDetails {...props} />);
    expect(screen.getByTestId("mcp-oauth-audience")).toHaveTextContent("urn:prod");
    expect(screen.queryByText("urn:dev")).not.toBeInTheDocument();
    expect(screen.getByTestId("mcp-oauth-issuer")).toHaveTextContent("https://idp.example");
    expect(screen.getAllByRole("button", { name: /Copy/ })).toHaveLength(2);
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });
  it("does not invent a default audience and distinguishes unconfirmed trust", () => {
    render(
      <MCPIdentityConnectionDetails
        {...props}
        entry={{ ...entry, status: { trusted: false } }}
      />,
    );
    expect(screen.getByText("Audience unavailable")).toBeInTheDocument();
    expect(
      screen.getByText("Gateway trust could not be confirmed."),
    ).toBeInTheDocument();
  });
  it("uses an explicit audience when no environment result exists", () => {
    render(
      <MCPIdentityConnectionDetails
        {...props}
        entry={{
          ...entry,
          spec: { ...entry.spec, audience: "urn:override" },
          status: { trusted: true },
        }}
      />,
    );
    expect(screen.getByTestId("mcp-oauth-audience")).toHaveTextContent("urn:override");
  });
  it("handles loading and retry without showing stale requirements", () => {
    const view = render(<MCPIdentityConnectionDetails {...props} loading />);
    expect(screen.getByLabelText("Loading MCP claims")).toBeInTheDocument();
    view.rerender(<MCPIdentityConnectionDetails {...props} error />);
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(props.onRetry).toHaveBeenCalledOnce();
    expect(screen.queryByTestId("mcp-oauth-audience")).not.toBeInTheDocument();
  });
});
