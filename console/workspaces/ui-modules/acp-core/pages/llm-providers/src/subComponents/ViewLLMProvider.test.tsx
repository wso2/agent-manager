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

const hoisted = vi.hoisted(() => ({
  provider: { data: undefined as unknown, isLoading: false, error: null as unknown },
  update: { mutateAsync: vi.fn(), isPending: false },
  models: { data: undefined as unknown, isLoading: false, error: null as unknown },
}));

vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: {},
  useTrack: () => ({ track: vi.fn() }),
  useGetLLMProvider: () => hoisted.provider,
  useUpdateLLMProvider: () => hoisted.update,
  useListAllModels: () => hoisted.models,
  useListLLMProviderTemplates: () => ({
    data: {
      templates: [
        {
          id: "openai",
          name: "OpenAI",
          metadata: {
            logoUrl: "https://logos.example.com/openai.svg",
            openapiSpecUrl: "https://specs.example.com/openai.yaml",
            auth: { valuePrefix: "Bearer " },
          },
        },
      ],
    },
  }),
}));

// Each tab has its own tests; these stubs show what the page passes them.
type TabProps = {
  openapiSpecUrl?: string;
  valuePrefix?: string;
  error?: Error | null;
  onUpdate?: (fields: Record<string, unknown>) => Promise<unknown>;
  onSelectTab?: (tabId: string) => void;
};
vi.mock("./LLMProviderOverviewTab", () => ({
  LLMProviderOverviewTab: (p: TabProps) => (
    <div>
      <div>{`overview tab spec=${p.openapiSpecUrl} error=${p.error?.message ?? "none"}`}</div>
      <button onClick={() => void p.onUpdate?.({ openapi: "https://new.example.com/spec.json" })}>
        overview update
      </button>
      <button onClick={() => p.onSelectTab?.("deployment")}>go to deployment</button>
    </div>
  ),
}));
vi.mock("./LLMProviderConnectionTab", () => ({
  LLMProviderConnectionTab: (p: TabProps) => (
    <div>
      <div>{`connection tab prefix=[${p.valuePrefix}]`}</div>
      <button
        onClick={() =>
          void p.onUpdate?.({
            upstream: {
              main: {
                url: "https://llm.example.com",
                auth: { type: "api-key", header: "Authorization", value: "Bearer new" },
              },
            },
          })
        }
      >
        connection update
      </button>
    </div>
  ),
}));
import { PageTabsProvider, type PageTabOption } from "@agent-management-platform/views";
import { makeProvider, renderWithProviders } from "../__test__/renderWithProviders";
import { ViewLLMProvider } from "./ViewLLMProvider";

// The AI Gateway's tabs, as the shell hands them to the page: open while the gateway is on,
// locked (no component, what to turn on) while it is off.
const GATEWAY = { type: "config-module" as const, module: "AI Gateway" };
const gatewayTab = (id: string, label: string, order: number, on: boolean): PageTabOption => ({
  key: `llm-provider-gateway:${id}`,
  pluginId: "llm-provider-gateway",
  type: "page-tab",
  id,
  page: "llm-provider",
  label,
  order,
  ...(on
    ? {
        Component: (p: Record<string, unknown>) => (
          <div>
            <div>{`${label.toLowerCase()} tab for ${String(p.providerId)}`}</div>
            {id === "api-keys" && (
              <button onClick={() => (p.onSelectTab as (id: string) => void)("security")}>
                api keys tab: go to security
              </button>
            )}
          </div>
        ),
      }
    : { requires: GATEWAY }),
});
const gatewayTabs = (on: boolean) => [
  gatewayTab("deployment", "Deployment", 10, on),
  gatewayTab("access-control", "Access Control", 20, on),
  gatewayTab("security", "Security", 30, on),
  gatewayTab("api-keys", "API Keys", 40, on),
  gatewayTab("rate-limiting", "Rate Limiting", 50, on),
  gatewayTab("guardrails", "Guardrails", 60, on),
  gatewayTab("consumers", "Consumers", 70, on),
];

const renderPage = (access: Record<string, boolean> = {}, gatewayOn = true) =>
  renderWithProviders(
    <PageTabsProvider value={gatewayTabs(gatewayOn)}>
      <ViewLLMProvider />
    </PageTabsProvider>,
    { access },
  );

const provider = makeProvider({ description: "  Primary OpenAI account  ", createdAt: "2026-01-01T00:00:00Z" });

beforeEach(() => {
  vi.clearAllMocks();
  hoisted.provider = { data: provider, isLoading: false, error: null };
  hoisted.update.mutateAsync.mockResolvedValue(provider);
});

