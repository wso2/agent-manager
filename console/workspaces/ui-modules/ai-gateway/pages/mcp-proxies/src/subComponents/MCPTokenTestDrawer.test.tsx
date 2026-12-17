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
import { MCPTokenTestDrawer } from "./MCPTokenTestDrawer";
import type { MCPProxyIssuerDocument } from "@agent-management-platform/types";
const issuer: MCPProxyIssuerDocument = {
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "MCPProxyIssuer",
  metadata: { name: "issuer" },
  status: { trusted: true },
  spec: {
    issuer: "https://idp.example",
    tools: [
      { name: "restricted", claims: [{ claim: "roles", values: ["reader"] }] },
    ],
  },
};
const enc = (v: unknown) => btoa(JSON.stringify(v)).replace(/=/g, "");
const jwt =
  enc({ alg: "RS256" }) +
  "." +
  enc({
    iss: issuer.spec.issuer,
    aud: "urn:mcp",
    roles: "reader",
    exp: 9999999999,
  }) +
  ".AA";
describe("MCP token test drawer", () => {
  it("checks decoded claims locally and clears sensitive state on close", () => {
    const fetch = vi.spyOn(globalThis, "fetch");
    const close = vi.fn();
    const props = {
      open: true,
      onClose: close,
      issuer,
      tools: ["restricted", "open"],
      audiences: ["urn:mcp"],
    };
    const view = render(<MCPTokenTestDrawer {...props} />);
    fireEvent.change(screen.getByRole("textbox", { name: "Token" }), {
      target: { value: jwt },
    });
    fireEvent.click(screen.getByRole("button", { name: "Check claims" }));
    expect(screen.getByText("restricted: Claim check passed")).toBeInTheDocument();
    expect(screen.getByText("open: Claim check passed")).toBeInTheDocument();
    expect(screen.getByText(/Signature not checked/)).toBeInTheDocument();
    expect(fetch).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(close).toHaveBeenCalledOnce();
    view.rerender(<MCPTokenTestDrawer {...props} open={false} />);
    view.rerender(<MCPTokenTestDrawer {...props} />);
    expect(screen.getByRole("textbox", { name: "Token" })).toHaveValue("");
    expect(screen.queryByText("restricted: Claim check passed")).not.toBeInTheDocument();
    fetch.mockRestore();
  });
  it("shows decoding errors and clears stale results when inputs change", () => {
    render(
      <MCPTokenTestDrawer
        open
        onClose={vi.fn()}
        issuer={issuer}
        tools={["open"]}
        audiences={["urn:mcp"]}
      />,
    );
    fireEvent.change(screen.getByRole("textbox", { name: "Token" }), {
      target: { value: "invalid" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Check claims" }));
    expect(
      screen.getByText("Enter a JWT with three base64url parts"),
    ).toBeInTheDocument();
    fireEvent.change(screen.getByRole("textbox", { name: "Token" }), {
      target: { value: jwt },
    });
    expect(
      screen.queryByText("Enter a JWT with three base64url parts"),
    ).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Check claims" }));
    fireEvent.change(
      screen.getByRole("textbox", {
        name: "Permission claim override (optional)",
      }),
      { target: { value: "scp" } },
    );
    expect(screen.queryByText("open: Claim check passed")).not.toBeInTheDocument();
  });
  it("shows a failed claim check separately from matching tools", () => {
    const wrongRoleToken =
      enc({ alg: "RS256" }) +
      "." +
      enc({ iss: issuer.spec.issuer, aud: "urn:mcp", roles: "writer", exp: 9999999999 }) +
      ".AA";
    render(
      <MCPTokenTestDrawer
        open
        onClose={vi.fn()}
        issuer={issuer}
        tools={["restricted", "open"]}
        audiences={["urn:mcp"]}
      />,
    );
    fireEvent.change(screen.getByRole("textbox", { name: "Token" }), {
      target: { value: wrongRoleToken },
    });
    fireEvent.click(screen.getByRole("button", { name: "Check claims" }));
    expect(screen.getByText("restricted: Claim check failed")).toBeInTheDocument();
    expect(screen.getByText("open: Claim check passed")).toBeInTheDocument();
    expect(screen.getByText(/1 of 2 tools/)).toBeInTheDocument();
  });
  it("resets token and audience when switching between issuers with different audiences", () => {
    const first = {
      ...issuer,
      status: {
        trusted: true,
        effectiveAudiences: [{ environment: "dev", audience: "urn:first" }],
      },
    };
    const second = {
      ...issuer,
      metadata: { name: "second" },
      spec: { ...issuer.spec, issuer: "https://second.example" },
      status: {
        trusted: true,
        effectiveAudiences: [{ environment: "dev", audience: "urn:second" }],
      },
    };
    render(
      <MCPTokenTestDrawer
        open
        onClose={vi.fn()}
        issuer={first}
        issuerOptions={[first, second]}
        tools={["open"]}
        audiences={["urn:first"]}
      />,
    );
    fireEvent.change(screen.getByRole("textbox", { name: "Token" }), {
      target: { value: jwt },
    });
    fireEvent.mouseDown(screen.getByRole("combobox", { name: "Token issuer" }));
    fireEvent.click(
      screen.getByRole("option", { name: "https://second.example" }),
    );
    expect(screen.getByRole("textbox", { name: "Token" })).toHaveValue("");
    expect(
      screen.getByRole("combobox", { name: "MCP audience" }),
    ).toHaveTextContent("urn:second");
    const token =
      enc({ alg: "RS256" }) +
      "." +
      enc({ iss: second.spec.issuer, aud: "urn:second", exp: 9999999999 }) +
      ".AA";
    fireEvent.change(screen.getByRole("textbox", { name: "Token" }), {
      target: { value: token },
    });
    fireEvent.click(screen.getByRole("button", { name: "Check claims" }));
    expect(screen.getByText("open: Claim check passed")).toBeInTheDocument();
  });
});
