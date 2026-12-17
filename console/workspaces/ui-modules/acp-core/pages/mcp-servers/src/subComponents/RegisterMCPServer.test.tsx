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

import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const hoisted = vi.hoisted(() => ({
  fetchInfo: { mutateAsync: vi.fn(), isPending: false, reset: vi.fn() },
  create: { mutateAsync: vi.fn(), isPending: false },
  panels: [] as unknown[],
}));

vi.mock("@agent-management-platform/views", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  useExternalComponentModulesByMountPoint: () => hoisted.panels,
}));

vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: {},
  useTrack: () => ({ track: vi.fn() }),
  useFetchMCPServerInfo: () => hoisted.fetchInfo,
  useCreateMCPServer: () => hoisted.create,
}));

import type { MCPServerRegisterPanelProps } from "@agent-management-platform/types";
import { renderWithProviders } from "../__test__/renderWithProviders";
import { SAMPLE_MCP_SERVER_URL } from "@agent-management-platform/shared-component";
import { RegisterMCPServer } from "./RegisterMCPServer";

const renderPage = (access: Record<string, boolean> = {}) =>
  renderWithProviders(<RegisterMCPServer />, {
    path: "/org/acme/mcp-servers/add",
    route: "/org/:orgId/mcp-servers/add",
    access,
  });

const info = {
  serverInfo: { name: "orders", version: "1.2.0" },
  tools: [{ name: "lookup_order", description: "Finds an order" }],
  prompts: [],
  resources: [],
  supportedVersions: ["2025-11-25"],
};

beforeEach(() => {
  vi.clearAllMocks();
  hoisted.panels = [];
  hoisted.fetchInfo.mutateAsync.mockResolvedValue(info);
  hoisted.create.mutateAsync.mockResolvedValue({ id: "orders", name: "Orders" });
});

