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

import { useMemo } from "react";
import { Box, Chip, CircularProgress, Link, Stack, Typography } from "@wso2/oxygen-ui";
import { Network } from "@wso2/oxygen-ui-icons-react";
import { Link as RouterLink, useNavigate } from "react-router-dom";
import {
  clientFormat,
  CodeCell,
  endpointPath,
  isReservedEndpoint,
  ManagedBadge,
  ResourceListShell,
  useEndpoints,
} from "@agent-management-platform/shared-component";
import { ResourceTable } from "@agent-management-platform/views";

export interface EndpointsTabProps {
  orgId: string;
}

/**
 * The model endpoints, all created on AI gateways and reported to AMP: the default one each
 * gateway provisions, first, then any an operator created on a gateway. None can be added,
 * edited or deleted here.
 */
export function EndpointsTab({ orgId }: EndpointsTabProps) {
  const navigate = useNavigate();
  const { endpoints: all, isLoading, error } = useEndpoints(orgId);
  // The default endpoint first, the rest as listed.
  const endpoints = useMemo(
    () => [...all.filter(isReservedEndpoint), ...all.filter((e) => !isReservedEndpoint(e))],
    [all],
  );

  return (
    <ResourceListShell
      resourceName="model-endpoints"
      contentSpacing={1}
      // Few rows: nothing to search. The toolbar says where endpoints come from instead.
      searchValue=""
      onSearchChange={() => undefined}
      toolbar={
        <Typography variant="body2" color="text.secondary">
          Each AI gateway provisions the default endpoint and reports it, and any endpoint created
          on it, to Control Plane. These are read-only on control plane and you can modify them on
          the gateway.
        </Typography>
      }
      error={
        error
          ? new Error("Endpoints could not be loaded. Reload the page and try again.")
          : undefined
      }
      isLoading={isLoading}
      loadingPlaceholder={
        <Box display="flex" justifyContent="center" alignItems="center" minHeight={240}>
          <CircularProgress aria-label="Loading model endpoints" />
        </Box>
      }
      isEmpty={!isLoading && endpoints.length === 0}
      emptyState={{
        illustration: <Network size={64} />,
        title: "No endpoints",
        description:
          "Endpoints created on an AI gateway appear here once the gateway reports them.",
      }}
    >
      <ResourceTable>
        <ResourceTable.Head>
          <ResourceTable.Row variant="table">
            <ResourceTable.Cell width="280px">Name</ResourceTable.Cell>
            <ResourceTable.Cell>Version</ResourceTable.Cell>
            <ResourceTable.Cell>Base path</ResourceTable.Cell>
            <ResourceTable.Cell>Client format</ResourceTable.Cell>
            <ResourceTable.Cell>Models</ResourceTable.Cell>
          </ResourceTable.Row>
        </ResourceTable.Head>
        <ResourceTable.Body>
          {endpoints.map((endpoint) => {
            const { spec, metadata } = endpoint;
            const reserved = isReservedEndpoint(endpoint);
            return (
              <ResourceTable.Row
                key={metadata.name}
                hover
                clickable
                onClick={() => navigate(endpointPath(orgId, metadata.name))}
              >
                <ResourceTable.Cell>
                  <Stack direction="row" spacing={1} alignItems="center" sx={{ minWidth: 0 }}>
                    {/* A link, so keyboard users can open the endpoint; the row click stays. */}
                    <Link
                      component={RouterLink}
                      to={endpointPath(orgId, metadata.name)}
                      underline="none"
                      color="inherit"
                      onClick={(e: React.MouseEvent) => e.stopPropagation()}
                      sx={{ minWidth: 0 }}
                    >
                      <ResourceTable.Name name={spec.displayName} />
                    </Link>
                    {reserved && (
                      <Chip label="Default" size="small" variant="outlined" color="info" />
                    )}
                    <ManagedBadge managed={endpoint.status?.managed} />
                  </Stack>
                </ResourceTable.Cell>
                <ResourceTable.Cell>{spec.version}</ResourceTable.Cell>
                <ResourceTable.Cell>
                  <CodeCell value={spec.context} />
                </ResourceTable.Cell>
                <ResourceTable.Cell>{clientFormat(spec.inboundFormat).label}</ResourceTable.Cell>
                <ResourceTable.Cell>{endpoint.status?.modelCount ?? 0}</ResourceTable.Cell>
              </ResourceTable.Row>
            );
          })}
        </ResourceTable.Body>
      </ResourceTable>
    </ResourceListShell>
  );
}
