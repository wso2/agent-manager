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

import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

// These pages render real MUI forms, which can be slow on a busy CI runner.
vi.setConfig({ testTimeout: 30000 });

const hoisted = vi.hoisted(() => ({
  create: { mutateAsync: vi.fn(), isPending: false },
  fetchInfo: { mutateAsync: vi.fn(), isPending: false },
  gateways: { data: { gateways: [] as unknown[] }, isLoading: false, error: null },
}));

vi.mock("@agent-management-platform/api-client", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useCreateMCPProxy: () => hoisted.create,
  useFetchMCPServerInfo: () => hoisted.fetchInfo,
  useListGateways: () => hoisted.gateways,
}));
vi.mock("@agent-management-platform/shared-component", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useUnsavedChangesGuard: () => ({ allowNavigation: (fn: () => void) => fn() }),
}));
vi.mock("./proxyName", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  randomNameSuffix: () => "abcde",
}));

import { AddMCPProxyForm } from "./AddMCPProxyForm";

const URL = "https://mcp.example.com/mcp";
const Location = () => <div data-testid="location">{useLocation().pathname}</div>;
const onCancel = vi.fn();

const renderForm = (path = "/org/acme/mcp-proxies/add") => {
  const form = <AddMCPProxyForm onCancel={onCancel} />;
  return render(
    <MemoryRouter
      initialEntries={[path]}
      future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
    >
      <Routes>
        <Route path="/org/:orgId/mcp-proxies/add" element={form} />
        <Route path="/org/:orgId/project/:projectId/mcp-proxies/add" element={form} />
        <Route path="*" element={<Location />} />
      </Routes>
    </MemoryRouter>,
  );
};

const type = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });

/** Fetches the server's info and moves on to naming the proxy. */
const openDetails = async () => {
  type("MCP server URL", ` ${URL} `);
  fireEvent.click(screen.getByRole("button", { name: "Fetch server info" }));
  fireEvent.click(await screen.findByRole("button", { name: "Next" }));
};

const createButton = () => screen.getByRole("button", { name: "Create MCP proxy" });
const createdBody = () => hoisted.create.mutateAsync.mock.calls[0][0].body;

const gateway = (name: string, displayName: string, overrides = {}) => ({
  uuid: `uuid-${name}`,
  name,
  displayName,
  gatewayType: "EGRESS",
  environments: [{ id: "env-dev", name: "dev" }],
  ...overrides,
});

beforeEach(() => {
  onCancel.mockReset();
  hoisted.create.mutateAsync.mockReset().mockResolvedValue({ id: "created" });
  hoisted.fetchInfo.mutateAsync.mockReset().mockResolvedValue({
    serverInfo: { name: "GitHub Server", version: "v2.1.0" },
    tools: [{ name: "list_issues" }],
    supportedVersions: ["2025-11-25"],
  });
  hoisted.gateways.data.gateways = [gateway("dev-gw", "Dev Gateway")];
});

