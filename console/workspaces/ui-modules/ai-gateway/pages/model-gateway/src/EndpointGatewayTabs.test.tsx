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

import { api, query, resetApi } from "./__test__/apiClientMock";
import { makeEndpoint, makeGateway, renderWithProviders } from "./__test__/renderWithProviders";
import {
  EndpointAPIKeysTab,
  EndpointDeploymentTab,
  EndpointGatewaySummary,
  EndpointSecurityTab,
  EndpointTransformersTab,
} from "./EndpointGatewayTabs";

const render = (id: string, element: ReactElement, access: Record<string, boolean> = {}) =>
  renderWithProviders(element, {
    path: `/org/acme/models/endpoints/view/${id}`,
    route: "/org/:orgId/models/endpoints/view/:endpointId",
    access,
  });
const at = (endpointId: string) => ({ orgName: "acme", endpointId });

const builtIn = () => {
  api.endpoint = query(makeEndpoint("openai", { context: "/openai/v1" })) as never;
};
/** A custom endpoint on `default`. */
const partners = (status: Record<string, unknown> = { modelCount: 0 }) => {
  api.endpoint = query(makeEndpoint("partners", { context: "/partners/v1" }, status)) as never;
  api.endpointGateways.set("partners", {
    security: { enabled: true },
    gateways: ["default"],
    deployments: [{ gatewayId: "gw-1", gatewayName: "default", status: "DEPLOYED" }],
    baseUrls: [{ gatewayId: "gw-1", url: "http://default/partners/v1" }],
  });
};
const twoEnvironments = () => {
  api.gateways = query({
    gateways: [
      makeGateway(),
      {
        ...makeGateway("gw-2", "edge-eu"),
        environments: [{ id: "env-2", name: "prod", displayName: "Production" }],
      },
    ],
  }) as never;
};

beforeEach(() => {
  resetApi();
  api.gateways = query({ gateways: [makeGateway(), makeGateway("gw-2", "edge-eu")] }) as never;
});