describe("ViewLLMProvider", () => {
  it("shows the provider's name, description and template", () => {
    renderPage();
    expect(screen.getByText("OpenAI Prod")).toBeInTheDocument();
    expect(screen.getByText("Primary OpenAI account")).toBeInTheDocument();
    expect(screen.getByText("OpenAI")).toBeInTheDocument();
    expect(screen.getAllByRole("img", { name: "OpenAI" }).length).toBeGreaterThan(0);
    expect(
      screen.getByText("overview tab spec=https://specs.example.com/openai.yaml error=none"),
    ).toBeInTheDocument();
  });

  it("opens the edit page for writers", () => {
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "Edit LLM provider" }));
    expect(screen.getByText("at /org/acme/llm-providers/view/p-1/edit")).toBeInTheDocument();
  });

  it("hides editing from read-only users", () => {
    renderPage({ llm_provider_write: false });
    expect(screen.queryByRole("button", { name: "Edit LLM provider" })).not.toBeInTheDocument();
  });

  it("switches between tabs", () => {
    renderPage();
    fireEvent.click(screen.getByRole("tab", { name: "Connection" }));
    expect(screen.getByText("connection tab prefix=[Bearer ]")).toBeInTheDocument();
    expect(screen.queryByText(/overview tab/)).not.toBeInTheDocument();

    for (const [tab, content] of [
      ["Access Control", "access control tab for p-1"],
      ["Security", "security tab for p-1"],
      ["Rate Limiting", "rate limiting tab for p-1"],
      ["Guardrails", "guardrails tab for p-1"],
      ["Consumers", "consumers tab for p-1"],
    ]) {
      fireEvent.click(screen.getByRole("tab", { name: tab }));
      expect(screen.getByText(content)).toBeInTheDocument();
    }
  });

  it("lists the Models that target the provider on its Models tab", () => {
    hoisted.models = {
      data: {
        list: [
          {
            metadata: { name: "router" },
            spec: {
              displayName: "Router",
              modelName: "support-router",
              targets: [
                { provider: provider.id, name: "gpt-4o", alias: "primary" },
                { provider: "other", name: "claude" },
              ],
            },
          },
        ],
      },
      isLoading: false,
      error: null,
    };
    renderPage();
    fireEvent.click(screen.getByRole("tab", { name: "Models" }));
    expect(screen.getByText("Models that use this provider")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Router" })).toHaveAttribute(
      "href",
      "/org/acme/models/view/router",
    );
    expect(screen.getByText("support-router")).toBeInTheDocument();
    expect(screen.getByText("primary · gpt-4o")).toBeInTheDocument();
    expect(screen.queryByText("claude")).not.toBeInTheDocument();
  });

  it("shows a spinner while the Models that use the provider load", () => {
    hoisted.models = { data: undefined, isLoading: true, error: null };
    renderPage();
    fireEvent.click(screen.getByRole("tab", { name: "Models" }));
    expect(
      screen.getByRole("progressbar", { name: "Loading models that use this provider" }),
    ).toBeInTheDocument();
  });

  it("says when no Models use the provider", () => {
    hoisted.models = { data: { list: [] }, isLoading: false, error: null };
    renderPage();
    fireEvent.click(screen.getByRole("tab", { name: "Models" }));
    expect(screen.getByText("No models use this provider")).toBeInTheDocument();
  });

  it("hides the Models tab from users who can't read Models", () => {
    renderPage({ model_read: false });
    expect(screen.queryByRole("tab", { name: "Models" })).not.toBeInTheDocument();
  });

  it("jumps to the tab a panel asks for", () => {
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "go to deployment" }));
    expect(screen.getByText("deployment tab for p-1")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("tab", { name: "API Keys" }));
    fireEvent.click(screen.getByRole("button", { name: "api keys tab: go to security" }));
    expect(screen.getByText("security tab for p-1")).toBeInTheDocument();
  });

  it("runs with the AI Gateway off, its tabs locked", () => {
    renderPage({}, false);
    // The provider's own tabs work.
    expect(screen.getByText("OpenAI Prod")).toBeInTheDocument();
    expect(screen.getByText(/^overview tab /)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Connection" }));
    expect(screen.getByText("connection tab prefix=[Bearer ]")).toBeInTheDocument();
    // The gateway's tabs stay, each saying what to turn on.
    for (const label of [
      "Deployment",
      "Access Control",
      "Security",
      "API Keys",
      "Rate Limiting",
      "Guardrails",
      "Consumers",
    ]) {
      fireEvent.click(screen.getByRole("tab", { name: label }));
      expect(screen.getByText(`${label} requires the AI Gateway module`)).toBeInTheDocument();
      expect(screen.queryByText(`${label.toLowerCase()} tab for p-1`)).not.toBeInTheDocument();
    }
  });

  it("merges a tab's changes into the full provider when updating", async () => {
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "overview update" }));
    await waitFor(() =>
      expect(hoisted.update.mutateAsync).toHaveBeenCalledWith({
        params: { orgName: "acme", providerId: "p-1" },
        body: { ...provider, openapi: "https://new.example.com/spec.json" },
      }),
    );
  });

  it("keeps the sandbox endpoint and its credential when the connection tab saves the main one", async () => {
    const sandbox = {
      url: "https://sandbox.example.com",
      auth: { type: "api-key" as const, header: "Authorization", value: "***REDACTED***" },
    };
    const withSandbox = makeProvider({
      upstream: { ...makeProvider().upstream, sandbox },
    });
    hoisted.provider = { data: withSandbox, isLoading: false, error: null };
    renderPage();
    fireEvent.click(screen.getByRole("tab", { name: "Connection" }));
    fireEvent.click(screen.getByRole("button", { name: "connection update" }));
    await waitFor(() =>
      expect(hoisted.update.mutateAsync).toHaveBeenCalledWith({
        params: { orgName: "acme", providerId: "p-1" },
        body: {
          ...withSandbox,
          upstream: {
            main: {
              url: "https://llm.example.com",
              auth: { type: "api-key", header: "Authorization", value: "Bearer new" },
            },
            sandbox,
          },
        },
      }),
    );
  });

  it("passes a load error to the tabs as an Error", () => {
    hoisted.provider = { data: undefined, isLoading: false, error: { message: "forbidden" } };
    renderPage();
    expect(screen.getByText(/^overview tab .* error=forbidden$/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Edit LLM provider" })).not.toBeInTheDocument();
  });
});
