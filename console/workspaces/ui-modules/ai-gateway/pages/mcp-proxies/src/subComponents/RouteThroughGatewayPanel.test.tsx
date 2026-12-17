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
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { MCPServerRegisterExtension } from "@agent-management-platform/types";

const hoisted = vi.hoisted(() => ({
  create: { mutateAsync: vi.fn() },
  gateways: { data: undefined as unknown, isLoading: false, error: null as unknown },
}));

vi.mock("@agent-management-platform/api-client", () => ({
  useCreateMCPProxy: () => hoisted.create,
  useListGateways: () => hoisted.gateways,
  isGatewayActive: (g: { status?: string }) => g.status === "ACTIVE",
}));
vi.mock("./proxyName", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  randomNameSuffix: () => "abcde",
}));

import { RouteThroughGatewayPanel } from "./RouteThroughGatewayPanel";

const gateway = (name: string) => ({
  uuid: `uuid-${name}`,
  name,
  displayName: name.toUpperCase(),
  gatewayType: "EGRESS",
  environments: [{ id: "env-dev", name: "dev" }],
});
const theSwitch = () => screen.getByRole("switch", { name: "Route through AI Gateway" });
const pickGateway = () => fireEvent.click(screen.getByRole("checkbox", { name: "GW-A" }));

const renderPanel = () => {
  const onChange = vi.fn<(ext: MCPServerRegisterExtension | null) => void>();
  const tree = (busy: boolean) => (
    <ThemeProvider theme={createTheme()}>
      <RouteThroughGatewayPanel orgId="acme" serverName="Orders" onChange={onChange} busy={busy} />
    </ThemeProvider>
  );
  const view = render(tree(false));
  return Object.assign(onChange, { setBusy: (busy: boolean) => view.rerender(tree(busy)) });
};

beforeEach(() => {
  vi.clearAllMocks();
  hoisted.gateways = {
    data: { gateways: [gateway("gw-a"), gateway("gw-b")] },
    isLoading: false,
    error: null,
  };
  hoisted.create.mutateAsync.mockResolvedValue({});
});

describe("RouteThroughGatewayPanel", () => {
  it("is on by default and ready once a gateway is picked", () => {
    const onChange = renderPanel();
    expect(theSwitch()).toBeChecked();
    expect(onChange).toHaveBeenLastCalledWith(expect.objectContaining({ ready: false }));

    pickGateway();
    expect(onChange).toHaveBeenLastCalledWith(expect.objectContaining({ ready: true }));
  });

  it("adds nothing when switched off", () => {
    const onChange = renderPanel();
    fireEvent.click(theSwitch());
    expect(onChange).toHaveBeenLastCalledWith(null);
    expect(screen.queryByText("Gateways")).not.toBeInTheDocument();
  });

  it("is ready right away when there is only one gateway", () => {
    hoisted.gateways.data = { gateways: [gateway("gw-a")] };
    const onChange = renderPanel();
    expect(screen.getByRole("alert")).toHaveTextContent("will be deployed to GW-A");
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
    expect(onChange).toHaveBeenLastCalledWith(expect.objectContaining({ ready: true }));
  });

  it("creates the proxy under a generated name it never shows", async () => {
    const onChange = renderPanel();
    pickGateway();
    expect(screen.queryByText(/proxy name/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/orders/i)).not.toBeInTheDocument();

    await onChange.mock.lastCall?.[0]?.afterRegister({
      id: "orders",
      name: "Orders",
      version: "v1.2.0",
    });
    expect(hoisted.create.mutateAsync).toHaveBeenCalledWith({
      params: { orgName: "acme" },
      body: {
        id: "orders",
        name: "Orders-proxy-abcde",
        version: "1.2.0",
        context: "/default/orders-proxy-abcde",
        mcpServer: "orders",
        endpoints: [expect.objectContaining({ id: "endpoint-1", gateways: ["gw-a"] })],
      },
    });
  });

  it.each([
    ["there is no gateway", { data: { gateways: [] }, error: null }, /No gateway can serve/],
    ["the gateways cannot be read", { data: undefined, error: new Error("no") }, /Couldn't load/],
  ])("lets the server register without a proxy when %s", (_, state, message) => {
    hoisted.gateways = { ...state, isLoading: false };
    const onChange = renderPanel();
    expect(onChange).toHaveBeenLastCalledWith(null);
    expect(theSwitch()).not.toBeChecked();
    expect(theSwitch()).toBeDisabled();
    expect(screen.getByText(message)).toBeInTheDocument();
    expect(screen.getByText("Register creates the server without an MCP proxy.")).toBeInTheDocument();
    expect(screen.queryByText(/Switch this off/)).not.toBeInTheDocument();
  });

  it("waits for the gateways to load", () => {
    hoisted.gateways = { data: undefined, isLoading: true, error: null };
    expect(renderPanel()).toHaveBeenLastCalledWith(expect.objectContaining({ ready: false }));
  });

  it("locks its fields while registering", () => {
    const onChange = renderPanel();
    onChange.setBusy(true);
    expect(theSwitch()).toBeDisabled();
    pickGateway();
    const card = screen.getByRole("checkbox", { name: "GW-A" });
    expect(card).toHaveAttribute("aria-disabled", "true");
    expect(card).not.toBeChecked();
  });
});
