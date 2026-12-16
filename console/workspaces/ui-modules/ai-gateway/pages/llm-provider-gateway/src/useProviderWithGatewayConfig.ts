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

import { useCallback, useMemo, useState } from "react";
import {
  useGetLLMProvider,
  useGetLLMProviderGatewayConfig,
  useListLLMProviderTemplates,
  useUpdateLLMProviderGatewayConfig,
} from "@agent-management-platform/api-client";
import {
  getErrorMessage,
  PROVIDER_ROUTE_IN_USE,
} from "@agent-management-platform/shared-component";
import type {
  LLMProviderGatewayConfig,
  LLMProviderWithGatewayConfig,
} from "@agent-management-platform/types";

/**
 * A provider with its gateway settings, as the gateway's tabs edit them. `onUpdate` sends the
 * whole config with the fields changed, since a PUT replaces it: a setting left out would
 * return to its default. The placement is sent only when the fields name it.
 */
export function useProviderWithGatewayConfig(orgName: string, providerId: string) {
  const params = { orgName, providerId };
  const provider = useGetLLMProvider(params);
  const config = useGetLLMProviderGatewayConfig(params);
  // The Deployment tab explains a refused switch to Models only itself.
  const update = useUpdateLLMProviderGatewayConfig({ quietCodes: [PROVIDER_ROUTE_IN_USE] });
  const [warnings, setWarnings] = useState<string[]>([]);

  const { data: templatesData } = useListLLMProviderTemplates({ orgName });
  const template = useMemo(() => {
    const handle = provider.data?.template;
    if (!handle) return undefined;
    return templatesData?.templates.find((t) => t.id === handle || t.name === handle);
  }, [provider.data?.template, templatesData?.templates]);

  const providerData = useMemo<LLMProviderWithGatewayConfig | undefined>(
    () => (provider.data && config.data ? { ...provider.data, ...config.data } : undefined),
    [provider.data, config.data],
  );

  const { mutateAsync } = update;
  const onUpdate = useCallback(
    async (fields: LLMProviderGatewayConfig): Promise<LLMProviderWithGatewayConfig> => {
      if (!provider.data) throw new Error("The LLM provider has not loaded yet");
      // The placement is sent only when the fields name it; warnings are read only.
      const current: LLMProviderGatewayConfig = { ...config.data };
      delete current.gateways;
      delete current.warnings;
      const saved = await mutateAsync({ params, body: { ...current, ...fields } });
      setWarnings(saved.warnings ?? []);
      return { ...provider.data, ...saved };
    },
    // params is rebuilt each render from these two.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [orgName, providerId, provider.data, config.data, mutateAsync],
  );

  const rawError = provider.error ?? config.error;
  const error = rawError
    ? rawError instanceof Error
      ? rawError
      : new Error(getErrorMessage(rawError))
    : null;

  return {
    providerData,
    isLoading: provider.isLoading || config.isLoading,
    error,
    onUpdate,
    isUpdating: update.isPending,
    /** Gateways the last save failed to deploy the provider to or remove it from. */
    warnings,
    openapiSpecUrl: template?.metadata?.openapiSpecUrl,
  };
}
