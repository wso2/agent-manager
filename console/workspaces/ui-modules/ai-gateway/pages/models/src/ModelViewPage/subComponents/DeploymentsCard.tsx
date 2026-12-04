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
import { Button, ListingTable, Stack, Typography } from "@wso2/oxygen-ui";
import { formatRelativeTime } from "@agent-management-platform/shared-component";
import type { GatewayResponse, ModelResourceStatus } from "@agent-management-platform/types";
import { gatewayLabel, hostingLabel } from "../../hooks/useModelsData";
import {
  placementRowAction,
  placementSentence,
  placementViews,
  ROW_ACTION_LABELS,
  type PlacementView,
  type RowAction,
} from "../../utils/deploymentStatus";
import { ReasonBox, StatusChip } from "../../subComponents/PlacementStatus";
import { SectionCard } from "../../subComponents/SectionCard";

export interface DeploymentsCardProps {
  /** Every gateway the resource could be placed on. */
  gateways: GatewayResponse[];
  status: ModelResourceStatus | undefined;
  /** Gateway UUIDs it is placed on now. */
  current: string[];
  /** The endpoints the Model names, for the not-served sentence. */
  endpoints?: string[];
  canDeploy: boolean;
  isPending?: boolean;
  onAction: (action: RowAction, gatewayId: string, gatewayName: string) => void;
  /** A refusal of the last action, shown above the table. */
  refusal?: ReactNode;
  description?: ReactNode;
}

interface Row {
  gatewayId: string;
  name: string;
  hosting: string;
  view: PlacementView | undefined;
}

/** Per gateway: status, what the gateway reported, and deploy, move or undeploy. */
export function DeploymentsCard({
  gateways,
  status,
  current,
  endpoints,
  canDeploy,
  isPending = false,
  onAction,
  refusal,
  description = "Where this model is served. A deploy is confirmed by the gateway a few seconds after you start it.",
}: DeploymentsCardProps) {
  const views = placementViews(status);
  const rows: Row[] = gateways.map((g) => ({
    gatewayId: g.uuid,
    name: gatewayLabel(g, g.uuid),
    hosting: hostingLabel(g),
    view: views.find((v) => v.gatewayId === g.uuid),
  }));
  // A placement on a gateway the list doesn't have (removed, or not egress-capable).
  views
    .filter((v) => !gateways.some((g) => g.uuid === v.gatewayId))
    .forEach((v) =>
      rows.push({ gatewayId: v.gatewayId, name: v.gatewayName, hosting: "", view: v }),
    );

  return (
    <SectionCard title="Deployments" description={description}>
      {refusal}
      {rows.length === 0 ? (
        <Typography variant="body2" color="text.secondary">
          No AI gateway is connected yet. Add a gateway to deploy this model.
        </Typography>
      ) : (
        <ListingTable.Container>
          <ListingTable>
            <ListingTable.Head>
              <ListingTable.Row>
                <ListingTable.Cell>Gateway</ListingTable.Cell>
                <ListingTable.Cell>Status</ListingTable.Cell>
                <ListingTable.Cell>Details</ListingTable.Cell>
                {canDeploy && <ListingTable.Cell align="right">Actions</ListingTable.Cell>}
              </ListingTable.Row>
            </ListingTable.Head>
            <ListingTable.Body>
              {rows.map(({ gatewayId, name, hosting, view }) => {
                const placedElsewhere = current.some((id) => id !== gatewayId);
                const action = placementRowAction(view, placedElsewhere);
                const sentence = placementSentence(view, {
                  since: view?.deployedAt ? formatRelativeTime(view.deployedAt) : undefined,
                  endpoints,
                  placedElsewhere,
                });
                const notServed = view?.notServed.map((n) => `${n.endpoint}: ${n.why}`).join("; ");
                return (
                  <ListingTable.Row key={gatewayId}>
                    <ListingTable.Cell>
                      <Typography variant="body2">{name}</Typography>
                      {hosting && (
                        <Typography variant="caption" color="text.secondary" component="div">
                          {hosting}
                        </Typography>
                      )}
                    </ListingTable.Cell>
                    <ListingTable.Cell>
                      <StatusChip
                        label={view?.label ?? "Not deployed"}
                        color={view?.color ?? "default"}
                      />
                    </ListingTable.Cell>
                    <ListingTable.Cell sx={{ maxWidth: 520 }}>
                      <Stack spacing={0.75}>
                        <Typography variant="body2" color="text.secondary">
                          {sentence}
                        </Typography>
                        {view && (view.failed || view.notServed.length > 0) && (
                          <ReasonBox
                            code={view.code}
                            detail={view.notServed.length ? notServed : view.detail}
                          />
                        )}
                      </Stack>
                    </ListingTable.Cell>
                    {canDeploy && (
                      <ListingTable.Cell align="right">
                        {action && (
                          <Button
                            size="small"
                            variant="outlined"
                            color={action === "undeploy" ? "error" : "primary"}
                            disabled={isPending}
                            onClick={() => onAction(action, gatewayId, name)}
                            sx={{ whiteSpace: "nowrap" }}
                          >
                            {ROW_ACTION_LABELS[action]}
                          </Button>
                        )}
                      </ListingTable.Cell>
                    )}
                  </ListingTable.Row>
                );
              })}
            </ListingTable.Body>
          </ListingTable>
        </ListingTable.Container>
      )}
    </SectionCard>
  );
}
