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

// Lookups the Models pages share: access, placement gateways, providers, endpoints.

import { useMemo } from "react";
import {
  useListGateways,
  useListAllLLMProviders,
  useListAllModelEndpoints,
} from "@agent-management-platform/api-client";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import {
  RESERVED_MODEL_ENDPOINT,
  type GatewayResponse,
  type LLMProviderResponse,
  type ModelEndpointDocument,
} from "@agent-management-platform/types";

export interface ModelsAccess {
  canRead: boolean;
  canWrite: boolean;
  /** The AI Gateway's settings of Models and endpoints. */
  canReadGateway: boolean;
  canWriteGateway: boolean;
  /**
   * Placing on or taking off gateways. It saves the gateway config, so the backend wants
   * model_gateway:update as well as model_gateway:deploy.
   */
  canDeploy: boolean;
  canManageKeys: boolean;
}

export function useModelsAccess(): ModelsAccess {
  const canWriteGateway = useFeatureAccess("model_gateway_write");
  const canDeploy = useFeatureAccess("model_deploy");
  return {
    canRead: useFeatureAccess("model_read"),
    canWrite: useFeatureAccess("model_write"),
    canReadGateway: useFeatureAccess("model_gateway_read"),
    canWriteGateway,
    canDeploy: canDeploy && canWriteGateway,
    canManageKeys: useFeatureAccess("model_api_key_manage"),
  };
}

/** Gateways a Model or endpoint can be placed on: egress-capable ones. */
export function usePlacementGateways(orgId: string | undefined) {
  const query = useListGateways({ orgName: orgId }, { limit: 500 });
  const gateways = useMemo<GatewayResponse[]>(
    () =>
      query.data?.gateways.filter((g) => g.gatewayType === "EGRESS" || g.gatewayType === "BOTH") ??
      [],
    [query.data?.gateways],
  );
  const byId = useMemo(() => new Map(gateways.map((g) => [g.uuid, g])), [gateways]);
  return {
    gateways,
    byId,
    /** Set when there is exactly one gateway: forms preselect it. */
    onlyGatewayId: gateways.length === 1 ? gateways[0].uuid : undefined,
    isLoading: query.isLoading,
    error: query.error,
  };
}

/** The organization's LLM providers, by handle (what a Model target names). */
export function useProviders(orgId: string | undefined) {
  // Every page: the API takes at most 100 providers per request.
  const query = useListAllLLMProviders({ orgName: orgId });
  const providers = useMemo<LLMProviderResponse[]>(
    () => (query.data?.providers ?? []) as LLMProviderResponse[],
    [query.data?.providers],
  );
  const byHandle = useMemo(() => new Map(providers.map((p) => [p.id, p])), [providers]);
  return { providers, byHandle, isLoading: query.isLoading, error: query.error };
}

/** The organization's model endpoints, the reserved openai first. */
export function useEndpoints(orgId: string | undefined, enabled = true) {
  const query = useListAllModelEndpoints({ orgName: orgId }, { enabled });
  const endpoints = useMemo<ModelEndpointDocument[]>(() => {
    const list = query.data?.list ?? [];
    const isReserved = (e: ModelEndpointDocument) =>
      e.status?.builtIn === true || e.metadata.name === RESERVED_MODEL_ENDPOINT;
    return [...list.filter(isReserved), ...list.filter((e) => !isReserved(e))];
  }, [query.data?.list]);
  const byName = useMemo(() => new Map(endpoints.map((e) => [e.metadata.name, e])), [endpoints]);
  return { endpoints, byName, isLoading: query.isLoading, error: query.error };
}

export const isReservedEndpoint = (e: ModelEndpointDocument | undefined) =>
  !!e && (e.status?.builtIn === true || e.metadata.name === RESERVED_MODEL_ENDPOINT);

export const hostingLabel = (gateway: GatewayResponse | undefined) =>
  gateway?.hosting === "SELF_HOSTED" ? "Self-hosted" : gateway ? "Managed" : "";

export const gatewayLabel = (gateway: GatewayResponse | undefined, fallback = "") =>
  gateway?.displayName || gateway?.name || fallback;
