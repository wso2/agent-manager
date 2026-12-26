/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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
import { describe, expect, it } from "vitest";
import { renderHook } from "@testing-library/react";
import {
  FeatureManagementProvider,
  useFeatureManagement,
  type FeatureManagementProviderProps,
} from "./FeatureManagementProvider";
import {
  useCredentialsFeatures,
  useEnvironmentFeatures,
  useGatewayFeatures,
  useKeyManagerFeatures,
  usePipelineFeatures,
} from "./features";
import { useFeatureFlag, useResourceAccess } from "./hooks";

const withProvider = (props: Omit<FeatureManagementProviderProps, "children">) =>
  function Wrapper({ children }: { children: ReactNode }) {
    return <FeatureManagementProvider {...props}>{children}</FeatureManagementProvider>;
  };

describe("FeatureManagementProvider", () => {
  it("enables everything without a provider", () => {
    const { result } = renderHook(() => ({
      env: useEnvironmentFeatures(),
      agent: useResourceAccess("agent"),
      loading: useFeatureManagement().isAccessLoading,
    }));
    expect(result.current).toEqual({
      env: { canView: true, canWrite: true },
      agent: { canRead: true, canWrite: true },
      loading: false,
    });
  });

  it("hides only the externally managed feature", () => {
    const { result } = renderHook(
      () => ({
        env: useEnvironmentFeatures(),
        gateway: useGatewayFeatures(),
        pipeline: usePipelineFeatures(),
      }),
      { wrapper: withProvider({ featureFlags: { externallyManagedGateway: true } }) },
    );
    expect(result.current.gateway).toEqual({
      canView: false,
      canWrite: false,
      canManageTokens: false,
    });
    expect(result.current.env).toEqual({ canView: true, canWrite: true });
    expect(result.current.pipeline).toEqual({ canView: true, canWrite: true });
  });

  it("keeps read and write access separate", () => {
    const { result } = renderHook(() => useEnvironmentFeatures(), {
      wrapper: withProvider({ featureAccess: { env_write: false } }),
    });
    expect(result.current).toEqual({ canView: true, canWrite: false });
  });

  it("denies write on a managed resource the user cannot read", () => {
    const { result } = renderHook(() => usePipelineFeatures(), {
      wrapper: withProvider({ featureAccess: { pipeline_read: false } }),
    });
    expect(result.current).toEqual({ canView: false, canWrite: false });
  });

  it("reads flags, defaulting to off", () => {
    const { result } = renderHook(() => ({
      selfHosted: useFeatureFlag("enableSelfHostedGateways"),
      agentId: useFeatureFlag("enableAgentIdentity"),
    }), {
      wrapper: withProvider({ featureFlags: { enableSelfHostedGateways: true } }),
    });
    expect(result.current).toEqual({ selfHosted: true, agentId: false });
  });

  it("treats only a real true as on", () => {
    // A hand-written config.js may carry strings; they must not turn a flag on.
    const looseFlags = { enableAgentIdentity: "false", enableUserManagement: "$FLAG" };
    const { result } = renderHook(() => ({
      agentId: useFeatureFlag("enableAgentIdentity"),
      users: useFeatureFlag("enableUserManagement"),
    }), {
      wrapper: withProvider({ featureFlags: looseFlags as unknown as Record<string, boolean> }),
    });
    expect(result.current).toEqual({ agentId: false, users: false });
  });

  it("keeps gateway token access separate from gateway write", () => {
    const { result } = renderHook(() => useGatewayFeatures(), {
      wrapper: withProvider({ featureAccess: { gateway_write: false } }),
    });
    expect(result.current).toEqual({ canView: true, canWrite: false, canManageTokens: true });
  });

  it("gates each key manager action on its own permission", () => {
    const { result } = renderHook(() => useKeyManagerFeatures(), {
      wrapper: withProvider({ featureAccess: { key_manager_create: false } }),
    });
    expect(result.current).toEqual({
      canView: true,
      canCreate: false,
      canUpdate: true,
      canDelete: true,
    });
  });

  it("denies every key manager action without read", () => {
    const { result } = renderHook(() => useKeyManagerFeatures(), {
      wrapper: withProvider({ featureAccess: { key_manager_read: false } }),
    });
    expect(result.current).toEqual({
      canView: false,
      canCreate: false,
      canUpdate: false,
      canDelete: false,
    });
  });

  // [access overrides, [view, create, update, delete, token]]
  it.each([
    [{}, [true, true, true, true, true]],
    [{ oauth2_key_read: false }, [false, false, false, false, false]],
    [{ key_manager_read: false }, [true, false, false, true, true]],
    [{ oauth2_key_create: false, oauth2_key_delete: false }, [true, false, true, false, true]],
    [{ oauth2_key_update: false }, [true, true, false, true, true]],
    [{ oauth2_key_token_manage: false }, [true, true, true, true, false]],
  ])("gates OAuth2 keys with access %j", (featureAccess, [view, create, update, remove, token]) => {
    const { result } = renderHook(() => useCredentialsFeatures(), {
      wrapper: withProvider({ featureAccess }),
    });
    expect(result.current).toEqual({
      canView: true,
      canViewOAuth2Keys: view,
      canCreateOAuth2Keys: create,
      canUpdateOAuth2Keys: update,
      canDeleteOAuth2Keys: remove,
      canGetOAuth2KeyTokens: token,
      canViewAPIKeys: true,
    });
  });

  // The page shows while any tab does. [access overrides, [page, API keys]]
  it.each([
    [{}, [true, true]],
    [{ llm_provider_api_key_manage: false }, [true, false]],
    [{ oauth2_key_read: false }, [true, true]],
    [{ oauth2_key_read: false, llm_provider_api_key_manage: false }, [false, false]],
  ])("gates the Credentials page and LLM service providers' API keys with access %j", (featureAccess, [page, apiKeys]) => {
    const { result } = renderHook(() => useCredentialsFeatures(), {
      wrapper: withProvider({ featureAccess }),
    });
    expect(result.current).toMatchObject({ canView: page, canViewAPIKeys: apiKeys });
  });

  it("reads a resource's access pair", () => {
    const { result } = renderHook(() => useResourceAccess("llm_provider"), {
      wrapper: withProvider({ featureAccess: { llm_provider_write: false } }),
    });
    expect(result.current).toEqual({ canRead: true, canWrite: false });
  });

  it("keeps the same value when re-rendered with equal inline objects", () => {
    let flags = { enableAgentIdentity: true };
    const { result, rerender } = renderHook(() => useFeatureManagement(), {
      wrapper: ({ children }) => (
        <FeatureManagementProvider featureFlags={{ ...flags }}>
          {children}
        </FeatureManagementProvider>
      ),
    });
    const first = result.current;
    rerender();
    expect(result.current).toBe(first);
    flags = { enableAgentIdentity: false };
    rerender();
    expect(result.current).not.toBe(first);
    expect(result.current.isFlagOn("enableAgentIdentity")).toBe(false);
  });

  it("lets a nested provider override only the keys it sets", () => {
    const Outer = withProvider({
      featureAccess: { env_read: false, env_write: false },
      isAccessLoading: true,
    });
    const Inner = withProvider({ featureAccess: { env_read: true } });
    const { result } = renderHook(() => useFeatureManagement(), {
      wrapper: ({ children }) => (
        <Outer>
          <Inner>{children}</Inner>
        </Outer>
      ),
    });
    expect(result.current.hasAccess("env_read")).toBe(true);
    expect(result.current.hasAccess("env_write")).toBe(false);
    expect(result.current.isAccessLoading).toBe(true);
  });
});
