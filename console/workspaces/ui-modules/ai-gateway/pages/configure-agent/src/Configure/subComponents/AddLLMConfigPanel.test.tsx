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
import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

const state = vi.hoisted(() => ({
  agent: undefined as unknown,
  catalog: { data: undefined as unknown, isLoading: false },
  envs: { environments: [] as unknown[], isLoading: false },
  create: {
    mutate: (() => undefined) as unknown as ReturnType<typeof vi.fn>,
    isError: false,
    isPending: false,
    error: null as unknown,
    reset: () => undefined,
  },
}));

vi.mock("@agent-management-platform/api-client", () => ({
  useListCatalogLLMProviders: () => state.catalog,
  useListLLMProviderTemplates: () => ({ data: { templates: [] } }),
  useGetAgent: () => ({ data: state.agent }),
  useListAgentModelConfigs: () => ({ data: { configs: [{ name: "openai" }] } }),
  useCreateAgentModelConfig: () => state.create,
}));
vi.mock("@agent-management-platform/shared-component", () => ({
  ENV_VAR_KEYS: ["url", "apikey"],
  getErrorMessage: (e: unknown) => (e instanceof Error ? e.message : ""),
  useOrgEnvironmentsState: () => state.envs,
  useUnsavedChangesGuard: () => ({ allowNavigation: (fn: () => void) => fn() }),
  // The guardrail picker has its own tests; this stand-in adds one guardrail.
  PolicyListSection: ({
    providerId,
    onAdd,
  }: {
    providerId?: string;
    onAdd: (g: { name: string; version: string; settings: Record<string, unknown> }) => void;
  }) => (
    <button onClick={() => onAdd({ name: "pii", version: "v1", settings: { mask: true } })}>
      {`add guardrail for ${providerId}`}
    </button>
  ),
}));
vi.mock("./ProviderDisplay", () => ({
  ProviderDisplay: ({ provider }: { provider: { name?: string } | null }) => (
    <span>{provider?.name}</span>
  ),
}));

import { AddLLMConfigPanel } from "./AddLLMConfigPanel";

function LocationProbe() {
  const location = useLocation();
  return (
    <>
      <div data-testid="location">{location.pathname}</div>
      <div data-testid="state">{JSON.stringify(location.state)}</div>
    </>
  );
}

const renderPanel = (onClose = vi.fn()) => {
  render(
    <MemoryRouter
      future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
      initialEntries={["/start"]}
    >
      <Routes>
        <Route
          path="/start"
          element={<AddLLMConfigPanel open orgId="org" projectId="p1" agentId="a1" onClose={onClose} />}
        />
        <Route path="*" element={<LocationProbe />} />
      </Routes>
    </MemoryRouter>,
  );
  return onClose;
};

const deployment = (environmentName: string) => ({
  gatewayId: `gw-${environmentName}`,
  gatewayName: `Gateway ${environmentName}`,
  environmentName,
  status: "deployed",
});

const pick = (name: string) => fireEvent.click(screen.getByRole("button", { name: `${name}. Click to select` }));
const save = () => screen.getByRole("button", { name: "Save" });

beforeEach(() => {
  // Pins the generated name's random suffix to "aaaa".
  vi.spyOn(Math, "random").mockReturnValue(0);
  state.agent = { provisioning: { type: "internal" } };
  state.catalog = {
    data: {
      entries: [
        {
          uuid: "u-openai",
          handle: "openai",
          name: "OpenAI",
          template: "openai",
          deployments: [deployment("dev"), deployment("prod")],
        },
        {
          uuid: "u-claude",
          handle: "claude",
          name: "Anthropic",
          template: "anthropic",
          deployments: [deployment("dev")],
        },
        { uuid: "u-idle", handle: "idle", name: "Idle", template: "openai", deployments: [] },
      ],
    },
    isLoading: false,
  };
  state.envs = {
    environments: [
      { name: "dev", displayName: "Development" },
      { name: "prod", displayName: "Production" },
    ],
    isLoading: false,
  };
  state.create = { mutate: vi.fn(), isError: false, isPending: false, error: null, reset: vi.fn() };
});

