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

import { useRef, useState } from "react";
import {
  currentGatewayIds,
  gatewayHandles,
  placementOf,
  type Refusal,
  refusalFromError,
  refusalTitle,
  useConfirmationDialog,
  usePlacementGateways,
} from "@agent-management-platform/shared-component";
import type { ModelDocument, ModelGatewayConfig } from "@agent-management-platform/types";

export type PlacementAction = "deploy" | "redeploy" | "undeploy";

export interface PlacementRefusal {
  title: string;
  refusal: Refusal;
}

/**
 * Deploy and undeploy a Model by saving its gateway config with a new `gateways`: a deploy adds
 * a gateway and keeps the others, as it may run in several environments, on one gateway in each.
 * A refusal (a prerequisite missing on the gateway, a closed provider route) is kept for the tab
 * to show; it is never forced. A confirmed undeploy reads the config again (`refresh`) when it
 * runs, so a change made while the dialog was open isn't overwritten.
 */
export function usePlacementActions(
  orgId: string,
  model: ModelDocument | undefined,
  config: ModelGatewayConfig | undefined,
  save: (fields: Pick<ModelGatewayConfig, "gateways">) => Promise<unknown>,
  isPending: boolean,
  refresh?: () => Promise<ModelGatewayConfig | undefined>,
) {
  const { addConfirmation } = useConfirmationDialog();
  const [refusal, setRefusal] = useState<PlacementRefusal>();

  const name = model?.spec.displayName ?? "";
  const { gateways: orgGateways } = usePlacementGateways(orgId);
  const placement = placementOf(config);
  const current = config ? currentGatewayIds(config.gateways, placement, orgGateways) : [];
  // What apply reads when it runs, which may be after a dialog was open for a while.
  const latest = useRef({ config, orgGateways, save });
  latest.current = { config, orgGateways, save };

  const titleFor = (action: PlacementAction, gatewayName: string, r: Refusal) => {
    if (r.kind === "bindings") {
      return action === "undeploy"
        ? `Can't undeploy ${name} from ${gatewayName}`
        : `Can't deploy ${name} to ${gatewayName}`;
    }
    if (r.code === "PREREQUISITE_NOT_DEPLOYED") {
      return `Deploy what ${name} needs to ${gatewayName} first`;
    }
    return refusalTitle(
      r.code,
      action === "undeploy"
        ? `Can't undeploy ${name} from ${gatewayName}`
        : `Can't deploy ${name} to ${gatewayName}`,
    );
  };

  const apply = async (
    action: PlacementAction,
    gatewayId: string,
    gatewayName: string,
    reread = false,
  ) => {
    if (!model) return;
    setRefusal(undefined);
    try {
      const stored = reread && refresh ? await refresh() : latest.current.config;
      const { orgGateways: known, save: saveNow } = latest.current;
      const where = placementOf(stored);
      const now = stored ? currentGatewayIds(stored.gateways, where, known) : [];
      const gateways =
        action === "undeploy"
          ? now.filter((id) => id !== gatewayId)
          : [...new Set([...now, gatewayId])];
      await saveNow({ gateways: gatewayHandles(gateways, known, where) });
    } catch (err) {
      const r = refusalFromError(err);
      setRefusal({ title: titleFor(action, gatewayName, r), refusal: r });
    }
  };

  const run = (action: PlacementAction, gatewayId: string, gatewayName: string) => {
    if (action === "undeploy") {
      addConfirmation({
        analytics: { entity: "model", action: "undeploy" },
        title: `Undeploy ${name} from ${gatewayName}?`,
        description: `Clients that call ${model?.spec.modelName ?? "it"} on ${gatewayName} get "model not found".`,
        confirmButtonText: "Undeploy",
        confirmButtonColor: "error",
        onConfirm: () => void apply(action, gatewayId, gatewayName, true),
      });
      return;
    }
    void apply(action, gatewayId, gatewayName);
  };

  return { run, isPending, refusal, clearRefusal: () => setRefusal(undefined), current };
}
