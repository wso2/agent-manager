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
  proxies: [] as { id: string }[],
  list: {
    data: undefined as unknown,
    isSuccess: true,
    isError: false,
    refetch: vi.fn(),
  },
}));

vi.mock("@agent-management-platform/api-client", () => ({
  useCreateMCPProxy: () => hoisted.create,
  useListAllMCPProxies: () => hoisted.list,
  useListEnvironments: () => ({ data: [{ id: "env-dev", name: "dev" }] }),
}));

// The endpoint editor has its own tests; here it only hands back one endpoint.
vi.mock("./EndpointsEditorSection", () => ({
  EndpointsEditorSection: ({
    onEndpointsChange,
    disabled,
  }: {
    onEndpointsChange: (e: unknown[]) => void;
    disabled?: boolean;
  }) => (
    <>
      <button disabled={disabled} onClick={() => onEndpointsChange([{ id: "d1", name: "Dev" }])}>
        Add endpoint
      </button>
      <button disabled={disabled} onClick={() => onEndpointsChange([])}>
        Remove endpoints
      </button>
    </>
  ),
}));

vi.mock("./mcpEndpoints", () => ({
  draftToEndpoint: (d: { name: string }) => ({ id: d.name.toLowerCase(), name: d.name }),
}));

import { proxyIdentity, RouteThroughGatewayPanel } from "./RouteThroughGatewayPanel";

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
  hoisted.proxies = [];
  hoisted.list = {
    data: { list: hoisted.proxies },
    isSuccess: true,
    isError: false,
    refetch: vi.fn().mockResolvedValue({ data: undefined }),
  };
  hoisted.create.mutateAsync.mockResolvedValue({});
});

describe("proxyIdentity", () => {
  it("keeps the server's name when its handle is free", () => {
    expect(proxyIdentity("GitHub MCP", new Set())).toEqual({ name: "GitHub MCP", id: "github-mcp" });
  });

  it("generates a new name when the handle is taken", () => {
    expect(proxyIdentity("GitHub", new Set(["github"]))).toEqual({
      name: "GitHub Proxy",
      id: "github-proxy",
    });
    expect(proxyIdentity("GitHub", new Set(["github", "github-proxy"]))).toEqual({
      name: "GitHub Proxy 2",
      id: "github-proxy-2",
    });
  });

  it("never leaves a double hyphen where a long handle is shortened", () => {
    const base = `${"a".repeat(93)}-${"b".repeat(6)}`;
    const { id } = proxyIdentity(`${"a".repeat(93)} ${"b".repeat(6)}`, new Set([base]));
    expect(id).toBe(`${"a".repeat(93)}-proxy`);
    expect(id).not.toContain("--");
  });
});