describe("Endpoint · Deployment tab", () => {
  it("shows the built-in endpoint's URL on every gateway, deployed only where reported", () => {
    builtIn();
    api.endpointGateways.set("openai", {
      baseUrls: [
        { gatewayId: "gw-1", url: "http://default/openai/v1" },
        { gatewayId: "gw-2", url: "http://edge/openai/v1" },
      ],
      // Only gw-1 has reported the endpoint.
      deployments: [{ gatewayId: "gw-1", gatewayName: "default", status: "DEPLOYED" }],
    });
    render("openai", <EndpointDeploymentTab {...at("openai")} />, { model_deploy: true });
    expect(screen.getByText("http://edge/openai/v1")).toBeInTheDocument();
    expect(screen.getAllByText("Deployed")).toHaveLength(1);
    expect(screen.getAllByText("Not deployed").length).toBeGreaterThan(0);
    expect(screen.queryByRole("button", { name: "Undeploy" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Deploy" })).not.toBeInTheDocument();
  });

  it("claims no gateway for the built-in endpoint until one reports it", () => {
    builtIn();
    api.endpointGateways.set("openai", {
      baseUrls: [{ gatewayId: "gw-1", url: "http://default/openai/v1" }],
      deployments: [],
    });
    render("openai", <EndpointDeploymentTab {...at("openai")} />, { model_deploy: true });
    expect(screen.getByText("http://default/openai/v1")).toBeInTheDocument();
    expect(screen.queryByText("Deployed")).not.toBeInTheDocument();
  });

  it("shows the base URLs in a gateways table per environment", () => {
    twoEnvironments();
    partners();
    render("partners", <EndpointDeploymentTab {...at("partners")} />, { model_deploy: true });
    const dflt = screen.getByRole("region", { name: "Environment: default" });
    expect(within(dflt).getByText("http://default/partners/v1")).toBeInTheDocument();
    const prod = screen.getByRole("region", { name: "Environment: Production" });
    expect(within(prod).getByText("edge-eu")).toBeInTheDocument();
    expect(within(prod).getByRole("button", { name: "Deploy" })).toBeInTheDocument();
  });

  it("holds an environment's other gateways until the endpoint is undeployed there", () => {
    partners();
    render("partners", <EndpointDeploymentTab {...at("partners")} />, { model_deploy: true });
    const edge = screen.getByText("edge-eu").closest("tr") as HTMLElement;
    expect(
      within(edge).getByText(/Undeploy it there first to use this gateway/),
    ).toBeInTheDocument();
    expect(within(edge).queryByRole("button")).not.toBeInTheDocument();
  });

  it("deploys to another environment's gateway by adding its handle to the gateway config", async () => {
    twoEnvironments();
    partners();
    render("partners", <EndpointDeploymentTab {...at("partners")} />, { model_deploy: true });
    fireEvent.click(screen.getByRole("button", { name: "Deploy" }));
    await waitFor(() => expect(api.updateEndpointGateway.mutateAsync).toHaveBeenCalledTimes(1));
    const call = api.updateEndpointGateway.mutateAsync.mock.calls[0][0];
    expect(call.params).toEqual(at("partners"));
    expect(call.body.gateways).toEqual(["default", "edge-eu"]);
    // Security goes back as it was: a PUT replaces it.
    expect(call.body.security).toEqual({ enabled: true });
  });

  it("offers an endpoint a gateway created no deploy or undeploy", () => {
    partners({
      managed: {
        manager: "ai-gateway",
        managerDisplayName: "AI Gateway",
        managerActive: true,
        sourceLabel: "default",
        editableFields: ["description"],
      },
    });
    render("partners", <EndpointDeploymentTab {...at("partners")} />, { model_deploy: true });
    expect(screen.getByText(/Managed by the gateway "default"/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Undeploy" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Deploy" })).not.toBeInTheDocument();
  });
});

describe("Endpoint · Transformers tab", () => {
  it("lists the transformers a gateway provisioned the default endpoint with", () => {
    builtIn();
    api.endpointGateways.set("openai", {
      transformers: [
        { template: "anthropic", type: "openai-to-anthropic-transformer", version: "v0" },
        { template: "gemini", type: "openai-to-gemini-transformer", version: "v0" },
      ],
      baseUrls: [{ gatewayId: "gw-1", url: "http://default/openai/v1" }],
      deployments: [{ gatewayId: "gw-1", gatewayName: "default", status: "DEPLOYED" }],
    });
    render("openai", <EndpointTransformersTab {...at("openai")} />);
    expect(screen.getByText("anthropic providers")).toBeInTheDocument();
    expect(screen.getByText("openai-to-gemini-transformer")).toBeInTheDocument();
  });

  it("waits for a gateway to report the default endpoint", () => {
    builtIn();
    api.endpointGateways.set("openai", { baseUrls: [] });
    render("openai", <EndpointTransformersTab {...at("openai")} />);
    expect(
      screen.getByText(/once a connected gateway reports the default endpoint/),
    ).toBeInTheDocument();
  });
});

describe("Endpoint · Security tab", () => {
  it("shows API key authentication, which can't be changed", () => {
    partners();
    render("partners", <EndpointSecurityTab {...at("partners")} />);
    const method = screen.getByRole("combobox", { name: "Method" });
    expect(method).toHaveTextContent("API key");
    expect(method).toHaveAttribute("aria-disabled", "true");
    expect(screen.getByText(/Authorization: Bearer <key>/)).toBeInTheDocument();
  });

  it("shows None, with a warning, for an endpoint whose gateway turned keys off", () => {
    partners();
    api.endpointGateways.set("partners", { security: { enabled: false }, gateways: ["default"] });
    render("partners", <EndpointSecurityTab {...at("partners")} />);
    expect(screen.getByRole("combobox", { name: "Method" })).toHaveTextContent("None");
    expect(screen.getByText(/Anyone who can reach the gateway/)).toBeInTheDocument();
  });
});

describe("Endpoint · API keys tab", () => {
  const provisioned = () => {
    builtIn();
    api.endpointGateways.set("openai", {
      security: { enabled: true },
      baseUrls: [{ gatewayId: "gw-1", url: "http://default/openai/v1" }],
      deployments: [{ gatewayId: "gw-1", gatewayName: "default", status: "DEPLOYED" }],
    });
  };

  it("lists the endpoint's keys, with agents' keys read-only and linked to the agent", () => {
    provisioned();
    api.keys = query({
      keys: [
        { name: "billing", maskedApiKey: "****3f9a", status: "active", createdAt: "" },
        {
          name: "agent-support-agent-support-llm-default",
          maskedApiKey: "****9b07",
          status: "active",
          createdAt: "",
          managedBy: {
            agentName: "support-agent",
            configurationName: "support-llm",
            projectName: "care",
          },
        },
      ],
    }) as never;
    render("openai", <EndpointAPIKeysTab {...at("openai")} />, { model_api_key_manage: true });
    expect(screen.getByRole("button", { name: "Rotate billing" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "support-agent" })).toHaveAttribute(
      "href",
      "/org/acme/project/care/agents/support-agent/configure",
    );
    expect(screen.queryByRole("button", { name: /Rotate agent-/ })).not.toBeInTheDocument();
  });

  it("generates a key on the endpoint and shows it once", async () => {
    provisioned();
    api.createKey.mutateAsync.mockResolvedValue({
      status: "ok",
      message: "",
      apiKey: "sk-secret-value",
    });
    render("openai", <EndpointAPIKeysTab {...at("openai")} />, { model_api_key_manage: true });
    fireEvent.click(screen.getByRole("button", { name: "Generate API key" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("Name"), {
      target: { value: "billing-service" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "Generate" }));
    await waitFor(() => expect(api.createKey.mutateAsync).toHaveBeenCalled());
    expect(api.createKey.mutateAsync.mock.calls[0][0]).toMatchObject({
      params: at("openai"),
      body: { name: "billing-service" },
    });
    expect(await screen.findByDisplayValue("sk-secret-value")).toBeInTheDocument();
  });

  it("pages the keys, five at a time", () => {
    provisioned();
    api.keys = query({
      keys: Array.from({ length: 7 }, (_, i) => ({
        name: `key-${i + 1}`,
        maskedApiKey: "****0000",
        status: "active",
        createdAt: "",
      })),
    }) as never;
    render("openai", <EndpointAPIKeysTab {...at("openai")} />, { model_api_key_manage: true });
    expect(screen.getByRole("button", { name: "Rotate key-5" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Rotate key-6" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /next page/i }));
    expect(screen.getByRole("button", { name: "Rotate key-7" })).toBeInTheDocument();
  });

  it("keeps the shown key until that key's revoke succeeds", async () => {
    provisioned();
    api.keys = query({
      keys: [
        { name: "billing", maskedApiKey: "****3f9a", status: "active", createdAt: "" },
        { name: "other", maskedApiKey: "****0000", status: "active", createdAt: "" },
      ],
    }) as never;
    api.createKey.mutateAsync.mockResolvedValue({ status: "ok", message: "", apiKey: "sk-new" });
    // A revoke succeeds unless the test says otherwise.
    const succeed = { value: true };
    api.revokeKey.mutate.mockImplementation(
      (_vars: unknown, options?: { onSuccess?: () => void }) => {
        if (succeed.value) options?.onSuccess?.();
      },
    );
    render("openai", <EndpointAPIKeysTab {...at("openai")} />, { model_api_key_manage: true });
    fireEvent.click(screen.getByRole("button", { name: "Generate API key" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("Name"), { target: { value: "other" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Generate" }));
    expect(await screen.findByDisplayValue("sk-new")).toBeInTheDocument();

    const revoke = async (name: string) => {
      fireEvent.click(screen.getByRole("button", { name: `Revoke ${name}` }));
      const confirm = await screen.findByRole("dialog");
      fireEvent.click(within(confirm).getByRole("button", { name: "Revoke" }));
      await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    };
    // Another key: the new one stays on show.
    await revoke("billing");
    expect(screen.getByDisplayValue("sk-new")).toBeInTheDocument();
    // Its own revoke failing keeps it too.
    succeed.value = false;
    await revoke("other");
    expect(screen.getByDisplayValue("sk-new")).toBeInTheDocument();
    succeed.value = true;
    await revoke("other");
    await waitFor(() => expect(screen.queryByDisplayValue("sk-new")).not.toBeInTheDocument());
  });

  it("has no keys where they'd do nothing", () => {
    // Not provisioned yet.
    builtIn();
    api.endpointGateways.set("openai", { baseUrls: [] });
    const first = render("openai", <EndpointAPIKeysTab {...at("openai")} />, {
      model_api_key_manage: true,
    });
    expect(
      screen.getByText(/No AI gateway has provisioned the default endpoint/),
    ).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Generate API key" })).not.toBeInTheDocument();
    first.unmount();
    // Security off.
    partners();
    api.endpointGateways.set("partners", { security: { enabled: false } });
    render("partners", <EndpointAPIKeysTab {...at("partners")} />, { model_api_key_manage: true });
    expect(screen.getByText(/doesn't check API keys/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Generate API key" })).not.toBeInTheDocument();
  });
});

describe("Endpoint · Overview panel", () => {
  it("says the default endpoint isn't in effect when no gateway has provisioned it", () => {
    builtIn();
    // A connected gateway that hasn't reported the endpoint doesn't make it in effect.
    api.endpointGateways.set("openai", {
      baseUrls: [{ gatewayId: "gw-1", url: "http://default/openai/v1" }],
      deployments: [],
    });
    render("openai", <EndpointGatewaySummary {...at("openai")} />);
    expect(screen.getByText("Not in effect yet")).toBeInTheDocument();
    expect(screen.getByText("No gateway yet")).toBeInTheDocument();
  });

  it("says the facts are unknown when the gateway config can't be read", () => {
    partners();
    api.endpointGateways.delete("partners");
    render("partners", <EndpointGatewaySummary {...at("partners")} />);
    expect(screen.getByText(/gateway settings could not be loaded/)).toBeInTheDocument();
    expect(screen.queryByText(/Required · Authorization: Bearer/)).not.toBeInTheDocument();
    expect(screen.queryByText("No gateway yet")).not.toBeInTheDocument();
  });

  it("says where the endpoint is served and whether it checks keys", () => {
    partners();
    api.endpointGateways.set("partners", {
      security: { enabled: false },
      deployments: [{ gatewayId: "gw-1", gatewayName: "default", status: "DEPLOYED" }],
    });
    render("partners", <EndpointGatewaySummary {...at("partners")} />);
    expect(screen.queryByText("Not in effect yet")).not.toBeInTheDocument();
    expect(screen.getByText("default")).toBeInTheDocument();
    expect(screen.getByText("Off · open to anyone")).toBeInTheDocument();
  });
});
