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

import { Fragment, type ReactNode } from "react";
import { ListingTable, Stack, Typography } from "@wso2/oxygen-ui";
import type { EnvironmentGroup } from "../utils/deploymentStatus";

export interface EnvironmentTablesProps<T> {
  groups: EnvironmentGroup<T>[];
  /** The header cells, the same for every environment's table. */
  head: ReactNode;
  rowKey: (row: T) => string;
  renderRow: (row: T) => ReactNode;
}

/** One gateways table per environment, under "Environment: <name>". */
export function EnvironmentTables<T>({
  groups,
  head,
  rowKey,
  renderRow,
}: EnvironmentTablesProps<T>) {
  return (
    <Stack spacing={2.5}>
      {groups.map((group) => {
        // Gateways with no environment are titled by that fact alone.
        const title = group.id ? `Environment: ${group.label}` : group.label;
        return (
          <Stack key={group.id || "none"} spacing={1} component="section" aria-label={title}>
            <Typography variant="subtitle2" component="h3">
              {title}
            </Typography>
            <ListingTable.Container>
              <ListingTable>
                <ListingTable.Head>
                  <ListingTable.Row>{head}</ListingTable.Row>
                </ListingTable.Head>
                <ListingTable.Body>
                  {group.rows.map((row) => (
                    <Fragment key={rowKey(row)}>{renderRow(row)}</Fragment>
                  ))}
                </ListingTable.Body>
              </ListingTable>
            </ListingTable.Container>
          </Stack>
        );
      })}
    </Stack>
  );
}
