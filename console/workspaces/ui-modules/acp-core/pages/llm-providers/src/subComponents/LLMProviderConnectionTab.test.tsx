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

import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

// Handles of the providers that serve Models only.
const modelsOnly = vi.hoisted(() => ({ handles: new Set<string>() }));
vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: {},
  useTrack: () => ({ track: vi.fn() }),
  useLLMProvidersModelsOnly: () => ({ modelsOnly: modelsOnly.handles, isLoading: false }),
}));

import type { LLMProviderResponse } from "@agent-management-platform/types";
import { makeProvider, renderWithProviders } from "../__test__/renderWithProviders";
import { LLMProviderConnectionTab } from "./LLMProviderConnectionTab";

const onUpdate = vi.fn();

const renderTab = (
  providerData: LLMProviderResponse | null | undefined = makeProvider(),
  { valuePrefix = "", isLoading = false, access = {} as Record<string, boolean> } = {},
) =>
  renderWithProviders(
    <LLMProviderConnectionTab
      providerData={providerData}
      valuePrefix={valuePrefix}
      isLoading={isLoading}
      onUpdate={onUpdate}
      isUpdating={false}
    />,
    { access },
  );

const endpoint = () => screen.getByLabelText("Provider Endpoint");
const save = () => screen.getByRole("button", { name: "Save" });

beforeEach(() => {
  modelsOnly.handles = new Set();
  onUpdate.mockReset();
  onUpdate.mockResolvedValue(makeProvider());
});

