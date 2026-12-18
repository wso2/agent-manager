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

import { useRef, useState } from "react";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type {
  MCPProxyIssuerDocument,
  GatewayResponse,
  IdentityProvider,
} from "@agent-management-platform/types";
import {
  MCPExternalIssuerSecurity,
  type MCPExternalIssuerController,
} from "./MCPExternalIssuerSecurity";
vi.hoisted(() => {
  (window as unknown as { __RUNTIME_CONFIG__: unknown }).__RUNTIME_CONFIG__ = {
    authConfig: { baseUrl: "https://thunder.example.com" },
  };
});
const h = vi.hoisted(() => ({
  list: {
    data: {
      list: [] as MCPProxyIssuerDocument[],
      externalAuthConfigured: false,
    },
    isLoading: false,
    error: null as Error | null,
    refetch: vi.fn(),
  },
  providers: {
    data: { list: [] as IdentityProvider[] },
    isLoading: false,
    error: null,
    refetch: vi.fn(),
  },
  gateways: {
    data: { gateways: [] as GatewayResponse[] },
    isLoading: false,
    error: null as Error | null,
    refetch: vi.fn(),
  },
  proxy: {
    data: {
      context: undefined as string | undefined,
      endpoints: [
        {
          id: "edge",
          gateways: ["edge"],
          security: { enabled: true, identity: { enabled: true } },
        },
      ],
    },
    refetch: vi.fn(),
  },
  create: vi.fn(),
  update: vi.fn(),
  remove: vi.fn(),
  endpoint: vi.fn(),
  testing: vi.fn(),
  dirty: vi.fn(),
}));
vi.mock("@agent-management-platform/api-client", async (orig) => ({
  ...(await orig<object>()),
  useListMCPProxyIssuers: () => h.list,
  useListIdentityProviders: () => h.providers,
  useListGateways: () => h.gateways,
  useGetMCPProxy: () => h.proxy,
  useCreateMCPProxyIssuer: () => ({ mutateAsync: h.create }),
  useUpdateMCPProxyIssuer: () => ({ mutateAsync: h.update }),
  useDeleteMCPProxyIssuer: () => ({ mutateAsync: h.remove }),
}));
vi.mock("./MCPTokenTestDrawer", () => ({
  MCPTokenTestDrawer: (props: unknown) => {
    h.testing(props);
    return <div>Token test</div>;
  },
}));

