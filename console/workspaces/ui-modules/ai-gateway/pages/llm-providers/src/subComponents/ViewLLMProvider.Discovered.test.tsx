/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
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

import { fireEvent, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const hoisted = vi.hoisted(() => ({
  provider: { data: undefined as unknown, isLoading: false, error: null as unknown },
}));

vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: {},
  useTrack: () => ({ track: vi.fn() }),
  useGetLLMProvider: () => hoisted.provider,
  useUpdateLLMProvider: () => ({ mutateAsync: vi.fn(), isPending: false }),
  useListLLMProviderTemplates: () => ({ data: { templates: [] } }),
  useListLLMProviderAPIKeys: () => ({ data: { keys: [] }, isLoading: false, isError: false }),
  useCreateLLMProviderAPIKey: () => ({ mutateAsync: vi.fn(), isPending: false }),
  useRevokeLLMProviderAPIKey: () => ({ mutate: vi.fn(), isPending: false }),
}));

// The runtime tabs have their own tests; the stubs show whether the page locked them.
type TabProps = { readOnly?: boolean };
const lockState = (name: string, p: TabProps) => (
  <div>{`${name} tab ${p.readOnly ? "locked" : "editable"}`}</div>
);
vi.mock("./LLMProviderOverviewTab", () => ({
  LLMProviderOverviewTab: (p: TabProps) => lockState("overview", p),
}));
vi.mock("./LLMProviderConnectionTab", () => ({
  LLMProviderConnectionTab: (p: TabProps) => lockState("connection", p),
}));
vi.mock("./LLMProviderDeploymentTab", () => ({
  LLMProviderDeploymentTab: (p: TabProps) => lockState("deployment", p),
}));
vi.mock("./LLMProviderAccessControlTab", () => ({
  LLMProviderAccessControlTab: (p: TabProps) => lockState("access control", p),
}));
vi.mock("./LLMProviderSecurityTab", () => ({
  LLMProviderSecurityTab: (p: TabProps) => lockState("security", p),
}));
vi.mock("./LLMProviderRateLimitingTab", () => ({
  LLMProviderRateLimitingTab: (p: TabProps) => lockState("rate limiting", p),
}));
vi.mock("./LLMProviderGuardrailsTab", () => ({
  LLMProviderGuardrailsTab: (p: TabProps) => lockState("guardrails", p),
}));
vi.mock("./LLMProviderConsumersTab", () => ({
  LLMProviderConsumersTab: (p: TabProps) => lockState("consumers", p),
}));

import { makeProvider, renderWithProviders } from "../__test__/renderWithProviders";
import { ViewLLMProvider } from "./ViewLLMProvider";

const NOTICE =
  "This provider was created on gateway edge-1. Change its connection, deployment and policies on that gateway.";

const discovered = () =>
  makeProvider({
    origin: "gateway",
    sourceGatewayId: "gw-1",
    sourceGatewayName: "edge-1",
    security: { enabled: true, apiKey: { enabled: true, key: "X-API-Key", in: "header" } },
  });

beforeEach(() => {
  vi.clearAllMocks();
  hoisted.provider = { data: discovered(), isLoading: false, error: null };
});

describe("ViewLLMProvider for a provider created on a gateway", () => {
  it("explains why its runtime can't be changed, and still allows edits to AMP's own fields", () => {
    renderWithProviders(<ViewLLMProvider />);
    expect(screen.getByText("Discovered")).toBeInTheDocument();
    expect(screen.getByText(NOTICE)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Edit LLM provider" })).toBeEnabled();
  });

  it("locks the runtime tabs and the overview's OpenAPI resources, and leaves consumers alone", () => {
    renderWithProviders(<ViewLLMProvider />);
    expect(screen.getByText("overview tab locked")).toBeInTheDocument();
    for (const [tab, text] of [
      ["Connection", "connection tab locked"],
      ["Deployment", "deployment tab locked"],
      ["Access Control", "access control tab locked"],
      ["Security", "security tab locked"],
      ["Rate Limiting", "rate limiting tab locked"],
      ["Guardrails", "guardrails tab locked"],
      ["Consumers", "consumers tab editable"],
    ]) {
      fireEvent.click(screen.getByRole("tab", { name: tab }));
      expect(screen.getByText(text)).toBeInTheDocument();
    }
  });

  it("keeps API keys usable", () => {
    renderWithProviders(<ViewLLMProvider />);
    fireEvent.click(screen.getByRole("tab", { name: "API Keys" }));
    expect(screen.getByRole("button", { name: "Create API key" })).toBeEnabled();
  });

  it("shows neither the chip nor the notice for a provider created in AMP", () => {
    hoisted.provider = { data: makeProvider({ origin: "control_plane" }), isLoading: false, error: null };
    renderWithProviders(<ViewLLMProvider />);
    expect(screen.queryByText("Discovered")).not.toBeInTheDocument();
    expect(screen.queryByText(/was created on gateway/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Connection" }));
    expect(screen.getByText("connection tab editable")).toBeInTheDocument();
  });
});
