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
}));

vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: {},
  useTrack: () => ({ track: vi.fn() }),
  modelErrorFromError: (e: unknown) =>
    e && typeof e === "object" && typeof (e as { code?: unknown }).code === "string"
      ? e
      : undefined,
  useListModels: () => ({ data: { list: [] }, isLoading: false, error: null }),
  useGetLLMProvider: () => hoisted.provider,
  useUpdateLLMProvider: () => hoisted.update,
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
  onGoToDeploymentTab?: () => void;
  onGoToSecurityTab?: () => void;
  readOnly?: boolean;
};
vi.mock("./LLMProviderOverviewTab", () => ({
  LLMProviderOverviewTab: (p: TabProps) => (
    <div data-readonly={String(p.readOnly)}>
      <div>{`overview tab spec=${p.openapiSpecUrl} error=${p.error?.message ?? "none"}`}</div>
      <button onClick={() => void p.onUpdate?.({ openapi: "https://new.example.com/spec.json" })}>
        overview update
      </button>
      <button onClick={p.onGoToDeploymentTab}>go to deployment</button>
    </div>
  ),
}));
vi.mock("./LLMProviderConnectionTab", () => ({
  LLMProviderConnectionTab: (p: TabProps) => (
    <div data-readonly={String(p.readOnly)}>{`connection tab prefix=[${p.valuePrefix}]`}</div>
  ),
}));
vi.mock("./ModelUsage/LLMProviderUsedByModelsTab", () => ({
  LLMProviderUsedByModelsTab: () => <div>used by models tab</div>,
}));
vi.mock("./LLMProviderDeploymentTab", () => ({
  LLMProviderDeploymentTab: (p: TabProps) => (
    <div data-readonly={String(p.readOnly)}>deployment tab</div>
  ),
}));
vi.mock("./LLMProviderAccessControlTab", () => ({
  LLMProviderAccessControlTab: (p: TabProps) => (
    <div data-readonly={String(p.readOnly)}>access control tab</div>
  ),
}));
vi.mock("./LLMProviderSecurityTab", () => ({
  LLMProviderSecurityTab: (p: TabProps) => (
    <div data-readonly={String(p.readOnly)}>security tab</div>
  ),
}));
vi.mock("./LLMProviderAPIKeysTab", () => ({
  LLMProviderAPIKeysTab: (p: TabProps) => (
    <button onClick={p.onGoToSecurityTab}>api keys tab: go to security</button>
  ),
}));
vi.mock("./LLMProviderRateLimitingTab", () => ({
  LLMProviderRateLimitingTab: (p: TabProps) => (
    <div data-readonly={String(p.readOnly)}>rate limiting tab</div>
  ),
}));
vi.mock("./LLMProviderGuardrailsTab", () => ({
  LLMProviderGuardrailsTab: (p: TabProps) => (
    <div data-readonly={String(p.readOnly)}>guardrails tab</div>
  ),
}));
vi.mock("./LLMProviderConsumersTab", () => ({
  LLMProviderConsumersTab: () => <div>consumers tab</div>,
}));

import { makeProvider, renderWithProviders } from "../__test__/renderWithProviders";
import { ViewLLMProvider } from "./ViewLLMProvider";

const renderPage = (access: Record<string, boolean> = {}) =>
  renderWithProviders(<ViewLLMProvider />, { access });

const provider = makeProvider({ description: "  Primary OpenAI account  ", createdAt: "2026-01-01T00:00:00Z" });

beforeEach(() => {
  vi.clearAllMocks();
  hoisted.provider = { data: provider, isLoading: false, error: null };
  hoisted.update.mutateAsync.mockResolvedValue(provider);
});

