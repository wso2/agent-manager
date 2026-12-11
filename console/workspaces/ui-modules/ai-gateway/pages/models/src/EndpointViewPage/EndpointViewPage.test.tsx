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

import { api, query, resetApi } from "../__test__/apiClientMock";
import {
  makeEndpoint,
  makeGateway,
  makeModel,
  renderWithProviders,
} from "../__test__/renderWithProviders";
import { EndpointViewPage } from "./EndpointViewPage";

const renderView = (id: string) =>
  renderWithProviders(<EndpointViewPage />, {
    path: `/org/acme/models/endpoints/view/${id}`,
    route: "/org/:orgId/models/endpoints/view/:endpointId",
  });

beforeEach(() => {
  resetApi();
  api.gateways = query({ gateways: [makeGateway(), makeGateway("gw-2", "edge-eu")] }) as never;
});

describe("EndpointViewPage", () => {
  it("shows the reserved endpoint read-only, with its URL on every gateway", () => {
    api.endpoint = query(
      makeEndpoint("openai", { context: "/openai/v1" }, {
        reserved: true,
        modelCount: 1,
        baseUrls: [
          { gatewayId: "gw-1", url: "http://default/openai/v1" },
          { gatewayId: "gw-2", url: "http://edge/openai/v1" },
        ],
      }),
    ) as never;
    renderView("openai");
    expect(screen.getByText("Default")).toBeInTheDocument();
    expect(screen.getByText("Managed on the gateway")).toBeInTheDocument();
    expect(screen.queryByText("Not in effect yet")).not.toBeInTheDocument();
    expect(screen.getByText("http://edge/openai/v1")).toBeInTheDocument();
    expect(screen.getAllByText("Deployed").length).toBeGreaterThan(0);
    expect(screen.queryByRole("link", { name: "Edit endpoint" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Delete endpoint" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Undeploy" })).not.toBeInTheDocument();
  });

  it("shows an endpoint a gateway created read-only, with no deploy or undeploy", () => {
    api.endpoint = query(
      makeEndpoint("partners", { context: "/partners/v1", gateways: ["default"] }, {
        origin: "gateway_api",
        readOnly: true,
        gateways: [{ gatewayId: "gw-1", gatewayName: "default", status: "DEPLOYED" }],
        baseUrls: [{ gatewayId: "gw-1", url: "http://default/partners/v1" }],
      }),
    ) as never;
    renderView("partners");
    expect(screen.getByText("Managed on the gateway")).toBeInTheDocument();
    expect(screen.getByText(/was created on an AI gateway/)).toBeInTheDocument();
    expect(screen.queryByText("Default")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Undeploy" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Deploy" })).not.toBeInTheDocument();
  });

  it("lists the transformers a gateway provisioned the default endpoint with", () => {
    api.endpoint = query(
      makeEndpoint("openai", {
        context: "/openai/v1",
        transformers: [
          { template: "anthropic", type: "openai-to-anthropic-transformer", version: "v0" },
          { template: "gemini", type: "openai-to-gemini-transformer", version: "v0" },
        ],
      }, { reserved: true, baseUrls: [{ gatewayId: "gw-1", url: "http://default/openai/v1" }] }),
    ) as never;
    renderView("openai");
    expect(screen.getByText("Transformers")).toBeInTheDocument();
    expect(screen.getByText("anthropic providers")).toBeInTheDocument();
    expect(screen.getByText("openai-to-gemini-transformer")).toBeInTheDocument();
  });

  it("says the default endpoint isn't in effect when no gateway has provisioned it", () => {
    api.gateways = query({ gateways: [] }) as never;
    api.endpoint = query(
      makeEndpoint("openai", { context: "/openai/v1" }, { reserved: true, modelCount: 0, baseUrls: [] }),
    ) as never;
    renderView("openai");
    expect(screen.getByText("Not in effect yet")).toBeInTheDocument();
    expect(screen.getByText(/No AI gateway has provisioned this endpoint/)).toBeInTheDocument();
    expect(screen.getByText("No AI gateway is connected yet.")).toBeInTheDocument();
  });

  it("flags a model the gateway doesn't serve here with no delete on the page", async () => {
    api.endpoint = query(
      makeEndpoint("partners", {}, {
        modelCount: 1,
        gateways: [{ gatewayId: "gw-1", gatewayName: "default", status: "DEPLOYED" }],
        baseUrls: [{ gatewayId: "gw-1", url: "http://default/partners/v1" }],
      }),
    ) as never;
    api.models = query({
      list: [
        makeModel({ endpoints: ["openai", "partners"] }, {
          gateways: [{ gatewayId: "gw-1", gatewayName: "default", status: "DEPLOYED", reason: "NOT_SERVED_ON_ENDPOINTS: partners: route denies it" }],
        }),
      ],
    }) as never;
    renderView("partners");
    expect(screen.getByText("Deployed · not served here")).toBeInTheDocument();
    expect(screen.getByText("route denies it")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Undeploy" })).toBeInTheDocument();
    // edge-eu shares default's environment, so it waits for an undeploy there.
    expect(screen.queryByRole("button", { name: "Deploy" })).not.toBeInTheDocument();
    // No line under the title, and no identifier under the model's name.
    expect(screen.queryByText(/OpenAI format/)).not.toBeInTheDocument();
    expect(screen.queryByText("Models that name this endpoint.")).not.toBeInTheDocument();
    expect(screen.queryByText("support-router")).not.toBeInTheDocument();
    // Deleting is on the endpoints table, not here.
    expect(screen.queryByRole("button", { name: "Delete endpoint" })).not.toBeInTheDocument();
  });

  it("shows the base URLs in a gateways table per environment", () => {
    api.gateways = query({
      gateways: [
        makeGateway(),
        {
          ...makeGateway("gw-2", "edge-eu"),
          environments: [{ id: "env-2", name: "prod", displayName: "Production" }],
        },
      ],
    }) as never;
    api.endpoint = query(
      makeEndpoint("partners", { context: "/partners/v1", gateways: ["default"] }, {
        gateways: [{ gatewayId: "gw-1", gatewayName: "default", status: "DEPLOYED" }],
        baseUrls: [{ gatewayId: "gw-1", url: "http://default/partners/v1" }],
      }),
    ) as never;
    renderView("partners");
    const dflt = screen.getByRole("region", { name: "Environment: default" });
    expect(within(dflt).getByText("http://default/partners/v1")).toBeInTheDocument();
    const prod = screen.getByRole("region", { name: "Environment: Production" });
    expect(within(prod).getByText("edge-eu")).toBeInTheDocument();
    expect(within(prod).getByRole("button", { name: "Deploy" })).toBeInTheDocument();
  });

  it("holds an environment's other gateways until the endpoint is undeployed there", () => {
    api.endpoint = query(
      makeEndpoint("partners", { context: "/partners/v1", gateways: ["default"] }, {
        gateways: [{ gatewayId: "gw-1", gatewayName: "default", status: "DEPLOYED" }],
        baseUrls: [{ gatewayId: "gw-1", url: "http://default/partners/v1" }],
      }),
    ) as never;
    renderView("partners");
    const edge = screen.getByText("edge-eu").closest("tr") as HTMLElement;
    expect(
      within(edge).getByText(/Undeploy it there first to use this gateway/),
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
    api.endpoint = query(
      makeEndpoint("partners", { context: "/partners/v1", gateways: ["default"] }, {
        gateways: [{ gatewayId: "gw-1", gatewayName: "default", status: "DEPLOYED" }],
        baseUrls: [{ gatewayId: "gw-1", url: "http://default/partners/v1" }],
      }),
    ) as never;
    renderView("partners");
    fireEvent.click(screen.getByRole("button", { name: "Deploy" }));
    await waitFor(() => expect(api.updateEndpoint.mutateAsync).toHaveBeenCalledTimes(1));
    expect(api.updateEndpoint.mutateAsync.mock.calls[0][0].body.spec.gateways).toEqual([
      "default",
      "edge-eu",
    ]);
  });
});

