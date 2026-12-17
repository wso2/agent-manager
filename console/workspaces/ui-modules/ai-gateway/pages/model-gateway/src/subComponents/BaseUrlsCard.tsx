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
import type { GatewayResponse, ModelEndpointGatewayConfig } from "@agent-management-platform/types";
import {
  environmentHolders,
  EnvironmentTables,
  gatewayLabel,
  groupByEnvironment,
  heldSentence,
  hostingLabel,
  placementOf,
  placementViews,
  ReasonBox,
  SectionCard,
  StatusChip,
} from "@agent-management-platform/shared-component";

export type EndpointGatewayAction = "deploy" | "undeploy";

export interface BaseUrlsCardProps {
  /** The endpoint's gateway config: its base URLs and where it runs. */
  config: ModelEndpointGatewayConfig | undefined;
  gateways: GatewayResponse[];
  reserved: boolean;
  /** Gateway UUIDs a custom endpoint is placed on now: one per environment. */
  current?: string[];
  /** Set for a custom endpoint the user may deploy. */
  onAction?: (action: EndpointGatewayAction, gatewayId: string, gatewayName: string) => void;
  isPending?: boolean;
  refusal?: ReactNode;
}

/**
 * Where clients call the endpoint, per environment and gateway, with deploy and undeploy for a
 * custom one.
 */
export function BaseUrlsCard({
  config,
  gateways,
  reserved,
  current = [],
  onAction,
  isPending = false,
  refusal,
}: BaseUrlsCardProps) {
  const urls = config?.baseUrls ?? [];
  const views = placementViews(placementOf(config));
  const ids = new Set([...gateways.map((g) => g.uuid), ...urls.map((u) => u.gatewayId)]);
  const rows = [...ids].map((id) => {
    const gateway = gateways.find((g) => g.uuid === id);
    const url = urls.find((u) => u.gatewayId === id);
    return {
      id,
      gateway,
      name: gatewayLabel(gateway, url?.gatewayName ?? id),
      hosting: hostingLabel(gateway),
      url: url?.url,
      view: views.find((v) => v.gatewayId === id),
    };
  });

  const groups = groupByEnvironment(rows, (r) => r.gateway);
  // A custom endpoint is on one gateway per environment, fixed until it is undeployed there.
  const held = reserved
    ? new Map<string, string>()
    : environmentHolders(
        groups,
        (r) => current.includes(r.id),
        (r) => r.id,
        (r) => r.name,
      );

  return (
    <SectionCard
      title="Base URLs"
      description="Where clients call this endpoint, on each AI gateway."
    >
      {refusal}
      {rows.length === 0 ? (
        <Typography variant="body2" color="text.secondary">
          No AI gateway is connected yet.
        </Typography>
      ) : (
        <EnvironmentTables
          groups={groups}
          rowKey={(r) => r.id}
          head={
            <>
              <ListingTable.Cell>Gateway</ListingTable.Cell>
              <ListingTable.Cell>Hosting</ListingTable.Cell>
              <ListingTable.Cell>Status</ListingTable.Cell>
              <ListingTable.Cell>Base URL</ListingTable.Cell>
              {onAction && <ListingTable.Cell align="right">Actions</ListingTable.Cell>}
            </>
          }
          renderRow={({ id, name, hosting, url, view }) => {
            // The default endpoint is in effect only where the gateway has reported it; a base
            // URL alone is where it will be served.
            const placed = reserved
              ? Boolean(view?.serving)
              : Boolean(view && (view.serving || view.inFlight || view.failed));
            const label = reserved
              ? placed
                ? "Deployed"
                : "Not deployed"
              : (view?.label ?? "Not deployed");
            const color = reserved ? (placed ? "success" : "warning") : (view?.color ?? "default");
            const heldBy = placed ? undefined : held.get(id);
            return (
              <ListingTable.Row key={id}>
                <ListingTable.Cell>{name}</ListingTable.Cell>
                <ListingTable.Cell>{hosting}</ListingTable.Cell>
                <ListingTable.Cell>
                  <Stack spacing={0.5} alignItems="flex-start">
                    <StatusChip label={label} color={color} />
                    {view?.failed && <ReasonBox code={view.code} detail={view.detail} />}
                  </Stack>
                </ListingTable.Cell>
                <ListingTable.Cell>
                  {url && (reserved || placed) ? (
                    <Typography variant="body2" component="code" sx={{ overflowWrap: "anywhere" }}>
                      {url}
                    </Typography>
                  ) : (
                    <Typography variant="body2" color="text.secondary">
                      {heldBy ? heldSentence(heldBy) : "Not deployed"}
                    </Typography>
                  )}
                </ListingTable.Cell>
                {onAction && (
                  <ListingTable.Cell align="right">
                    {view?.status !== "UNDEPLOYING" && !heldBy && (
                      <Button
                        size="small"
                        variant="outlined"
                        color={placed && !view?.failed ? "error" : "primary"}
                        disabled={isPending}
                        onClick={() =>
                          onAction(placed && !view?.failed ? "undeploy" : "deploy", id, name)
                        }
                        sx={{ whiteSpace: "nowrap" }}
                      >
                        {placed && !view?.failed
                          ? "Undeploy"
                          : view?.failed
                            ? "Deploy again"
                            : "Deploy"}
                      </Button>
                    )}
                  </ListingTable.Cell>
                )}
              </ListingTable.Row>
            );
          }}
        />
      )}
    </SectionCard>
  );
}
