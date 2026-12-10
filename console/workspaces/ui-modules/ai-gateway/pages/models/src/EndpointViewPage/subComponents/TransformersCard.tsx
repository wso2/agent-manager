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

import { ListingTable, Typography } from "@wso2/oxygen-ui";
import type { ModelEndpointTransformer } from "@agent-management-platform/types";
import { SectionCard } from "../../subComponents/SectionCard";
import { CodeCell } from "../../subComponents/ListCells";

export interface TransformersCardProps {
  transformers: ModelEndpointTransformer[] | undefined;
}

/** What a request is converted to for each provider the endpoint reaches. */
export function TransformersCard({ transformers = [] }: TransformersCardProps) {
  return (
    <SectionCard
      title="Transformers"
      description="Requests reach providers of these kinds converted to their API. OpenAI-compatible providers need none."
    >
      {transformers.length === 0 ? (
        <Typography variant="body2" color="text.secondary">
          No transformers: only OpenAI-compatible providers are reachable from this endpoint.
        </Typography>
      ) : (
        <ListingTable.Container>
          <ListingTable>
            <ListingTable.Head>
              <ListingTable.Row>
                <ListingTable.Cell>Applies to</ListingTable.Cell>
                <ListingTable.Cell>Transformer</ListingTable.Cell>
                <ListingTable.Cell>Version</ListingTable.Cell>
              </ListingTable.Row>
            </ListingTable.Head>
            <ListingTable.Body>
              {transformers.map((t) => {
                const target = t.provider
                  ? `Provider ${t.provider}`
                  : t.template
                    ? `${t.template} providers`
                    : "Every provider";
                return (
                  <ListingTable.Row key={`${t.provider ?? t.template ?? "*"}:${t.type}`}>
                    <ListingTable.Cell>{target}</ListingTable.Cell>
                    <ListingTable.Cell>
                      <CodeCell value={t.type} />
                    </ListingTable.Cell>
                    <ListingTable.Cell>{t.version ?? "—"}</ListingTable.Cell>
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