describe("LLMProviderConnectionTab", () => {
  it("shows the saved connection with a masked credential, and no gateway timeouts", () => {
    renderTab(makeProvider());
    expect(endpoint()).toHaveValue("https://api.openai.com/v1");
    expect(screen.getByLabelText("Authentication Header")).toHaveValue("Authorization");
    expect(screen.getByLabelText("Credentials")).toHaveValue("••••••••••••");
    // Timeouts are the AI Gateway's settings, not the provider's.
    expect(screen.queryByLabelText("Request Timeout")).not.toBeInTheDocument();
    expect(screen.getByRole("combobox")).toHaveTextContent("API Key");
    expect(save()).toBeDisabled();
  });

  it("shows a managed provider's connection read-only, with the reason", () => {
    renderTab({ ...makeProvider(), managed: {
      manager: "ai-gateway",
      managerDisplayName: "AI Gateway",
      managerActive: true,
      sourceLabel: "prod-eu",
      editableFields: ["description"],
    } });
    expect(screen.getByText(/Managed by the gateway "prod-eu"/)).toBeInTheDocument();
    expect(endpoint()).toBeDisabled();
    expect(screen.getByLabelText("Authentication Header")).toBeDisabled();
    expect(screen.getByLabelText("Credentials")).toBeDisabled();
    expect(screen.getByRole("combobox")).toHaveAttribute("aria-disabled", "true");
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
  });

  it("saves a new endpoint and sends the redacted credential back to keep it", async () => {
    renderTab(makeProvider());
    fireEvent.change(endpoint(), { target: { value: "https://llm.example.com " } });
    fireEvent.click(save());

    await screen.findByText("Connection updated successfully.");
    expect(onUpdate).toHaveBeenCalledWith({
      upstream: {
        main: {
          url: "https://llm.example.com",
          auth: { type: "api-key", header: "Authorization", value: "Bearer secret" },
        },
      },
    });
  });

  it("prefixes a newly typed credential with the template's value prefix", async () => {
    renderTab(makeProvider(), { valuePrefix: "Bearer " });
    const cred = screen.getByLabelText("Credentials");
    fireEvent.focus(cred);
    expect(cred).toHaveValue("");
    fireEvent.change(cred, { target: { value: "sk-new" } });
    fireEvent.click(save());

    await waitFor(() => expect(onUpdate).toHaveBeenCalled());
    expect(onUpdate.mock.calls[0][0]).toMatchObject({
      upstream: { main: { auth: { value: "Bearer sk-new" } } },
    });
    // The credential is masked again after a successful save.
    expect(await screen.findByDisplayValue("••••••••••••")).toBeInTheDocument();
  });

  it("keeps the stored credential when the user types and then clears the field", async () => {
    renderTab(makeProvider(), { valuePrefix: "Bearer " });
    const cred = screen.getByLabelText("Credentials");
    fireEvent.focus(cred);
    fireEvent.change(cred, { target: { value: "sk-new" } });
    fireEvent.change(cred, { target: { value: "  " } });
    fireEvent.change(endpoint(), { target: { value: "https://llm.example.com" } });
    fireEvent.click(save());

    await waitFor(() => expect(onUpdate).toHaveBeenCalled());
    // The redacted value goes back, so the server keeps the credential; it refuses an empty one.
    expect(onUpdate.mock.calls[0][0].upstream.main.auth).toEqual({
      type: "api-key",
      header: "Authorization",
      value: "Bearer secret",
    });
  });

  it("sends no credential value when none is stored and none is typed", async () => {
    renderTab(
      makeProvider({
        upstream: { main: { url: "https://api.openai.com/v1", auth: { type: "none" } } },
      }),
    );
    fireEvent.mouseDown(screen.getByRole("combobox"));
    fireEvent.click(within(screen.getByRole("listbox")).getByRole("option", { name: "API Key" }));
    fireEvent.change(screen.getByLabelText("Authentication Header"), { target: { value: "X-Key" } });
    fireEvent.click(save());

    await waitFor(() => expect(onUpdate).toHaveBeenCalled());
    expect(onUpdate.mock.calls[0][0].upstream.main.auth).toEqual({ type: "api-key", header: "X-Key" });
  });

  it("sends an empty auth block when authentication is set to None", async () => {
    renderTab();
    fireEvent.mouseDown(screen.getByRole("combobox"));
    fireEvent.click(within(screen.getByRole("listbox")).getByRole("option", { name: "None" }));
    fireEvent.click(save());

    await waitFor(() => expect(onUpdate).toHaveBeenCalled());
    expect(onUpdate.mock.calls[0][0].upstream.main.auth).toEqual({
      type: "none",
      header: "",
      value: "",
    });
  });

  it("validates the endpoint on blur and blocks saving", () => {
    renderTab();
    fireEvent.change(endpoint(), { target: { value: "not a url" } });
    fireEvent.blur(endpoint());
    expect(screen.getByText("Please enter a valid URL")).toBeInTheDocument();
    expect(save()).toBeDisabled();

    fireEvent.change(endpoint(), { target: { value: "" } });
    expect(screen.getByText("Provider Endpoint is required")).toBeInTheDocument();

    fireEvent.change(endpoint(), { target: { value: "https://ok.example.com" } });
    expect(screen.queryByText("Provider Endpoint is required")).not.toBeInTheDocument();
    expect(save()).toBeEnabled();
  });

  it("requires an API version for an Azure provider that serves Models only", async () => {
    modelsOnly.handles = new Set(["openai-prod"]);
    const azure = makeProvider({
      template: "azure-openai",
      upstream: {
        main: {
          url: "https://acme.openai.azure.com/openai",
          apiVersion: "2024-10-21",
          auth: { type: "api-key", header: "api-key", value: "secret" },
        },
      },
    });
    renderTab(azure);
    const version = screen.getByLabelText("API version");
    fireEvent.change(version, { target: { value: "" } });
    expect(
      screen.getByText("API version is required while this provider serves Models only."),
    ).toBeInTheDocument();
    expect(save()).toBeDisabled();
    fireEvent.change(version, { target: { value: "2025-01-01" } });
    fireEvent.click(save());
    await waitFor(() => expect(onUpdate).toHaveBeenCalled());
    expect(onUpdate.mock.calls[0][0].upstream.main.apiVersion).toBe("2025-01-01");
  });

  it("keeps the API version optional for an Azure provider with its own route", () => {
    const azure = makeProvider({
      template: "azure-openai",
      upstream: {
        main: {
          url: "https://acme.openai.azure.com/openai",
          apiVersion: "2024-10-21",
          auth: { type: "api-key", header: "api-key", value: "secret" },
        },
      },
    });
    renderTab(azure);
    fireEvent.change(screen.getByLabelText("API version (optional)"), { target: { value: "" } });
    expect(save()).toBeEnabled();
  });

  it("reports a failed save", async () => {
    onUpdate.mockRejectedValue(new Error("nope"));
    renderTab();
    fireEvent.change(screen.getByLabelText("Authentication Header"), { target: { value: "X-Key" } });
    fireEvent.click(save());
    expect(await screen.findByText("Failed to update connection.")).toBeInTheDocument();
  });

  it("discard restores the saved connection", () => {
    renderTab();
    fireEvent.change(endpoint(), { target: { value: "https://changed.example.com" } });
    fireEvent.click(screen.getByRole("button", { name: "Discard" }));
    expect(endpoint()).toHaveValue("https://api.openai.com/v1");
    expect(save()).toBeDisabled();
  });

  it("hides Save and Discard without write access", () => {
    renderTab(makeProvider(), { access: { llm_provider_write: false } });
    expect(endpoint()).toBeDisabled();
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
  });

  it("renders nothing without a provider and a placeholder while loading", () => {
    const { container, rerenderWith } = renderTab(null);
    expect(container).toBeEmptyDOMElement();
    rerenderWith(
      <LLMProviderConnectionTab
        providerData={undefined}
        isLoading
        onUpdate={onUpdate}
        isUpdating={false}
      />,
    );
    expect(screen.queryByLabelText("Provider Endpoint")).not.toBeInTheDocument();
    expect(container).not.toBeEmptyDOMElement();
  });
  it("keeps and saves an Azure OpenAI provider's API version, which it doesn't require", async () => {
    const azure = makeProvider({
      template: "azure-openai",
      upstream: {
        main: {
          url: "https://acme.openai.azure.com",
          apiVersion: "2024-10-21",
          auth: { type: "api-key", header: "api-key", value: "********" },
        },
      },
    } as never);
    renderTab(azure);
    const version = screen.getByLabelText("API version (optional)");
    expect(version).toHaveValue("2024-10-21");

    fireEvent.change(version, { target: { value: "2025-01-01" } });
    fireEvent.click(save());
    await waitFor(() =>
      expect(onUpdate).toHaveBeenCalledWith({
        upstream: {
          main: expect.objectContaining({
            url: "https://acme.openai.azure.com",
            apiVersion: "2025-01-01",
          }),
        },
      }),
    );
  });

  it("keeps a stored API version when another template saves its connection", async () => {
    const withVersion = makeProvider();
    withVersion.upstream.main = { ...withVersion.upstream.main, apiVersion: "v9" } as never;
    renderTab(withVersion);
    expect(screen.getByLabelText("API version (optional)")).toHaveValue("v9");
    fireEvent.change(endpoint(), { target: { value: "https://llm.example.com" } });
    fireEvent.click(save());
    await waitFor(() =>
      expect(onUpdate).toHaveBeenCalledWith({
        upstream: { main: expect.objectContaining({ apiVersion: "v9" }) },
      }),
    );
  });
});
