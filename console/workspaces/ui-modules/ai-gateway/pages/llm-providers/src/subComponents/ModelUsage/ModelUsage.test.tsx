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
  models: { data: undefined as unknown, isLoading: false, error: null as unknown },
  listQuery: vi.fn(),
}));

vi.mock("@agent-management-platform/api-client", () => ({
  ConsoleAction: {},
  useTrack: () => ({ track: vi.fn() }),
  useListModels: (params: unknown, query: unknown, options: unknown) => {
    hoisted.listQuery(params, query, options);
    return hoisted.models;
  },
}));

import type { ModelDocument } from "@agent-management-platform/types";
import { makeProvider, renderWithProviders } from "../../__test__/renderWithProviders";
import { LLMProviderUsedByModelsTab } from "./LLMProviderUsedByModelsTab";
import { ProviderUsedByModelsDialog } from "./ProviderUsedByModelsDialog";

const model = (
  name: string,
  displayName: string,
  targets: ModelDocument["spec"]["targets"],
  gateways: NonNullable<ModelDocument["status"]>["gateways"] = [],
): ModelDocument => ({
  apiVersion: "ai-control-plane.choreolabs.com/v1",
  kind: "Model",
  metadata: { name },
  spec: { displayName, version: "v1.0", modelName: name, targets },
  status: { gateways },
});

const NO_MODELS = { count: 0, pagination: {}, list: [] };

const anthropic = makeProvider({
  id: "anthropic-prod",
  name: "Anthropic Prod",
  template: "anthropic",
  context: "/anthropic-prod",
});

beforeEach(() => {
  vi.clearAllMocks();
  hoisted.models = {
    data: {
      count: 2,
      pagination: {},
      list: [
        model(
          "support-router",
          "Support Router",
          [
            { provider: "openai-prod", name: "gpt-4o" },
            { provider: "anthropic-prod", name: "claude-sonnet-4-5", alias: "claude" },
          ],
          [{ gatewayId: "g1", gatewayName: "Default", status: "FAILED", reason: "PROVIDER_ROUTE_CLOSED: blocked" }],
        ),
        model("claude-sonnet", "Claude Sonnet", [{ provider: "anthropic-prod", name: "claude-sonnet-4-5" }], [
          { gatewayId: "g1", gatewayName: "Default", status: "DEPLOYED" },
        ]),
      ],
    },
    isLoading: false,
    error: null,
  };
});

describe("LLMProviderUsedByModelsTab", () => {
  it("lists the Models that target the provider, with the path each needs", () => {
    renderWithProviders(<LLMProviderUsedByModelsTab providerData={anthropic} orgName="acme" />);
    expect(hoisted.listQuery).toHaveBeenCalledWith(
      { orgName: "acme" },
      { provider: "anthropic-prod", limit: 100 },
      { enabled: true },
    );
    expect(screen.getByRole("link", { name: "Support Router" })).toHaveAttribute(
      "href",
      "/org/acme/models/view/support-router",
    );
    expect(screen.getByText("claude · claude-sonnet-4-5")).toBeInTheDocument();
    expect(screen.getAllByText("POST /v1/messages")).toHaveLength(2);
    expect(screen.getByText("Default · Failed")).toBeInTheDocument();
    expect(screen.getByText("Default · Deployed")).toBeInTheDocument();
    expect(screen.queryByText(/Access control blocks/)).not.toBeInTheDocument();
  });

  it("warns when the route's access control blocks a path the Models need", () => {
    const onGoToAccessControl = vi.fn();
    renderWithProviders(
      <LLMProviderUsedByModelsTab
        providerData={{ ...anthropic, accessControl: { mode: "deny_all", exceptions: [] } }}
        orgName="acme"
        onGoToAccessControl={onGoToAccessControl}
      />,
    );
    expect(screen.getByText("Access control blocks POST /v1/messages")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Edit access control" }));
    expect(onGoToAccessControl).toHaveBeenCalled();
  });

  it("leaves out the path for a models-only provider", () => {
    renderWithProviders(
      <LLMProviderUsedByModelsTab
        providerData={{ ...anthropic, exposure: "none", context: "" }}
        orgName="acme"
      />,
    );
    expect(screen.queryByText("Path it needs")).not.toBeInTheDocument();
    expect(screen.getByText(/call the vendor directly/)).toBeInTheDocument();
  });

  it("says when no Model uses the provider", () => {
    hoisted.models = { data: NO_MODELS, isLoading: false, error: null };
    renderWithProviders(<LLMProviderUsedByModelsTab providerData={anthropic} orgName="acme" />);
    expect(screen.getByText("No models use this provider")).toBeInTheDocument();
  });
});

describe("ProviderUsedByModelsDialog", () => {
  it("names the Models that block a delete", () => {
    const onClose = vi.fn();
    renderWithProviders(
      <ProviderUsedByModelsDialog
        orgName="acme"
        refusal={{ action: "delete", providerHandle: "anthropic-prod", providerName: "Anthropic Prod" }}
        onClose={onClose}
      />,
    );
    expect(screen.getByText("Can't delete Anthropic Prod")).toBeInTheDocument();
    expect(
      screen.getByText(
        "2 models target it: Support Router and Claude Sonnet. Remove it from their targets, or delete those models, then try again.",
      ),
    ).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Claude Sonnet" })).toHaveAttribute(
      "href",
      "/org/acme/models/view/claude-sonnet",
    );
    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(onClose).toHaveBeenCalled();
  });

  it("explains an undeploy and falls back to the server message", () => {
    hoisted.models = { data: NO_MODELS, isLoading: false, error: null };
    renderWithProviders(
      <ProviderUsedByModelsDialog
        orgName="acme"
        refusal={{
          action: "undeploy",
          providerHandle: "anthropic-prod",
          providerName: "Anthropic Prod",
          message: "the LLM provider is a target of models: support-router",
        }}
        onClose={vi.fn()}
      />,
    );
    expect(screen.getByText("Can't undeploy Anthropic Prod")).toBeInTheDocument();
    expect(
      screen.getByText("the LLM provider is a target of models: support-router"),
    ).toBeInTheDocument();
  });

  it("shows Models as plain text without access to the Models page", () => {
    renderWithProviders(
      <ProviderUsedByModelsDialog
        orgName="acme"
        refusal={{ action: "delete", providerHandle: "anthropic-prod", providerName: "Anthropic Prod" }}
        onClose={vi.fn()}
      />,
      { access: { model_read: false } },
    );
    expect(screen.queryByRole("link", { name: "Claude Sonnet" })).not.toBeInTheDocument();
    expect(screen.getByText("Claude Sonnet")).toBeInTheDocument();
  });
});
