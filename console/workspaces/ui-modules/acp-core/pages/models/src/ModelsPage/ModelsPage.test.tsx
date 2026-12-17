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

import { fireEvent, screen, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("@agent-management-platform/api-client", async () =>
  (await import("../__test__/apiClientMock")).apiClientMock(),
);

import { api, listModelsCalls, query, resetApi } from "../__test__/apiClientMock";
import { makeEndpoint, makeModel, renderWithProviders } from "../__test__/renderWithProviders";
import { ModelsPage } from "./ModelsPage";

const renderModels = (access: Record<string, boolean> = {}) =>
  renderWithProviders(<ModelsPage />, { access });

beforeEach(() => resetApi());

describe("ModelsPage · Models tab", () => {
  it("shows the empty state with Add model and Add LLM provider, and no header button", () => {
    renderModels();
    expect(screen.getByText("No models yet")).toBeInTheDocument();
    expect(screen.getAllByRole("link", { name: "Add model" })).toHaveLength(1);
    expect(screen.getByRole("link", { name: "Add LLM provider" })).toBeInTheDocument();
    // No Model Endpoints tab before the first Model.
    expect(screen.getAllByRole("tab").map((t) => t.textContent)).toEqual(["Models"]);
  });

  it("shows a spinner while the models load", () => {
    api.models = { ...query(), isLoading: true } as never;
    renderModels();
    expect(screen.getByRole("progressbar", { name: "Loading models" })).toBeInTheDocument();
    expect(screen.queryByText("No models yet")).not.toBeInTheDocument();
  });

  it("shows the Model endpoints tab once a model exists", () => {
    api.models = query({ list: [makeModel()] }) as never;
    renderModels();
    expect(screen.getAllByRole("tab").map((t) => t.textContent)).toEqual([
      "Models",
      "Model endpoints",
    ]);
  });

  it("shows a load error instead of the empty state", () => {
    api.models = { ...query(), isError: true, error: new Error("x") } as never;
    renderModels();
    expect(screen.getByText(/Models could not be loaded/)).toBeInTheDocument();
    expect(screen.queryByText("No models yet")).not.toBeInTheDocument();
  });

  it("lists a model by name with its endpoints and no status column", () => {
    api.models = query({
      list: [
        makeModel(
          {
            endpoints: ["openai", "partners"],
            targets: [
              { provider: "openai-prod", name: "gpt-4o-mini", alias: "primary" },
              { provider: "anthropic-prod", name: "claude" },
            ],
            routing: {
              policy: { name: "model-weighted-round-robin", version: "v1" },
              params: {
                models: [
                  { model: "primary", weight: 1 },
                  { model: "claude", weight: 1 },
                ],
              },
            },
          },
          {
            gateways: [
              {
                gatewayId: "gw-1",
                gatewayName: "default",
                status: "DEPLOYED",
                reason: "NOT_SERVED_ON_ENDPOINTS: partners: route denies POST /v1/messages",
              },
            ],
          },
        ),
      ],
    }) as never;
    renderModels();
    const row = screen.getAllByRole("row")[1];
    expect(within(row).getByText("Support Router")).toBeInTheDocument();
    // No identifier under the name; the version has its own column next to it.
    expect(within(row).queryByText("support-router")).not.toBeInTheDocument();
    expect(within(row).getByText("v1.0")).toBeInTheDocument();
    const headers = screen.getAllByRole("columnheader").map((h) => h.textContent);
    expect(headers.slice(0, 3)).toEqual(["Name", "Version", "Endpoints"]);
    expect(headers).not.toContain("Status");
    expect(within(row).getByText("openai")).toBeInTheDocument();
    expect(within(row).getByText("partners")).toBeInTheDocument();
    // Where it runs is on its Deployments tab, per environment.
    expect(within(row).queryByText(/Deployed/)).not.toBeInTheDocument();
    expect(screen.queryByText("Weighted round robin")).not.toBeInTheDocument();
    // The add button sits in the tab, next to search.
    expect(screen.getByRole("link", { name: "Add model" })).toBeInTheDocument();
  });

  it("hides write actions without model_write", () => {
    api.models = query({ list: [makeModel()] }) as never;
    renderModels({ model_write: false });
    expect(screen.queryByRole("link", { name: "Add model" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Delete Support Router/ })).not.toBeInTheDocument();
  });

  it("lists the agents that block a delete", async () => {
    api.models = query({ list: [makeModel()] }) as never;
    api.deleteModel.mutateAsync.mockRejectedValue({
      code: "MODEL_IN_USE",
      message: "deleting it would cut off 1 agent model configuration",
      additionalData: {
        affectedBindings: [
          {
            agentName: "support-agent",
            projectName: "care",
            configurationName: "llm",
            model: "support-router",
            endpoint: "openai",
          },
        ],
      },
    });
    renderModels();
    fireEvent.click(screen.getByRole("button", { name: "Delete Support Router" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Delete" }));
    expect(await screen.findByText("Can't delete Support Router")).toBeInTheDocument();
    expect(await screen.findByRole("link", { name: "support-agent" })).toHaveAttribute(
      "href",
      "/org/acme/project/care/agents/support-agent/configure",
    );
  });

  it("pages through more than five models", () => {
    api.models = query({
      list: Array.from({ length: 7 }, (_, i) => {
        const m = makeModel({ displayName: `Model ${i + 1}` });
        return { ...m, metadata: { ...m.metadata, name: `model-${i + 1}` } };
      }),
    }) as never;
    renderModels();
    expect(screen.getAllByRole("row")).toHaveLength(6);
    fireEvent.click(screen.getByRole("button", { name: /next page/i }));
    expect(screen.getByText("Model 7")).toBeInTheDocument();
  });

  it("says a delete undeploys the model, without API keys", async () => {
    api.models = query({ list: [makeModel()] }) as never;
    renderModels();
    fireEvent.click(screen.getByRole("button", { name: "Delete Support Router" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(/Deleting undeploys Support Router/)).toBeInTheDocument();
    expect(within(dialog).queryByText(/API keys/)).not.toBeInTheDocument();
  });

  it("marks a managed model, keeps Delete disabled, and offers Detach", async () => {
    const managed = {
      manager: "ai-gateway",
      managerDisplayName: "AI Gateway",
      managerActive: true,
      sourceLabel: "prod-eu",
      editableFields: ["description"],
    };
    api.models = query({ list: [makeModel({}, { managed })] }) as never;
    renderModels();
    const row = screen.getAllByRole("row")[1];
    expect(within(row).getByText("Gateway import")).toBeInTheDocument();
    expect(within(row).getByRole("button", { name: "Delete Support Router" })).toBeDisabled();
    fireEvent.click(within(row).getByRole("button", { name: "Detach Support Router" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Detach" }));
    expect(api.detachModel.mutate).toHaveBeenCalledWith({
      orgName: "acme",
      modelId: "support-router",
    });
  });

  it("offers no Detach for a model no module manages", () => {
    api.models = query({ list: [makeModel()] }) as never;
    renderModels();
    expect(screen.queryByRole("button", { name: /Detach/ })).not.toBeInTheDocument();
  });

  it("has no provider or gateway filters, and lists every Model", () => {
    api.models = query({ list: [makeModel()] }) as never;
    renderModels();
    expect(screen.queryByRole("combobox", { name: "Filter by provider" })).not.toBeInTheDocument();
    // useListAllModels reads every page; no filter narrows it.
    expect(listModelsCalls[listModelsCalls.length - 1]).toEqual([{ orgName: "acme" }]);
  });
});

describe("ModelsPage · Endpoints tab", () => {
  const renderEndpoints = () =>
    renderWithProviders(<ModelsPage />, {
      path: "/org/acme/models/endpoints",
      route: "/org/:orgId/models/endpoints",
    });

  it("lists the default endpoint first, then gateway-created ones, with no add or delete", () => {
    api.endpoints = query({
      list: [
        makeEndpoint("sandbox", { displayName: "Sandbox" }, { modelCount: 0 }),
        makeEndpoint("openai", { context: "/openai/v1" }),
      ],
    }) as never;
    renderEndpoints();
    const rows = screen.getAllByRole("row");
    expect(rows).toHaveLength(3);
    expect(within(rows[1]).getByText("Default")).toBeInTheDocument();
    expect(within(rows[2]).getByText("Sandbox")).toBeInTheDocument();
    expect(within(rows[2]).queryByText("Default")).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Add endpoint" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Delete/ })).not.toBeInTheDocument();
    expect(screen.getByText(/Each AI gateway provisions the default endpoint/)).toBeInTheDocument();
    const headers = screen.getAllByRole("columnheader").map((h) => h.textContent);
    expect(headers.slice(0, 3)).toEqual(["Name", "Version", "Base path"]);
    // Security and placement are the AI Gateway's, on the endpoint's page.
    expect(headers).not.toContain("Status");
    expect(headers).not.toContain("Security");
  });

  it("shows a spinner while the endpoints load", () => {
    api.endpoints = { ...query(), isLoading: true } as never;
    renderEndpoints();
    expect(screen.getByRole("progressbar", { name: "Loading model endpoints" })).toBeInTheDocument();
  });

  it("links each endpoint's name to its page, for keyboard users too", () => {
    api.endpoints = query({ list: [makeEndpoint("sandbox", { displayName: "Sandbox" })] }) as never;
    renderEndpoints();
    const link = screen.getByRole("link", { name: /Sandbox/ });
    expect(link).toHaveAttribute("href", "/org/acme/models/endpoints/view/sandbox");
    fireEvent.click(link);
    expect(screen.getByText("at /org/acme/models/endpoints/view/sandbox")).toBeInTheDocument();
  });

  it("marks an endpoint a gateway created, as its own page does", () => {
    const managed = {
      manager: "ai-gateway",
      managerDisplayName: "AI Gateway",
      managerActive: true,
      sourceLabel: "edge",
      editableFields: ["description"],
    };
    api.endpoints = query({
      list: [makeEndpoint("openai"), makeEndpoint("sandbox", {}, { managed })],
    }) as never;
    renderEndpoints();
    const rows = screen.getAllByRole("row");
    expect(within(rows[1]).queryByText("Gateway import")).not.toBeInTheDocument();
    expect(within(rows[2]).getByText("Gateway import")).toBeInTheDocument();
  });

  // Whether a gateway serves the default endpoint is the AI Gateway's to say, on the endpoint's
  // Overview and Deployment tabs: the list makes no claim about it.
  it("makes no deployment claim about the default endpoint", () => {
    api.endpoints = query({ list: [makeEndpoint("openai")] }) as never;
    renderEndpoints();
    expect(screen.queryByText("Not deployed")).not.toBeInTheDocument();
    expect(screen.queryByText(/effective yet/)).not.toBeInTheDocument();
  });
});
