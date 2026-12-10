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

import { useState } from "react";
import { modelDocument, useUpdateModel } from "@agent-management-platform/api-client";
import { useConfirmationDialog } from "@agent-management-platform/shared-component";
import type { ModelDocument } from "@agent-management-platform/types";
import { usePlacementGateways } from "../../hooks/useModelsData";
import { currentGatewayIds, gatewayHandles } from "../../utils/deploymentStatus";
import { refusalFromError, refusalTitle, type Refusal } from "../../utils/refusals";

export type PlacementAction = "deploy" | "redeploy" | "move" | "undeploy";

export interface PlacementRefusal {
  title: string;
  refusal: Refusal;
}

/**
 * Deploy, move and undeploy a Model by PUTting it with a new spec.gateways.
 * A refusal (bound agents, a prerequisite missing on the gateway, a closed
 * provider route) is kept for the page to show; it is never forced.
 */
export function usePlacementActions(orgId: string, model: ModelDocument | undefined) {
  const { addConfirmation } = useConfirmationDialog();
  const { mutateAsync: updateModel, isPending } = useUpdateModel({ showError: false });
  const [refusal, setRefusal] = useState<PlacementRefusal>();

  const name = model?.spec.displayName ?? "";
  const { gateways: orgGateways } = usePlacementGateways(orgId);
  const current = model ? currentGatewayIds(model.spec.gateways, model.status, orgGateways) : [];

  const titleFor = (action: PlacementAction, gatewayName: string, r: Refusal) => {
    if (r.kind === "bindings") {
      return action === "move"
        ? `Can't move ${name} to ${gatewayName}`
        : action === "undeploy"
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

  const apply = async (action: PlacementAction, gatewayId: string, gatewayName: string) => {
    if (!model) return;
    const gateways =
      action === "undeploy" ? current.filter((id) => id !== gatewayId) : [gatewayId];
    setRefusal(undefined);
    try {
      await updateModel({
        params: { orgName: orgId, modelId: model.metadata.name },
        body: modelDocument(model.metadata.name, {
          ...model.spec,
          gateways: gatewayHandles(gateways, orgGateways, model.status),
        }),
      });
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
        description:
          `Clients that call ${model?.spec.modelName ?? "it"} on ${gatewayName} get "model ` +
          "not found\". Undeploying is refused while agents' model configurations use it.",
        confirmButtonText: "Undeploy",
        confirmButtonColor: "error",
        onConfirm: () => void apply(action, gatewayId, gatewayName),
      });
      return;
    }
    if (action === "move") {
      addConfirmation({
        analytics: { entity: "model", action: "move" },
        title: `Move ${name} to ${gatewayName}?`,
        description:
          "A model runs on one gateway at a time: it is removed from its current gateway and " +
          `deployed to ${gatewayName}. Models-only providers it uses go with it; a provider ` +
          `with its own route and any custom endpoint it uses must already be on ${gatewayName}.`,
        confirmButtonText: "Move",
        onConfirm: () => void apply(action, gatewayId, gatewayName),
      });
      return;
    }
    void apply(action, gatewayId, gatewayName);
  };

  return { run, isPending, refusal, clearRefusal: () => setRefusal(undefined), current };
}
