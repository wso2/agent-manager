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

import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("@agent-management-platform/api-client", async () =>
  (await import("../__test__/apiClientMock")).apiClientMock(),
);
// The policy picker has its own tests; adding one policy is enough here.
vi.mock("@agent-management-platform/shared-component", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  PolicyListSection: ({ title, onAdd }: {
    title: string;
    onAdd: (p: { name: string; version: string; settings: Record<string, unknown> }) => void;
  }) => (
    <button type="button" onClick={() => onAdd({ name: "pii-masking", version: "v1", settings: {} })}>
      {`Add to ${title}`}
    </button>
  ),
}));

import { api, query, resetApi } from "../__test__/apiClientMock";
import {
  makeEndpoint,
  makeGateway,
  makeModel,
  makeProvider,
  renderWithProviders,
} from "../__test__/renderWithProviders";
import { ModelViewPage } from "./ModelViewPage";

const deployed = (reason?: string, status = "DEPLOYED") =>
  makeModel({ gateways: ["default"] }, { gateways: [{ gatewayId: "gw-1", gatewayName: "default", status, reason }] });

const binding = {
  agentName: "support-agent",
  projectName: "care",
  configurationName: "support-llm",
  model: "support-router",
  endpoint: "openai",
};

const renderOverview = (access: Record<string, boolean> = {}) =>
  renderWithProviders(<ModelViewPage />, {
    path: "/org/acme/models/view/support-router",
    route: "/org/:orgId/models/view/:modelId",
    access,
  });

const renderTab = (
  tab: "routing" | "policies" | "deployments",
  access: Record<string, boolean> = {},
) =>
  renderWithProviders(<ModelViewPage />, {
    path: `/org/acme/models/view/support-router/${tab}`,
    route: `/org/:orgId/models/view/:modelId/${tab}`,
    access,
  });

const renderKeys = (access: Record<string, boolean> = {}) =>
  renderWithProviders(<ModelViewPage />, {
    path: "/org/acme/models/view/support-router/keys",
    route: "/org/:orgId/models/view/:modelId/keys",
    access,
  });

beforeEach(() => {
  resetApi();
  api.gateways = query({ gateways: [makeGateway(), makeGateway("gw-2", "edge-eu")] }) as never;
  api.providers = query({ providers: [makeProvider("openai-prod")] }) as never;
  api.endpoints = query({
    list: [
      makeEndpoint("openai", { context: "/openai/v1" }, {
        reserved: true,
        baseUrls: [{ gatewayId: "gw-1", gatewayName: "default", url: "http://gw/openai/v1" }],
      }),
    ],
  }) as never;
  api.consumers = query({
    consumers: [
      { consumerType: "agent", consumerName: "support-agent", projectName: "care", configurationName: "support-llm", endpointName: "openai" },
    ],
    total: 1,
  }) as never;
});

