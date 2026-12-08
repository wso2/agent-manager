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
// The policy picker has its own tests and fetches a catalog; a title is enough here.
vi.mock("@agent-management-platform/shared-component", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  PolicyListSection: ({ title }: { title: string }) => <div>{title}</div>,
}));

import { api, query, resetApi } from "../__test__/apiClientMock";
import {
  makeEndpoint,
  makeGateway,
  makeModel,
  makeProvider,
  renderWithProviders,
} from "../__test__/renderWithProviders";
import { ModelForm } from "./ModelForm";

beforeEach(() => {
  resetApi();
  api.providers = query({ providers: [makeProvider("openai-prod"), makeProvider("anthropic-prod", "route")] }) as never;
  api.endpoints = query({ list: [makeEndpoint("openai", { context: "/openai/v1" }), makeEndpoint("partners")] }) as never;
  api.gateways = query({ gateways: [makeGateway()] }) as never;
});

const type = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });

const chooseProvider = async (index: number, name: RegExp) => {
  fireEvent.mouseDown(screen.getAllByRole("combobox", { name: "LLM provider" })[index]);
  fireEvent.click(await screen.findByRole("option", { name }));
};

describe("ModelForm · create", () => {
  it("creates a model on the only gateway and opens its page", async () => {
    api.createModel.mutateAsync.mockResolvedValue(makeModel());
    renderWithProviders(<ModelForm orgId="acme" />, { path: "/org/acme/models/add", route: "/org/:orgId/models/add" });
    const create = screen.getByRole("button", { name: "Create model" });
    expect(create).toBeDisabled();
    type("Name", "Support Router");
    expect(screen.getByLabelText("Identifier")).toHaveValue("support-router");
    expect(screen.queryByLabelText("Model name clients send")).not.toBeInTheDocument();
    // One target: nothing to route.
    expect(screen.queryByLabelText("Routing policy")).not.toBeInTheDocument();
    await chooseProvider(0, /^openai-prod/);
    // Disabled until the target names its model too.
    expect(create).toBeDisabled();
    type("Model", "gpt-4o-mini");
    expect(create).toBeEnabled();
    fireEvent.click(create);

    await waitFor(() => expect(api.createModel.mutateAsync).toHaveBeenCalled());
    const { body } = api.createModel.mutateAsync.mock.calls[0][0];
    expect(body.metadata.name).toBe("support-router");
    expect(body.spec).toMatchObject({
      displayName: "Support Router",
      modelName: "support-router",
      endpoints: ["openai"],
      targets: [{ provider: "openai-prod", name: "gpt-4o-mini" }],
      gateways: ["gw-1"],
    });
    expect(body.spec.routing).toBeUndefined();
    expect(await screen.findByText("at /org/acme/models/view/support-router")).toBeInTheDocument();
  });

  it("asks for routing weights with two targets and warns about a routed provider", async () => {
    renderWithProviders(<ModelForm orgId="acme" />, { path: "/org/acme/models/add", route: "/org/:orgId/models/add" });
    fireEvent.click(screen.getByRole("button", { name: "Add target" }));
    await chooseProvider(1, /^anthropic-prod/);
    expect(screen.getByText(/Requests go through anthropic-prod's own route/)).toBeInTheDocument();
    expect(screen.getByText("Through provider's route")).toBeInTheDocument();
    expect(screen.getByLabelText("Routing policy")).toBeInTheDocument();
    expect(screen.getAllByText("50%")).toHaveLength(2);
  });

  it("names its sections as reviewed", () => {
    renderWithProviders(<ModelForm orgId="acme" />, { path: "/org/acme/models/add", route: "/org/:orgId/models/add" });
    expect(screen.getByText("Target providers")).toBeInTheDocument();
    expect(screen.getByText("Endpoints")).toBeInTheDocument();
    expect(screen.getByText("Model policies (optional)")).toBeInTheDocument();
    expect(screen.queryByText(/Alias/)).not.toBeInTheDocument();
  });

  it("shows a taken model name on the identifier", async () => {
    api.createModel.mutateAsync.mockRejectedValue({ code: "MODEL_NAME_TAKEN", message: "support-router is used by Chat Legacy" });
    renderWithProviders(<ModelForm orgId="acme" />, { path: "/org/acme/models/add", route: "/org/:orgId/models/add" });
    type("Name", "Support Router");
    await chooseProvider(0, /^openai-prod/);
    type("Model", "gpt-4o-mini");
    fireEvent.click(screen.getByRole("button", { name: "Create model" }));
    expect(await screen.findByText("That model name is already used")).toBeInTheDocument();
    expect(screen.getAllByText("support-router is used by Chat Legacy").length).toBeGreaterThan(1);
  });
});

describe("ModelForm · edit", () => {
  const binding = {
    agentName: "support-agent",
    projectName: "care",
    configurationName: "support-llm",
    model: "support-router",
    endpoint: "openai",
  };

  it("lists affected agents on a 409 and repeats the save with force", async () => {
    const model = makeModel({}, { gateways: [{ gatewayId: "gw-1", gatewayName: "default", status: "DEPLOYED" }] });
    api.updateModel.mutateAsync
      .mockRejectedValueOnce({ code: "MODEL_IN_USE", message: "in use", additionalData: { affectedBindings: [binding] } })
      .mockResolvedValueOnce(model);
    renderWithProviders(<ModelForm orgId="acme" model={model} />, {
      path: "/org/acme/models/view/support-router/edit",
      route: "/org/:orgId/models/view/:modelId/edit",
    });
    expect(screen.getByLabelText("Identifier")).toBeDisabled();
    expect(screen.getByText(/Deployed on default/)).toBeInTheDocument();
    type("Description (optional)", "Moved to a new provider");
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));

    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("This change affects 1 agent")).toBeInTheDocument();
    // The model name clients send is kept as saved.
    expect(api.updateModel.mutateAsync.mock.calls[0][0].body.spec.modelName).toBe("support-router");
    // Placement is kept: an edit never sends spec.gateways.
    expect(api.updateModel.mutateAsync.mock.calls[0][0].body.spec).not.toHaveProperty("gateways");

    fireEvent.click(within(dialog).getByRole("button", { name: "Change anyway" }));
    await waitFor(() => expect(api.updateModel.mutateAsync).toHaveBeenCalledTimes(2));
    expect(api.updateModel.mutateAsync.mock.calls[1][0]).toMatchObject({ force: true });
  });
});
