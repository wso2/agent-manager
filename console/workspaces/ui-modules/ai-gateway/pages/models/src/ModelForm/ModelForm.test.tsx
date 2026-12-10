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

import { fireEvent, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("@agent-management-platform/api-client", async () =>
  (await import("../__test__/apiClientMock")).apiClientMock(),
);
// The policy picker has its own tests and fetches a catalog; a title is enough here.
vi.mock("@agent-management-platform/shared-component", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  PolicyListSection: ({ title }: { title: string }) => <div>{title}</div>,
  // The provider form has its own tests; submitting is enough here.
  AddLLMProviderForm: ({ onSubmit, submitLabel }: {
    onSubmit: (values: unknown, guardrails: unknown[]) => void;
    submitLabel: string;
  }) => (
    <button type="button" onClick={() => onSubmit({ name: "new-prov" }, [])}>
      {submitLabel}
    </button>
  ),
  buildCreateLLMProviderRequest: (values: unknown) => values,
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
      gateways: ["default"], // by handle
    });
    expect(body.spec.routing).toBeUndefined();
    expect(await screen.findByText("at /org/acme/models/view/support-router")).toBeInTheDocument();
  });

  it("leaves routing out of create, sending two targets round robin, and warns about a routed provider", async () => {
    api.createModel.mutateAsync.mockResolvedValue(makeModel());
    renderWithProviders(<ModelForm orgId="acme" />, { path: "/org/acme/models/add", route: "/org/:orgId/models/add" });
    type("Name", "Support Router");
    await chooseProvider(0, /^openai-prod/);
    fireEvent.click(screen.getByRole("button", { name: "Add target" }));
    await chooseProvider(1, /^anthropic-prod/);
    expect(screen.getByText(/Requests go through anthropic-prod's own route/)).toBeInTheDocument();
    expect(screen.getByText("Through provider's route")).toBeInTheDocument();
    // Routing is changed on the model's Routing tab once it exists.
    expect(screen.queryByLabelText("Routing policy")).not.toBeInTheDocument();
    expect(screen.getByText(/targets in turn \(round robin\)/)).toBeInTheDocument();
    const [first, second] = screen.getAllByLabelText("Model");
    fireEvent.change(first, { target: { value: "gpt-4o-mini" } });
    fireEvent.change(second, { target: { value: "claude-haiku" } });
    fireEvent.click(screen.getByRole("button", { name: "Create model" }));
    await waitFor(() => expect(api.createModel.mutateAsync).toHaveBeenCalled());
    const { routing } = api.createModel.mutateAsync.mock.calls[0][0].body.spec;
    expect(routing.policy.name).toBe("model-round-robin");
    const weights = routing.params.models.map((m: { weight?: number }) => m.weight);
    expect(weights).toEqual([undefined, undefined]);
  });

  it("names its sections as reviewed", () => {
    renderWithProviders(<ModelForm orgId="acme" />, { path: "/org/acme/models/add", route: "/org/:orgId/models/add" });
    expect(screen.getByText("Target providers")).toBeInTheDocument();
    // Models are served on the default endpoint: nothing to choose.
    expect(screen.queryByText("Endpoints")).not.toBeInTheDocument();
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

describe("ModelForm · create a provider inline", () => {
  const renderCreate = (access?: Record<string, boolean>) =>
    renderWithProviders(<ModelForm orgId="acme" />, {
      path: "/org/acme/models/add",
      route: "/org/:orgId/models/add",
      access,
    });

  it("creates an LLM provider from a target's picker and uses it there", async () => {
    api.createProvider.mutate.mockImplementation(
      (_req: unknown, opts: { onSuccess: (p: { id: string }) => void }) =>
        opts.onSuccess({ id: "new-prov" }),
    );
    renderCreate();
    await chooseProvider(0, /Create LLM provider/);
    expect(await screen.findByText("Once it's created, this target uses it.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Create and use provider" }));
    expect(api.createProvider.mutate).toHaveBeenCalledWith(
      { params: { orgName: "acme" }, body: { name: "new-prov" } },
      expect.anything(),
    );
    await waitFor(() =>
      expect(screen.getByRole("combobox", { name: "LLM provider" })).toHaveTextContent("new-prov"),
    );
    await waitFor(() =>
      expect(screen.queryByText("Once it's created, this target uses it.")).not.toBeInTheDocument(),
    );
  });

  it("offers to create the first provider when there are none", async () => {
    api.providers = query({ providers: [] }) as never;
    renderCreate();
    fireEvent.click(screen.getByRole("button", { name: "Create LLM provider" }));
    expect(await screen.findByText("Once it's created, this target uses it.")).toBeInTheDocument();
  });

  it("offers no create without permission to write LLM providers", async () => {
    renderCreate({ llm_provider_write: false });
    fireEvent.mouseDown(screen.getByRole("combobox", { name: "LLM provider" }));
    await screen.findByRole("option", { name: /^openai-prod/ });
    expect(screen.queryByRole("option", { name: /Create LLM provider/ })).not.toBeInTheDocument();
  });
});
