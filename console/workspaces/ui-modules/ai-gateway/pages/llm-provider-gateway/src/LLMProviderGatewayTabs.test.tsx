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
import type { LLMProviderWithGatewayConfig } from "@agent-management-platform/types";

const hoisted = vi.hoisted(() => ({
  tab: {
    providerData: undefined as unknown,
    openapiSpecUrl: undefined,
    isLoading: false,
    error: null,
    warnings: [] as string[],
    onUpdate: vi.fn(),
    isUpdating: false,
  },
  models: undefined as unknown,
}));

vi.mock("./useProviderWithGatewayConfig", () => ({
  useProviderWithGatewayConfig: () => hoisted.tab,
}));

vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: {},
  useTrack: () => ({ track: vi.fn() }),
  useListAllModels: () => ({ data: hoisted.models, isLoading: false }),
  modelErrorFromError: (error: unknown) =>
    error && typeof error === "object" && "code" in error ? error : undefined,
}));

// Each tab has its own tests; these stand-ins show which one renders.
vi.mock("./subComponents/LLMProviderDeploymentTab", () => ({
  LLMProviderDeploymentTab: () => <div>placement section</div>,
}));
vi.mock("./subComponents/LLMProviderResilienceSection", () => ({
  LLMProviderResilienceSection: () => <div>resilience section</div>,
}));
vi.mock("./subComponents/LLMProviderAccessControlTab", () => ({
  LLMProviderAccessControlTab: () => <div>access control editor</div>,
}));
vi.mock("./subComponents/LLMProviderSecurityTab", () => ({
  LLMProviderSecurityTab: () => <div>security editor</div>,
}));
vi.mock("./subComponents/LLMProviderAPIKeysTab", () => ({
  LLMProviderAPIKeysTab: () => <div>api keys editor</div>,
}));
vi.mock("./subComponents/LLMProviderRateLimitingTab", () => ({
  LLMProviderRateLimitingTab: () => <div>rate limiting editor</div>,
}));
vi.mock("./subComponents/LLMProviderGuardrailsTab", () => ({
  LLMProviderGuardrailsTab: () => <div>guardrails editor</div>,
}));
vi.mock("./subComponents/LLMProviderConsumersTab", () => ({
  LLMProviderConsumersTab: () => <div>consumers list</div>,
}));

import { makeProvider, renderWithProviders } from "./__test__/renderWithProviders";
import {
  AccessControlTab,
  APIKeysTab,
  ConsumersTab,
  DeploymentTab,
  GuardrailsTab,
  RateLimitingTab,
  SecurityTab,
} from "./LLMProviderGatewayTabs";

const routeSwitch = () => screen.getByRole("switch", { name: "Deploy API route" });
const withProvider = (overrides: Partial<LLMProviderWithGatewayConfig> = {}) => {
  hoisted.tab.providerData = makeProvider(overrides);
};

beforeEach(() => {
  hoisted.tab.onUpdate.mockReset().mockResolvedValue({});
  hoisted.tab.isUpdating = false;
  hoisted.models = undefined;
  withProvider();
});

