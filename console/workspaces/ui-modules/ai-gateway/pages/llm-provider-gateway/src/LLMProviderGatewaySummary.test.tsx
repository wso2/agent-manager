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

import { fireEvent, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const hoisted = vi.hoisted(() => ({
  provider: undefined as unknown,
  deployments: { data: undefined as unknown, isLoading: false },
  gateways: { data: undefined as unknown, isLoading: false },
  createKey: { mutateAsync: vi.fn(), isPending: false },
  rotateKey: { mutateAsync: vi.fn(), isPending: false },
}));

vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: {},
  useTrack: () => ({ track: vi.fn() }),
  useListLLMDeployments: () => hoisted.deployments,
  useListGateways: () => hoisted.gateways,
  useCreateLLMProviderAPIKey: () => hoisted.createKey,
  useRotateLLMProviderAPIKey: () => hoisted.rotateKey,
}));
vi.mock("./useProviderWithGatewayConfig", () => ({
  useProviderWithGatewayConfig: () => ({ providerData: hoisted.provider }),
}));

import type { LLMProviderWithGatewayConfig } from "@agent-management-platform/types";
import { managedByGateway, makeProvider, renderWithProviders } from "./__test__/renderWithProviders";
import { LLMProviderGatewaySummary } from "./LLMProviderGatewaySummary";

const onSelectTab = vi.fn();

// Placement (providerData.gateways) names gateways by handle; deployment rows
// carry the UUID. They differ here so a join on the wrong key fails.
const gwUuid = (handle: string) => `uuid-of-${handle}`;

const gateway = (name: string, envName: string | null, vhost = `${name}.example.com`) => ({
  uuid: gwUuid(name),
  name,
  displayName: `Gateway ${name}`,
  vhost,
  environments: envName ? [{ id: `env-${envName}`, name: envName, displayName: envName }] : [],
});

const renderSummary = (
  providerData: LLMProviderWithGatewayConfig,
  access: Record<string, boolean> = {},
) => {
  hoisted.provider = providerData;
  return renderWithProviders(
    <LLMProviderGatewaySummary orgName="acme" providerId="p-1" onSelectTab={onSelectTab} />,
    { access },
  );
};

beforeEach(() => {
  vi.clearAllMocks();
  hoisted.deployments = { data: [], isLoading: false };
  hoisted.gateways = { data: { gateways: [] }, isLoading: false };
  hoisted.createKey.isPending = false;
  hoisted.rotateKey.isPending = false;
});

