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
import { act, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

const state = vi.hoisted(() => ({
  agent: undefined as unknown,
  agentLoading: false,
  allowNavigation: (fn: () => void) => fn(),
  catalog: { data: undefined as unknown, isLoading: false, error: null as unknown },
  // The `enabled` option each catalog/template query was last given.
  queriesEnabled: [] as (boolean | undefined)[],
  envs: { environments: [] as unknown[], isLoading: false, isError: false },
  create: {
    mutate: (() => undefined) as unknown as ReturnType<typeof vi.fn>,
    isError: false,
    isPending: false,
    error: null as unknown,
    reset: () => undefined,
  },
}));

vi.mock("@agent-management-platform/api-client", () => ({
  useListAllCatalogLLMProviders: (_p: unknown, _q: unknown, o?: { enabled?: boolean }) => {
    state.queriesEnabled.push(o?.enabled);
    return state.catalog;
  },
  useListLLMProviderTemplates: (_p: unknown, _q: unknown, o?: { enabled?: boolean }) => {
    state.queriesEnabled.push(o?.enabled);
    return { data: { templates: [] } };
  },
  useGetAgent: () => ({ data: state.agent, isLoading: state.agentLoading }),
  useListAgentModelConfigs: () => ({ data: { configs: [{ name: "openai" }] } }),
  useCreateAgentModelConfig: () => state.create,
}));
vi.mock("@agent-management-platform/shared-component", () => ({
  ENV_VAR_KEYS: ["url", "apikey"],
  getErrorMessage: (e: unknown) => (e instanceof Error ? e.message : ""),
  useOrgEnvironmentsState: () => state.envs,
  useUnsavedChangesGuard: () => ({ allowNavigation: state.allowNavigation }),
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

const panelAt = (onClose: () => void, agentId = "a1") => (
  <MemoryRouter
    future={{ v7_startTransition: true, v7_relativeSplatPath: true }}
    initialEntries={["/start"]}
  >
    <Routes>
      <Route
        path="/start"
        element={
          <AddLLMConfigPanel open orgId="org" projectId="p1" agentId={agentId} onClose={onClose} />
        }
      />
      <Route path="*" element={<LocationProbe />} />
    </Routes>
  </MemoryRouter>
);

const renderPanel = (onClose = vi.fn()) => {
  render(panelAt(onClose));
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
  state.queriesEnabled = [];
  // Pins the generated name's random suffix to "aaaa".
  vi.spyOn(Math, "random").mockReturnValue(0);
  state.agent = { provisioning: { type: "internal" } };
  state.agentLoading = false;
  state.allowNavigation = vi.fn((fn: () => void) => fn());
  state.catalog = {
    error: null,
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
    isError: false,
  };
  state.create = { mutate: vi.fn(), isError: false, isPending: false, error: null, reset: vi.fn() };
});

describe("AddLLMConfigPanel", () => {
  it("starts by listing the catalog's providers, with nothing to save yet", () => {
    renderPanel();
    expect(screen.getByText("Add model configuration")).toBeInTheDocument();
    expect(screen.getByText("Choose the LLM service provider for this agent.")).toBeInTheDocument();
    expect(screen.getByText("OpenAI")).toBeInTheDocument();
    expect(screen.getByText("Anthropic")).toBeInTheDocument();
    expect(save()).toBeDisabled();
  });

  it("points to adding a provider when the catalog is empty", () => {
    state.catalog = { data: { entries: [] }, isLoading: false, error: null };
    renderPanel();
    expect(screen.getByText("No LLM service providers available")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Add LLM service provider" }));
    expect(screen.getByTestId("location")).toHaveTextContent("/org/org/llm-providers/add");
    // The add page's Back and Cancel return here.
    expect(screen.getByTestId("state")).toHaveTextContent('{"from":"/start"}');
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
    // Environments are mapped behind the scenes, never shown.
    expect(screen.queryByText("Environments")).not.toBeInTheDocument();
    expect(screen.queryByText("Production")).not.toBeInTheDocument();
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

  it("maps only the environments the provider is deployed in", () => {
    renderPanel();
    pick("Anthropic");
    expect(screen.queryByText(/Not deployed in/)).not.toBeInTheDocument();
    fireEvent.click(save());
    expect(Object.keys(state.create.mutate.mock.calls[0][0].body.envMappings)).toEqual(["dev"]);
  });

  it("can't save a provider deployed nowhere", () => {
    renderPanel();
    pick("Idle");
    expect(screen.getByText(/This provider isn't deployed yet/)).toBeInTheDocument();
    expect(save()).toBeDisabled();
  });

  it("shows a failed environments load, not a deployment warning", () => {
    state.envs = { environments: [], isLoading: false, isError: true };
    renderPanel();
    pick("OpenAI");
    expect(screen.getByText(/Could not load the environments/)).toBeInTheDocument();
    expect(screen.queryByText(/This provider isn't deployed yet/)).not.toBeInTheDocument();
    expect(save()).toBeDisabled();
  });

  it("stays on another agent when a create finishes after the switch", () => {
    let finish: (data: unknown) => void = () => undefined;
    state.create.mutate = vi.fn((_vars, opts) => {
      finish = opts.onSuccess;
    });
    const onClose = vi.fn();
    const { rerender } = render(panelAt(onClose));
    pick("OpenAI");
    fireEvent.click(save());

    rerender(panelAt(onClose, "a2"));
    act(() => finish({ uuid: "cfg-1", envMappings: {} }));

    expect(screen.queryByTestId("location")).not.toBeInTheDocument();
    expect(onClose).not.toHaveBeenCalled();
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

  it("shows a spinner while the catalog loads", () => {
    state.catalog = { data: undefined, isLoading: true, error: null };
    renderPanel();
    expect(screen.getByRole("progressbar", { name: "Loading LLM service providers" })).toBeInTheDocument();
  });

  it("shows a failed catalog load, not an empty catalog", () => {
    state.catalog = { data: undefined, isLoading: false, error: new Error("catalog unavailable") };
    renderPanel();
    expect(screen.getByText("catalog unavailable")).toBeInTheDocument();
    expect(screen.queryByText("No LLM service providers available")).not.toBeInTheDocument();
  });

  it("loads the catalog only while open", () => {
    renderPanel();
    expect(state.queriesEnabled.every((e) => e === true)).toBe(true);
  });

  it("can't be dismissed while the create is pending", () => {
    state.create = { ...state.create, isPending: true };
    const onClose = renderPanel();
    pick("OpenAI");
    const cancel = screen.getByRole("button", { name: "Cancel" });
    expect(cancel).toBeDisabled();
    fireEvent.keyDown(screen.getByRole("presentation"), { key: "Escape" });
    expect(onClose).not.toHaveBeenCalled();
  });

  it("closes on cancel without the leave-page prompt", () => {
    const onClose = renderPanel();
    pick("OpenAI");
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(state.allowNavigation).toHaveBeenCalledWith(onClose);
    expect(onClose).toHaveBeenCalled();
  });

  it("matches a deployment named by its environment's UUID", () => {
    state.envs = {
      environments: [
        { id: "env-1", name: "dev", displayName: "Development" },
        { id: "env-2", name: "prod", displayName: "Production" },
      ],
      isLoading: false,
      isError: false,
    };
    const entries = (state.catalog.data as { entries: Record<string, unknown>[] }).entries;
    entries[0] = { ...entries[0], deployments: [deployment("env-1"), deployment("env-2")] };
    renderPanel();
    pick("OpenAI");
    fireEvent.click(save());
    expect(Object.keys(state.create.mutate.mock.calls[0][0].body.envMappings)).toEqual([
      "dev",
      "prod",
    ]);
  });

  it("gives a new provider a new name, even after a rename", () => {
    renderPanel();
    pick("OpenAI");
    fireEvent.click(screen.getByRole("button", { name: "Edit configuration name" }));
    fireEvent.change(screen.getByDisplayValue("openai-aaaa"), { target: { value: "mine" } });
    fireEvent.click(screen.getByRole("button", { name: "Selected: OpenAI. Click to change." }));
    pick("Anthropic");
    expect(screen.getByDisplayValue("anthropic-aaaa")).toBeInTheDocument();
  });

  it("waits for the agent before saving", () => {
    state.agentLoading = true;
    state.agent = undefined;
    renderPanel();
    pick("OpenAI");
    expect(save()).toBeDisabled();
  });
});