describe("EndpointViewPage · API keys", () => {
  const provisioned = () =>
    query(
      makeEndpoint("openai", { context: "/openai/v1" }, {
        reserved: true,
        baseUrls: [{ gatewayId: "gw-1", url: "http://default/openai/v1" }],
      }),
    ) as never;

  it("lists the endpoint's keys, with agents' keys read-only and linked to the agent", () => {
    api.endpoint = provisioned();
    api.keys = query({
      keys: [
        { name: "billing", maskedApiKey: "****3f9a", status: "active", createdAt: "" },
        {
          name: "agent-support-agent-support-llm-default",
          maskedApiKey: "****9b07",
          status: "active",
          createdAt: "",
          managedBy: { agentName: "support-agent", configurationName: "support-llm", projectName: "care" },
        },
      ],
    }) as never;
    renderView("openai");
    expect(screen.getByRole("button", { name: "Rotate billing" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "support-agent" })).toHaveAttribute(
      "href",
      "/org/acme/project/care/agents/support-agent/configure",
    );
    expect(screen.queryByRole("button", { name: /Rotate agent-/ })).not.toBeInTheDocument();
  });

  it("generates a key on the endpoint and shows it once", async () => {
    api.endpoint = provisioned();
    api.createKey.mutateAsync.mockResolvedValue({ status: "ok", message: "", apiKey: "sk-secret-value" });
    renderView("openai");
    fireEvent.click(screen.getByRole("button", { name: "Generate API key" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("Name"), { target: { value: "billing-service" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Generate" }));
    await waitFor(() => expect(api.createKey.mutateAsync).toHaveBeenCalled());
    expect(api.createKey.mutateAsync.mock.calls[0][0]).toMatchObject({
      params: { orgName: "acme", endpointId: "openai" },
      body: { name: "billing-service" },
    });
    expect(await screen.findByDisplayValue("sk-secret-value")).toBeInTheDocument();
  });

  it("has no keys where they'd do nothing or the user can't manage them", () => {
    // Not provisioned yet.
    api.endpoint = query(
      makeEndpoint("openai", { context: "/openai/v1" }, { reserved: true, baseUrls: [] }),
    ) as never;
    const first = renderView("openai");
    expect(screen.queryByRole("button", { name: "Generate API key" })).not.toBeInTheDocument();
    first.unmount();
    // Security off.
    api.endpoint = query(
      makeEndpoint("sandbox", { security: { enabled: false } }, {
        baseUrls: [{ gatewayId: "gw-1", url: "http://default/sandbox" }],
      }),
    ) as never;
    const second = renderView("sandbox");
    expect(screen.queryByRole("button", { name: "Generate API key" })).not.toBeInTheDocument();
    second.unmount();
    // No key permission.
    api.endpoint = provisioned();
    renderWithProviders(<EndpointViewPage />, {
      path: "/org/acme/models/endpoints/view/openai",
      route: "/org/:orgId/models/endpoints/view/:endpointId",
      access: { model_api_key_manage: false },
    });
    expect(screen.queryByRole("button", { name: "Generate API key" })).not.toBeInTheDocument();
  });
});
