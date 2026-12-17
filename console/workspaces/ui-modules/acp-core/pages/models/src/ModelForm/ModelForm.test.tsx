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

// What the stand-in provider form submits.
const providerForm = vi.hoisted(() => ({ values: { name: "new-prov" } as Record<string, unknown> }));

vi.mock("@agent-management-platform/api-client", async () =>
  (await import("../__test__/apiClientMock")).apiClientMock(),
);
// The policy picker has its own tests and fetches a catalog; a title is enough here.
vi.mock("@agent-management-platform/shared-component", async (importOriginal) => ({
  ...(await importOriginal<object>()),
  PolicyListSection: ({
    title,
    readOnly,
    onAdd,
  }: {
    title: string;
    readOnly?: boolean;
    onAdd: (p: { name: string; version: string }) => void;
  }) => (
    <>
      <div data-readonly={readOnly ? "true" : undefined}>{title}</div>
      <button type="button" onClick={() => onAdd({ name: "rl", version: "v1" })}>
        {`Add to ${title}`}
      </button>
    </>
  ),
  // The provider form has its own tests; submitting is enough here.
  AddLLMProviderForm: ({
    onSubmit,
    submitLabel,
  }: {
    onSubmit: (values: unknown, guardrails: unknown[]) => void;
    submitLabel: string;
  }) => (
    <button type="button" onClick={() => onSubmit(providerForm.values, [])}>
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
import { UIModuleStatusProvider } from "@agent-management-platform/views";
import { ModelForm } from "./ModelForm";


beforeEach(() => {
  resetApi();
  api.providers = query({
    providers: [makeProvider("openai-prod"), makeProvider("anthropic-prod", "route")],
  }) as never;
  api.endpoints = query({
    list: [makeEndpoint("openai", { context: "/openai/v1" }), makeEndpoint("partners")],
  }) as never;
  api.gateways = query({ gateways: [makeGateway()] }) as never;
});

const type = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });

const chooseProvider = async (index: number, name: RegExp) => {
  fireEvent.mouseDown(screen.getAllByRole("combobox", { name: "LLM provider" })[index]);
  fireEvent.click(await screen.findByRole("option", { name }));
};

const renderForm = (gateway: "installed" | "not-installed" = "installed") =>
  renderWithProviders(
    <UIModuleStatusProvider value={{ "ai-gateway": gateway }}>
      <ModelForm orgId="acme" />
    </UIModuleStatusProvider>,
    { path: "/org/acme/models/add", route: "/org/:orgId/models/add" },
  );

const fillIn = async () => {
  type("Name", "Support Router");
  await chooseProvider(0, /^openai-prod/);
  type("Model", "gpt-4o-mini");
};

describe("ModelForm · create", () => {
  it("creates a model on the only gateway and opens its page", async () => {
    api.createModel.mutateAsync.mockResolvedValue(makeModel());
    renderWithProviders(<ModelForm orgId="acme" />, {
      path: "/org/acme/models/add",
      route: "/org/:orgId/models/add",
    });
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
    });
    expect(body.spec).not.toHaveProperty("gateways");
    expect(body.spec.routing).toBeUndefined();
    // Then where it runs, in the Model's gateway config.
    await waitFor(() => expect(api.updateModelGateway.mutateAsync).toHaveBeenCalled());
    expect(api.updateModelGateway.mutateAsync.mock.calls[0][0]).toEqual({
      params: { orgName: "acme", modelId: "support-router" },
      body: { policies: [], faultPolicies: [], gateways: ["default"] }, // by handle
    });
    expect(await screen.findByText("at /org/acme/models/view/support-router")).toBeInTheDocument();
  });

  it("asks nothing of the AI Gateway while it is off, and creates the Model alone", async () => {
    api.createModel.mutateAsync.mockResolvedValue(makeModel());
    renderForm("not-installed");
    expect(screen.queryByText("Model policies (optional)")).not.toBeInTheDocument();
    expect(screen.queryByText(/Deploy after creating/)).not.toBeInTheDocument();
    await fillIn();
    fireEvent.click(screen.getByRole("button", { name: "Create model" }));
    expect(await screen.findByText("at /org/acme/models/view/support-router")).toBeInTheDocument();
    expect(api.createModel.mutateAsync).toHaveBeenCalledTimes(1);
    expect(api.updateModelGateway.mutateAsync).not.toHaveBeenCalled();
  });

  it("asks for no policies without gateway write access", () => {
    renderWithProviders(
      <UIModuleStatusProvider value={{ "ai-gateway": "installed" }}>
        <ModelForm orgId="acme" />
      </UIModuleStatusProvider>,
      {
        path: "/org/acme/models/add",
        route: "/org/:orgId/models/add",
        access: { model_gateway_write: false },
      },
    );
    expect(screen.queryByText("Model policies (optional)")).not.toBeInTheDocument();
    expect(screen.queryByText("Fault policies (optional)")).not.toBeInTheDocument();
  });

  it("keeps a Model whose deploy failed, and retries the same settings", async () => {
    api.createModel.mutateAsync.mockResolvedValue(makeModel());
    api.updateModelGateway.mutateAsync
      .mockRejectedValueOnce(new Error("gateway unreachable"))
      .mockResolvedValueOnce({});
    renderForm();
    await fillIn();
    fireEvent.click(screen.getByRole("button", { name: "Create model" }));
    expect(
      await screen.findByText(
        /Support Router was created, but its gateway settings were not saved/,
      ),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Create model" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(await screen.findByText("at /org/acme/models/view/support-router")).toBeInTheDocument();
    expect(api.createModel.mutateAsync).toHaveBeenCalledTimes(1);
    expect(api.updateModelGateway.mutateAsync).toHaveBeenCalledTimes(2);
  });

  it("leaves routing out of create, sending two targets round robin, and warns about a routed provider", async () => {
    api.createModel.mutateAsync.mockResolvedValue(makeModel());
    renderWithProviders(<ModelForm orgId="acme" />, {
      path: "/org/acme/models/add",
      route: "/org/:orgId/models/add",
    });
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
    renderWithProviders(<ModelForm orgId="acme" />, {
      path: "/org/acme/models/add",
      route: "/org/:orgId/models/add",
    });
    expect(screen.getByText("Target providers")).toBeInTheDocument();
    // Models are served on the default endpoint: nothing to choose.
    expect(screen.queryByText("Endpoints")).not.toBeInTheDocument();
    expect(screen.getByText("Model policies (optional)")).toBeInTheDocument();
    expect(screen.queryByText(/Alias/)).not.toBeInTheDocument();
  });

  it("shows a taken model name on the identifier", async () => {
    api.createModel.mutateAsync.mockRejectedValue({
      code: "MODEL_NAME_IN_USE",
      message: "support-router is used by Chat Legacy",
    });
    renderWithProviders(<ModelForm orgId="acme" />, {
      path: "/org/acme/models/add",
      route: "/org/:orgId/models/add",
    });
    type("Name", "Support Router");
    await chooseProvider(0, /^openai-prod/);
    type("Model", "gpt-4o-mini");
    fireEvent.click(screen.getByRole("button", { name: "Create model" }));
    expect(await screen.findByText("That model name is already used")).toBeInTheDocument();
    expect(screen.getAllByText("support-router is used by Chat Legacy").length).toBeGreaterThan(1);
    // Changing the name it was about clears the refusal.
    type("Identifier", "support-router-2");
    expect(screen.queryByText("That model name is already used")).not.toBeInTheDocument();
  });

  it("keeps a taken-name refusal while other fields change", async () => {
    api.createModel.mutateAsync.mockRejectedValue({
      code: "MODEL_EXISTS",
      message: "support-router exists",
    });
    renderForm();
    await fillIn();
    fireEvent.click(screen.getByRole("button", { name: "Create model" }));
    expect(await screen.findAllByText("support-router exists")).not.toHaveLength(0);
    type("Description (optional)", "Routes support");
    expect(screen.getAllByText("support-router exists")).not.toHaveLength(0);
  });

  it("shows a spinner while the LLM providers load", () => {
    api.providers = { ...query(), isLoading: true } as never;
    renderForm();
    expect(screen.getByRole("progressbar", { name: "Loading LLM providers" })).toBeInTheDocument();
    expect(screen.queryByText("No LLM providers yet")).not.toBeInTheDocument();
  });

  it("waits for the gateways before it creates a Model to deploy", async () => {
    api.gateways = { data: undefined, isLoading: true, isError: false, error: null } as never;
    renderForm();
    await fillIn();
    const create = screen.getByRole("button", { name: "Create model" });
    expect(create).toBeDisabled();
    fireEvent.submit(create.closest("form")!);
    expect(api.createModel.mutateAsync).not.toHaveBeenCalled();
  });

  it("locks the policy lists while the Model is being created", () => {
    api.createModel = { mutateAsync: vi.fn(), mutate: vi.fn(), isPending: true } as never;
    renderForm();
    expect(screen.getByText("Model policies (optional)")).toHaveAttribute("data-readonly", "true");
    expect(screen.getByText("Fault policies (optional)")).toHaveAttribute("data-readonly", "true");
    fireEvent.click(screen.getByRole("button", { name: "Add to Model policies (optional)" }));
    fireEvent.click(screen.getByRole("button", { name: "Add to Fault policies (optional)" }));
  });

  it("sends the policies added before Create", async () => {
    api.createModel.mutateAsync.mockResolvedValue(makeModel());
    renderForm();
    await fillIn();
    fireEvent.click(screen.getByRole("button", { name: "Add to Model policies (optional)" }));
    fireEvent.click(screen.getByRole("button", { name: "Add to Fault policies (optional)" }));
    fireEvent.click(screen.getByRole("button", { name: "Create model" }));
    await waitFor(() => expect(api.updateModelGateway.mutateAsync).toHaveBeenCalled());
    const { body } = api.updateModelGateway.mutateAsync.mock.calls[0][0];
    expect(body.policies).toEqual([expect.objectContaining({ name: "rl" })]);
    expect(body.faultPolicies).toEqual([expect.objectContaining({ name: "rl" })]);
  });

  it("sends a typed model name, and shows it taken on that field", async () => {
    api.createModel.mutateAsync.mockRejectedValue({
      code: "MODEL_NAME_IN_USE",
      message: "openai/gpt-4.1 is used by Chat Legacy",
    });
    renderWithProviders(<ModelForm orgId="acme" />, {
      path: "/org/acme/models/add",
      route: "/org/:orgId/models/add",
    });
    await fillIn();
    type("Model name (optional)", "openai/gpt-4.1");
    fireEvent.click(screen.getByRole("button", { name: "Create model" }));
    await waitFor(() => expect(api.createModel.mutateAsync).toHaveBeenCalled());
    const { body } = api.createModel.mutateAsync.mock.calls[0][0];
    expect(body.metadata.name).toBe("support-router");
    expect(body.spec.modelName).toBe("openai/gpt-4.1");
    expect(await screen.findByText("That model name is already used")).toBeInTheDocument();
    expect(screen.getByLabelText("Model name (optional)")).toHaveAttribute("aria-invalid", "true");
    expect(screen.getByLabelText("Identifier")).not.toHaveAttribute("aria-invalid", "true");
  });
});

describe("ModelForm · create a provider inline", () => {
  const renderCreate = (access?: Record<string, boolean>) =>
    renderWithProviders(<ModelForm orgId="acme" />, {
      path: "/org/acme/models/add",
      route: "/org/:orgId/models/add",
      access,
    });

  beforeEach(() => {
    providerForm.values = { name: "new-prov" };
    api.createProvider.mutateAsync.mockResolvedValue({ id: "new-prov" });
  });

  it("creates an LLM provider from a target's picker and uses it there", async () => {
    renderCreate();
    await chooseProvider(0, /Create LLM provider/);
    expect(await screen.findByText("Once it's created, this target uses it.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Create and use provider" }));
    await waitFor(() =>
      expect(api.createProvider.mutateAsync).toHaveBeenCalledWith({
        params: { orgName: "acme" },
        body: { name: "new-prov" },
      }),
    );
    // No gateway chosen and not Models only: no gateway settings to save.
    expect(api.createProviderGateway.mutateAsync).not.toHaveBeenCalled();
    await waitFor(() =>
      expect(screen.getByRole("combobox", { name: "LLM provider" })).toHaveTextContent("new-prov"),
    );
    await waitFor(() =>
      expect(screen.queryByText("Once it's created, this target uses it.")).not.toBeInTheDocument(),
    );
  });

  it("saves a Models-only provider's gateway settings before using it", async () => {
    providerForm.values = { name: "new-prov", exposure: "none" };
    renderCreate();
    await chooseProvider(0, /Create LLM provider/);
    fireEvent.click(await screen.findByRole("button", { name: "Create and use provider" }));
    await waitFor(() =>
      expect(api.createProviderGateway.mutateAsync).toHaveBeenCalledWith({
        params: { orgName: "acme", providerId: "new-prov" },
        body: { exposure: "none" },
      }),
    );
    await waitFor(() =>
      expect(screen.getByRole("combobox", { name: "LLM provider" })).toHaveTextContent("new-prov"),
    );
  });

  it("keeps the drawer open with a retry when the gateway settings fail", async () => {
    providerForm.values = { name: "new-prov", exposure: "none" };
    api.createProviderGateway.mutateAsync
      .mockRejectedValueOnce(new Error("gateway down"))
      .mockResolvedValueOnce({});
    renderCreate();
    await chooseProvider(0, /Create LLM provider/);
    fireEvent.click(await screen.findByRole("button", { name: "Create and use provider" }));
    fireEvent.click(await screen.findByRole("button", { name: "Retry" }));
    await waitFor(() =>
      expect(screen.getByRole("combobox", { name: "LLM provider" })).toHaveTextContent("new-prov"),
    );
    expect(api.createProvider.mutateAsync).toHaveBeenCalledTimes(1);
    expect(api.createProviderGateway.mutateAsync).toHaveBeenCalledTimes(2);
  });

  it("starts the next drawer session without the previous provider's retry", async () => {
    providerForm.values = { name: "new-prov", exposure: "none" };
    api.createProviderGateway.mutateAsync.mockRejectedValueOnce(new Error("gateway down"));
    renderCreate();
    await chooseProvider(0, /Create LLM provider/);
    fireEvent.click(await screen.findByRole("button", { name: "Create and use provider" }));
    expect(await screen.findByRole("button", { name: "Retry" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /close/i }));
    await waitFor(() =>
      expect(screen.queryByText("Once it's created, this target uses it.")).not.toBeInTheDocument(),
    );
    await chooseProvider(0, /Create LLM provider/);
    expect(await screen.findByRole("button", { name: "Create and use provider" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Retry" })).not.toBeInTheDocument();
  });

  it("ignores a provider create that finishes after its drawer closed", async () => {
    let finish: (value: unknown) => void = () => undefined;
    api.createProvider.mutateAsync.mockReturnValue(new Promise((resolve) => (finish = resolve)));
    renderCreate();
    type("Name", "First");
    await chooseProvider(0, /Create LLM provider/);
    fireEvent.click(await screen.findByRole("button", { name: "Create and use provider" }));
    fireEvent.click(screen.getByRole("button", { name: /close/i }));
    await waitFor(() =>
      expect(screen.queryByText("Once it's created, this target uses it.")).not.toBeInTheDocument(),
    );
    type("Name", "Second");
    finish({ id: "new-prov" });
    await Promise.resolve();
    await waitFor(() => expect(screen.getByLabelText("Name")).toHaveValue("Second"));
    expect(screen.getByRole("combobox", { name: "LLM provider" })).not.toHaveTextContent(
      "new-prov",
    );
  });

  it("selects a provider whose handle looks like the create option", async () => {
    api.providers = query({ providers: [makeProvider("__create-provider__")] }) as never;
    renderCreate();
    await chooseProvider(0, /^__create-provider__/);
    expect(screen.getByRole("combobox", { name: "LLM provider" })).toHaveTextContent(
      "__create-provider__",
    );
    expect(screen.queryByText("Once it's created, this target uses it.")).not.toBeInTheDocument();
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
