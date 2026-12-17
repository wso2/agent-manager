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

import type { ReactElement } from "react";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("@agent-management-platform/api-client", async () =>
  (await import("./__test__/apiClientMock")).apiClientMock(),
);
// The policy picker has its own tests; adding one policy is enough here.
vi.mock("@agent-management-platform/shared-component", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  PolicyListSection: ({
    title,
    onAdd,
  }: {
    title: string;
    onAdd: (p: { name: string; version: string; settings: Record<string, unknown> }) => void;
  }) => (
    <button
      type="button"
      onClick={() => onAdd({ name: "pii-masking", version: "v1", settings: {} })}
    >
      {`Add to ${title}`}
    </button>
  ),
}));

import { api, query, resetApi } from "./__test__/apiClientMock";
import {
  makeEndpoint,
  makeGateway,
  makeModel,
  renderWithProviders,
} from "./__test__/renderWithProviders";
import {
  ModelAPIKeysTab,
  ModelDeploymentsTab,
  ModelGatewaySummary,
  ModelPoliciesTab,
} from "./ModelGatewayTabs";

const props = { orgName: "acme", modelId: "support-router" };
const render = (element: ReactElement, access: Record<string, boolean> = {}) =>
  renderWithProviders(element, {
    path: "/org/acme/models/view/support-router",
    route: "/org/:orgId/models/view/:modelId",
    access,
  });

/** The Model's gateway config: on `default`, as that gateway reported. */
const placed = (reason?: string, status = "DEPLOYED") => ({
  policies: [],
  faultPolicies: [],
  gateways: ["default"],
  deployments: [{ gatewayId: "gw-1", gatewayName: "default", status, reason }],
});

const managed = {
  manager: "ai-gateway",
  managerDisplayName: "AI Gateway",
  managerActive: true,
  sourceLabel: "default",
  editableFields: ["description"],
};

beforeEach(() => {
  resetApi();
  api.model = query(makeModel()) as never;
  api.modelGateway = query(placed()) as never;
  api.gateways = query({ gateways: [makeGateway(), makeGateway("gw-2", "edge-eu")] }) as never;
  api.endpoints = query({ list: [makeEndpoint("openai", { context: "/openai/v1" })] }) as never;
  api.endpointGateways.set("openai", {
    security: { enabled: true },
    baseUrls: [{ gatewayId: "gw-1", gatewayName: "default", url: "http://gw/openai/v1" }],
    deployments: [{ gatewayId: "gw-1", gatewayName: "default", status: "DEPLOYED" }],
  });
});

