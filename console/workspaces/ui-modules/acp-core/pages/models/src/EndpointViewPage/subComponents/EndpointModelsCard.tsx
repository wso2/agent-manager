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

import {
  Alert,
  Box,
  CircularProgress,
  Link,
  ListingTable,
  Typography,
} from "@wso2/oxygen-ui";
import { Link as RouterLink } from "react-router-dom";
import type { ModelDocument } from "@agent-management-platform/types";
import { modelPath, routingLabel, ViewSectionCard } from "@agent-management-platform/shared-component";

export interface EndpointModelsCardProps {
  orgId: string;
  models: ModelDocument[];
  isLoading: boolean;
  isError: boolean;
}

/** The Models that name the endpoint. */
export function EndpointModelsCard({ orgId, models, isLoading, isError }: EndpointModelsCardProps) {
  return (
    <ViewSectionCard title="Models on this endpoint">
      {isLoading ? (
        <Box
          sx={{ minHeight: 80, display: "flex", alignItems: "center", justifyContent: "center" }}
        >
          <CircularProgress size={28} aria-label="Loading models on this endpoint" />
        </Box>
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
                <ListingTable.Cell>Model name</ListingTable.Cell>
                <ListingTable.Cell>Routing</ListingTable.Cell>
              </ListingTable.Row>
            </ListingTable.Head>
            <ListingTable.Body>
              {models.map((m) => (
                <ListingTable.Row key={m.metadata.name}>
                  <ListingTable.Cell>
                    <Link component={RouterLink} to={modelPath(orgId, m.metadata.name)}>
                      {m.spec.displayName}
                    </Link>
                  </ListingTable.Cell>
                  <ListingTable.Cell>
                    <Typography variant="body2" component="code">
                      {m.spec.modelName}
                    </Typography>
                  </ListingTable.Cell>
                  <ListingTable.Cell>{routingLabel(m.spec)}</ListingTable.Cell>
                </ListingTable.Row>
              ))}
            </ListingTable.Body>
          </ListingTable>
        </ListingTable.Container>
      )}
    </ViewSectionCard>
  );
}
