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
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  FeatureManagementProvider,
  type FeatureAccessConfig,
} from "@agent-management-platform/feature-management";
import type {
  PluginNavItemContribution,
  PluginResourceSummaryContribution,
  PluginRouteContribution,
} from "@agent-management-platform/types";

const list = vi.hoisted(() => ({
  result: { data: undefined as unknown, isLoading: true },
  calls: [] as unknown[][],
}));
vi.mock("@agent-management-platform/api-client", () => ({
  useListModels: (...args: unknown[]) => {
    list.calls.push(args);
    return list.result;
  },
}));

import { modelsPlugin } from "./plugin";
import * as pages from "./index";

const contribution = <T,>(id: string) => modelsPlugin.contributions.find((c) => c.id === id) as T;

const withAccess = (access: Partial<FeatureAccessConfig>) =>
  function Wrapper({ children }: { children: ReactNode }) {
    return (
      <FeatureManagementProvider featureFlags={{}} featureAccess={access}>
        <MemoryRouter initialEntries={["/org/acme"]}>
          <Routes>
            <Route path="/org/:orgId" element={children} />
          </Routes>
        </MemoryRouter>
      </FeatureManagementProvider>
    );
  };

beforeEach(() => {
  list.result = { data: undefined, isLoading: true };
  list.calls = [];
});

describe("modelsPlugin routes", () => {
  it.each([
    ["models-page", "/org/:orgId/models", "ModelsPage"],
    ["endpoints-page", "/org/:orgId/models/endpoints", "ModelsPage"],
    ["add-model-page", "/org/:orgId/models/add", "AddModelPage"],
    ["model-page", "/org/:orgId/models/view/:modelId", "ModelViewPage"],
    ["model-keys-page", "/org/:orgId/models/view/:modelId/keys", "ModelViewPage"],
    ["model-routing-page", "/org/:orgId/models/view/:modelId/routing", "ModelViewPage"],
    ["model-policies-page", "/org/:orgId/models/view/:modelId/policies", "ModelViewPage"],
    ["model-deployments-page", "/org/:orgId/models/view/:modelId/deployments", "ModelViewPage"],
    ["model-endpoints-page", "/org/:orgId/models/view/:modelId/endpoints", "ModelViewPage"],
    ["edit-model-page", "/org/:orgId/models/view/:modelId/edit", "EditModelPage"],
    ["endpoint-page", "/org/:orgId/models/endpoints/view/:endpointId", "EndpointViewPage"],
  ])("%s mounts %s", async (id, path, page) => {
    const route = contribution<PluginRouteContribution>(id);
    expect(route).toMatchObject({ type: "route", level: "org", path });
    await expect(route.load()).resolves.toEqual({
      default: (pages as Record<string, unknown>)[page],
    });
  });

  it("routes no endpoint create or edit page: gateways provision the default endpoint", () => {
    expect(contribution<PluginRouteContribution>("add-endpoint-page")).toBeUndefined();
    expect(contribution<PluginRouteContribution>("edit-endpoint-page")).toBeUndefined();
  });
});

describe("modelsPlugin nav item", () => {
  it("stays in the menu, locked, while the AI Gateway module is off", () => {
    expect(modelsPlugin.requires).toEqual({ type: "config-module", module: "AI Gateway" });
  });

  it("is the Models section's model catalog, before LLM providers", () => {
    const nav = contribution<PluginNavItemContribution>("nav");
    expect(nav).toMatchObject({ level: "org", section: "models", label: "Model catalog" });
    expect(nav.order).toBeLessThan(20);
    expect(nav.route.path).toBe("/org/:orgId/models");
  });

  it("shows only to users who can read Models", () => {
    const { useActivation } = contribution<PluginNavItemContribution>("nav");
    const active = (access: Partial<FeatureAccessConfig>) =>
      renderHook(() => useActivation!(), { wrapper: withAccess(access) }).result.current;
    expect(active({ model_read: true })).toBe(true);
    expect(active({ model_read: false })).toBe(false);
  });
});

describe("modelsPlugin resource summary", () => {
  const summary = contribution<PluginResourceSummaryContribution>("models-summary");
  const run = (access: Partial<FeatureAccessConfig>) =>
    renderHook(() => summary.useSummary(), { wrapper: withAccess(access) }).result.current;

  it("counts from the list's pagination total with a one-item page", () => {
    list.result = {
      data: { count: 1, list: [{}], pagination: { total: 7, limit: 1, offset: 0 } },
      isLoading: false,
    };
    expect(run({ model_write: true })).toEqual({
      count: 7,
      isLoading: false,
      actionLabel: "Add a model",
      to: "/org/acme/models/add",
    });
    expect(list.calls[0]).toEqual([{ orgName: "acme" }, { limit: 1 }]);
  });

  it("leaves the count out while loading and links read-only users to the list", () => {
    expect(run({ model_write: false })).toEqual({
      count: undefined,
      isLoading: true,
      actionLabel: "View models",
      to: "/org/acme/models",
    });
  });

  it("is gated by model read access", () => {
    const active = (access: Partial<FeatureAccessConfig>) =>
      renderHook(() => summary.useActivation!(), { wrapper: withAccess(access) }).result.current;
    expect(active({ model_read: false })).toBe(false);
    expect(active({})).toBe(true);
  });
});
