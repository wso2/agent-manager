/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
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

const mutation = () => ({ mutate: vi.fn(), mutateAsync: vi.fn(), isPending: false });

const hoisted = vi.hoisted(() => ({
  pages: [] as unknown[],
  api: {} as {
    keys: { data: unknown; isLoading: boolean; isError: boolean };
    createProviderKey: ReturnType<typeof mutation>;
    revokeProviderKey: ReturnType<typeof mutation>;
    rotateProviderKey: ReturnType<typeof mutation>;
  },
}));
const api = hoisted.api;

vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: {},
  useTrack: () => ({ track: vi.fn() }),
  extractServerErrorMessage: (e: unknown) => (e instanceof Error ? e.message : undefined),
  // One request lists a page of the providers that take API keys, with their keys.
  useListOrgLLMProviderAPIKeys: (_params: unknown, query: unknown) => {
    hoisted.pages.push(query);
    return hoisted.api.keys;
  },
  useCreateLLMProviderAPIKey: () => hoisted.api.createProviderKey,
  useRevokeLLMProviderAPIKey: () => hoisted.api.revokeProviderKey,
  useRotateLLMProviderAPIKey: () => hoisted.api.rotateProviderKey,
  llmProviderAPIKeyName: (id: string) => `provider-${id}-test`,
}));

import { CredentialsAPIKeysTab } from "./CredentialsAPIKeysTab";

beforeEach(() => {
  vi.clearAllMocks();
  hoisted.pages.length = 0;
  api.keys = {
    data: {
      providers: [
        {
          providerId: "u1",
          providerName: "OpenAI",
          keys: [
            {
              name: "k1",
              displayName: "Prod key",
              maskedApiKey: "sk-****abcd",
              status: "active",
              createdAt: "2026-01-01T00:00:00Z",
            },
          ],
        },
        { providerId: "u2", providerName: "Mistral", keys: [] },
      ],
      total: 2,
      limit: 5,
      offset: 0,
    },
    isLoading: false,
    isError: false,
  };
  api.createProviderKey = mutation();
  api.createProviderKey.mutateAsync.mockResolvedValue({ apiKey: "sk-new" });
  api.revokeProviderKey = mutation();
  api.rotateProviderKey = mutation();
  api.rotateProviderKey.mutateAsync.mockResolvedValue({ apiKey: "sk-rotated" });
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

const section = (name: string) => screen.getByRole("region", { name });

describe("the Credentials page's API Keys tab", () => {
  it("lists the keys of the LLM service providers that take them, under their provider", () => {
    renderTab();
    expect(within(section("OpenAI")).getByText("Prod key")).toBeInTheDocument();
    expect(within(section("Mistral")).queryByText("Prod key")).not.toBeInTheDocument();
  });

  it("revokes a key on its provider", async () => {
    renderTab();
    fireEvent.click(screen.getByRole("button", { name: "Revoke API key" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Revoke" }));
    await waitFor(() =>
      expect(api.revokeProviderKey.mutate).toHaveBeenCalledWith({
        orgName: "acme",
        providerId: "u1",
        keyName: "k1",
      }),
    );
  });

  it("regenerates a key on its provider", async () => {
    renderTab();
    fireEvent.click(screen.getByRole("button", { name: "Regenerate API key" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Regenerate" }));
    await waitFor(() =>
      expect(api.rotateProviderKey.mutateAsync).toHaveBeenCalledWith({
        params: { orgName: "acme", providerId: "u1", keyName: "k1" },
        body: {},
      }),
    );
  });

  it("creates a key on the provider whose section it is created in", async () => {
    renderTab();
    fireEvent.click(within(section("Mistral")).getByRole("button", { name: /Create/ }));
    const create = await screen.findByRole("button", { name: "Create" });
    fireEvent.change(document.getElementById("displayName")!, { target: { value: "CI key" } });
    await act(async () => {
      fireEvent.click(create);
    });
    expect(api.createProviderKey.mutateAsync).toHaveBeenCalledWith({
      params: { orgName: "acme", providerId: "u2" },
      body: expect.objectContaining({ name: "provider-u2-test", displayName: "CI key" }),
    });
  });

  it("says no LLM service provider uses API keys yet", () => {
    api.keys = { ...api.keys, data: { providers: [], total: 0, limit: 5, offset: 0 } };
    renderTab();
    expect(screen.getByText("No LLM service providers use API keys yet")).toBeInTheDocument();
  });

  it("asks for one page of providers at a time, and pages through them", () => {
    renderTab();
    expect(hoisted.pages[hoisted.pages.length - 1]).toEqual({ limit: 5, offset: 0 });
    expect(screen.queryByRole("button", { name: /next page/i }), "no paging for one page").toBeNull();

    api.keys = { ...api.keys, data: { ...(api.keys.data as object), total: 12 } };
    renderTab();
    fireEvent.click(screen.getByRole("button", { name: /next page/i }));
    expect(hoisted.pages[hoisted.pages.length - 1]).toEqual({ limit: 5, offset: 5 });
  });

  it("says when the keys did not load", () => {
    api.keys = { data: undefined, isLoading: false, isError: true };
    renderTab();
    expect(screen.getByText("Couldn't load API keys")).toBeInTheDocument();
  });
});
