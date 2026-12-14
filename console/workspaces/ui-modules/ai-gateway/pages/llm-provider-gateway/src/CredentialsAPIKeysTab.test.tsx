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

import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { MemoryRouter } from "react-router-dom";
import { ThemeProvider, createTheme } from "@wso2/oxygen-ui";
import { FeatureManagementProvider } from "@agent-management-platform/feature-management";
import { ConfirmationDialogProvider } from "@agent-management-platform/shared-component";
import { SnackBarProvider } from "@agent-management-platform/views";

vi.setConfig({ testTimeout: 30000 });

/** An LLM service provider's API key as the gateway lists it, with the provider it is on. */
interface ProviderKey {
  name: string;
  displayName: string;
  maskedApiKey?: string;
  status: string;
  providerId: string;
}

const query = (data: unknown) => ({ data, isLoading: false, isError: false });
const mutation = () => ({ mutate: vi.fn(), mutateAsync: vi.fn(), isPending: false });
const multi = <T,>(value: T) => ({ ...value, isLoading: false, isError: false });

const hoisted = vi.hoisted(() => ({
  api: {} as {
    providers: ReturnType<typeof query>;
    gatewayConfigs: ReturnType<typeof multi<{ configs: Map<string, unknown> }>>;
    providerKeys: ReturnType<typeof multi<{ keys: ProviderKey[] }>>;
    createProviderKey: ReturnType<typeof mutation>;
    revokeProviderKey: ReturnType<typeof mutation>;
  },
}));
const api = hoisted.api;

vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: {},
  useTrack: () => ({ track: vi.fn() }),
  extractServerErrorMessage: (e: unknown) => (e instanceof Error ? e.message : undefined),
  useListLLMProviders: () => hoisted.api.providers,
  useLLMProvidersGatewayConfigs: () => hoisted.api.gatewayConfigs,
  // Only the asked providers' keys, as the hook reads one query per provider.
  useLLMProvidersAPIKeys: (_: string, providerIds: string[]) => ({
    ...hoisted.api.providerKeys,
    keys: hoisted.api.providerKeys.keys.filter((k) => providerIds.includes(k.providerId)),
  }),
  useCreateLLMProviderAPIKey: () => hoisted.api.createProviderKey,
  useRevokeLLMProviderAPIKey: () => hoisted.api.revokeProviderKey,
  llmProviderAPIKeyName: (handle: string) => `provider-${handle}-test`,
}));

import { CredentialsAPIKeysTab } from "./CredentialsAPIKeysTab";

beforeEach(() => {
  vi.clearAllMocks();
  // OpenAI takes API keys; Anthropic has API-key authentication off.
  api.providers = query({
    providers: [
      { uuid: "u1", id: "openai", name: "OpenAI", template: "openai" },
      { uuid: "u2", id: "anthropic", name: "Anthropic", template: "anthropic" },
    ],
    total: 2,
    limit: 100,
    offset: 0,
  });
  api.gatewayConfigs = multi({
    configs: new Map<string, unknown>([
      ["openai", { security: { enabled: true, apiKey: { enabled: true } } }],
      ["anthropic", { security: { enabled: true, apiKey: { enabled: false } } }],
    ]),
  });
  api.providerKeys = multi({
    keys: [
      {
        name: "k1",
        displayName: "Prod key",
        maskedApiKey: "sk-****abcd",
        status: "active",
        providerId: "openai",
      },
    ],
  });
  api.createProviderKey = mutation();
  api.createProviderKey.mutateAsync.mockResolvedValue({ apiKey: "sk-new" });
  api.revokeProviderKey = mutation();
});

const renderTab = () =>
  render(
    <MemoryRouter future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
      <ThemeProvider theme={createTheme()}>
        <FeatureManagementProvider featureAccess={{}}>
          <SnackBarProvider>
            <ConfirmationDialogProvider>
              <CredentialsAPIKeysTab orgName="acme" />
            </ConfirmationDialogProvider>
          </SnackBarProvider>
        </FeatureManagementProvider>
      </ThemeProvider>
    </MemoryRouter>,
  );

const row = (name: string) => screen.getByText(name).closest("tr") as HTMLElement;

describe("the Credentials page's API Keys tab", () => {
  it("lists the keys of the LLM service providers that take them, beside their provider", () => {
    renderTab();
    expect(screen.getByText("Prod key")).toBeInTheDocument();
    expect(within(row("Prod key")).getByText("OpenAI")).toBeInTheDocument();
    // Anthropic has API-key authentication off, so it takes no keys.
    expect(screen.queryByText("Anthropic")).not.toBeInTheDocument();
  });

  it("revokes a key on its provider", async () => {
    renderTab();
    fireEvent.click(screen.getByRole("button", { name: "Revoke API key" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Revoke" }));
    await waitFor(() =>
      expect(api.revokeProviderKey.mutate).toHaveBeenCalledWith({
        orgName: "acme",
        providerId: "openai",
        keyName: "k1",
      }),
    );
  });

  it("creates a key on a provider that takes API keys", async () => {
    renderTab();
    fireEvent.click(screen.getByRole("button", { name: /Create API key/ }));
    const create = await screen.findByRole("button", { name: "Create" });
    fireEvent.change(document.getElementById("displayName")!, { target: { value: "CI key" } });
    await act(async () => {
      fireEvent.click(create);
    });
    expect(api.createProviderKey.mutateAsync).toHaveBeenCalledWith({
      params: { orgName: "acme", providerId: "openai" },
      body: expect.objectContaining({ name: "provider-openai-test", displayName: "CI key" }),
    });
  });

  it("says no LLM service provider uses API keys yet", () => {
    api.gatewayConfigs = multi({ configs: new Map() });
    api.providerKeys = multi({ keys: [] });
    renderTab();
    expect(screen.getByText("No LLM service providers use API keys yet")).toBeInTheDocument();
  });

  it("says when it lists only the first providers", () => {
    api.providers = query({ ...(api.providers.data as object), total: 150 });
    renderTab();
    expect(
      screen.getByText(/Showing the API keys of the first 100 LLM service providers/),
    ).toBeInTheDocument();
  });

  it("says when the keys did not load", () => {
    api.providerKeys = { ...api.providerKeys, isError: true };
    renderTab();
    expect(screen.getByText("Couldn't load API keys")).toBeInTheDocument();
  });
});
