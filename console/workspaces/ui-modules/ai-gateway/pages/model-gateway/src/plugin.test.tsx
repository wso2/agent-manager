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
import {
  PLUGIN_MOUNT_POINTS,
  PLUGIN_PAGE_TABS,
  type PluginPageTabContribution,
  type PluginPanelContribution,
} from "@agent-management-platform/types";

// The tabs are tested on their own; importing them for real here only makes load() slow.
vi.mock("./index", () => ({
  ModelPoliciesTab: () => null,
  ModelDeploymentsTab: () => null,
  ModelAPIKeysTab: () => null,
  ModelGatewaySummary: () => null,
  EndpointDeploymentTab: () => null,
  EndpointTransformersTab: () => null,
  EndpointAPIKeysTab: () => null,
  EndpointGatewaySummary: () => null,
}));

import { modelGatewayPlugin } from "./plugin";

const tabs = (page: string) =>
  modelGatewayPlugin.contributions.filter(
    (c): c is PluginPageTabContribution => c.type === "page-tab" && c.page === page,
  );
const panel = (mountPoint: string) =>
  modelGatewayPlugin.contributions.find(
    (c): c is PluginPanelContribution => c.type === "panel" && c.mountPoint === mountPoint,
  );

const isActive = (
  contribution: { useActivation?: () => boolean },
  access: Partial<FeatureAccessConfig>,
) =>
  renderHook(() => contribution.useActivation!(), {
    wrapper: ({ children }: { children: ReactNode }) => (
      <FeatureManagementProvider featureAccess={access}>{children}</FeatureManagementProvider>
    ),
  }).result.current;

describe("modelGatewayPlugin", () => {
  it("adds Policies, Deployments and API keys to a Model's page, loading each on demand", async () => {
    const modelTabs = tabs(PLUGIN_PAGE_TABS.model);
    expect(modelTabs.map((t) => [t.id, t.label, t.order])).toEqual([
      ["policies", "Policies", 10],
      ["deployments", "Deployments", 20],
      ["api-keys", "API keys", 30],
    ]);
    const { ModelDeploymentsTab } = await import("./index");
    await expect(modelTabs[1].load()).resolves.toEqual({ default: ModelDeploymentsTab });
  });

  it("adds Deployment, Transformers, Security and API keys to a model endpoint's page", () => {
    expect(tabs(PLUGIN_PAGE_TABS.modelEndpoint).map((t) => t.label)).toEqual([
      "Deployment",
      "Transformers",
      "Security",
      "API keys",
    ]);
  });

  it("adds a section to each Overview tab", async () => {
    const { ModelGatewaySummary, EndpointGatewaySummary } = await import("./index");
    await expect(panel(PLUGIN_MOUNT_POINTS.modelOverview)!.load()).resolves.toEqual({
      default: ModelGatewaySummary,
    });
    await expect(panel(PLUGIN_MOUNT_POINTS.modelEndpointOverview)!.load()).resolves.toEqual({
      default: EndpointGatewaySummary,
    });
  });

  it("shows the settings to users who can read them, and API keys to users who manage them", () => {
    const [policies, , keys] = tabs(PLUGIN_PAGE_TABS.model);
    expect(isActive(policies, {})).toBe(true);
    expect(isActive(policies, { model_gateway_read: false })).toBe(false);
    expect(isActive(keys, {})).toBe(true);
    // The keys tab reads the gateway config first, so it needs both.
    expect(isActive(keys, { model_gateway_read: false })).toBe(false);
    expect(isActive(keys, { model_api_key_manage: false })).toBe(false);
    const endpointKeys = tabs(PLUGIN_PAGE_TABS.modelEndpoint)[3];
    expect(isActive(endpointKeys, { model_gateway_read: false })).toBe(false);
    expect(isActive(panel(PLUGIN_MOUNT_POINTS.modelOverview)!, { model_gateway_read: false })).toBe(
      false,
    );
  });
});
