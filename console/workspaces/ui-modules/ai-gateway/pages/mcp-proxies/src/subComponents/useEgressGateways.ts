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

import { useMemo, useState } from "react";
import { useListGateways } from "@agent-management-platform/api-client";
import { type GatewayResponse, inferredEgressGateway } from "@agent-management-platform/types";

const environmentIdOf = (gateway: GatewayResponse | undefined) => gateway?.environments?.[0]?.id;

/** Both gateways serve the same environment; unknown environments never match. */
export function sharesEnvironment(
  a: GatewayResponse | undefined,
  b: GatewayResponse | undefined,
): boolean {
  const envId = environmentIdOf(a);
  return envId !== undefined && envId === environmentIdOf(b);
}

/** The gateways an MCP proxy can be deployed to: those that carry egress traffic. */
export function useEgressGateways(orgId: string) {
  // Without a limit the server's default page size silently cuts the list short.
  const { data, isLoading, error } = useListGateways({ orgName: orgId }, { limit: 500 });
  return useMemo(() => {
    const gateways = (data?.gateways ?? []).filter(
      (gateway) => gateway.gatewayType === "EGRESS" || gateway.gatewayType === "BOTH",
    );
    // The only gateway there is, else the only one the platform would pick itself.
    const inferred = gateways.length === 1 ? gateways[0] : inferredEgressGateway(gateways);
    return {
      gateways,
      defaultSelection: inferred ? [inferred.name] : [],
      isLoaded: data !== undefined,
      isLoading,
      error,
    };
  }, [data, isLoading, error]);
}

/**
 * The gateways picked for a new proxy, or the default until the user picks. A picked gateway
 * that is no longer offered is dropped: its card is gone, so the user couldn't unpick it.
 */
export function useGatewaySelection(egress: ReturnType<typeof useEgressGateways>) {
  const { gateways: offered, defaultSelection, isLoaded } = egress;
  const [picked, setPicked] = useState<string[] | null>(null);
  const gateways = useMemo(() => {
    if (!picked) return defaultSelection;
    // Until a list is read, nothing says a pick is gone.
    return isLoaded ? picked.filter((name) => offered.some((g) => g.name === name)) : picked;
  }, [picked, defaultSelection, isLoaded, offered]);
  return { gateways, setPicked, hasPicked: picked !== null };
}