const doc = (
  id = "corp",
  issuer = "https://corp.example.com",
  audience: string | null = null,
): MCPProxyIssuerDocument => ({
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "MCPProxyIssuer",
  metadata: { name: id },
  spec: { issuer, audience, tools: [] },
  status: {
    revision: "r1",
    effectiveAudiences: [
      { environment: "dev", audience: audience ?? "https://mcp.example.com/ledger/mcp" },
    ],
  },
});
function Harness({
  readonly = false,
  legacy = false,
  toolNames = ["read", "write"],
  deploymentNote,
}: {
  readonly?: boolean;
  legacy?: boolean;
  toolNames?: string[];
  deploymentNote?: string;
}) {
  const controller = useRef<MCPExternalIssuerController | null>(null);
  const [failure, setFailure] = useState("");
  const [discards, setDiscards] = useState(0);
  return (
    <>
      <MCPExternalIssuerSecurity
        orgName="org"
        proxyId="ledger"
        selectedEndpointId="edge"
        gatewayNames={["edge"]}
        tools={toolNames}
        canWrite={!readonly}
        legacyAvailable={legacy}
        controllerRef={controller}
        onDirtyChange={h.dirty}
        onExternalModeChange={() => {}}
        deploymentNote={deploymentNote}
      />
      <button
        onClick={() =>
          void (async () => {
            setFailure("");
            try {
              await controller.current!.save();
              await h.endpoint();
              controller.current!.complete();
            } catch (e) {
              setFailure((e as Error).message);
            }
          })()
        }
      >
        Save
      </button>
      <button
        onClick={() =>
          void (async () => {
            await controller.current!.discard();
            // The result line is the harness's own: clear it, so what is left is the editor's.
            setFailure("");
            setDiscards((n) => n + 1);
          })()
        }
      >
        Discard
      </button>
      <div data-testid="discards">{discards}</div>
      <div data-testid="result">{failure}</div>
    </>
  );
}
const click = (name: string) => fireEvent.click(screen.getByRole("button", { name }));
const addClaim = (key: string, value: string, toolNames = ["read"]) => {
  click("Create claim");
  fireEvent.change(screen.getByLabelText("Claim key"), { target: { value: key } });
  fireEvent.change(screen.getByLabelText("Value", { exact: true }), { target: { value } });
  for (const tool of toolNames) {
    const input = screen.getByRole("combobox", { name: "Tools" });
    fireEvent.change(input, { target: { value: tool } });
    fireEvent.click(screen.getByRole("option", { name: tool }));
  }
  fireEvent.click(screen.getAllByRole("button", { name: "Create claim" }).slice(-1)[0]);
};
beforeEach(() => {
  vi.clearAllMocks();
  h.list.data.list = [];
  h.list.data.externalAuthConfigured = false;
  h.list.isLoading = false;
  h.list.error = null;
  h.gateways.error = null;
  h.providers.data.list = [
    { id: "corp", displayName: "Corp", type: "oauth2", tokenEndpoint: "", issuer: "https://corp.example.com", keyProperties: [] },
    { id: "partner", displayName: "Partner", type: "oauth2", tokenEndpoint: "", issuer: "https://partner.example.com", keyProperties: [] },
  ];
  h.gateways.data.gateways = [
    {
      uuid: "gw-edge",
      name: "edge",
      vhost: "https://gateway.example.com",
      environments: [{ id: "dev", name: "dev" }],
    } as GatewayResponse,
  ];
  h.proxy.data.context = undefined;
  h.proxy.data.endpoints = [
    { id: "edge", gateways: ["edge"], security: { enabled: true, identity: { enabled: true } } },
  ];
  h.list.refetch.mockImplementation(async () => ({ data: h.list.data }));
  h.providers.refetch.mockImplementation(async () => ({ data: h.providers.data }));
  h.gateways.refetch.mockImplementation(async () => ({ data: h.gateways.data }));
  h.proxy.refetch.mockImplementation(async () => ({ data: h.proxy.data }));
  h.create.mockImplementation(async ({ body }) => {
    const created = { ...body, metadata: { name: `created-${h.list.data.list.length}` }, status: { revision: "r1" } };
    h.list.data.list = [...h.list.data.list, created];
    return created;
  });
  h.update.mockImplementation(async ({ body }) => {
    const updated = { ...body, status: { revision: "r2" } };
    h.list.data.list = h.list.data.list.map((d) =>
      d.metadata.name === body.metadata.name ? updated : d,
    );
    return updated;
  });
  h.remove.mockImplementation(async ({ params }) => {
    h.list.data.list = h.list.data.list.filter((d) => d.metadata.name !== params.issuerId);
  });
  h.endpoint.mockResolvedValue(undefined);
});
describe("unified OAuth draft", () => {
  it("shows saved claim options when tools load after issuer settings", async () => {
    const existing = doc();
    existing.spec.tools = [
      { name: "read", claims: [{ claim: "scope", values: ["read"] }] },
    ];
    h.list.data.list = [existing];
    const view = render(<Harness toolNames={[]} />);
    await screen.findByRole("checkbox", { name: "Corp" });
    view.rerender(<Harness toolNames={["read", "write"]} />);
    fireEvent.click(screen.getByRole("tab", { name: "Claims" }));
    expect(screen.getByText("scope: read")).toBeInTheDocument();
  });
  it("hydrates async data without writes or dirty state", async () => {
    h.list.isLoading = true;
    const view = render(<Harness />);
    expect(screen.getByLabelText("Loading OAuth settings")).toBeInTheDocument();
    h.list.isLoading = false;
    h.list.data.list = [doc()];
    view.rerender(<Harness />);
    expect(await screen.findByRole("checkbox", { name: "Corp" })).toBeChecked();
    expect(screen.getByText("Registered public URL for edge: https://gateway.example.com")).toBeInTheDocument();
    expect(screen.getByLabelText("Audience")).toHaveValue("https://mcp.example.com/ledger/mcp");
    expect(h.dirty).toHaveBeenLastCalledWith(false);
    expect(h.create).not.toHaveBeenCalled();
  });
  it("groups values by key, reuses options on multiple tools and saves once", async () => {
    render(<Harness />);
    fireEvent.click(await screen.findByRole("checkbox", { name: "Corp" }));
    addClaim("scope", "read");
    addClaim("scope", "admin");
    addClaim("roles", "reader", ["read", "write"]);
    expect(h.create).not.toHaveBeenCalled();
    click("Save");
    await waitFor(() => expect(h.endpoint).toHaveBeenCalledOnce());
    const body = h.create.mock.calls[0][0].body;
    expect(body.metadata.name).toBe("issuer");
    expect(body.spec.tools).toEqual([
      {
        name: "read",
        claims: [
          { claim: "scope", values: ["read", "admin"] },
          { claim: "roles", values: ["reader"] },
        ],
      },
      { name: "write", claims: [{ claim: "roles", values: ["reader"] }] },
    ]);
    expect(h.dirty).toHaveBeenLastCalledWith(false);
  });
  it("edits a claim and its tool assignments without leaving the old rule", async () => {
    render(<Harness />);
    fireEvent.click(await screen.findByRole("checkbox", { name: "Corp" }));
    addClaim("roles", "reader", ["read", "write"]);
    fireEvent.click(screen.getByRole("tab", { name: "Claims" }));
    fireEvent.click(screen.getByRole("button", { name: /Edit roles: reader/ }));
    fireEvent.change(screen.getByLabelText("Claim key"), { target: { value: "team" } });
    fireEvent.change(screen.getByLabelText("Value", { exact: true }), { target: { value: "finance" } });
    click("Save claim");
    click("Save");
    await waitFor(() => expect(h.endpoint).toHaveBeenCalledOnce());
    expect(h.create.mock.calls[0][0].body.spec.tools).toEqual([
      { name: "read", claims: [{ claim: "team", values: ["finance"] }] },
      { name: "write", claims: [{ claim: "team", values: ["finance"] }] },
    ]);
  });
  it("edits a claim loaded from an existing issuer", async () => {
    const existing = doc();
    existing.spec.tools = [
      { name: "read", claims: [{ claim: "roles", values: ["reader"] }] },
      { name: "write", claims: [{ claim: "roles", values: ["reader"] }] },
    ];
    h.list.data.list = [existing];
    render(<Harness />);
    await screen.findByRole("checkbox", { name: "Corp" });
    fireEvent.click(screen.getByRole("tab", { name: "Claims" }));
    fireEvent.click(screen.getByRole("button", { name: /Edit roles: reader/ }));
    expect(screen.getByLabelText("Value", { exact: true })).toHaveValue("reader");
    fireEvent.change(screen.getByLabelText("Value", { exact: true }), {
      target: { value: "admin" },
    });
    click("Save claim");
    click("Save");
    await waitFor(() => expect(h.endpoint).toHaveBeenCalledOnce());
    expect(h.update.mock.calls[0][0].body.spec.tools).toEqual([
      { name: "read", claims: [{ claim: "roles", values: ["admin"] }] },
      { name: "write", claims: [{ claim: "roles", values: ["admin"] }] },
    ]);
  });
  it("deletes a claim from every assigned tool", async () => {
    const existing = doc();
    existing.spec.tools = [
      { name: "read", claims: [{ claim: "scope", values: ["read", "admin"] }] },
      { name: "write", claims: [{ claim: "scope", values: ["read"] }] },
    ];
    h.list.data.list = [existing];
    render(<Harness />);
    await screen.findByRole("checkbox", { name: "Corp" });
    fireEvent.click(screen.getByRole("tab", { name: "Claims" }));
    fireEvent.click(screen.getByRole("button", { name: "Delete scope: read" }));
    click("Save");
    await waitFor(() => expect(h.endpoint).toHaveBeenCalledOnce());
    expect(h.update.mock.calls[0][0].body.spec.tools).toEqual([
      { name: "read", claims: [{ claim: "scope", values: ["admin"] }] },
    ]);
  });
  it("keeps a claim available after its last tool assignment is removed, then prunes it on save", async () => {
    const existing = doc();
    existing.spec.tools = [
      { name: "read", claims: [{ claim: "scope", values: ["read"] }] },
    ];
    h.list.data.list = [existing];
    render(<Harness />);
    await screen.findByRole("checkbox", { name: "Corp" });
    fireEvent.keyDown(screen.getByRole("combobox", { name: "Claims for read" }), {
      key: "Backspace",
    });
    fireEvent.click(screen.getByRole("tab", { name: "Claims" }));
    expect(screen.getByText("scope: read")).toBeInTheDocument();
    expect(screen.getByText("Unassigned (removed on save)")).toBeInTheDocument();
    click("Save");
    await waitFor(() => expect(h.endpoint).toHaveBeenCalledOnce());
    expect(h.update.mock.calls[0][0].body.spec.tools).toEqual([]);
    expect(screen.queryByText("scope: read")).not.toBeInTheDocument();
  });
  it("can reassign an unassigned claim to another tool before saving", async () => {
    const existing = doc();
    existing.spec.tools = [
      { name: "read", claims: [{ claim: "scope", values: ["read"] }] },
    ];
    h.list.data.list = [existing];
    render(<Harness />);
    await screen.findByRole("checkbox", { name: "Corp" });
    fireEvent.keyDown(screen.getByRole("combobox", { name: "Claims for read" }), {
      key: "Backspace",
    });
    const target = screen.getByRole("combobox", { name: "Claims for write" });
    fireEvent.change(target, { target: { value: "scope" } });
    fireEvent.click(screen.getByRole("option", { name: "scope: read" }));
    click("Save");
    await waitFor(() => expect(h.endpoint).toHaveBeenCalledOnce());
    expect(h.update.mock.calls[0][0].body.spec.tools).toEqual([
      { name: "write", claims: [{ claim: "scope", values: ["read"] }] },
    ]);
  });
  it("offers each organization issuer once, on every selected gateway", async () => {
    h.proxy.data.endpoints.push({
      id: "other",
      gateways: ["second"],
      security: { enabled: true, identity: { enabled: true } },
    });
    h.gateways.data.gateways.push({
      uuid: "gw-second",
      name: "second",
      environments: [],
    } as unknown as GatewayResponse);
    h.providers.data.list.push({
      id: "corp-second",
      displayName: "Corp second",
      type: "oauth2",
      tokenEndpoint: "",
      issuer: "https://corp.example.com",
      keyProperties: [],
    });
    render(<Harness />);
    expect(await screen.findByRole("checkbox", { name: "Corp" })).toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: "Partner" })).toBeInTheDocument();
    expect(screen.queryByRole("checkbox", { name: "Corp second" })).not.toBeInTheDocument();
    expect(screen.getByText("Issuer selection applies to all endpoints.")).toBeInTheDocument();
  });
  it("leaves out the platform identity provider, which the API refuses", async () => {
    h.providers.data.list.push({
      id: "platform",
      displayName: "Platform",
      type: "thunderid",
      tokenEndpoint: "",
      issuer: "https://thunder.example.com/",
      keyProperties: [],
    });
    render(<Harness />);
    expect(await screen.findByRole("checkbox", { name: "Corp" })).toBeInTheDocument();
    expect(screen.queryByRole("checkbox", { name: "Platform" })).not.toBeInTheDocument();
  });
  it("keeps each issuer's own rules and other endpoint tools", async () => {
    const a = doc(),
      b = doc("partner", "https://partner.example.com");
    a.spec.tools = [
      { name: "read", claims: [{ claim: "roles", values: ["reader"] }] },
      { name: "hidden", claims: [{ claim: "team", values: ["A"] }] },
    ];
    b.spec.tools = [
      { name: "read", claims: [{ claim: "scope", values: ["read"] }] },
      { name: "hidden", claims: [{ claim: "team", values: ["B"] }] },
    ];
    h.list.data.list = [a, b];
    render(<Harness />);
    await screen.findByRole("checkbox", { name: "Corp" });
    expect(screen.getAllByText("roles: reader").length).toBeGreaterThan(0);
    expect(screen.queryAllByText("scope: read")).toHaveLength(0);
    click("Save");
    await waitFor(() => expect(h.endpoint).toHaveBeenCalledOnce());
    expect(h.update).not.toHaveBeenCalled();
    // Open the Partner panel by its header chip (Corp comes first).
    fireEvent.click(screen.getAllByText("Tools with claims: 1", { selector: "span" })[1]);
    expect((await screen.findAllByText("scope: read")).length).toBeGreaterThan(0);
    expect(screen.queryAllByText("roles: reader")).toHaveLength(0);
    fireEvent.click(screen.getByRole("tab", { name: "Claims" }));
    click("Edit scope: read");
    fireEvent.change(screen.getByLabelText("Value", { exact: true }), { target: { value: "write" } });
    click("Save claim");
    click("Save");
    await waitFor(() => expect(h.update).toHaveBeenCalledOnce());
    const body = h.update.mock.calls[0][0].body;
    expect(body.metadata.name).toBe("partner");
    expect(body.spec.tools).toEqual([
      { name: "hidden", claims: [{ claim: "team", values: ["B"] }] },
      { name: "read", claims: [{ claim: "scope", values: ["write"] }] },
    ]);
  });
  it("opens an empty panel for a newly selected issuer and saves only its rules", async () => {
    const a = doc();
    a.spec.tools = [{ name: "read", claims: [{ claim: "roles", values: ["reader"] }] }];
    h.list.data.list = [a];
    render(<Harness />);
    fireEvent.click(await screen.findByRole("checkbox", { name: "Partner" }));
    expect(screen.queryAllByText("roles: reader")).toHaveLength(0);
    addClaim("scope", "write", ["write"]);
    click("Save");
    await waitFor(() => expect(h.endpoint).toHaveBeenCalledOnce());
    expect(h.update).not.toHaveBeenCalled();
    expect(h.create.mock.calls[0][0].body.spec).toMatchObject({
      issuer: "https://partner.example.com",
      tools: [{ name: "write", claims: [{ claim: "scope", values: ["write"] }] }],
    });
  });
  it("never silently flattens inherited audiences and tests each issuer's real audience", async () => {
    h.list.data.list = [
      doc("corp", "https://corp.example.com", "api://A"),
      doc("partner", "https://partner.example.com", "api://B"),
    ];
    render(<Harness />);
    await screen.findByRole("checkbox", { name: "Corp" });
    expect(h.dirty).toHaveBeenLastCalledWith(false);
    click("Test a token");
    const props = h.testing.mock.calls[h.testing.mock.calls.length - 1]![0];
    expect(props.issuerOptions[1].status.effectiveAudiences[0].audience).toBe("api://B");
    click("Save");
    await waitFor(() =>
      expect(screen.getByTestId("result")).toHaveTextContent("Remove issuers until one remains"),
    );
    expect(h.update).not.toHaveBeenCalled();
    expect(screen.getByRole("button", { name: "Use default audience" })).toBeDisabled();
  });
  it("can remove an issuer to resolve conflicting saved audiences", async () => {
    h.list.data.list = [
      doc("corp", "https://corp.example.com", "api://A"),
      doc("partner", "https://partner.example.com", "api://B"),
    ];
    render(<Harness />);
    fireEvent.click(await screen.findByRole("checkbox", { name: "Partner" }));
    click("Save");
    await waitFor(() => expect(h.endpoint).toHaveBeenCalledOnce());
    expect(h.remove).toHaveBeenCalledOnce();
    expect(h.update).not.toHaveBeenCalled();
  });
  it("keeps partial progress and retries only remaining issuer writes", async () => {
    render(<Harness />);
    fireEvent.click(await screen.findByRole("checkbox", { name: "Corp" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "Partner" }));
    const normal = h.create.getMockImplementation()!;
    h.create.mockImplementationOnce(normal).mockRejectedValueOnce(new Error("offline"));
    click("Save");
    expect(await screen.findByTestId("result")).toHaveTextContent("Partial save");
    expect(h.endpoint).not.toHaveBeenCalled();
    click("Save");
    await waitFor(() => expect(h.endpoint).toHaveBeenCalledOnce());
    expect(h.create).toHaveBeenCalledTimes(3);
  });
  it("rejects whole-set concurrent changes before any write", async () => {
    h.list.data.list = [doc("corp", "https://corp.example.com", "api://old")];
    render(<Harness />);
    await screen.findByRole("checkbox", { name: "Corp" });
    click("Use default audience");
    h.list.data.list = [...h.list.data.list, doc("new", "https://new.example.com")];
    click("Save");
    await waitFor(() =>
      expect(screen.getByTestId("result")).toHaveTextContent("changed on the server"),
    );
    expect(h.update).not.toHaveBeenCalled();
  });
  it("shows the audience read-only, built from the gateway before the first save", async () => {
    h.gateways.data.gateways[0].vhost = "gw.example.com/";
    render(<Harness />);
    await screen.findByRole("checkbox", { name: "Corp" });
    const audience = screen.getByLabelText("Audience");
    expect(audience).toHaveValue("https://gw.example.com/mcp");
    expect(audience).toHaveAttribute("readonly");
  });
  it("prefers the saved audience and Discard reloads the saved draft", async () => {
    h.list.data.list = [doc("corp", "https://corp.example.com", "api://custom")];
    h.gateways.data.gateways[0].vhost = "gw.example.com";
    h.proxy.data.context = "/wiki/";
    render(<Harness />);
    await screen.findByRole("checkbox", { name: "Corp" });
    expect(screen.getByLabelText("Audience")).toHaveValue("api://custom");
    click("Use default audience");
    expect(screen.getByLabelText("Audience")).toHaveValue("https://gw.example.com/wiki/mcp");
    click("Discard");
    await waitFor(() => expect(screen.getByLabelText("Audience")).toHaveValue("api://custom"));
  });
  it("has no mutable controls for read-only users", async () => {
    h.list.data.list = [doc()];
    render(<Harness readonly />);
    expect(await screen.findByRole("checkbox", { name: "Corp" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Create claim" })).toBeDisabled();
  });
  it("keeps the separate Thunder path and refuses mixing", async () => {
    render(<Harness legacy />);
    expect(await screen.findByRole("checkbox", { name: "Agent Identity (Thunder)" })).toBeChecked();
    fireEvent.click(screen.getByRole("checkbox", { name: "Corp" }));
    expect(screen.getByRole("checkbox", { name: "Agent Identity (Thunder)" })).not.toBeChecked();
    expect(screen.getByRole("checkbox", { name: "Agent Identity (Thunder)" })).toBeDisabled();
  });
  it("saves a Thunder edit while issuer authorization is still off", async () => {
    render(<Harness legacy />);
    expect(await screen.findByRole("checkbox", { name: "Agent Identity (Thunder)" })).toBeChecked();
    click("Save");
    await waitFor(() => expect(h.endpoint).toHaveBeenCalledOnce());
    expect(h.create).not.toHaveBeenCalled();
  });
  it("refuses a Thunder edit once issuer authorization was configured meanwhile", async () => {
    render(<Harness legacy />);
    expect(await screen.findByRole("checkbox", { name: "Agent Identity (Thunder)" })).toBeChecked();
    // Another client added and removed the last issuer: the list is empty but the mode changed.
    h.list.data.externalAuthConfigured = true;
    click("Save");
    expect(await screen.findByTestId("result")).toHaveTextContent("configured meanwhile");
    expect(h.endpoint).not.toHaveBeenCalled();
  });
  it("keeps external authorization after the last issuer was removed through the API", async () => {
    h.list.data.externalAuthConfigured = true;
    render(<Harness legacy />);
    expect(await screen.findByRole("checkbox", { name: "Agent Identity (Thunder)" })).not.toBeChecked();
    expect(screen.getByRole("checkbox", { name: "Agent Identity (Thunder)" })).toBeDisabled();
  });
  it("can save when the user cannot read gateway details", async () => {
    h.gateways.error = new Error("forbidden");
    h.gateways.refetch.mockRejectedValue(new Error("forbidden"));
    render(<Harness />);
    fireEvent.click(await screen.findByRole("checkbox", { name: "Corp" }));
    click("Save");
    await waitFor(() => expect(h.endpoint).toHaveBeenCalledOnce());
  });
  it("sends the read revision when replacing issuer rules", async () => {
    h.list.data.list = [doc()];
    render(<Harness />);
    await screen.findByRole("checkbox", { name: "Corp" });
    addClaim("scope", "read");
    click("Save");
    await waitFor(() => expect(h.update).toHaveBeenCalledOnce());
    expect(h.update.mock.calls[0][0].revision).toBe("r1");
  });
  it("reconciles a create that committed before the server returned an error", async () => {
    const normal = h.create.getMockImplementation()!;
    h.create.mockImplementationOnce(async (request) => {
      await normal(request);
      throw new Error("saved but gateway not applied");
    });
    render(<Harness />);
    fireEvent.click(await screen.findByRole("checkbox", { name: "Corp" }));
    click("Save");
    expect(await screen.findByTestId("result")).toHaveTextContent("Partial save");
    click("Save");
    await waitFor(() => expect(h.endpoint).toHaveBeenCalledOnce());
    expect(h.create).toHaveBeenCalledOnce();
  });
  it("reconciles an update that committed before the response failed", async () => {
    h.list.data.list = [doc()];
    const normal = h.update.getMockImplementation()!;
    h.update.mockImplementationOnce(async (request) => {
      await normal(request);
      throw new Error("saved but response failed");
    });
    render(<Harness />);
    await screen.findByRole("checkbox", { name: "Corp" });
    addClaim("scope", "read");
    click("Save");
    expect(await screen.findByTestId("result")).toHaveTextContent("could not be confirmed");
    click("Save");
    await waitFor(() => expect(h.endpoint).toHaveBeenCalledOnce());
    // The stored rules are not written again; one unchanged update re-applies the deployment.
    expect(h.update).toHaveBeenCalledTimes(2);
    expect(h.update.mock.calls[1][0].body.spec).toEqual(h.update.mock.calls[0][0].body.spec);
    expect(screen.getByTestId("result")).toHaveTextContent("");
    expect(screen.queryByText(/could not be confirmed/)).not.toBeInTheDocument();
  });
  it("reconciles a delete that committed before the response failed", async () => {
    h.list.data.list = [doc(), doc("partner", "https://partner.example.com")];
    const normal = h.remove.getMockImplementation()!;
    h.remove.mockImplementationOnce(async (request) => {
      await normal(request);
      throw new Error("saved but gateway not applied");
    });
    render(<Harness />);
    fireEvent.click(await screen.findByRole("checkbox", { name: "Partner" }));
    click("Save");
    expect(await screen.findByTestId("result")).toHaveTextContent("Partial save");
    expect(h.remove.mock.calls[0][0].revision).toBe("r1");
    click("Save");
    await waitFor(() => expect(h.endpoint).toHaveBeenCalledOnce());
    expect(h.remove).toHaveBeenCalledOnce();
    // The removal is not repeated; one unchanged update of the issuer that stays re-applies it.
    expect(h.update).toHaveBeenCalledOnce();
    expect(h.update.mock.calls[0][0].params.issuerId).toBe("corp");
  });
  it("rejects an unrelated edit after an update response is lost", async () => {
    h.list.data.list = [doc(), doc("partner", "https://partner.example.com")];
    const normal = h.update.getMockImplementation()!;
    h.update.mockImplementationOnce(async (request) => {
      await normal(request);
      h.list.data.list = h.list.data.list.map((d) => d.metadata.name === "partner"
        ? { ...d, spec: { ...d.spec, audience: "api://other" }, status: { revision: "r3" } } : d);
      throw new Error("response lost");
    });
    render(<Harness />);
    await screen.findByRole("checkbox", { name: "Corp" });
    addClaim("scope", "read");
    click("Save");
    expect(await screen.findByTestId("result")).toHaveTextContent("response lost");
    click("Save");
    await waitFor(() => expect(screen.getByTestId("result")).toHaveTextContent("changed on the server"));
    expect(h.update).toHaveBeenCalledOnce();
    expect(h.endpoint).not.toHaveBeenCalled();
  });
  it("rejects a new issuer after a delete response is lost", async () => {
    h.list.data.list = [doc(), doc("partner", "https://partner.example.com")];
    const normal = h.remove.getMockImplementation()!;
    h.remove.mockImplementationOnce(async (request) => {
      await normal(request);
      h.list.data.list = [...h.list.data.list, doc("new", "https://new.example.com")];
      throw new Error("response lost");
    });
    render(<Harness />);
    fireEvent.click(await screen.findByRole("checkbox", { name: "Partner" }));
    click("Save");
    expect(await screen.findByTestId("result")).toHaveTextContent("response lost");
    click("Save");
    await waitFor(() => expect(screen.getByTestId("result")).toHaveTextContent("changed on the server"));
    expect(h.remove).toHaveBeenCalledOnce();
    expect(h.endpoint).not.toHaveBeenCalled();
  });
  it("keeps failed gateway deployment visible across retries", async () => {
    const normal = h.create.getMockImplementation()!;
    h.create.mockImplementationOnce(async (request) => {
      await normal(request);
      throw { body: { code: "MCP_PROXY_ISSUER_NOT_APPLIED" } };
    });
    render(<Harness />);
    fireEvent.click(await screen.findByRole("checkbox", { name: "Corp" }));
    click("Save");
    expect(await screen.findByTestId("result")).toHaveTextContent("gateway deployment failed");
    click("Save");
    await waitFor(() => expect(h.endpoint).toHaveBeenCalledOnce());
    // The stored issuer is not created again; one unchanged update re-applies the deployment.
    expect(h.create).toHaveBeenCalledOnce();
    expect(h.update).toHaveBeenCalledOnce();
    expect(screen.queryByText(/gateway deployment failed/)).not.toBeInTheDocument();
  });
  it("keeps a failed deployment visible after Discard and re-applies it on Save", async () => {
    const normal = h.create.getMockImplementation()!;
    h.create.mockImplementationOnce(async (request) => {
      await normal(request);
      throw { body: { code: "MCP_PROXY_ISSUER_NOT_APPLIED" } };
    });
    render(<Harness />);
    fireEvent.click(await screen.findByRole("checkbox", { name: "Corp" }));
    click("Save");
    expect(await screen.findByTestId("result")).toHaveTextContent("gateway deployment failed");
    click("Discard");
    // Discard reloads the settings but confirms nothing about the gateway.
    await waitFor(() => expect(screen.getByTestId("discards")).toHaveTextContent("1"));
    expect(screen.getByTestId("result")).toHaveTextContent("");
    expect(
      screen.getByText(/Issuer settings were saved, but gateway deployment failed/),
    ).toBeVisible();
    click("Save");
    await waitFor(() => expect(h.endpoint).toHaveBeenCalledOnce());
    expect(h.update).toHaveBeenCalledOnce();
    expect(screen.queryByText(/gateway deployment failed/)).not.toBeInTheDocument();
  });
  it("keeps the deployment unresolved while the re-apply also fails", async () => {
    const create = h.create.getMockImplementation()!;
    h.create.mockImplementationOnce(async (request) => {
      await create(request);
      throw { body: { code: "MCP_PROXY_ISSUER_NOT_APPLIED" } };
    });
    h.update.mockImplementationOnce(async () => {
      throw { body: { code: "MCP_PROXY_ISSUER_NOT_APPLIED" } };
    });
    render(<Harness />);
    fireEvent.click(await screen.findByRole("checkbox", { name: "Corp" }));
    click("Save");
    expect(await screen.findByTestId("result")).toHaveTextContent("gateway deployment failed");
    click("Save");
    await waitFor(() =>
      expect(screen.getByTestId("result")).toHaveTextContent("gateway deployment failed"),
    );
    expect(h.endpoint).not.toHaveBeenCalled();
  });
  it("does not repeat a write the server reported saved and applied", async () => {
    h.list.data.list = [doc()];
    const normal = h.update.getMockImplementation()!;
    h.update.mockImplementationOnce(async (request) => {
      await normal(request);
      throw { body: { code: "MCP_PROXY_ISSUER_SAVED" } };
    });
    render(<Harness />);
    await screen.findByRole("checkbox", { name: "Corp" });
    addClaim("scope", "read");
    click("Save");
    expect(await screen.findByTestId("result")).toHaveTextContent("Partial save");
    expect(screen.queryByText(/could not be confirmed/)).not.toBeInTheDocument();
    click("Save");
    await waitFor(() => expect(h.endpoint).toHaveBeenCalledOnce());
    expect(h.update).toHaveBeenCalledOnce();
  });
  it("retries after the re-apply update committed but its response failed", async () => {
    const create = h.create.getMockImplementation()!;
    h.create.mockImplementationOnce(async (request) => {
      await create(request);
      throw { body: { code: "MCP_PROXY_ISSUER_NOT_APPLIED" } };
    });
    const update = h.update.getMockImplementation()!;
    h.update.mockImplementationOnce(async (request) => {
      await update(request);
      throw { body: { code: "MCP_PROXY_ISSUER_NOT_APPLIED" } };
    });
    render(<Harness />);
    fireEvent.click(await screen.findByRole("checkbox", { name: "Corp" }));
    click("Save");
    expect(await screen.findByTestId("result")).toHaveTextContent("gateway deployment failed");
    // The re-apply stored a new revision and then failed to deploy.
    click("Save");
    await waitFor(() => expect(h.update).toHaveBeenCalledOnce());
    await waitFor(() =>
      expect(screen.getByTestId("result")).toHaveTextContent("gateway deployment failed"),
    );
    expect(screen.getByTestId("result")).not.toHaveTextContent("changed on the server");
    // The next Save retries from that revision instead of calling its own write a concurrent edit.
    click("Save");
    await waitFor(() => expect(h.endpoint).toHaveBeenCalledOnce());
    expect(h.update).toHaveBeenCalledTimes(2);
    expect(screen.queryByText(/gateway deployment failed/)).not.toBeInTheDocument();
  });
  it("still refuses a retry when another writer changed an issuer meanwhile", async () => {
    h.list.data.list = [doc(), doc("partner", "https://partner.example.com")];
    const update = h.update.getMockImplementation()!;
    h.update.mockImplementationOnce(async (request) => {
      await update(request);
      throw { body: { code: "MCP_PROXY_ISSUER_NOT_APPLIED" } };
    });
    render(<Harness />);
    await screen.findByRole("checkbox", { name: "Corp" });
    addClaim("scope", "read");
    click("Save");
    expect(await screen.findByTestId("result")).toHaveTextContent("gateway deployment failed");
    h.list.data.list = h.list.data.list.map((d) =>
      d.metadata.name === "partner"
        ? { ...d, spec: { ...d.spec, audience: "api://other" }, status: { revision: "r9" } }
        : d,
    );
    click("Save");
    await waitFor(() =>
      expect(screen.getByTestId("result")).toHaveTextContent("changed on the server"),
    );
    expect(h.endpoint).not.toHaveBeenCalled();
  });
  it("clears the old deployment warning once a write of the same save re-applies it", async () => {
    h.list.data.list = [doc()];
    const update = h.update.getMockImplementation()!;
    h.update.mockImplementationOnce(async (request) => {
      await update(request);
      throw { body: { code: "MCP_PROXY_ISSUER_NOT_APPLIED" } };
    });
    render(<Harness />);
    await screen.findByRole("checkbox", { name: "Corp" });
    addClaim("scope", "read");
    click("Save");
    expect(await screen.findByTestId("result")).toHaveTextContent("gateway deployment failed");
    // The retry updates Corp (applied) and then fails to create Partner: the old warning is stale.
    h.create.mockRejectedValueOnce(new Error("offline"));
    addClaim("team", "a");
    fireEvent.click(screen.getByRole("checkbox", { name: "Partner" }));
    click("Save");
    expect(await screen.findByTestId("result")).toHaveTextContent("offline");
    expect(screen.queryByText(/gateway deployment failed/)).not.toBeInTheDocument();
    // Nothing is left to re-apply: the next Save sends only what changed.
    h.endpoint.mockClear();
    h.update.mockClear();
    click("Save");
    await waitFor(() => expect(h.endpoint).toHaveBeenCalledOnce());
    expect(h.update).not.toHaveBeenCalled();
  });
  it("treats a saved-and-applied reply as confirmation of the deployment", async () => {
    h.list.data.list = [doc()];
    const update = h.update.getMockImplementation()!;
    h.update.mockImplementationOnce(async (request) => {
      await update(request);
      throw { body: { code: "MCP_PROXY_ISSUER_NOT_APPLIED" } };
    });
    h.update.mockImplementationOnce(async (request) => {
      await update(request);
      throw { body: { code: "MCP_PROXY_ISSUER_SAVED" } };
    });
    render(<Harness />);
    await screen.findByRole("checkbox", { name: "Corp" });
    addClaim("scope", "read");
    click("Save");
    expect(await screen.findByTestId("result")).toHaveTextContent("gateway deployment failed");
    click("Save");
    await waitFor(() => expect(h.update).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(screen.getByTestId("result")).not.toHaveTextContent("failed"));
    expect(screen.queryByText(/gateway deployment failed/)).not.toBeInTheDocument();
  });
  it("loads the saved issuers when it remounts with a warning kept from before", async () => {
    h.list.data.list = [doc()];
    render(<Harness deploymentNote="Issuer settings were saved, but gateway deployment failed." />);
    // Not stuck loading: the issuers are there, with the warning shown above them.
    expect(await screen.findByRole("checkbox", { name: "Corp" })).toBeChecked();
    expect(screen.getByText(/gateway deployment failed/)).toBeVisible();
    click("Save");
    await waitFor(() => expect(h.endpoint).toHaveBeenCalledOnce());
    // Save re-applies the deployment with one unchanged update, then clears the warning.
    expect(h.update).toHaveBeenCalledOnce();
    expect(screen.queryByText(/gateway deployment failed/)).not.toBeInTheDocument();
  });
  it("removes a conflicting issuer before updating the one that stays", async () => {
    h.list.data.list = [
      doc("corp", "https://corp.example.com", "api://A"),
      doc("partner", "https://partner.example.com", "api://B"),
    ];
    render(<Harness />);
    fireEvent.click(await screen.findByRole("checkbox", { name: "Partner" }));
    addClaim("scope", "read");
    click("Save");
    await waitFor(() => expect(h.endpoint).toHaveBeenCalledOnce());
    expect(h.remove).toHaveBeenCalledOnce();
    expect(h.update).toHaveBeenCalledOnce();
    expect(h.remove.mock.invocationCallOrder[0]).toBeLessThan(h.update.mock.invocationCallOrder[0]);
  });
  it("keeps a failed deployment visible after deleting an issuer", async () => {
    h.list.data.list = [doc(), doc("partner", "https://partner.example.com")];
    const normal = h.remove.getMockImplementation()!;
    h.remove.mockImplementationOnce(async (request) => {
      await normal(request);
      throw { body: { code: "MCP_PROXY_ISSUER_NOT_APPLIED" } };
    });
    render(<Harness />);
    fireEvent.click(await screen.findByRole("checkbox", { name: "Partner" }));
    click("Save");
    expect(await screen.findByTestId("result")).toHaveTextContent("gateway deployment failed");
    click("Save");
    await waitFor(() => expect(h.endpoint).toHaveBeenCalledOnce());
    // The removal is not repeated; the issuer that stays gets one unchanged update to re-apply it.
    expect(h.remove).toHaveBeenCalledOnce();
    expect(h.update).toHaveBeenCalledOnce();
  });
  it("retries after an audience change and issuer creation both committed", async () => {
    h.list.data.list = [doc("corp", "https://corp.example.com", "api://old")];
    const normal = h.create.getMockImplementation()!;
    h.create.mockImplementationOnce(async (request) => {
      await normal(request);
      throw new Error("response lost");
    });
    render(<Harness />);
    fireEvent.click(await screen.findByRole("checkbox", { name: "Partner" }));
    click("Use default audience");
    click("Save");
    expect(await screen.findByTestId("result")).toHaveTextContent("Partial save");
    click("Save");
    await waitFor(() => expect(h.endpoint).toHaveBeenCalledOnce());
    // The audience write and the create are not repeated; one unchanged update re-applies it.
    expect(h.update).toHaveBeenCalledTimes(2);
    expect(h.create).toHaveBeenCalledOnce();
  });
});