describe("ViewLLMProvider", () => {
  it("shows the provider's name, description, template and version", () => {
    renderPage();
    expect(screen.getByText("OpenAI Prod")).toBeInTheDocument();
    expect(screen.getByText("Primary OpenAI account")).toBeInTheDocument();
    expect(screen.getByText("OpenAI")).toBeInTheDocument();
    expect(screen.getByText("v1.0")).toBeInTheDocument();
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
      ["Access Control", "access control tab"],
      ["Security", "security tab"],
      ["Rate Limiting", "rate limiting tab"],
      ["Guardrails", "guardrails tab"],
      ["Consumers", "consumers tab"],
    ]) {
      fireEvent.click(screen.getByRole("tab", { name: tab }));
      expect(screen.getByText(content)).toBeInTheDocument();
    }
  });

  it("jumps to the tab a panel asks for", () => {
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "go to deployment" }));
    expect(screen.getByText("deployment tab")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("tab", { name: "API Keys" }));
    fireEvent.click(screen.getByRole("button", { name: "api keys tab: go to security" }));
    expect(screen.getByText("security tab")).toBeInTheDocument();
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

  it("lists the Models that use the provider in their own tab", () => {
    renderPage();
    fireEvent.click(screen.getByRole("tab", { name: "Models" }));
    expect(screen.getByText("used by models tab")).toBeInTheDocument();
  });

  it("hides the Models tab without model_read", () => {
    renderPage({ model_read: false });
    expect(screen.queryByRole("tab", { name: "Models" })).not.toBeInTheDocument();
  });

  it("shows a models-only provider without its route tabs", () => {
    hoisted.provider = {
      data: makeProvider({ exposure: "none", context: "", gateways: [] }),
      isLoading: false,
      error: null,
    };
    renderPage();
    expect(screen.getByText("Models only", { selector: ".MuiAlertTitle-root" })).toBeInTheDocument();
    for (const tab of [
      "Access Control",
      "Security",
      "API Keys",
      "Rate Limiting",
      "Guardrails",
      "Consumers",
      "Deployment",
    ]) {
      expect(screen.queryByRole("tab", { name: tab })).not.toBeInTheDocument();
    }
    expect(screen.getByRole("tab", { name: "Connection" })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "Models" })).toBeInTheDocument();
  });

  it("passes a load error to the tabs as an Error", () => {
    hoisted.provider = { data: undefined, isLoading: false, error: { message: "forbidden" } };
    renderPage();
    expect(screen.getByText(/^overview tab .* error=forbidden$/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Edit LLM provider" })).not.toBeInTheDocument();
  });

  it("locks the runtime tabs of a provider created on a gateway", () => {
    hoisted.provider = { data: { ...provider, readOnly: true }, isLoading: false, error: null };
    renderPage();
    expect(screen.queryByText("From gateway")).not.toBeInTheDocument();
    // Its description stays editable, on the edit page.
    expect(screen.getByRole("button", { name: "Edit LLM provider" })).toBeInTheDocument();
    expect(screen.getByText(/^overview tab/).parentElement).toHaveAttribute("data-readonly", "true");
    const locked = [
      ["Connection", "connection tab prefix=[Bearer ]"],
      ["Deployment", "deployment tab"],
      ["Access Control", "access control tab"],
      ["Security", "security tab"],
      ["Rate Limiting", "rate limiting tab"],
      ["Guardrails", "guardrails tab"],
    ];
    for (const [tab, text] of locked) {
      fireEvent.click(screen.getByRole("tab", { name: tab }));
      expect(screen.getByText(text)).toHaveAttribute("data-readonly", "true");
    }
  });

  it("leaves the tabs unlocked for a provider that is not from a gateway", () => {
    renderPage();
    expect(screen.getByRole("button", { name: "Edit LLM provider" })).toBeInTheDocument();
    expect(screen.getByText(/^overview tab/).parentElement).toHaveAttribute("data-readonly", "false");
    fireEvent.click(screen.getByRole("tab", { name: "Deployment" }));
    expect(screen.getByText("deployment tab")).toHaveAttribute("data-readonly", "false");
  });
});