describe("Model · Policies tab", () => {
  it("adds a policy and saves it to the gateway config only, keeping the placement", async () => {
    api.updateModelGateway.mutateAsync.mockResolvedValue(placed());
    render(<ModelPoliciesTab {...props} />, { model_gateway_write: true });
    fireEvent.click(screen.getByRole("button", { name: "Add to Model policies" }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(api.updateModelGateway.mutateAsync).toHaveBeenCalled());
    const call = api.updateModelGateway.mutateAsync.mock.calls[0][0];
    expect(call.params).toEqual(props);
    expect(call.body.policies).toEqual([
      expect.objectContaining({ name: "pii-masking", version: "v1" }),
    ]);
    expect(call.body.faultPolicies).toEqual([]);
    // Leaving gateways out keeps where it runs.
    expect(call.body).not.toHaveProperty("gateways");
  });

  it("shows the policies read-only to users who can't change gateway settings", () => {
    render(<ModelPoliciesTab {...props} />, { model_gateway_write: false });
    expect(screen.getByText("Model policies")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
  });

  it("shows a managed Model's policies read-only", () => {
    api.model = query(makeModel({}, { managed })) as never;
    render(<ModelPoliciesTab {...props} />, { model_gateway_write: true });
    expect(screen.getByText(/Managed by the gateway "default"/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
  });

  it("says which gateways a saved change could not reach", async () => {
    api.updateModelGateway.mutateAsync.mockResolvedValue({ ...placed(), warnings: ["edge-eu"] });
    render(<ModelPoliciesTab {...props} />, { model_gateway_write: true });
    fireEvent.click(screen.getByRole("button", { name: "Add to Model policies" }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(
      await screen.findByText(/these gateways could not be updated: edge-eu/),
    ).toBeInTheDocument();
  });
});

describe("Model · Deployments tab", () => {
  it("shows the failure the gateway reported, split into code and detail", () => {
    api.modelGateway = query(
      placed("MODEL_VALIDATION_FAILED: spec.endpoints[1]: no transformer", "FAILED"),
    ) as never;
    render(<ModelDeploymentsTab {...props} />, { model_deploy: true });
    expect(screen.getAllByText("Failed").length).toBeGreaterThan(0);
    expect(screen.getByText(/refused this definition/)).toBeInTheDocument();
    expect(
      screen.getByText("MODEL_VALIDATION_FAILED: spec.endpoints[1]: no transformer"),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Deploy again" })).toBeInTheDocument();
    // edge-eu shares default's environment, which still has the Model.
    expect(screen.queryByRole("button", { name: "Deploy" })).not.toBeInTheDocument();
  });

  it("gives a curl for the endpoint on the model's gateway", () => {
    render(<ModelDeploymentsTab {...props} />, { model_deploy: true });
    expect(screen.getByText(/curl http:\/\/gw\/openai\/v1\/chat\/completions/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Copy command" })).toBeInTheDocument();
  });

  it("undeploys by saving the gateway config without that gateway", async () => {
    render(<ModelDeploymentsTab {...props} />, { model_deploy: true });
    fireEvent.click(screen.getByRole("button", { name: "Undeploy" }));
    fireEvent.click(
      within(await screen.findByRole("dialog")).getByRole("button", { name: "Undeploy" }),
    );
    await waitFor(() => expect(api.updateModelGateway.mutateAsync).toHaveBeenCalledTimes(1));
    expect(api.updateModelGateway.mutateAsync.mock.calls[0][0].body.gateways).toEqual([]);
  });

  it("undeploys from the config as stored when confirmed, not as it was when asked", async () => {
    // While the dialog is open another session deploys it to edge-eu and adds a policy; the
    // confirmed undeploy reads the config again.
    const policy = { name: "pii-masking", version: "v1", params: {} };
    const now = {
      ...placed(),
      policies: [policy],
      gateways: ["default", "edge-eu"],
      deployments: [
        { gatewayId: "gw-1", gatewayName: "default", status: "DEPLOYED" },
        { gatewayId: "gw-2", gatewayName: "edge-eu", status: "DEPLOYED" },
      ],
    };
    api.modelGateway = { ...query(placed()), refetch: async () => ({ data: now }) } as never;
    render(<ModelDeploymentsTab {...props} />, { model_deploy: true });
    fireEvent.click(screen.getByRole("button", { name: "Undeploy" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Undeploy" }));
    await waitFor(() => expect(api.updateModelGateway.mutateAsync).toHaveBeenCalledTimes(1));
    const { body } = api.updateModelGateway.mutateAsync.mock.calls[0][0];
    expect(body.gateways).toEqual(["edge-eu"]);
    expect(body.policies).toEqual([policy]);
  });

  it("offers each gateway the model runs on in Call this model", () => {
    api.gateways = query({
      gateways: [
        makeGateway(),
        {
          ...makeGateway("gw-2", "edge-eu"),
          environments: [{ id: "env-2", name: "prod", displayName: "Production" }],
        },
      ],
    }) as never;
    api.modelGateway = query({
      ...placed(),
      gateways: ["default", "edge-eu"],
      deployments: [
        { gatewayId: "gw-1", gatewayName: "default", status: "DEPLOYED" },
        { gatewayId: "gw-2", gatewayName: "edge-eu", status: "DEPLOYED" },
      ],
    }) as never;
    api.endpointGateways.set("openai", {
      security: { enabled: true },
      baseUrls: [
        { gatewayId: "gw-1", gatewayName: "default", url: "http://gw/openai/v1" },
        { gatewayId: "gw-2", gatewayName: "edge-eu", url: "http://edge/openai/v1" },
      ],
    });
    render(<ModelDeploymentsTab {...props} />, { model_deploy: true });
    expect(screen.getByText(/curl http:\/\/gw\/openai\/v1/)).toBeInTheDocument();
    const picker = screen.getByRole("group", { name: "Gateway" });
    fireEvent.click(within(picker).getByRole("button", { name: "edge-eu" }));
    expect(screen.getByText(/curl http:\/\/edge\/openai\/v1/)).toBeInTheDocument();
  });

  it("waits for the endpoint's base URL before saying it isn't deployed", () => {
    api.endpointGatewayQueries.set("openai", {
      data: undefined,
      isLoading: true,
      isError: false,
      error: null,
    });
    render(<ModelDeploymentsTab {...props} />, { model_deploy: true });
    expect(screen.getByRole("progressbar", { name: "Loading the endpoint's base URL" })).toBeInTheDocument();
    expect(screen.queryByText(/isn't deployed on/)).not.toBeInTheDocument();
  });

  it("says the base URL is unknown when the endpoint's settings can't be read", () => {
    api.endpointGatewayQueries.set("openai", {
      data: undefined,
      isLoading: false,
      isError: true,
      error: new Error("boom"),
    });
    render(<ModelDeploymentsTab {...props} />, { model_deploy: true });
    expect(screen.getByText(/gateway settings could not be loaded/)).toBeInTheDocument();
    expect(screen.queryByText(/isn't deployed on/)).not.toBeInTheDocument();
  });

  it("shows a refused deploy and why", async () => {
    api.updateModelGateway.mutateAsync.mockRejectedValue({
      code: "PROVIDER_ROUTE_CLOSED",
      message: "openai-prod's route allows no calls",
    });
    render(<ModelDeploymentsTab {...props} />, { model_deploy: true });
    fireEvent.click(screen.getByRole("button", { name: "Undeploy" }));
    fireEvent.click(
      within(await screen.findByRole("dialog")).getByRole("button", { name: "Undeploy" }),
    );
    expect(await screen.findByText("openai-prod's route allows no calls")).toBeInTheDocument();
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
    render(<ModelDeploymentsTab {...props} />, { model_deploy: true });
    const sections = screen.getAllByRole("region").map((r) => r.getAttribute("aria-label"));
    expect(sections).toEqual(["Environment: default", "Environment: Production", "No environment"]);
    const dflt = screen.getByRole("region", { name: "Environment: default" });
    expect(within(dflt).getByText("Deployed")).toBeInTheDocument();
    const prod = screen.getByRole("region", { name: "Environment: Production" });
    expect(within(prod).getByText("edge-eu")).toBeInTheDocument();
    expect(within(prod).getByRole("button", { name: "Deploy" })).toBeInTheDocument();
  });

  it("holds an environment's other gateways until the model is undeployed there", () => {
    render(<ModelDeploymentsTab {...props} />, { model_deploy: true });
    const edge = screen.getByText("edge-eu").closest("tr") as HTMLElement;
    expect(
      within(edge).getByText(
        "Deployed on default in this environment. Undeploy it there first to use this gateway.",
      ),
    ).toBeInTheDocument();
    expect(within(edge).queryByRole("button")).not.toBeInTheDocument();
  });

  it("deploys to another environment's gateway by adding its handle to the gateway config", async () => {
    api.gateways = query({
      gateways: [
        makeGateway(),
        {
          ...makeGateway("gw-2", "edge-eu"),
          environments: [{ id: "env-2", name: "prod", displayName: "Production" }],
        },
      ],
    }) as never;
    render(<ModelDeploymentsTab {...props} />, { model_deploy: true });
    const prod = screen.getByRole("region", { name: "Environment: Production" });
    fireEvent.click(within(prod).getByRole("button", { name: "Deploy" }));
    await waitFor(() => expect(api.updateModelGateway.mutateAsync).toHaveBeenCalledTimes(1));
    const { body } = api.updateModelGateway.mutateAsync.mock.calls[0][0];
    expect(body.gateways).toEqual(["default", "edge-eu"]);
    // The policies go back as they were: a PUT replaces them.
    expect(body.policies).toEqual([]);
  });

  it("offers no deploy or undeploy without the right to change gateway settings", () => {
    // A placement change saves the gateway config: the backend wants update as well as deploy.
    render(<ModelDeploymentsTab {...props} />, { model_deploy: true, model_gateway_write: false });
    expect(screen.getByText("Deployed")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Undeploy" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Deploy/ })).not.toBeInTheDocument();
  });

  it("offers a managed Model no deploy or undeploy", () => {
    api.model = query(makeModel({}, { managed })) as never;
    render(<ModelDeploymentsTab {...props} />, { model_deploy: true });
    expect(screen.getByText(/Managed by the gateway "default"/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Undeploy" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Deploy/ })).not.toBeInTheDocument();
  });
});

describe("Model · API keys tab", () => {
  const twoEndpoints = () => {
    api.model = query(makeModel({ endpoints: ["partners", "openai"] })) as never;
    api.endpoints = query({
      list: [
        makeEndpoint("openai", { context: "/openai/v1" }),
        makeEndpoint("partners", { displayName: "Partners" }),
      ],
    }) as never;
    api.endpointGateways.set("partners", {
      security: { enabled: true },
      baseUrls: [{ gatewayId: "gw-1", url: "http://gw/partners/v1" }],
    });
  };

  it("picks the default endpoint first, and generates keys on the endpoint picked", async () => {
    twoEndpoints();
    api.createKey.mutateAsync.mockResolvedValue({
      status: "ok",
      message: "",
      apiKey: "sk-secret-value",
    });
    render(<ModelAPIKeysTab {...props} />, { model_api_key_manage: true });
    expect(screen.getByText(/generated for the model endpoint this model is exposed/)).toBeTruthy();
    expect(screen.getByLabelText("Model endpoint")).toHaveTextContent("openai (default)");
    fireEvent.mouseDown(screen.getByLabelText("Model endpoint"));
    fireEvent.click(await screen.findByRole("option", { name: "Partners" }));
    fireEvent.click(screen.getByRole("button", { name: "Generate API key" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("Name"), {
      target: { value: "billing-service" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "Generate" }));
    await waitFor(() => expect(api.createKey.mutateAsync).toHaveBeenCalled());
    expect(api.createKey.mutateAsync.mock.calls[0][0].params).toEqual({
      orgName: "acme",
      endpointId: "partners",
    });
  });

  it("drops a key shown for one endpoint when another is picked", async () => {
    twoEndpoints();
    api.createKey.mutateAsync.mockResolvedValue({ status: "ok", message: "", apiKey: "sk-a" });
    render(<ModelAPIKeysTab {...props} />, { model_api_key_manage: true });
    fireEvent.click(screen.getByRole("button", { name: "Generate API key" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("Name"), { target: { value: "billing" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Generate" }));
    expect(await screen.findByDisplayValue("sk-a")).toBeInTheDocument();
    fireEvent.mouseDown(screen.getByLabelText("Model endpoint"));
    fireEvent.click(await screen.findByRole("option", { name: "Partners" }));
    expect(screen.queryByDisplayValue("sk-a")).not.toBeInTheDocument();
  });

  it("lists only the model's endpoints, and stays enabled with just one", async () => {
    twoEndpoints();
    api.model = query(makeModel({ endpoints: ["openai"] })) as never;
    render(<ModelAPIKeysTab {...props} />, { model_api_key_manage: true });
    const picker = screen.getByLabelText("Model endpoint");
    expect(picker).not.toHaveAttribute("aria-disabled", "true");
    fireEvent.mouseDown(picker);
    const options = await screen.findAllByRole("option");
    expect(options.map((o) => o.textContent)).toEqual(["openai (default)"]);
  });

  it("says when the picked endpoint can't take keys", () => {
    api.endpointGateways.set("openai", { baseUrls: [], deployments: [] });
    render(<ModelAPIKeysTab {...props} />, { model_api_key_manage: true });
    expect(screen.getByText(/No AI gateway has provisioned the default endpoint/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Generate API key" })).not.toBeInTheDocument();
  });
});

describe("Model · Overview panel", () => {
  it("says where the Model runs and lists its gateway policies", () => {
    api.modelGateway = query({
      ...placed(),
      policies: [{ name: "pii-masking", version: "v1" }],
    }) as never;
    render(<ModelGatewaySummary {...props} />);
    expect(screen.getByText("AI gateway")).toBeInTheDocument();
    expect(screen.getByText("default · Deployed")).toBeInTheDocument();
    expect(screen.getByText("Model policies")).toBeInTheDocument();
  });

  it("says when it isn't deployed anywhere", () => {
    api.modelGateway = query({ policies: [], faultPolicies: [], deployments: [] }) as never;
    render(<ModelGatewaySummary {...props} />);
    expect(screen.getByText("Not deployed")).toBeInTheDocument();
    expect(screen.getByText("No gateway yet.")).toBeInTheDocument();
  });
});
