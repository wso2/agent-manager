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
  makeProvider,
  renderWithProviders,
} from "../__test__/renderWithProviders";
import { ModelViewPage } from "./ModelViewPage";

const deployed = (reason?: string, status = "DEPLOYED") =>
  makeModel({ gateways: ["gw-1"] }, { gateways: [{ gatewayId: "gw-1", gatewayName: "default", status, reason }] });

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

const renderTab = (tab: "routing" | "deployments", access: Record<string, boolean> = {}) =>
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
      makeModel({ gateways: ["gw-1"], targets: [{ provider: "p1", name: "gpt-4o-mini" }, ...targets] }),
    ) as never;
    renderOverview();
    expect(screen.getByText("Target providers")).toBeInTheDocument();
    for (const p of ["p1", "p2", "p3", "p4", "p5"]) {
      expect(screen.getAllByText(p)).toHaveLength(1);
    }
    expect(screen.queryByText("p6")).not.toBeInTheDocument();
    expect(screen.getByText("+2")).toBeInTheDocument();
  });

  it("has Overview, Routing and Deployments tabs and no line under the title", () => {
    api.model = query(deployed()) as never;
    renderOverview();
    const tabs = screen.getAllByRole("tab").map((t) => t.textContent);
    expect(tabs.slice(0, 3)).toEqual(["Overview", "Routing", "Deployments"]);
    expect(screen.getByRole("tab", { name: "Overview" })).toHaveAttribute("aria-selected", "true");
    expect(screen.queryByText(/Clients send/)).not.toBeInTheDocument();
    // Deployments and routing live on their own tabs.
    expect(screen.queryByRole("button", { name: "Undeploy" })).not.toBeInTheDocument();
    expect(screen.queryByText("Targets and routing")).not.toBeInTheDocument();
    expect(screen.getByText("Used by")).toBeInTheDocument();
  });

  it("shows the targets and routing on the Routing tab", () => {
    api.model = query(deployed()) as never;
    renderTab("routing");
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
          gateways: ["gw-1"],
          targets: [
            { provider: "openai-prod", name: "gpt-4o" },
            { provider: "azure-prod", name: "gpt-4o", alias: "azure-prod" },
          ],
          routing: { policy: { name: "model-weighted-round-robin", version: "v1" } },
        },
        { gateways: [{ gatewayId: "gw-1", gatewayName: "default", status: "DEPLOYED" }] },
      ),
    ) as never;
    renderTab("routing");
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

describe("ModelViewPage · deployments", () => {
  it("shows the failure the gateway reported, split into code and detail", () => {
    api.model = query(deployed("MODEL_VALIDATION_FAILED: spec.endpoints[1]: no transformer", "FAILED")) as never;
    renderTab("deployments");
    expect(screen.getAllByText("Support Router").length).toBeGreaterThan(0);
    expect(screen.getAllByText("Failed").length).toBeGreaterThan(0);
    expect(screen.getByText(/refused this definition/)).toBeInTheDocument();
    expect(screen.getByText("MODEL_VALIDATION_FAILED: spec.endpoints[1]: no transformer")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Deploy again" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Move here" })).toBeInTheDocument();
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

});

describe("ModelViewPage · keys", () => {
  it("shows the key summary only to key managers", () => {
    api.model = query(deployed()) as never;
    api.keys = query({ keys: [{ name: "k", maskedApiKey: "x", status: "active", createdAt: "" }] }) as never;
    const { unmount } = renderOverview();
    expect(screen.getByText("1 active · 0 for agents")).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "API keys" })).toBeInTheDocument();
    unmount();
    renderOverview({ model_api_key_manage: false });
    expect(screen.getByText("1 agent")).toBeInTheDocument();
    expect(screen.queryByRole("tab", { name: "API keys" })).not.toBeInTheDocument();
  });
});

describe("ModelViewPage · API keys", () => {
  it("marks agent keys read-only and offers rotate and revoke on the others", () => {
    api.model = query(deployed()) as never;
    api.keys = query({
      keys: [
        { name: "billing", maskedApiKey: "****3f9a", status: "active", createdAt: "" },
        {
          name: "agent-support-agent-support-llm-default",
          maskedApiKey: "****9b07",
          status: "active",
          createdAt: "",
          managedBy: { agentName: "support-agent", configurationName: "support-llm" },
        },
      ],
    }) as never;
    renderKeys();
    expect(screen.getByRole("button", { name: "Rotate billing" })).toBeInTheDocument();
    expect(screen.getAllByRole("columnheader").map((c) => c.textContent)).toEqual([
      "Name", "Key", "Status", "Expires", "Created", "Actions",
    ]);
    expect(screen.getAllByText("Active")).toHaveLength(2);
    // The agent that owns a key is named under the key's name.
    expect(screen.getByRole("link", { name: "support-agent" })).toHaveAttribute(
      "href",
      "/org/acme/project/care/agents/support-agent/configure",
    );
    expect(screen.queryByRole("button", { name: /Rotate agent-/ })).not.toBeInTheDocument();
    expect(
      screen.getByLabelText("agent-support-agent-support-llm-default is managed from the agent's model configuration"),
    ).toBeInTheDocument();
  });

  it("generates a key and shows it once", async () => {
    api.model = query(deployed()) as never;
    api.createKey.mutateAsync.mockResolvedValue({ status: "ok", message: "", apiKey: "sk-secret-value" });
    renderKeys();
    fireEvent.click(screen.getByRole("button", { name: "Generate API key" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("Name"), { target: { value: "billing-service" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Generate" }));
    await waitFor(() => expect(api.createKey.mutateAsync).toHaveBeenCalled());
    expect(api.createKey.mutateAsync.mock.calls[0][0].body).toMatchObject({ name: "billing-service" });
    expect(await screen.findByText("API key billing-service created")).toBeInTheDocument();
    expect(screen.getByDisplayValue("sk-secret-value")).toBeInTheDocument();
  });

  it("says keys aren't needed when every endpoint has them off", () => {
    api.model = query(deployed()) as never;
    api.endpoints = query({ list: [makeEndpoint("openai", { security: { enabled: false } })] }) as never;
    renderKeys();
    expect(screen.getByText("API keys aren't needed for this model")).toBeInTheDocument();
  });

  it("sends users without key access back to the overview", () => {
    api.model = query(deployed()) as never;
    renderKeys({ model_api_key_manage: false });
    expect(screen.getByText("at /org/acme/models/view/support-router")).toBeInTheDocument();
  });
});
