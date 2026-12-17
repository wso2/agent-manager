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

// A Model or endpoint with its gateway config, for the AI Gateway's tabs. Both are read; a save
// writes only the gateway config, as the provider tabs do.

import { useCallback, useRef, useState } from "react";
import {
  useGetModel,
  useGetModelEndpoint,
  useGetModelEndpointGatewayConfig,
  useGetModelGatewayConfig,
  useUpdateModelEndpointGatewayConfig,
  useUpdateModelGatewayConfig,
} from "@agent-management-platform/api-client";
import type {
  ModelEndpointGatewayConfig,
  ModelGatewayConfig,
} from "@agent-management-platform/types";

export function useModelWithGatewayConfig(orgName: string, modelId: string) {
  const params = { orgName, modelId };
  const model = useGetModel(params);
  const config = useGetModelGatewayConfig(params);
  const { mutateAsync, isPending } = useUpdateModelGatewayConfig({ showError: false });
  const [warnings, setWarnings] = useState<string[]>([]);
  const current = config.data;
  // Read when a save runs, not when its callback was made: a confirmation dialog may stay open
  // while the config changes underneath it.
  const latest = useRef(current);
  latest.current = current;
  const { refetch } = config;

  /**
   * Saves the changed fields over the stored settings. The policies are always sent, as a PUT
   * replaces them; `gateways` only when given, as leaving it out keeps the placement. Throws
   * the refusal, for the tab to show.
   */
  const onUpdate = useCallback(
    async (fields: Pick<ModelGatewayConfig, "policies" | "faultPolicies" | "gateways">) => {
      const base = latest.current;
      const saved = await mutateAsync({
        params: { orgName, modelId },
        body: { policies: base?.policies, faultPolicies: base?.faultPolicies, ...fields },
      });
      setWarnings(saved?.warnings ?? []);
      return saved;
    },
    [modelId, mutateAsync, orgName],
  );

  /** Reads the stored config again, for a change confirmed after a dialog. */
  const refresh = useCallback(async (): Promise<ModelGatewayConfig | undefined> => {
    const fresh = refetch ? (await refetch()).data : undefined;
    if (fresh) latest.current = fresh;
    return latest.current;
  }, [refetch]);

  return {
    model: model.data,
    config: current,
    isLoading: model.isLoading || config.isLoading,
    error: model.error ?? config.error,
    onUpdate,
    refresh,
    isUpdating: isPending,
    warnings,
  };
}

export function useEndpointWithGatewayConfig(orgName: string, endpointId: string) {
  const params = { orgName, endpointId };
  const endpoint = useGetModelEndpoint(params);
  const config = useGetModelEndpointGatewayConfig(params);
  const { mutateAsync, isPending } = useUpdateModelEndpointGatewayConfig({ showError: false });
  const [warnings, setWarnings] = useState<string[]>([]);
  const current = config.data;
  // As for a Model: read when the save runs.
  const latest = useRef(current);
  latest.current = current;
  const { refetch } = config;

  /** As for a Model: security, transformers and policies are always sent; gateways when given. */
  const onUpdate = useCallback(
    async (
      fields: Pick<
        ModelEndpointGatewayConfig,
        "security" | "transformers" | "policies" | "gateways"
      >,
    ) => {
      const base = latest.current;
      const saved = await mutateAsync({
        params: { orgName, endpointId },
        body: {
          security: base?.security,
          transformers: base?.transformers,
          policies: base?.policies,
          ...fields,
        },
      });
      setWarnings(saved?.warnings ?? []);
      return saved;
    },
    [endpointId, mutateAsync, orgName],
  );

  /** Reads the stored config again, for a change confirmed after a dialog. */
  const refresh = useCallback(async (): Promise<ModelEndpointGatewayConfig | undefined> => {
    const fresh = refetch ? (await refetch()).data : undefined;
    if (fresh) latest.current = fresh;
    return latest.current;
  }, [refetch]);

  return {
    endpoint: endpoint.data,
    config: current,
    isLoading: endpoint.isLoading || config.isLoading,
    error: endpoint.error ?? config.error,
    onUpdate,
    refresh,
    isUpdating: isPending,
    warnings,
  };
}
