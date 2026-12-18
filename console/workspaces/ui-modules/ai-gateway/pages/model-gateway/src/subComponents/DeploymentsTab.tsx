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
import {
  RESERVED_MODEL_ENDPOINT,
  type ModelDocument,
  type ModelGatewayConfig,
} from "@agent-management-platform/types";
import {
  gatewayLabel,
  isGatewayManaged,
  ManagedNotice,
  placementOf,
  RefusalAlert,
  useEndpoints,
  useModelsAccess,
  usePlacementGateways,
} from "@agent-management-platform/shared-component";
import { usePlacementActions } from "./usePlacementActions";
import { CallModelCard } from "./CallModelCard";
import { DeploymentsCard } from "./DeploymentsCard";

export interface DeploymentsTabProps {
  orgId: string;
  model: ModelDocument;
  config: ModelGatewayConfig | undefined;
  onUpdate: (fields: Pick<ModelGatewayConfig, "gateways">) => Promise<unknown>;
  /** Reads the stored config again before a confirmed change. */
  refresh?: () => Promise<ModelGatewayConfig | undefined>;
  isUpdating: boolean;
}

/** Where the Model is deployed, deploy and undeploy, and how to call it there. */
export function DeploymentsTab({
  orgId,
  model,
  config,
  onUpdate,
  refresh,
  isUpdating,
}: DeploymentsTabProps) {
  const { canDeploy: canDeployModels } = useModelsAccess();
  const managed = isGatewayManaged(model);
  // An import runs where its gateway put it.
  const canDeploy = canDeployModels && !managed;
  const endpointNames = model.spec.endpoints?.length
    ? model.spec.endpoints
    : [RESERVED_MODEL_ENDPOINT];
  const placement = usePlacementGateways(orgId);
  const { byName: endpointsByName } = useEndpoints(orgId);
  const actions = usePlacementActions(orgId, model, config, onUpdate, isUpdating, refresh);
  // One gateway per environment it is deployed in; Call this model picks among them.
  const runsOn = actions.current.map((id) => ({
    id,
    name: gatewayLabel(placement.byId.get(id), id),
  }));

  return (
    <Stack spacing={3}>
      {managed && <ManagedNotice managed={model.status?.managed} />}
      <DeploymentsCard
        gateways={placement.gateways}
        placement={placementOf(config)}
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
              onClose={actions.clearRefusal}
            />
          )
        }
      />
      <CallModelCard
        orgId={orgId}
        model={model}
        endpointsByName={endpointsByName}
        gateways={runsOn}
      />
    </Stack>
  );
}