describe("RegisterMCPServer", () => {
  it("fetches what the server reports, then registers it under a name", async () => {
    renderPage();
    fireEvent.change(screen.getByLabelText("MCP server URL"), {
      target: { value: " https://mcp.example.com/mcp " },
    });
    fireEvent.change(screen.getByLabelText("Header"), { target: { value: "X-API-Key" } });
    fireEvent.change(screen.getByLabelText("Value"), { target: { value: "secret" } });
    // Nothing to name until the server info is fetched.
    expect(screen.queryByRole("button", { name: "Next" })).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Fetch server info" }));
    expect(await screen.findByText("lookup_order")).toBeInTheDocument();
    expect(screen.getByText("v1.2.0")).toBeInTheDocument();
    expect(screen.getByText("2025-11-25 · Latest")).toBeInTheDocument();
    expect(hoisted.fetchInfo.mutateAsync).toHaveBeenCalledWith(
      expect.objectContaining({
        params: { orgName: "acme" },
        body: {
          url: "https://mcp.example.com/mcp",
          auth: { type: "api-key", header: "X-API-Key", value: "secret" },
        },
      }),
    );

    fireEvent.click(screen.getByRole("button", { name: "Next" }));
    // The server's own name and version are the starting point.
    expect(screen.getByLabelText("Name")).toHaveValue("orders");
    expect(screen.getByLabelText("Version")).toHaveValue("v1.2.0");
    expect(screen.getByLabelText("Target")).toHaveValue("https://mcp.example.com/mcp");
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Orders" } });
    fireEvent.click(screen.getByRole("button", { name: "Register" }));
    await waitFor(() => expect(hoisted.create.mutateAsync).toHaveBeenCalled());
    expect(hoisted.create.mutateAsync).toHaveBeenCalledWith({
      params: { orgName: "acme" },
      body: {
        id: "orders",
        name: "Orders",
        description: undefined,
        upstream: {
          url: "https://mcp.example.com/mcp",
          auth: { type: "api-key", header: "X-API-Key", value: "secret" },
        },
        mcpSpecVersions: ["2025-11-25"],
        tools: info.tools,
        prompts: [],
        resources: [],
        serverInfo: { ...info.serverInfo, version: "v1.2.0" },
      },
    });
    expect(await screen.findByText("at /org/acme/mcp-servers/view/orders")).toBeInTheDocument();
  });

  it("needs a name and a version the server didn't report", async () => {
    hoisted.fetchInfo.mutateAsync.mockResolvedValue({ ...info, serverInfo: {} });
    renderPage();
    fireEvent.change(screen.getByLabelText("MCP server URL"), {
      target: { value: "https://mcp.example.com/mcp" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Fetch server info" }));
    fireEvent.click(await screen.findByRole("button", { name: "Next" }));

    const register = screen.getByRole("button", { name: "Register" });
    expect(register).toBeDisabled();
    fireEvent.blur(screen.getByLabelText("Version"));
    expect(screen.getByText("Enter a version")).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Orders" } });
    fireEvent.change(screen.getByLabelText("Version"), { target: { value: "v2" } });
    expect(register).toBeEnabled();
  });

  it("fills in the sample server's URL and fetches its info straight away", async () => {
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "Try with sample URL" }));
    expect(screen.getByLabelText("MCP server URL")).toHaveValue(SAMPLE_MCP_SERVER_URL);
    expect(await screen.findByText("lookup_order")).toBeInTheDocument();
    expect(hoisted.fetchInfo.mutateAsync).toHaveBeenCalledWith(
      expect.objectContaining({ body: { url: SAMPLE_MCP_SERVER_URL } }),
    );
    expect(screen.getByRole("button", { name: "Next" })).toBeInTheDocument();
  });

  it("never sends an entered credential to the sample server", async () => {
    renderPage();
    fireEvent.change(screen.getByLabelText("Header"), { target: { value: "Authorization" } });
    fireEvent.change(screen.getByLabelText("Value"), { target: { value: "secret" } });
    fireEvent.click(screen.getByRole("button", { name: "Try with sample URL" }));
    await screen.findByText("lookup_order");
    expect(hoisted.fetchInfo.mutateAsync.mock.calls[0][0].body).toEqual({
      url: SAMPLE_MCP_SERVER_URL,
    });
    expect(screen.getByLabelText("Header")).toHaveValue("");
    expect(screen.getByLabelText("Value")).toHaveValue("");
  });

  it("waits for the fetch button when the user types a URL", () => {
    renderPage();
    fireEvent.change(screen.getByLabelText("MCP server URL"), {
      target: { value: "https://mcp.example.com/mcp" },
    });
    expect(hoisted.fetchInfo.mutateAsync).not.toHaveBeenCalled();
    expect(screen.getByRole("button", { name: "Fetch server info" })).toBeEnabled();
  });

  it("asks for the server info again after the URL changes", async () => {
    renderPage();
    fireEvent.change(screen.getByLabelText("MCP server URL"), {
      target: { value: "https://a.example.com/mcp" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Fetch server info" }));
    await screen.findByText("lookup_order");
    fireEvent.change(screen.getByLabelText("MCP server URL"), {
      target: { value: "https://b.example.com/mcp" },
    });
    expect(screen.queryByText("lookup_order")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Next" })).not.toBeInTheDocument();
  });

  it.each([
    ["succeeds", () => Promise.resolve(info)],
    ["fails", () => Promise.reject(new Error("refused"))],
  ])("ignores a fetch that %s after its credential was changed", async (_, settle) => {
    let finish!: () => void;
    hoisted.fetchInfo.mutateAsync.mockReturnValue(
      new Promise<void>((resolve) => { finish = resolve; }).then(settle),
    );
    renderPage();
    fireEvent.change(screen.getByLabelText("MCP server URL"), {
      target: { value: "https://mcp.example.com/mcp" },
    });
    fireEvent.change(screen.getByLabelText("Header"), { target: { value: "X-Key" } });
    fireEvent.change(screen.getByLabelText("Value"), { target: { value: "old" } });
    fireEvent.click(screen.getByRole("button", { name: "Fetch server info" }));
    fireEvent.change(screen.getByLabelText("Value"), { target: { value: "new" } });
    await act(async () => finish());
    expect(screen.queryByText("lookup_order")).not.toBeInTheDocument();
    expect(screen.queryByText("refused")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Next" })).not.toBeInTheDocument();
  });

  it("aborts a fetch when its URL changes, and when the page is left", () => {
    hoisted.fetchInfo.mutateAsync.mockReturnValue(new Promise(() => undefined));
    const { unmount } = renderPage();
    const fetchFrom = (url: string) => {
      fireEvent.change(screen.getByLabelText("MCP server URL"), { target: { value: url } });
      fireEvent.click(screen.getByRole("button", { name: "Fetch server info" }));
      return hoisted.fetchInfo.mutateAsync.mock.lastCall?.[0].signal as AbortSignal;
    };
    const first = fetchFrom("https://a.example.com/mcp");
    expect(first.aborted).toBe(false);
    const second = fetchFrom("https://b.example.com/mcp");
    expect(first.aborted).toBe(true);
    expect(second.aborted).toBe(false);
    unmount();
    expect(second.aborted).toBe(true);
  });

  it("shows why the fetch failed", async () => {
    hoisted.fetchInfo.mutateAsync.mockRejectedValue({ message: "the MCP server refused the credential" });
    renderPage();
    fireEvent.change(screen.getByLabelText("MCP server URL"), {
      target: { value: "https://mcp.example.com/mcp" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Fetch server info" }));
    expect(await screen.findByText("the MCP server refused the credential")).toBeInTheDocument();
    expect(hoisted.create.mutateAsync).not.toHaveBeenCalled();
  });

  it("waits for a module's step and runs it once the server is registered", async () => {
    const afterRegister = vi.fn().mockResolvedValue(undefined);
    const Panel = ({ onChange }: MCPServerRegisterPanelProps) => (
      <>
        <button onClick={() => onChange({ ready: false, afterRegister })}>Turn on</button>
        <button onClick={() => onChange({ ready: true, afterRegister })}>Complete</button>
      </>
    );
    hoisted.panels = [{ moduleName: "gateway", component: Panel }];
    renderPage();
    fireEvent.change(screen.getByLabelText("MCP server URL"), {
      target: { value: "https://mcp.example.com/mcp" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Fetch server info" }));
    fireEvent.click(await screen.findByRole("button", { name: "Next" }));

    const register = screen.getByRole("button", { name: "Register" });
    fireEvent.click(screen.getByRole("button", { name: "Turn on" }));
    expect(register).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "Complete" }));
    expect(register).toBeEnabled();

    fireEvent.click(register);
    await waitFor(() =>
      expect(afterRegister).toHaveBeenCalledWith({ id: "orders", name: "orders", version: "v1.2.0" }),
    );
    expect(await screen.findByText("at /org/acme/mcp-servers/view/orders")).toBeInTheDocument();
  });

  it("still opens the server when a module's step fails", async () => {
    const Panel = ({ onChange }: MCPServerRegisterPanelProps) => (
      <button
        onClick={() =>
          onChange({ ready: true, afterRegister: () => Promise.reject(new Error("no gateway")) })
        }
      >
        Complete
      </button>
    );
    hoisted.panels = [{ moduleName: "gateway", component: Panel }];
    renderPage();
    fireEvent.change(screen.getByLabelText("MCP server URL"), {
      target: { value: "https://mcp.example.com/mcp" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Fetch server info" }));
    fireEvent.click(await screen.findByRole("button", { name: "Next" }));
    fireEvent.click(screen.getByRole("button", { name: "Complete" }));
    fireEvent.click(screen.getByRole("button", { name: "Register" }));
    expect(await screen.findByText("at /org/acme/mcp-servers/view/orders")).toBeInTheDocument();
  });

  it("registers into the project the page is in, and hands it to the module's step", async () => {
    const Panel = ({ projectId }: MCPServerRegisterPanelProps) => <div>{`panel in ${projectId}`}</div>;
    hoisted.panels = [{ moduleName: "gateway", component: Panel }];
    renderWithProviders(<RegisterMCPServer />, {
      path: "/org/acme/project/web/mcp-servers/add",
      route: "/org/:orgId/project/:projectId/mcp-servers/add",
    });
    fireEvent.change(screen.getByLabelText("MCP server URL"), {
      target: { value: "https://mcp.example.com/mcp" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Fetch server info" }));
    fireEvent.click(await screen.findByRole("button", { name: "Next" }));
    expect(screen.getByText("panel in web")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Register" }));
    await waitFor(() => expect(hoisted.create.mutateAsync).toHaveBeenCalled());
    expect(hoisted.create.mutateAsync.mock.calls[0][0].body.projectName).toBe("web");
    expect(
      await screen.findByText("at /org/acme/project/web/mcp-servers/view/orders"),
    ).toBeInTheDocument();
  });

  it("sends users without write access back to the list", () => {
    renderPage({ mcp_server_create: false });
    expect(screen.getByText("at /org/acme/mcp-servers")).toBeInTheDocument();
  });
});