describe("LLMProviderGatewaySummary", () => {
  it("summarises how the gateway serves the provider", () => {
    renderSummary(
      makeProvider({
        context: "/openai",
        accessControl: { mode: "deny_all", exceptions: [] },
        inCatalog: true,
      }),
    );
    expect(screen.getByText("/openai")).toBeInTheDocument();
    expect(screen.getByText("deny_all")).toBeInTheDocument();
    expect(screen.getByText("Yes")).toBeInTheDocument();
  });

  it("offers a shortcut to the Deployment tab when the provider is not deployed", () => {
    renderSummary(makeProvider({ context: "/openai", gateways: [] }));
    expect(screen.getByText("Not deployed")).toBeInTheDocument();
    expect(screen.getByText(/No invoke URLs available/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Deploy to a gateway" }));
    expect(onSelectTab).toHaveBeenCalledWith("deployment");
  });

  it("shows environment chips with deployment status and an invoke URL for deployed gateways", () => {
    hoisted.gateways = {
      data: {
        gateways: [
          gateway("gw-1", "Production", "https://prod.example.com/"),
          gateway("gw-2", "Staging"),
          gateway("gw-3", null),
        ],
      },
      isLoading: false,
    };
    hoisted.deployments = {
      data: [
        { gatewayId: gwUuid("gw-1"), status: "DEPLOYED" },
        { gatewayId: gwUuid("gw-2"), status: "FAILED", statusReason: "bad config" },
      ],
      isLoading: false,
    };
    renderSummary(makeProvider({ context: "/openai", gateways: ["gw-1", "gw-2", "gw-3", "gw-gone"] }));

    expect(screen.getByText("Production")).toBeInTheDocument();
    expect(screen.getByText("Staging · Failed")).toBeInTheDocument();
    // gw-3 has no environment and gw-gone is not in the gateway list.
    expect(screen.getAllByText("Unmapped")).toHaveLength(2);
    expect(screen.getByDisplayValue("https://prod.example.com/openai")).toBeInTheDocument();
    expect(screen.queryByDisplayValue(/gw-2/)).not.toBeInTheDocument();
  });

  it("shows a placeholder for the deployment card while gateways load", () => {
    hoisted.gateways = { data: undefined, isLoading: true };
    renderSummary(makeProvider({ context: "/openai", gateways: ["gw-1"] }));
    expect(screen.queryByText("Unmapped")).not.toBeInTheDocument();
    expect(screen.queryByText("Not deployed")).not.toBeInTheDocument();
  });

  describe("API key generation", () => {
    beforeEach(() => {
      hoisted.gateways = { data: { gateways: [gateway("gw-1", "Production")] }, isLoading: false };
      hoisted.deployments = { data: [{ gatewayId: gwUuid("gw-1"), status: "DEPLOYED" }], isLoading: false };
    });

    it("creates a key named after the provider and shows it once", async () => {
      hoisted.createKey.mutateAsync.mockResolvedValue({ apiKey: "amp-key-123" });
      renderSummary(makeProvider({ context: "/openai", gateways: ["gw-1"] }));
      fireEvent.click(screen.getByRole("button", { name: "Generate API key" }));

      expect(await screen.findByDisplayValue("amp-key-123")).toBeInTheDocument();
      const call = hoisted.createKey.mutateAsync.mock.calls[0][0];
      expect(call.params).toEqual({ orgName: "acme", providerId: "p-1" });
      expect(call.body.name).toMatch(/^provider-openai-prod-[a-z0-9]+$/);
      expect(call.body.displayName).toBe(call.body.name);
    });

    it("rotates the key when one already exists", async () => {
      hoisted.createKey.mutateAsync.mockRejectedValue({ status: 409 });
      hoisted.rotateKey.mutateAsync.mockResolvedValue({ apiKey: "rotated-key" });
      renderSummary(makeProvider({ context: "/openai", gateways: ["gw-1"] }));
      fireEvent.click(screen.getByRole("button", { name: "Generate API key" }));

      expect(await screen.findByDisplayValue("rotated-key")).toBeInTheDocument();
      const call = hoisted.rotateKey.mutateAsync.mock.calls[0][0];
      expect(call.params.keyName).toBe(hoisted.createKey.mutateAsync.mock.calls[0][0].body.name);
      expect(call.body).toEqual({});
    });

    it("reports a failed rotation", async () => {
      hoisted.createKey.mutateAsync.mockRejectedValue(new Error("key already exists"));
      hoisted.rotateKey.mutateAsync.mockRejectedValue(new Error("rotate broke"));
      renderSummary(makeProvider({ context: "/openai", gateways: ["gw-1"] }));
      fireEvent.click(screen.getByRole("button", { name: "Generate API key" }));
      expect(await screen.findByText("rotate broke")).toBeInTheDocument();
    });

    it("reports a failed create that is not a conflict", async () => {
      hoisted.createKey.mutateAsync.mockRejectedValue(new Error("server down"));
      renderSummary(makeProvider({ context: "/openai", gateways: ["gw-1"] }));
      fireEvent.click(screen.getByRole("button", { name: "Generate API key" }));
      expect(await screen.findByText("server down")).toBeInTheDocument();
      expect(hoisted.rotateKey.mutateAsync).not.toHaveBeenCalled();
    });

    it("hides key generation from read-only users", () => {
      renderSummary(makeProvider({ context: "/openai", gateways: ["gw-1"] }), { llm_provider_api_key_manage: false });
      expect(screen.getByDisplayValue("https://gw-1.example.com/openai")).toBeInTheDocument();
      expect(screen.queryByRole("button", { name: "Generate API key" })).not.toBeInTheDocument();
    });
  });

});

describe("LLMProviderGatewaySummary of a managed provider", () => {
  it("offers no shortcut to deploy", () => {
    renderSummary(makeProvider({ context: "/openai", gateways: [], managed: managedByGateway }));
    expect(screen.getByText("Not deployed")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Deploy to a gateway" })).not.toBeInTheDocument();
  });

  it("greys out the invoke URLs", () => {
    hoisted.gateways = { data: { gateways: [gateway("gw-1", "Production", "prod.example.com")] }, isLoading: false };
    hoisted.deployments = { data: [{ gatewayId: gwUuid("gw-1"), status: "DEPLOYED" }], isLoading: false };
    renderSummary(makeProvider({ context: "/openai", gateways: ["gw-1"], managed: managedByGateway }));
    expect(screen.getByDisplayValue("https://prod.example.com/openai")).toBeDisabled();
  });

  it("is unchanged without managed", () => {
    hoisted.gateways = { data: { gateways: [gateway("gw-1", "Production", "prod.example.com")] }, isLoading: false };
    hoisted.deployments = { data: [{ gatewayId: gwUuid("gw-1"), status: "DEPLOYED" }], isLoading: false };
    renderSummary(makeProvider({ context: "/openai", gateways: ["gw-1"] }));
    expect(screen.getByDisplayValue("https://prod.example.com/openai")).toBeEnabled();
  });
});