describe("AddLLMConfigPanel", () => {
  it("starts by listing the catalog's providers, with nothing to save yet", () => {
    renderPanel();
    expect(screen.getByText("Add LLM Configuration")).toBeInTheDocument();
    expect(screen.getByText("Choose the LLM service provider for this agent.")).toBeInTheDocument();
    expect(screen.getByText("OpenAI")).toBeInTheDocument();
    expect(screen.getByText("Anthropic")).toBeInTheDocument();
    expect(save()).toBeDisabled();
  });

  it("points to adding a provider when the catalog is empty", () => {
    state.catalog = { data: { entries: [] }, isLoading: false };
    renderPanel();
    expect(screen.getByText("No LLM service providers available")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Add LLM service provider" }));
    expect(screen.getByTestId("location")).toHaveTextContent("/org/org/llm-providers/add");
  });

  it("filters providers by name or template", () => {
    renderPanel();
    fireEvent.change(screen.getByPlaceholderText("Search providers"), { target: { value: "anthro" } });
    expect(screen.queryByText("OpenAI")).not.toBeInTheDocument();
    expect(screen.getByText("Anthropic")).toBeInTheDocument();
    fireEvent.change(screen.getByPlaceholderText("Search providers"), { target: { value: "nope" } });
    expect(screen.getByText("No service providers match your search")).toBeInTheDocument();
  });

  it("shows the picked provider with a unique name and generated variable names, and can change it", () => {
    renderPanel();
    pick("OpenAI");
    expect(screen.getByRole("button", { name: "Selected: OpenAI. Click to change." })).toBeInTheDocument();
    expect(screen.getByDisplayValue("openai-aaaa")).toBeInTheDocument();
    expect(screen.getByText("Environment Variable Names")).toBeInTheDocument();
    expect(save()).toBeEnabled();

    fireEvent.click(screen.getByRole("button", { name: "Selected: OpenAI. Click to change." }));
    expect(screen.getByText("Choose the LLM service provider for this agent.")).toBeInTheDocument();
  });

  it("maps the provider to every environment it is deployed in, with the guardrails, and opens the new configuration", () => {
    state.create.mutate = vi.fn((_vars, opts) =>
      opts.onSuccess({
        uuid: "cfg 1",
        envMappings: {
          dev: { configuration: { authInfo: { type: "apikey", in: "header", name: "X-Key", value: "sk-once" } } },
        },
      }),
    );
    const onClose = renderPanel();
    pick("OpenAI");
    expect(screen.getByText("Development")).toBeInTheDocument();
    expect(screen.getByText("Production")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "add guardrail for u-openai" }));
    fireEvent.click(save());

    const policies = [{ name: "pii", version: "v1", paths: [{ path: "/*", methods: ["*"], params: { mask: true } }] }];
    expect(state.create.mutate).toHaveBeenCalledWith(
      {
        params: { orgName: "org", projName: "p1", agentName: "a1" },
        body: {
          name: "openai-aaaa",
          type: "llm",
          envMappings: {
            dev: { providerName: "openai", configuration: { policies } },
            prod: { providerName: "openai", configuration: { policies } },
          },
          environmentVariables: expect.arrayContaining([
            expect.objectContaining({ key: "url" }),
            expect.objectContaining({ key: "apikey" }),
          ]),
        },
      },
      expect.anything(),
    );
    expect(onClose).toHaveBeenCalled();
    expect(screen.getByTestId("location")).toHaveTextContent(
      "/org/org/project/p1/agents/a1/configure/llm-providers/view/cfg%201",
    );
    expect(screen.getByTestId("state")).toHaveTextContent('"openEnvPanel":true');
    expect(screen.getByTestId("state")).toHaveTextContent("sk-once");
  });

  it("skips environments the provider isn't deployed in, and says so", () => {
    renderPanel();
    pick("Anthropic");
    expect(screen.getByText(/Not deployed in Production/)).toBeInTheDocument();
    fireEvent.click(save());
    expect(Object.keys(state.create.mutate.mock.calls[0][0].body.envMappings)).toEqual(["dev"]);
  });

  it("can't save a provider deployed nowhere", () => {
    renderPanel();
    pick("Idle");
    expect(screen.getByText(/isn't deployed in any environment yet/)).toBeInTheDocument();
    expect(save()).toBeDisabled();
  });

  it("asks an external agent for no environment variables", () => {
    state.agent = { provisioning: { type: "external" } };
    renderPanel();
    pick("OpenAI");
    expect(screen.queryByText("Environment Variable Names")).not.toBeInTheDocument();
    fireEvent.click(save());
    expect(state.create.mutate.mock.calls[0][0].body.environmentVariables).toBeUndefined();
  });

  it("shows a failed create", () => {
    state.create = {
      ...state.create,
      isError: true,
      error: new Error("name already taken"),
    };
    renderPanel();
    expect(screen.getByText("name already taken")).toBeInTheDocument();
  });

  it("closes on cancel", () => {
    const onClose = renderPanel();
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(onClose).toHaveBeenCalled();
  });
});
