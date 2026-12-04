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

import { Alert, Link, ListingTable, Skeleton, Stack, Typography } from "@wso2/oxygen-ui";
import { Link as RouterLink } from "react-router-dom";
import type { ModelDocument } from "@agent-management-platform/types";
import { placementViews } from "../../utils/deploymentStatus";
import { routingLabel } from "../../utils/routing";
import { modelPath } from "../../utils/paths";
import { ReasonBox, StatusChip } from "../../subComponents/PlacementStatus";
import { SectionCard } from "../../subComponents/SectionCard";

export interface EndpointModelsCardProps {
  orgId: string;
  endpointName: string;
  models: ModelDocument[];
  isLoading: boolean;
  isError: boolean;
}

/** Models that name the endpoint; one the gateway left unserved here shows a warning and why. */
export function EndpointModelsCard({
  orgId,
  endpointName,
  models,
  isLoading,
  isError,
}: EndpointModelsCardProps) {
  return (
    <SectionCard
      title="Models on this endpoint"
      description="Models that name this endpoint."
    >
      {isLoading ? (
        <Skeleton variant="rounded" height={80} />
      ) : isError ? (
        <Alert severity="error">The models on this endpoint could not be loaded.</Alert>
      ) : models.length === 0 ? (
        <Typography variant="body2" color="text.secondary">
          No model names this endpoint yet.
        </Typography>
      ) : (
        <ListingTable.Container>
          <ListingTable>
            <ListingTable.Head>
              <ListingTable.Row>
                <ListingTable.Cell>Model</ListingTable.Cell>
                <ListingTable.Cell>Routing</ListingTable.Cell>
                <ListingTable.Cell>Deployment</ListingTable.Cell>
              </ListingTable.Row>
            </ListingTable.Head>
            <ListingTable.Body>
              {models.map((m) => {
                const views = placementViews(m.status);
                return (
                  <ListingTable.Row key={m.metadata.name}>
                    <ListingTable.Cell>
                      <Stack alignItems="flex-start">
                        <Link component={RouterLink} to={modelPath(orgId, m.metadata.name)}>
                          {m.spec.displayName}
                        </Link>
                        <Typography variant="caption" color="text.secondary" component="code">
                          {m.metadata.name}
                        </Typography>
                      </Stack>
                    </ListingTable.Cell>
                    <ListingTable.Cell>{routingLabel(m.spec)}</ListingTable.Cell>
                    <ListingTable.Cell sx={{ maxWidth: 420 }}>
                      {views.length === 0 ? (
                        <StatusChip label="Not deployed" color="default" />
                      ) : (
                        <Stack spacing={0.75}>
                          {views.map((v) => {
                            const here = v.notServed.find((n) => n.endpoint === endpointName);
                            return (
                              <Stack key={v.gatewayId} spacing={0.5} alignItems="flex-start">
                                <StatusChip
                                  label={
                                    here
                                      ? `${v.gatewayName} · Deployed · not served here`
                                      : v.serving
                                        ? `${v.gatewayName} · Deployed`
                                        : `${v.gatewayName} · ${v.label}`
                                  }
                                  color={here ? "warning" : v.serving ? "success" : v.color}
                                />
                                {here && (
                                  <ReasonBox
                                    sentence="Deployed, but the gateway can't serve it on this endpoint:"
                                    detail={here.why}
                                  />
                                )}
                              </Stack>
                            );
                          })}
                        </Stack>
                      )}
                    </ListingTable.Cell>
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
