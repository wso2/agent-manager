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

import type { ReactNode } from "react";
import { renderHook } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import {
  FeatureManagementProvider,
  type FeatureAccessConfig,
} from "@agent-management-platform/feature-management";
import { PLUGIN_PAGE_TABS, type PluginPageTabContribution } from "@agent-management-platform/types";

// The tabs are tested on their own; importing them for real here only makes load() slow.
vi.mock("./index", () => ({
  CredentialsAPIKeysTab: () => null,
  LLMProviderTemplateTokenExtractionTab: () => null,
}));

import { llmProviderAPIKeysPlugin, llmProviderGatewayPlugin } from "./plugin";

const credentialsTab = llmProviderAPIKeysPlugin.contributions.find(
  (c) => c.type === "page-tab",
) as PluginPageTabContribution;

const isActive = (access: Partial<FeatureAccessConfig>) =>
  renderHook(() => credentialsTab.useActivation!(), {
    wrapper: ({ children }: { children: ReactNode }) => (
      <FeatureManagementProvider featureAccess={access}>{children}</FeatureManagementProvider>
    ),
  }).result.current;

describe("llmProviderAPIKeysPlugin", () => {
  it("adds the API Keys tab to the Credentials page, loading it on demand", async () => {
    expect(credentialsTab).toMatchObject({
      id: "api-keys",
      page: PLUGIN_PAGE_TABS.credentials,
      label: "API Keys",
    });
    const { CredentialsAPIKeysTab } = await import("./index");
    await expect(credentialsTab.load()).resolves.toEqual({ default: CredentialsAPIKeysTab });
  });

  it("shows the tab to users who can read providers and their gateway settings and manage their keys", () => {
    expect(isActive({})).toBe(true);
    expect(isActive({ llm_provider_read: false })).toBe(false);
    expect(isActive({ llm_provider_gateway_read: false })).toBe(false);
    expect(isActive({ llm_provider_api_key_manage: false })).toBe(false);
  });
});

describe("llmProviderGatewayPlugin's template tab", () => {
  const templateTab = llmProviderGatewayPlugin.contributions.find(
    (c) => c.type === "page-tab" && c.page === PLUGIN_PAGE_TABS.llmProviderTemplate,
  ) as PluginPageTabContribution;

  const isTemplateTabActive = (access: Partial<FeatureAccessConfig>) =>
    renderHook(() => templateTab.useActivation!(), {
      wrapper: ({ children }: { children: ReactNode }) => (
        <FeatureManagementProvider featureAccess={access}>{children}</FeatureManagementProvider>
      ),
    }).result.current;

  it("adds Token extraction to a template's page, loading it on demand", async () => {
    expect(templateTab).toMatchObject({ id: "token-extraction", label: "Token extraction" });
    const { LLMProviderTemplateTokenExtractionTab } = await import("./index");
    await expect(templateTab.load()).resolves.toEqual({
      default: LLMProviderTemplateTokenExtractionTab,
    });
  });

  it("shows it to users who can read the gateway settings", () => {
    expect(isTemplateTabActive({})).toBe(true);
    expect(isTemplateTabActive({ llm_provider_gateway_read: false })).toBe(false);
  });
});