describe("AddMCPProxyForm", () => {
  it("creates a proxy from a URL and its credential, without an MCP server", async () => {
    renderForm();
    expect(screen.queryByRole("button", { name: "Next" })).not.toBeInTheDocument();
    type("Header", "X-Key");
    type("Value", "secret");
    type("MCP server URL", URL);
    fireEvent.click(screen.getByRole("button", { name: "Fetch server info" }));
    expect(await screen.findByText("list_issues")).toBeInTheDocument();
    const auth = { type: "api-key", header: "X-Key", value: "secret" };
    expect(hoisted.fetchInfo.mutateAsync).toHaveBeenCalledWith({
      params: { orgName: "acme" },
      body: { url: URL, auth },
      signal: expect.any(AbortSignal),
    });

    fireEvent.click(screen.getByRole("button", { name: "Next" }));
    // What the server reported is the starting point.
    expect(screen.getByLabelText("Name")).toHaveValue("GitHub Server-proxy-abcde");
    expect(screen.getByLabelText("Version")).toHaveValue("2.1.0");
    expect(screen.getByLabelText("Target")).toHaveValue(URL);
    type("Description (optional)", "  Code tools  ");
    fireEvent.click(createButton());

    await waitFor(() => expect(hoisted.create.mutateAsync).toHaveBeenCalledTimes(1));
    expect(hoisted.create.mutateAsync).toHaveBeenCalledWith({
      params: { orgName: "acme" },
      body: {
        id: "github-server-proxy-abcde",
        name: "GitHub Server-proxy-abcde",
        version: "2.1.0",
        description: "Code tools",
        context: "/default/github-server-proxy-abcde",
        projectName: undefined,
        endpoints: [
          {
            id: "endpoint-1",
            security: {
              enabled: true,
              apiKey: { enabled: true, key: "X-API-Key", in: "header" },
            },
            gateways: ["dev-gw"],
            upstream: { main: { url: URL, auth } },
          },
        ],
      },
    });
    expect(createdBody()).not.toHaveProperty("mcpServer");
    expect(await screen.findByTestId("location")).toHaveTextContent(
      "/org/acme/mcp-proxies/view/created",
    );
  });

  it("creates the proxy in the project the page is in", async () => {
    renderForm("/org/acme/project/web/mcp-proxies/add");
    await openDetails();
    // The gateway puts the project in front of the context itself.
    expect(screen.getByLabelText("Context (optional)")).toHaveValue("/github-server-proxy-abcde");
    expect(screen.getByText("Served under /web")).toBeInTheDocument();
    fireEvent.click(createButton());
    expect(await screen.findByTestId("location")).toHaveTextContent(
      "/org/acme/project/web/mcp-proxies/view/created",
    );
    expect(createdBody()).toMatchObject({
      projectName: "web",
      endpoints: [{ upstream: { main: { url: URL } } }],
    });
  });

  it("derives the handle and context from the name until they are edited", async () => {
    renderForm();
    await openDetails();
    type("Name", "My Docs");
    expect(screen.getByLabelText("Handle")).toHaveValue("my-docs");
    expect(screen.getByLabelText("Context (optional)")).toHaveValue("/default/my-docs");

    fireEvent.click(screen.getByRole("button", { name: "Edit handle" }));
    type("Handle", "Team Docs-");
    type("Name", "Renamed");
    expect(screen.getByLabelText("Handle")).toHaveValue("team-docs-");
    fireEvent.click(createButton());
    await waitFor(() => expect(hoisted.create.mutateAsync).toHaveBeenCalled());
    expect(createdBody()).toMatchObject({ id: "team-docs", name: "Renamed" });
  });

  it("needs a name the server didn't report, and starts at 1.0.0 without a semantic version", async () => {
    hoisted.fetchInfo.mutateAsync.mockResolvedValue({ serverInfo: { version: "beta" } });
    renderForm();
    await openDetails();
    expect(screen.getByLabelText("Version")).toHaveValue("1.0.0");
    expect(createButton()).toBeDisabled();
    type("Name", "Docs");
    expect(createButton()).toBeEnabled();
  });

  it("checks the version and the handle", async () => {
    renderForm();
    await openDetails();
    type("Version", "v-one");
    expect(screen.getByText("Use a semantic version, e.g. 0.0.1")).toBeInTheDocument();
    expect(createButton()).toBeDisabled();
    type("Version", "");
    expect(screen.getByText("Version is required")).toBeInTheDocument();
    type("Version", "1.0.0");

    type("Name", "a".repeat(101));
    expect(
      screen.getByText("Handle must be at most 100 characters (currently 101)."),
    ).toBeInTheDocument();
    type("Name", "\u6587\u6863");
    expect(screen.getByText("Enter a handle with letters or digits.")).toBeInTheDocument();
    expect(createButton()).toBeDisabled();
  });

  it("shows why the fetch failed and goes no further", async () => {
    hoisted.fetchInfo.mutateAsync.mockRejectedValue({ message: "the URL is not reachable" });
    renderForm();
    type("MCP server URL", URL);
    fireEvent.click(screen.getByRole("button", { name: "Fetch server info" }));
    expect(await screen.findByText("the URL is not reachable")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Next" })).not.toBeInTheDocument();
  });

  it("stays on the form, with its values, when the create fails", async () => {
    hoisted.create.mutateAsync.mockRejectedValue(new Error("in use"));
    renderForm();
    await openDetails();
    type("Name", "Docs");
    fireEvent.click(createButton());
    await waitFor(() => expect(hoisted.create.mutateAsync).toHaveBeenCalled());
    expect(screen.getByLabelText("Name")).toHaveValue("Docs");
    // Going back to the URL keeps them too.
    fireEvent.click(screen.getByRole("button", { name: "Back" }));
    fireEvent.click(screen.getByRole("button", { name: "Next" }));
    expect(screen.getByLabelText("Name")).toHaveValue("Docs");
  });

  it("deploys to the gateway picked among several", async () => {
    hoisted.gateways.data.gateways = [gateway("dev-gw", "Dev Gateway"), gateway("eu-gw", "EU Gateway")];
    renderForm();
    await openDetails();
    // More than one candidate: nothing is picked for the user.
    expect(createButton()).toBeDisabled();
    fireEvent.click(screen.getByRole("checkbox", { name: "EU Gateway" }));
    fireEvent.click(createButton());
    await waitFor(() => expect(hoisted.create.mutateAsync).toHaveBeenCalledTimes(1));
    expect(createdBody().endpoints[0].gateways).toEqual(["eu-gw"]);
  });

  it("drops a picked gateway that is no longer offered", async () => {
    const [dev, eu, us] = ["dev", "eu", "us"].map((n) => gateway(`${n}-gw`, n.toUpperCase()));
    hoisted.gateways.data = { gateways: [dev, eu, us] };
    renderForm();
    await openDetails();
    fireEvent.click(screen.getByRole("checkbox", { name: "EU" }));
    expect(createButton()).toBeEnabled();

    hoisted.gateways.data = { gateways: [dev, us] };
    type("Name", "Docs");
    expect(createButton()).toBeDisabled();
    fireEvent.click(screen.getByRole("checkbox", { name: "US" }));
    fireEvent.click(createButton());
    await waitFor(() => expect(hoisted.create.mutateAsync).toHaveBeenCalled());
    expect(createdBody().endpoints[0].gateways).toEqual(["us-gw"]);
  });

  it("checks the length of the handle it sends, not of the draft", async () => {
    renderForm();
    await openDetails();
    fireEvent.click(screen.getByRole("button", { name: "Edit handle" }));
    type("Handle", `${"a".repeat(100)}-`);
    expect(screen.queryByText(/Handle must be at most/)).not.toBeInTheDocument();
    expect(createButton()).toBeEnabled();
  });

  it("cannot create without a gateway", async () => {
    hoisted.gateways.data.gateways = [gateway("in-gw", "Ingress", { gatewayType: "INGRESS" })];
    renderForm();
    await openDetails();
    expect(screen.getByText(/No gateway can serve an MCP proxy yet/)).toBeInTheDocument();
    expect(createButton()).toBeDisabled();
  });

  it("cancels through the onCancel callback", () => {
    renderForm();
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(onCancel).toHaveBeenCalledTimes(1);
  });
});
