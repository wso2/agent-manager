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

import { Stack } from "@wso2/oxygen-ui";
import type { ModelDocument } from "@agent-management-platform/types";
import { GatewayManagedNotice } from "@agent-management-platform/views";
import {
  gatewayLabel,
  useEndpoints,
  useModelsAccess,
  usePlacementGateways,
} from "../../hooks/useModelsData";
import { RefusalAlert } from "../../subComponents/RefusalAlert";
import { usePlacementActions } from "../hooks/usePlacementActions";
import { CallModelCard } from "./CallModelCard";
import { DeploymentsCard } from "./DeploymentsCard";
import { GATEWAY_MANAGED_MESSAGES, isGatewayManaged } from "../../utils/gatewayManaged";

export interface DeploymentsTabProps {
  orgId: string;
  model: ModelDocument;
}

/** Where the Model is deployed, deploy and undeploy, and how to call it there. */
export function DeploymentsTab({ orgId, model }: DeploymentsTabProps) {
  const { canDeploy: canDeployModels } = useModelsAccess();
  const managed = isGatewayManaged(model);
  // An import runs where its gateway put it.
  const canDeploy = canDeployModels && !managed;
  const { spec } = model;
  const endpointNames = spec.endpoints?.length ? spec.endpoints : ["openai"];
  const placement = usePlacementGateways(orgId);
  const { byName: endpointsByName } = useEndpoints(orgId);
  const actions = usePlacementActions(orgId, model);
  const runsOn = actions.current[0];
  const runsOnName = runsOn ? gatewayLabel(placement.byId.get(runsOn), runsOn) : undefined;

  return (
    <Stack spacing={3}>
      {managed && <GatewayManagedNotice message={GATEWAY_MANAGED_MESSAGES.deployments} />}
      <DeploymentsCard
        gateways={placement.gateways}
        status={model.status}
        current={actions.current}
        endpoints={endpointNames}
        canDeploy={canDeploy}
        isPending={actions.isPending}
        onAction={actions.run}
        refusal={
          actions.refusal && (
            <RefusalAlert
              title={actions.refusal.title}
              refusal={actions.refusal.refusal}
              footer={
                actions.refusal.refusal.kind === "bindings"
                  ? "Delete those model configurations, or switch them to another model, first."
                  : undefined
              }
              onClose={actions.clearRefusal}
            />
          )
        }
      />
      <CallModelCard
        orgId={orgId}
        model={model}
        endpointsByName={endpointsByName}
        gatewayId={runsOn}
        gatewayName={runsOnName}
      />
    </Stack>
  );
}