describe("RouteThroughGatewayPanel", () => {
  it("adds nothing until the switch is on, and is ready once an endpoint is added", () => {
    const onChange = renderPanel();
    expect(onChange).toHaveBeenLastCalledWith(null);
    expect(screen.queryByText("Environments and gateways")).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("switch", { name: "Route through AI Gateway" }));
    expect(screen.getByText("Environments and gateways")).toBeInTheDocument();
    expect(onChange).toHaveBeenLastCalledWith(expect.objectContaining({ ready: false }));

    fireEvent.click(screen.getByRole("button", { name: "Add endpoint" }));
    expect(onChange).toHaveBeenLastCalledWith(expect.objectContaining({ ready: true }));
  });

  it("creates a proxy for the registered server, renamed when the name is taken", async () => {
    hoisted.list = { ...hoisted.list, data: { list: [{ id: "orders" }] } };
    const onChange = renderPanel();
    fireEvent.click(screen.getByRole("switch", { name: "Route through AI Gateway" }));
    fireEvent.click(screen.getByRole("button", { name: "Add endpoint" }));

    const ext = onChange.mock.lastCall?.[0];
    await ext?.afterRegister({ id: "orders", name: "Orders", version: "v1.2.0" });
    expect(hoisted.create.mutateAsync).toHaveBeenCalledWith({
      params: { orgName: "acme" },
      body: {
        id: "orders-proxy",
        name: "Orders Proxy",
        version: "1.2.0",
        context: "/default/orders-proxy",
        mcpServer: "orders",
        endpoints: [{ id: "dev", name: "Dev" }],
      },
    });
  });

  it("renames the proxy inline and creates it under the new name and handle", async () => {
    const onChange = renderPanel();
    fireEvent.click(screen.getByRole("switch", { name: "Route through AI Gateway" }));
    expect(screen.getByText("Orders")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Edit MCP proxy name" }));
    const input = screen.getByRole("textbox", { name: "MCP proxy name" });
    fireEvent.change(input, { target: { value: "  " } });
    expect(screen.getByRole("button", { name: "Save MCP proxy name" })).toBeDisabled();
    fireEvent.change(input, { target: { value: "Orders Gateway" } });
    fireEvent.click(screen.getByRole("button", { name: "Add endpoint" }));
    // Not ready while the name is still being edited.
    expect(onChange).toHaveBeenLastCalledWith(expect.objectContaining({ ready: false }));
    fireEvent.click(screen.getByRole("button", { name: "Save MCP proxy name" }));
    expect(screen.getByText("Orders Gateway")).toBeInTheDocument();
    expect(screen.getByText("orders-gateway")).toBeInTheDocument();
    expect(onChange).toHaveBeenLastCalledWith(expect.objectContaining({ ready: true }));

    await onChange.mock.lastCall?.[0]?.afterRegister({ id: "orders", name: "Orders" });
    expect(hoisted.create.mutateAsync).toHaveBeenCalledWith(
      expect.objectContaining({
        body: expect.objectContaining({
          id: "orders-gateway",
          name: "Orders Gateway",
          context: "/default/orders-gateway",
        }),
      }),
    );
  });

  it("cancels a rename with Escape", () => {
    renderPanel();
    fireEvent.click(screen.getByRole("switch", { name: "Route through AI Gateway" }));
    fireEvent.click(screen.getByRole("button", { name: "Edit MCP proxy name" }));
    const input = screen.getByRole("textbox", { name: "MCP proxy name" });
    fireEvent.change(input, { target: { value: "Other" } });
    fireEvent.keyDown(input, { key: "Escape" });
    expect(screen.getByText("Orders")).toBeInTheDocument();
  });

  it("isn't ready until existing proxies are checked, and offers a retry when that fails", () => {
    hoisted.list = { data: undefined, isSuccess: false, isError: false, refetch: vi.fn() };
    const onChange = renderPanel();
    fireEvent.click(screen.getByRole("switch", { name: "Route through AI Gateway" }));
    fireEvent.click(screen.getByRole("button", { name: "Add endpoint" }));
    expect(screen.getByText("Checking existing MCP proxies…")).toBeInTheDocument();
    expect(onChange).toHaveBeenLastCalledWith(expect.objectContaining({ ready: false }));

    hoisted.list = { ...hoisted.list, isError: true };
    onChange.setBusy(false);
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(hoisted.list.refetch).toHaveBeenCalled();
    expect(onChange).toHaveBeenLastCalledWith(expect.objectContaining({ ready: false }));
  });

  it("locks its fields while registering and sends the configuration it was ready with", async () => {
    const onChange = renderPanel();
    fireEvent.click(screen.getByRole("switch", { name: "Route through AI Gateway" }));
    fireEvent.click(screen.getByRole("button", { name: "Add endpoint" }));
    const accepted = onChange.mock.lastCall?.[0];
    expect(accepted?.ready).toBe(true);

    onChange.setBusy(true);
    expect(screen.getByRole("switch", { name: "Route through AI Gateway" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Edit MCP proxy name" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Remove endpoints" })).toBeDisabled();

    await accepted?.afterRegister({ id: "orders", name: "Orders" });
    expect(hoisted.create.mutateAsync).toHaveBeenCalledWith(
      expect.objectContaining({
        body: expect.objectContaining({ endpoints: [{ id: "dev", name: "Dev" }] }),
      }),
    );
  });

  it("checks the latest proxy names when it creates the proxy", async () => {
    const onChange = renderPanel();
    fireEvent.click(screen.getByRole("switch", { name: "Route through AI Gateway" }));
    fireEvent.click(screen.getByRole("button", { name: "Add endpoint" }));
    // Someone took "orders" after the page loaded its list.
    hoisted.list.refetch.mockResolvedValue({ data: { list: [{ id: "orders" }] } });
    await onChange.mock.lastCall?.[0]?.afterRegister({ id: "orders", name: "Orders" });
    expect(hoisted.list.refetch).toHaveBeenCalled();
    expect(hoisted.create.mutateAsync).toHaveBeenCalledWith(
      expect.objectContaining({ body: expect.objectContaining({ id: "orders-proxy" }) }),
    );
  });

  it("names the lookup spinner", () => {
    hoisted.list = { ...hoisted.list, isSuccess: false };
    renderPanel();
    fireEvent.click(screen.getByRole("switch", { name: "Route through AI Gateway" }));
    expect(screen.getByRole("progressbar", { name: "Checking existing MCP proxies" }))
      .toBeInTheDocument();
  });
});
