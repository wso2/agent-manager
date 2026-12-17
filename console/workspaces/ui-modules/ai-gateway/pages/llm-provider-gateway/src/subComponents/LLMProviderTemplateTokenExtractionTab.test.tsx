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
import { beforeEach, describe, expect, it, vi } from "vitest";
import type {
  LLMProviderTemplateGatewayConfig,
  LLMProviderTemplateResponse,
} from "@agent-management-platform/types";

const hoisted = vi.hoisted(() => ({
  config: {
    data: undefined as LLMProviderTemplateGatewayConfig | undefined,
    isLoading: false,
    error: null as unknown,
  },
  canWrite: true,
  save: vi.fn(),
}));

vi.mock("@agent-management-platform/api-client", () => ({
  useGetLLMProviderTemplateGatewayConfig: () => hoisted.config,
  useUpdateLLMProviderTemplateGatewayConfig: () => ({
    mutateAsync: hoisted.save,
    isPending: false,
    error: null,
  }),
}));
vi.mock("@agent-management-platform/feature-management", () => ({
  useFeatureManagement: () => ({
    hasAccess: (key: string) => key !== "llm_provider_gateway_write" || hoisted.canWrite,
  }),
}));

import {
  configFromMappings,
  LLMProviderTemplateTokenExtractionTab,
  mappingsFromConfig,
} from "./LLMProviderTemplateTokenExtractionTab";

const template: LLMProviderTemplateResponse = {
  uuid: "6f1c0f4e-1c1b-4a43-9a4e-0d6f8f2b7a10",
  id: "acme-llm",
  name: "Acme Inference",
  createdAt: "2026-12-01T10:00:00Z",
  updatedAt: "2026-12-02T10:00:00Z",
};

const saved: LLMProviderTemplateGatewayConfig = {
  promptTokens: { location: "payload", identifier: "$.meta.tokens.in" },
  completionTokens: { location: "payload", identifier: "$.meta.tokens.out" },
  responseModel: { location: "header", identifier: "x-model" },
};

const renderTab = (lockReason?: string) =>
  render(
    <LLMProviderTemplateTokenExtractionTab orgName="acme" template={template} lockReason={lockReason} />,
  );

beforeEach(() => {
  vi.clearAllMocks();
  hoisted.canWrite = true;
  hoisted.config = { data: saved, isLoading: false, error: null };
  hoisted.save.mockResolvedValue(saved);
});

describe("token mappings", () => {
  it("offers OpenAI's mappings to a template with none, and keeps a template's own as saved", () => {
    expect(mappingsFromConfig({}).promptTokens).toEqual({
      location: "payload",
      identifier: "$.usage.prompt_tokens",
    });
    const own = mappingsFromConfig(saved);
    expect(own.promptTokens.identifier).toBe("$.meta.tokens.in");
    expect(own.totalTokens.identifier).toBe("");
  });

  it("saves only the mappings with an identifier", () => {
    expect(configFromMappings(mappingsFromConfig(saved))).toEqual(saved);
  });
});

describe("LLMProviderTemplateTokenExtractionTab", () => {
  it("shows the saved mappings and saves a change as the whole config", async () => {
    renderTab();

    expect(screen.getByLabelText("Prompt tokens identifier (optional)")).toHaveValue("$.meta.tokens.in");
    const save = screen.getByRole("button", { name: "Save changes" });
    expect(save).toBeDisabled();

    fireEvent.change(screen.getByLabelText("Total tokens identifier (optional)"), {
      target: { value: "$.meta.tokens.total" },
    });
    await act(async () => {
      fireEvent.click(save);
    });

    expect(hoisted.save).toHaveBeenCalledWith({
      params: { orgName: "acme", templateId: "acme-llm" },
      body: { ...saved, totalTokens: { location: "payload", identifier: "$.meta.tokens.total" } },
    });
  });

  it("lets a template with no mappings save OpenAI's without changing them", async () => {
    hoisted.config = { data: {}, isLoading: false, error: null };
    renderTab();

    expect(screen.getByText(/has no token mappings yet/)).toBeInTheDocument();
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    });
    expect(hoisted.save.mock.calls[0][0].body.promptTokens).toEqual({
      location: "payload",
      identifier: "$.usage.prompt_tokens",
    });
  });

  it("is read-only on a locked template and for users who can't change gateway settings", () => {
    const { unmount } = renderTab("Built-in templates ship with every gateway and can't be changed.");
    expect(screen.getByText(/Built-in templates ship/)).toBeInTheDocument();
    expect(screen.getByLabelText("Prompt tokens identifier (optional)")).toBeDisabled();
    expect(screen.queryByRole("button", { name: "Save changes" })).not.toBeInTheDocument();
    unmount();

    hoisted.canWrite = false;
    renderTab();
    expect(screen.getByLabelText("Prompt tokens identifier (optional)")).toBeDisabled();
    expect(screen.queryByRole("button", { name: "Save changes" })).not.toBeInTheDocument();
  });

  it("shows a failed load as an error", () => {
    hoisted.config = { data: undefined, isLoading: false, error: new Error("boom") };
    renderTab();

    expect(screen.getByText(/Failed to load the token extraction settings/)).toBeInTheDocument();
  });
});
