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

import { fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { FeatureManagementProvider } from "@agent-management-platform/feature-management";
import type { ModelDocument, ModelEndpointDocument } from "@agent-management-platform/types";

// MUI selects and first renders are slow on a busy machine.
vi.setConfig({ testTimeout: 30000 });

type Mutation = {
  mutate: ReturnType<typeof vi.fn>;
  isPending: boolean;
  isError: boolean;
  error: unknown;
  reset: ReturnType<typeof vi.fn>;
};

const model = (
  name: string,
  displayName: string,
  endpoints?: string[],
): ModelDocument => ({
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "Model",
  metadata: { name },
  spec: { displayName, version: "v1.0", modelName: name, endpoints, targets: [] },
  status: { gateways: [{ gatewayId: "gw-1", gatewayName: "Default", status: "DEPLOYED" }] },
});

const endpoint = (name: string, context: string, url: string): ModelEndpointDocument => ({
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "ModelEndpoint",
  metadata: { name },
  spec: { displayName: name, version: "v1.0", context },
  status: { baseUrls: [{ gatewayId: "gw-1", url }] },
});

const state = vi.hoisted(() => ({
  config: { data: undefined as unknown, isLoading: false, isError: false },
  models: [] as unknown[],
  endpoints: [] as unknown[],
  create: undefined as unknown as Mutation,
  update: undefined as unknown as Mutation,
}));

vi.mock("@agent-management-platform/api-client", () => ({
  modelErrorFromError: (e: unknown) =>
    e && typeof e === "object" && typeof (e as { code?: unknown }).code === "string"
      ? e
      : undefined,
  useGetAgent: () => ({ data: { provisioning: { type: "internal" } } }),
  useListAgentModelConfigs: () => ({ data: { configs: [{ name: "taken" }] } }),
  useListCatalogLLMProviders: () => ({ data: { entries: [] } }),
  useListLLMProviderTemplates: () => ({ data: { templates: [] } }),
  useGetAgentModelConfig: () => state.config,
  useCreateAgentModelConfig: () => state.create,
  useUpdateAgentModelConfig: () => state.update,
  useListModels: () => ({ data: { list: state.models }, isLoading: false, error: null }),
  useGetModel: (p: { modelId?: string }) => ({
    data: (state.models as ModelDocument[]).find((m) => m.metadata.name === p.modelId),
  }),
  useListModelEndpoints: () => ({ data: { list: state.endpoints } }),
  useListLLMConfigAPIKeys: () => ({ data: { keys: [] }, isLoading: false, isError: false }),
  useCreateLLMConfigAPIKey: () => ({ mutateAsync: vi.fn(), isPending: false }),
  useRotateLLMConfigAPIKey: () => ({ mutateAsync: vi.fn(), isPending: false }),
  useRevokeLLMConfigAPIKey: () => ({ mutate: vi.fn(), isPending: false }),
}));

vi.mock("@agent-management-platform/shared-component", async (orig) => ({
  ...(await orig<Record<string, unknown>>()),
  useOrgEnvironmentsState: () => ({
    environments: [{ name: "default", displayName: "Default", id: "e1" }],
    isLoading: false,
  }),
  useUnsavedChangesGuard: () => ({ allowNavigation: (fn: () => void) => fn() }),
}));

import { AddLLMProviderComponent } from "../AddLLMProvider.Component";
import { ModelConfigView } from "./ModelConfigView";
import {
  describeConfigSaveError,
  endpointUrlFor,
  modelBindingOf,
} from "./modelBinding";

const BASE = "/org/o/project/p/agents/a";

function LocationProbe() {
  const location = useLocation();
  return <div data-testid="location">{location.pathname}</div>;
}

const renderPage = (path = `${BASE}/llm/add`, access: Record<string, boolean> = {}) =>
  render(
    <FeatureManagementProvider featureAccess={{ agent_write: true, ...access }}>
      <MemoryRouter
        future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
        initialEntries={[path]}
      >
        <Routes>
          <Route path="/org/:orgId/project/:projectId/agents/:agentId/llm/add" element={<AddLLMProviderComponent />} />
          <Route path="/org/:orgId/project/:projectId/agents/:agentId/llm/:configId/edit" element={<AddLLMProviderComponent />} />
          <Route path="*" element={<LocationProbe />} />
        </Routes>
      </MemoryRouter>
    </FeatureManagementProvider>,
  );

const mutation = (): Mutation => ({
  mutate: vi.fn(),
  isPending: false,
  isError: false,
  error: null,
  reset: vi.fn(),
});

const pickOption = (comboboxIndex: number, name: RegExp) => {
  fireEvent.mouseDown(screen.getAllByRole("combobox")[comboboxIndex]);
  fireEvent.click(within(screen.getByRole("listbox")).getByRole("option", { name }));
};

beforeEach(() => {
  state.config = { data: undefined, isLoading: false, isError: false };
  state.models = [
    model("chat-standard", "Chat Standard"),
    model("support-router", "Support Router", ["openai", "partners"]),
  ];
  state.endpoints = [
    endpoint("openai", "/openai/v1", "https://gw.example.com/openai/v1"),
    endpoint("partners", "/partners/v1", "https://gw.example.com/partners/v1"),
  ];
  state.create = mutation();
  state.update = mutation();
});

describe("modelBinding", () => {
  it("reads a Model binding and defaults its endpoint to openai", () => {
    expect(
      modelBindingOf({ envMappings: { default: { environmentName: "default", configuration: { modelName: "m" } } } }),
    ).toEqual({ modelName: "m", endpointName: "openai" });
    expect(
      modelBindingOf({ envMappings: { default: { environmentName: "default", configuration: { providerName: "p" } } } }),
    ).toBeUndefined();
  });

  it("prefers the endpoint URL on a gateway the Model is deployed on", () => {
    const ep = endpoint("openai", "/openai/v1", "https://a/openai/v1");
    ep.status!.baseUrls = [
      { gatewayId: "gw-0", url: "https://other/openai/v1" },
      { gatewayId: "gw-1", url: "https://a/openai/v1" },
    ];
    expect(endpointUrlFor(ep, model("m", "M"))).toBe("https://a/openai/v1");
    expect(endpointUrlFor(undefined, model("m", "M"))).toBeUndefined();
  });

  it.each([
    [{ code: "MODEL_NOT_FOUND", message: "Model not found" }, /no longer exists/],
    [{ code: "MODEL_NOT_AVAILABLE", message: "x" }, /isn't deployed on a gateway/],
    [{ code: "PROVIDER_MODELS_ONLY", message: "x" }, /Models only/],
    [{ code: "VALIDATION", message: "spec.configuration is not allowed" }, /no guardrails or resilience/],
    [{ code: "OTHER", message: "boom" }, /^boom$/],
  ])("explains %j", (error, expected) => {
    expect(describeConfigSaveError(error)).toMatch(expected);
  });
});

describe("Add model configuration with a Model", () => {
  it("asks first what the agent calls", () => {
    renderPage();
    expect(screen.getByRole("radio", { name: "Model" })).toHaveAttribute("aria-checked", "false");
    expect(screen.getByRole("radio", { name: "LLM service provider" })).toBeInTheDocument();
    expect(screen.getByText("New")).toBeInTheDocument();
    expect(screen.queryByText("No service providers available")).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("radio", { name: "LLM service provider" }));
    expect(screen.getByText("No service providers available")).toBeInTheDocument();
  });

  it("prompts for a model, with no endpoint to choose: Models use the default one", () => {
    renderPage();
    fireEvent.click(screen.getByRole("radio", { name: "Model" }));
    const [modelSelect] = screen.getAllByRole("combobox");
    expect(modelSelect).toHaveTextContent("Select a model");
    expect(screen.queryByRole("combobox", { name: "Endpoint" })).not.toBeInTheDocument();
    pickOption(0, /Support Router · support-router/);
    expect(screen.getAllByRole("combobox")[0]).toHaveTextContent("Support Router · support-router");
  });

  it("starts on the kind the agent map's Add asked for", () => {
    renderPage(`${BASE}/llm/add?kind=model`);
    expect(screen.getByRole("radio", { name: "Model" })).toHaveAttribute("aria-checked", "true");
  });

  it("starts on the provider flow when the map asks for a provider", () => {
    renderPage(`${BASE}/llm/add?kind=provider`);
    expect(screen.getByRole("radio", { name: "LLM service provider" })).toHaveAttribute(
      "aria-checked",
      "true",
    );
    expect(screen.getByText("No service providers available")).toBeInTheDocument();
  });

  it("offers only the provider flow without access to Models", () => {
    renderPage(`${BASE}/llm/add`, { model_read: false });
    expect(screen.queryByRole("radio", { name: "Model" })).not.toBeInTheDocument();
    expect(screen.getByText("No service providers available")).toBeInTheDocument();
  });

  it("binds a Model and endpoint, with no provider settings", () => {
    renderPage();
    fireEvent.click(screen.getByRole("radio", { name: "Model" }));
    expect(screen.queryByText("Guardrails")).not.toBeInTheDocument();

    pickOption(0, /Support Router · support-router/);
    expect(screen.getAllByRole("combobox")[1]).toHaveTextContent("openai · /openai/v1 (default)");
    expect(screen.getByText("https://gw.example.com/openai/v1")).toBeInTheDocument();
    expect(screen.getByText('"model": "support-router"')).toBeInTheDocument();
    expect(screen.getByLabelText("Name")).toHaveValue("support-router");
    expect(screen.getByDisplayValue("SUPPORT_ROUTER_URL")).toBeInTheDocument();
    expect(screen.getByDisplayValue("SUPPORT_ROUTER_API_KEY")).toBeInTheDocument();
    expect(screen.getByText(/It calls every model that endpoint serves/)).toBeInTheDocument();

    pickOption(1, /partners · \/partners\/v1/);
    expect(screen.getByText("https://gw.example.com/partners/v1")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Add configuration" }));
    expect(state.create.mutate).toHaveBeenCalledWith(
      {
        params: { orgName: "o", projName: "p", agentName: "a" },
        body: {
          name: "support-router",
          type: "llm",
          envMappings: { default: { modelName: "support-router", endpointName: "partners" } },
          environmentVariables: [
            { key: "url", name: "SUPPORT_ROUTER_URL" },
            { key: "apikey", name: "SUPPORT_ROUTER_API_KEY" },
          ],
        },
      },
      expect.anything(),
    );
  });

  it("shows a readable error when the Model can't be bound", () => {
    const error = { code: "MODEL_NOT_AVAILABLE", message: "x" };
    state.create = { ...mutation(), isError: true, error };
    renderPage();
    fireEvent.click(screen.getByRole("radio", { name: "Model" }));
    expect(screen.getByText(/deployed on a gateway this agent can reach/)).toBeInTheDocument();
  });

  it("says when no Model is deployed", () => {
    state.models = [];
    renderPage();
    fireEvent.click(screen.getByRole("radio", { name: "Model" }));
    expect(screen.getByText("No deployed models")).toBeInTheDocument();
  });
});

describe("Edit a Model configuration", () => {
  beforeEach(() => {
    state.config = {
      data: {
        uuid: "c1",
        name: "support-llm",
        envMappings: {
          default: {
            environmentName: "default",
            configuration: { modelName: "support-router", endpointName: "openai" },
          },
        },
        environmentVariables: [
          { key: "url", name: "SUPPORT_LLM_URL" },
          { key: "apikey", name: "SUPPORT_LLM_API_KEY" },
        ],
      },
      isLoading: false,
      isError: false,
    };
  });

  it("changes the endpoint or Model, warns about the new key, and never switches type", () => {
    renderPage(`${BASE}/llm/c1/edit`);
    expect(screen.queryByRole("radio", { name: "LLM service provider" })).not.toBeInTheDocument();
    expect(screen.getByText(/delete it and add a new configuration/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();

    pickOption(0, /Chat Standard · chat-standard/);
    expect(screen.getByText(/issues this agent a new API key/)).toBeInTheDocument();
    // The name the user saved is kept.
    expect(screen.getByLabelText("Name")).toHaveValue("support-llm");
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(state.update.mutate).toHaveBeenCalledWith(
      {
        params: { orgName: "o", projName: "p", agentName: "a", configId: "c1" },
        body: expect.objectContaining({
          envMappings: { default: { modelName: "chat-standard", endpointName: "openai" } },
        }),
      },
      expect.anything(),
    );
  });
});

describe("ModelConfigView", () => {
  const config = {
    uuid: "c1",
    name: "support-llm",
    agentId: "a",
    type: "llm" as const,
    organizationName: "o",
    projectName: "p",
    createdAt: "",
    updatedAt: "",
    envMappings: {
      default: {
        environmentName: "default",
        configuration: { modelName: "support-router", endpointName: "partners" },
      },
    },
    environmentVariables: [{ key: "url", name: "SUPPORT_LLM_URL" }],
  };

  const renderView = (access: Record<string, boolean> = {}, isExternal = false) =>
    render(
      <FeatureManagementProvider featureAccess={access}>
        <MemoryRouter initialEntries={["/x"]}>
          <Routes>
            <Route
              path="/x"
              element={
                <ModelConfigView
                  orgId="o"
                  projectId="p"
                  agentId="a"
                  config={config}
                  envName="default"
                  isExternal={isExternal}
                  canWrite
                  backHref="/back"
                />
              }
            />
            <Route path="*" element={<LocationProbe />} />
          </Routes>
        </MemoryRouter>
      </FeatureManagementProvider>,
    );

  it("shows the Model, endpoint and URL, linking to the Model", () => {
    renderView();
    expect(screen.getByRole("link", { name: "Support Router" })).toHaveAttribute(
      "href",
      "/org/o/models/view/support-router",
    );
    expect(screen.getByText("Model · support-router")).toBeInTheDocument();
    expect(screen.getByText("partners · /partners/v1")).toBeInTheDocument();
    expect(screen.getByText("https://gw.example.com/partners/v1")).toBeInTheDocument();
    expect(screen.getByText("SUPPORT_LLM_URL")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Edit configuration" }));
    expect(screen.getByTestId("location")).toHaveTextContent(
      "/org/o/project/p/agents/a/configure/llm-providers/edit/c1",
    );
  });

  it("names the Model without a link when Models are not available", () => {
    renderView({ model_read: false });
    expect(screen.queryByRole("link", { name: "Support Router" })).not.toBeInTheDocument();
    expect(screen.getByText("Support Router")).toBeInTheDocument();
  });

  it("manages an external agent's key for the Model", () => {
    renderView({}, true);
    expect(
      screen.getByText(/The API key this agent sends to call support-router/),
    ).toBeInTheDocument();
  });
});
