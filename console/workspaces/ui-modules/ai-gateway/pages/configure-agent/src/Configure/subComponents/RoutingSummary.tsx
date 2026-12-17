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

import { Chip, Form, ListingTable, Stack, Typography } from "@wso2/oxygen-ui";
import type { LLMRoutingConfig } from "@agent-management-platform/types";
import { routingShares } from "../../utils/routing";

export interface RoutingSummaryProps {
  routing: LLMRoutingConfig;
  /** The provider's display name, by handle. */
  providerName?: (handle: string) => string | undefined;
}

/** A configuration's multi-provider routing, read-only: its strategy and each target's share. */
export function RoutingSummary({ routing, providerName }: RoutingSummaryProps) {
  const shares = routingShares(routing);
  const weighted = routing.strategy === "weighted";
  return (
    <Form.Section>
      <Stack direction="row" spacing={1} alignItems="center">
        <Form.Subheader>Multi-provider routing</Form.Subheader>
        <Chip size="small" variant="outlined" label={weighted ? "Weighted" : "Round robin"} />
      </Stack>
      <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>
        The gateway spreads this agent&apos;s chat completions across these models
        {routing.suspendDuration === 0
          ? "."
          : `, and skips one that fails for ${routing.suspendDuration ?? 30} seconds.`}
      </Typography>
      <ListingTable.Container>
        <ListingTable density="compact">
          <ListingTable.Head>
            <ListingTable.Row>
              <ListingTable.Cell>Provider</ListingTable.Cell>
              <ListingTable.Cell>Model</ListingTable.Cell>
              {weighted && <ListingTable.Cell>Weight</ListingTable.Cell>}
              <ListingTable.Cell>Share</ListingTable.Cell>
            </ListingTable.Row>
          </ListingTable.Head>
          <ListingTable.Body>
            {routing.targets.map((t, i) => (
              <ListingTable.Row key={`${t.providerName}/${t.model}`}>
                <ListingTable.Cell>
                  {providerName?.(t.providerName) ?? t.providerName}
                </ListingTable.Cell>
                <ListingTable.Cell>{t.model}</ListingTable.Cell>
                {weighted && <ListingTable.Cell>{t.weight ?? 1}</ListingTable.Cell>}
                <ListingTable.Cell>{shares[i]}%</ListingTable.Cell>
              </ListingTable.Row>
            ))}
          </ListingTable.Body>
        </ListingTable>
      </ListingTable.Container>
    </Form.Section>
  );
}