describe("ModelViewPage · overview", () => {
  it("lists the target providers as chips, folding past five into +N", () => {
    const targets = ["p1", "p2", "p3", "p4", "p5", "p6", "p7"].map((provider) => ({
      provider,
      name: "gpt-4o",
    }));
    // p1 twice: a provider is listed once however many targets it has.
    api.model = query(
      makeModel({ gateways: ["default"], targets: [{ provider: "p1", name: "gpt-4o-mini" }, ...targets] }),
    ) as never;
    renderOverview();
    expect(screen.getByText("Target providers")).toBeInTheDocument();
    for (const p of ["p1", "p2", "p3", "p4", "p5"]) {
      expect(screen.getAllByText(p)).toHaveLength(1);
    }
    expect(screen.queryByText("p6")).not.toBeInTheDocument();
    expect(screen.getByText("+2")).toBeInTheDocument();
  });

  it("has Overview, Routing, Policies and Deployments tabs and no line under the title", () => {
    api.model = query(deployed()) as never;
    renderOverview();
    const tabs = screen.getAllByRole("tab").map((t) => t.textContent);
    expect(tabs.slice(0, 4)).toEqual(["Overview", "Routing", "Policies", "Deployments"]);
    expect(screen.getByRole("tab", { name: "Overview" })).toHaveAttribute("aria-selected", "true");
    expect(screen.queryByText(/Clients send/)).not.toBeInTheDocument();
    // Deployments and routing live on their own tabs.
    expect(screen.queryByRole("button", { name: "Undeploy" })).not.toBeInTheDocument();
    expect(screen.queryByText("Targets and routing")).not.toBeInTheDocument();
    expect(screen.getByText("Used by")).toBeInTheDocument();
  });

  it("shows the targets and routing on the Routing tab to users who can't change it", () => {
    api.model = query(deployed()) as never;
    renderTab("routing", { model_write: false });
    expect(screen.getByRole("tab", { name: "Routing" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByText("Targets and routing")).toBeInTheDocument();
    expect(screen.queryByText("Used by")).not.toBeInTheDocument();
  });

  it("lists each target model with its connection, and a routing name only when set", () => {
    api.providers = query({
      providers: [makeProvider("openai-prod"), makeProvider("azure-prod", "route")],
    }) as never;
    api.model = query(
      makeModel(
        {
          gateways: ["default"],
          targets: [
            { provider: "openai-prod", name: "gpt-4o" },
            { provider: "azure-prod", name: "gpt-4o", alias: "azure-prod" },
          ],
          routing: { policy: { name: "model-weighted-round-robin", version: "v1" } },
        },
        { gateways: [{ gatewayId: "gw-1", gatewayName: "default", status: "DEPLOYED" }] },
      ),
    ) as never;
    renderTab("routing", { model_write: false });
    const headers = screen.getAllByRole("columnheader").map((h) => h.textContent);
    expect(headers).toContain("Target model");
    expect(headers).toContain("Connection");
    expect(headers).not.toContain("Alias");
    const rows = screen.getAllByRole("row").slice(1);
    expect(within(rows[0]).getByText("gpt-4o")).toBeInTheDocument();
    expect(within(rows[0]).getByText("Default")).toBeInTheDocument();
    expect(within(rows[0]).getByText("Direct")).toBeInTheDocument();
    expect(within(rows[0]).queryByText(/Routing name/)).not.toBeInTheDocument();
    expect(within(rows[1]).getByText("Routing name: azure-prod")).toBeInTheDocument();
    expect(within(rows[1]).getByText("Via provider's route")).toBeInTheDocument();
  });
});

describe("ModelViewPage · edit in place", () => {
  const save = () => fireEvent.click(screen.getByRole("button", { name: "Save" }));

  it("saves a target change from the Routing tab, and discards one", async () => {
    api.model = query(deployed()) as never;
    api.updateModel.mutateAsync.mockResolvedValue(deployed());
    renderTab("routing");
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    const model = screen.getByLabelText("Model");
    const before = (model as HTMLInputElement).value;
    fireEvent.change(model, { target: { value: "gpt-4.1-mini" } });
    fireEvent.click(screen.getByRole("button", { name: "Discard" }));
    expect(screen.getByLabelText("Model")).toHaveValue(before);

    fireEvent.change(screen.getByLabelText("Model"), { target: { value: "gpt-4.1-mini" } });
    save();
    await waitFor(() => expect(api.updateModel.mutateAsync).toHaveBeenCalled());
    const call = api.updateModel.mutateAsync.mock.calls[0][0];
    expect(call).toMatchObject({ params: { orgName: "acme", modelId: "support-router" }, force: false });
    expect(call.body.spec.targets[0]).toMatchObject({ provider: "openai-prod", name: "gpt-4.1-mini" });
    // The rest of the Model goes back as it was.
    expect(call.body.spec.displayName).toBe(deployed().spec.displayName);
  });

  it("asks before a change that affects agents, and forces it on confirm", async () => {
    api.model = query(deployed()) as never;
    api.updateModel.mutateAsync
      .mockRejectedValueOnce({
        code: "MODEL_IN_USE",
        message: "in use",
        additionalData: { affectedBindings: [binding] },
      })
      .mockResolvedValueOnce(deployed());
    renderTab("routing");
    fireEvent.change(screen.getByLabelText("Model"), { target: { value: "gpt-4.1-mini" } });
    save();
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(/support-agent/)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Change anyway" }));
    await waitFor(() => expect(api.updateModel.mutateAsync).toHaveBeenCalledTimes(2));
    expect(api.updateModel.mutateAsync.mock.calls[1][0]).toMatchObject({ force: true });
  });

  it("adds a policy from the Policies tab and saves it", async () => {
    api.model = query(deployed()) as never;
    api.updateModel.mutateAsync.mockResolvedValue(deployed());
    renderTab("policies");
    expect(screen.getByRole("tab", { name: "Policies" })).toHaveAttribute("aria-selected", "true");
    fireEvent.click(screen.getByRole("button", { name: "Add to Model policies" }));
    save();
    await waitFor(() => expect(api.updateModel.mutateAsync).toHaveBeenCalled());
    expect(api.updateModel.mutateAsync.mock.calls[0][0].body.spec.policies).toEqual([
      expect.objectContaining({ name: "pii-masking", version: "v1" }),
    ]);
  });

  it("shows the policies read-only to users who can't change the Model", () => {
    api.model = query(deployed()) as never;
    renderTab("policies", { model_write: false });
    expect(screen.getByText("Model policies")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
  });
});

describe("ModelViewPage · deployments", () => {
  it("shows the failure the gateway reported, split into code and detail", () => {
    api.model = query(deployed("MODEL_VALIDATION_FAILED: spec.endpoints[1]: no transformer", "FAILED")) as never;
    renderTab("deployments");
    expect(screen.getAllByText("Support Router").length).toBeGreaterThan(0);
    expect(screen.getAllByText("Failed").length).toBeGreaterThan(0);
    expect(screen.getByText(/refused this definition/)).toBeInTheDocument();
    expect(screen.getByText("MODEL_VALIDATION_FAILED: spec.endpoints[1]: no transformer")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Deploy again" })).toBeInTheDocument();
    // edge-eu shares default's environment, which still has the Model.
    expect(screen.queryByRole("button", { name: "Deploy" })).not.toBeInTheDocument();
  });

  it("gives a curl for the endpoint on the model's gateway", () => {
    api.model = query(deployed()) as never;
    renderTab("deployments");
    expect(screen.getByText(/curl http:\/\/gw\/openai\/v1\/chat\/completions/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Copy command" })).toBeInTheDocument();
  });

  it("lists the agents that block an undeploy, with no way to force it", async () => {
    api.model = query(deployed()) as never;
    api.updateModel.mutateAsync.mockRejectedValue({
      code: "MODEL_IN_USE",
      message: "undeploying it from gateway default would cut off agent model configurations",
      additionalData: { affectedBindings: [binding] },
    });
    renderTab("deployments");
    fireEvent.click(screen.getByRole("button", { name: "Undeploy" }));
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Undeploy" }));
    expect(await screen.findByText("Can't undeploy Support Router from default")).toBeInTheDocument();
    expect(api.updateModel.mutateAsync.mock.calls[0][0].body.spec.gateways).toEqual([]);
    expect(screen.queryByRole("button", { name: "Change anyway" })).not.toBeInTheDocument();
  });

  it("shows a gateways table per environment", () => {
    api.gateways = query({
      gateways: [
        makeGateway(),
        {
          ...makeGateway("gw-2", "edge-eu"),
          environments: [{ id: "env-2", name: "prod", displayName: "Production" }],
        },
        { ...makeGateway("gw-3", "loose"), environments: [] },
      ],
    }) as never;
    api.model = query(deployed()) as never;
    renderTab("deployments");
    const sections = screen.getAllByRole("region").map((r) => r.getAttribute("aria-label"));
    expect(sections).toEqual(["Environment: default", "Environment: Production", "No environment"]);
    const dflt = screen.getByRole("region", { name: "Environment: default" });
    expect(within(dflt).getByText("Deployed")).toBeInTheDocument();
    expect(within(dflt).queryByText("edge-eu")).not.toBeInTheDocument();
    const prod = screen.getByRole("region", { name: "Environment: Production" });
    expect(within(prod).getByText("edge-eu")).toBeInTheDocument();
    expect(within(prod).getByRole("button", { name: "Deploy" })).toBeInTheDocument();
    expect(
      within(screen.getByRole("region", { name: "No environment" })).getByText("loose"),
    ).toBeInTheDocument();
  });

  it("holds an environment's other gateways until the model is undeployed there", () => {
    api.model = query(deployed()) as never;
    renderTab("deployments");
    const edge = screen.getByText("edge-eu").closest("tr") as HTMLElement;
    expect(
      within(edge).getByText(
        "Deployed on default in this environment. Undeploy it there first to use this gateway.",
      ),
    ).toBeInTheDocument();
    expect(within(edge).queryByRole("button")).not.toBeInTheDocument();
  });

  it("deploys to another environment's gateway by adding its handle to spec.gateways", async () => {
    api.gateways = query({
      gateways: [
        makeGateway(),
        {
          ...makeGateway("gw-2", "edge-eu"),
          environments: [{ id: "env-2", name: "prod", displayName: "Production" }],
        },
      ],
    }) as never;
    api.model = query(deployed()) as never;
    renderTab("deployments");
    const prod = screen.getByRole("region", { name: "Environment: Production" });
    fireEvent.click(within(prod).getByRole("button", { name: "Deploy" }));
    await waitFor(() => expect(api.updateModel.mutateAsync).toHaveBeenCalledTimes(1));
    expect(api.updateModel.mutateAsync.mock.calls[0][0].body.spec.gateways).toEqual([
      "default",
      "edge-eu",
    ]);
  });
});

describe("ModelViewPage · API keys", () => {
  const twoEndpoints = () => {
    api.model = query(
      makeModel({ endpoints: ["partners", "openai"], gateways: ["default"] }, {
        gateways: [{ gatewayId: "gw-1", gatewayName: "default", status: "DEPLOYED" }],
      }),
    ) as never;
    api.endpoints = query({
      list: [
        makeEndpoint("openai", { context: "/openai/v1" }, {
          reserved: true,
          baseUrls: [{ gatewayId: "gw-1", gatewayName: "default", url: "http://gw/openai/v1" }],
        }),
        makeEndpoint("partners", { displayName: "Partners" }),
      ],
    }) as never;
  };

  it("is a tab for key managers only, and says keys are the endpoint's", () => {
    api.model = query(deployed()) as never;
    const { unmount } = renderOverview();
    expect(screen.getByRole("tab", { name: "API keys" })).toBeInTheDocument();
    unmount();
    renderOverview({ model_api_key_manage: false });
    expect(screen.queryByRole("tab", { name: "API keys" })).not.toBeInTheDocument();
  });

  it("picks the default endpoint first, and generates keys on the endpoint picked", async () => {
    twoEndpoints();
    api.createKey.mutateAsync.mockResolvedValue({ status: "ok", message: "", apiKey: "sk-secret-value" });
    renderKeys();
    expect(screen.getByText(/generated for the model endpoint this model is exposed/)).toBeTruthy();
    expect(screen.getByLabelText("Model endpoint")).toHaveTextContent("openai (default)");
    fireEvent.mouseDown(screen.getByLabelText("Model endpoint"));
    fireEvent.click(await screen.findByRole("option", { name: "Partners" }));
    expect(screen.getByLabelText("Model endpoint")).toHaveTextContent("Partners");
    fireEvent.click(screen.getByRole("button", { name: "Generate API key" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("Name"), { target: { value: "billing-service" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Generate" }));
    await waitFor(() => expect(api.createKey.mutateAsync).toHaveBeenCalled());
    expect(api.createKey.mutateAsync.mock.calls[0][0].params).toEqual({
      orgName: "acme",
      endpointId: "partners",
    });
  });

  it("lists only the model's endpoints, and stays enabled with just one", async () => {
    twoEndpoints();
    // The org has partners too, but this model is only on the default endpoint.
    api.model = query(
      makeModel({ endpoints: ["openai"], gateways: ["default"] }, {
        gateways: [{ gatewayId: "gw-1", gatewayName: "default", status: "DEPLOYED" }],
      }),
    ) as never;
    renderKeys();
    const picker = screen.getByLabelText("Model endpoint");
    expect(picker).toHaveTextContent("openai (default)");
    expect(picker).not.toHaveAttribute("aria-disabled", "true");
    fireEvent.mouseDown(picker);
    const options = await screen.findAllByRole("option");
    expect(options.map((o) => o.textContent)).toEqual(["openai (default)"]);
  });

  it("says when the picked endpoint can't take keys", () => {
    api.model = query(deployed()) as never;
    api.endpoints = query({
      list: [makeEndpoint("openai", { context: "/openai/v1" }, { reserved: true, baseUrls: [] })],
    }) as never;
    renderKeys();
    expect(screen.getByText(/No AI gateway has provisioned the default endpoint/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Generate API key" })).not.toBeInTheDocument();
  });

  it("sends users without key access back to the overview", () => {
    api.model = query(deployed()) as never;
    renderKeys({ model_api_key_manage: false });
    expect(screen.getByText("at /org/acme/models/view/support-router")).toBeInTheDocument();
  });
});

describe("ModelViewPage · Model endpoints", () => {
  const renderEndpoints = (access: Record<string, boolean> = {}) =>
    renderWithProviders(<ModelViewPage />, {
      path: "/org/acme/models/view/support-router/endpoints",
      route: "/org/:orgId/models/view/:modelId/endpoints",
      access,
    });
  const withPartners = () => {
    api.endpoints = query({
      list: [
        makeEndpoint("openai", { context: "/openai/v1" }, {
          reserved: true,
          baseUrls: [{ gatewayId: "gw-1", gatewayName: "default", url: "http://gw/openai/v1" }],
        }),
        makeEndpoint("partners", { displayName: "Partners", context: "/partners/v1" }),
      ],
    }) as never;
  };

  it("has no tab while the default endpoint is the only one", () => {
    api.model = query(makeModel()) as never;
    renderOverview();
    expect(screen.queryByRole("tab", { name: "Model endpoints" })).not.toBeInTheDocument();
  });

  it("sits before API keys once a gateway reports another endpoint", () => {
    withPartners();
    api.model = query(makeModel()) as never;
    renderOverview();
    const tabs = screen.getAllByRole("tab").map((t) => t.textContent);
    expect(tabs.indexOf("Model endpoints")).toBeGreaterThan(-1);
    expect(tabs.indexOf("Model endpoints")).toBe(tabs.indexOf("API keys") - 1);
  });

  it("adds an endpoint in place and saves the model", async () => {
    withPartners();
    api.model = query(makeModel({ endpoints: ["openai"] })) as never;
    renderEndpoints();
    const group = screen.getByRole("group", { name: "Serve on endpoints" });
    expect(within(group).getByRole("checkbox", { name: /openai/ })).toBeChecked();
    fireEvent.click(within(group).getByRole("checkbox", { name: /Partners/ }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(api.updateModel.mutateAsync).toHaveBeenCalled());
    expect(api.updateModel.mutateAsync.mock.calls[0][0].body.spec.endpoints).toEqual([
      "openai",
      "partners",
    ]);
  });

  it("needs at least one endpoint", () => {
    withPartners();
    api.model = query(makeModel({ endpoints: ["openai"] })) as never;
    renderEndpoints();
    fireEvent.click(screen.getByRole("checkbox", { name: /openai/ }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(screen.getByText("Serve the model on at least one endpoint.")).toBeInTheDocument();
    expect(api.updateModel.mutateAsync).not.toHaveBeenCalled();
  });

  it("is read-only for a model a gateway created, and for readers", () => {
    withPartners();
    api.model = query(makeModel({}, { readOnly: true, origin: "gateway_api" } as never)) as never;
    const first = renderEndpoints();
    expect(screen.getByText(/Model endpoints are managed by the gateway/)).toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: /Partners/ })).toBeDisabled();
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
    first.unmount();
    api.model = query(makeModel()) as never;
    renderEndpoints({ model_write: false });
    expect(screen.getByRole("checkbox", { name: /openai/ })).toBeDisabled();
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
  });

  it("sends the endpoints URL back to the overview when there's nothing to choose", () => {
    api.model = query(makeModel()) as never;
    renderEndpoints();
    expect(screen.getByText("at /org/acme/models/view/support-router")).toBeInTheDocument();
  });
});