describe("route-only tabs of a Models-only provider", () => {
  it.each([
    ["access control", AccessControlTab, "access control editor"],
    ["security", SecurityTab, "security editor"],
    ["API keys", APIKeysTab, "api keys editor"],
    ["rate limiting", RateLimitingTab, "rate limiting editor"],
    ["guardrails", GuardrailsTab, "guardrails editor"],
    ["consumers", ConsumersTab, "consumers list"],
  ])("say %s doesn't apply, and open the Deployment tab", (setting, Tab, editor) => {
    withProvider({ exposure: "none" });
    const onSelectTab = vi.fn();
    renderWithProviders(<Tab orgName="acme" providerId="openai-prod" onSelectTab={onSelectTab} />);
    expect(screen.getByText("Models only")).toBeInTheDocument();
    expect(screen.getByText(new RegExp(`so ${setting} doesn't apply`))).toBeInTheDocument();
    expect(screen.queryByText(editor)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Open deployment" }));
    expect(onSelectTab).toHaveBeenCalledWith("deployment");
  });

  it("show their editor while the provider has its own route", () => {
    renderWithProviders(<SecurityTab orgName="acme" providerId="openai-prod" />);
    expect(screen.getByText("security editor")).toBeInTheDocument();
    expect(screen.queryByText("Models only")).not.toBeInTheDocument();
  });
});

describe("DeploymentTab · API route", () => {
  const render = () => renderWithProviders(<DeploymentTab orgName="acme" providerId="openai-prod" />);

  it("makes a provider Models only, keeping its placement until it is removed", async () => {
    withProvider({ gateways: ["edge"] });
    render();
    expect(routeSwitch()).toBeChecked();
    expect(screen.getByText("placement section")).toBeInTheDocument();
    fireEvent.click(routeSwitch());
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(hoisted.tab.onUpdate).toHaveBeenCalledWith({ exposure: "none" }));
  });

  it("hides the placement of a Models-only provider placed nowhere, and keeps resilience", () => {
    withProvider({ exposure: "none", gateways: [] });
    render();
    expect(routeSwitch()).not.toBeChecked();
    expect(screen.queryByText("placement section")).not.toBeInTheDocument();
    expect(screen.getByText("resilience section")).toBeInTheDocument();
  });

  it("asks a Models-only provider with no context for one when it gets a route back", async () => {
    withProvider({ exposure: "none", context: undefined, name: "Direct OpenAI" });
    render();
    fireEvent.click(routeSwitch());
    const context = screen.getByLabelText("Context path");
    expect(context).toHaveValue("/direct-openai");

    fireEvent.change(context, { target: { value: "/openai/v1" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(
      screen.getByText("Can't be /openai/v1: the default model endpoint uses it."),
    ).toBeInTheDocument();
    expect(hoisted.tab.onUpdate).not.toHaveBeenCalled();

    fireEvent.change(context, { target: { value: "/direct" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(hoisted.tab.onUpdate).toHaveBeenCalledWith({ exposure: "route", context: "/direct" }),
    );
  });

  it("gives a route back with the saved context when it has one", async () => {
    withProvider({ exposure: "none", context: "/openai" });
    render();
    fireEvent.click(routeSwitch());
    expect(screen.queryByLabelText("Context path")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(hoisted.tab.onUpdate).toHaveBeenCalledWith({ exposure: "route" }));
  });

  it("explains a refusal while LLM proxies use the route, and discards", async () => {
    hoisted.tab.onUpdate.mockRejectedValue({ code: "PROVIDER_ROUTE_IN_USE", message: "in use" });
    render();
    fireEvent.click(routeSwitch());
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText(/LLM proxies use this provider's route/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Discard" }));
    expect(routeSwitch()).toBeChecked();
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
  });

  it("refuses Models only for an Azure provider with no API version", () => {
    withProvider({
      template: "azure-openai",
      upstream: {
        main: {
          url: "https://acme.openai.azure.com/openai",
          auth: { type: "api-key", header: "api-key", value: "secret" },
        },
      },
    });
    render();
    fireEvent.click(routeSwitch());
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(screen.getByText(/it has none\. Add one on the Connection tab/)).toBeInTheDocument();
    expect(hoisted.tab.onUpdate).not.toHaveBeenCalled();
  });

  it("makes an Azure provider with an API version Models only", async () => {
    withProvider({
      template: "azure-openai",
      upstream: {
        main: {
          url: "https://acme.openai.azure.com/openai",
          apiVersion: "2024-10-21",
          auth: { type: "api-key", header: "api-key", value: "secret" },
        },
      },
    });
    render();
    fireEvent.click(routeSwitch());
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(hoisted.tab.onUpdate).toHaveBeenCalledWith({ exposure: "none" }));
  });

  it("resets a typed context on Discard", () => {
    withProvider({ exposure: "none", context: undefined, name: "Direct OpenAI" });
    render();
    fireEvent.click(routeSwitch());
    fireEvent.change(screen.getByLabelText("Context path"), { target: { value: "/temporary" } });
    fireEvent.click(screen.getByRole("button", { name: "Discard" }));
    fireEvent.click(routeSwitch());
    expect(screen.getByLabelText("Context path")).toHaveValue("/direct-openai");
  });

  it("locks the switch for users who may not change gateway settings", () => {
    renderWithProviders(<DeploymentTab orgName="acme" providerId="openai-prod" />, {
      access: { llm_provider_gateway_write: false },
    });
    expect(routeSwitch()).toBeDisabled();
  });
});

describe("AccessControlTab · paths Models need", () => {
  const model = (name: string, target: string) => ({
    metadata: { name },
    spec: { displayName: name, modelName: name, targets: [{ provider: "openai-prod", name: target }] },
  });

  it("warns about a path the access control turns away, naming the Models", () => {
    withProvider({
      accessControl: { mode: "deny_all", exceptions: [{ path: "/embeddings", methods: ["POST"] }] },
    });
    hoisted.models = { list: [model("Router", "gpt-4o"), model("Backup", "gpt-4o-mini")] };
    renderWithProviders(<AccessControlTab orgName="acme" providerId="openai-prod" />);
    expect(screen.getByText("Access control blocks POST /chat/completions")).toBeInTheDocument();
    expect(screen.getByText(/Used by Router and Backup/)).toBeInTheDocument();
    expect(screen.getByText("access control editor")).toBeInTheDocument();
  });

  it("says nothing when the access control allows what the Models call", () => {
    withProvider({ accessControl: { mode: "allow_all", exceptions: [] } });
    hoisted.models = { list: [model("Router", "gpt-4o")] };
    renderWithProviders(<AccessControlTab orgName="acme" providerId="openai-prod" />);
    expect(screen.queryByText(/Access control blocks/)).not.toBeInTheDocument();
  });
});
