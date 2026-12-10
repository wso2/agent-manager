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
import { Chip, Stack, Tooltip, Typography } from "@wso2/oxygen-ui";
import { Network } from "@wso2/oxygen-ui-icons-react";
import { useNavigate } from "react-router-dom";
import { ResourceListShell } from "@agent-management-platform/shared-component";
import { ResourceTable } from "@agent-management-platform/views";
import type { ModelEndpointDocument } from "@agent-management-platform/types";
import { isReservedEndpoint, useEndpoints } from "../../hooks/useModelsData";
import { clientFormat } from "../../utils/endpointForm";
import { defaultEndpointGateways } from "../../utils/deploymentStatus";
import { endpointPath } from "../../utils/paths";
import { CodeCell, DeploymentStatusCell } from "../../subComponents/ListCells";

export interface EndpointsTabProps {
  orgId: string;
}

/** "API key" or "None": how callers of the endpoint authenticate. */
export function securityLabel(endpoint: ModelEndpointDocument): string {
  return endpoint.spec.security?.enabled === false ? "None" : "API key";
}

/** Deployed where a gateway has provisioned it; otherwise not in effect anywhere yet. */
export function DefaultEndpointStatus({ endpoint }: { endpoint: ModelEndpointDocument }) {
  const gateways = defaultEndpointGateways(endpoint);
  return gateways.length ? (
    <Tooltip title={`Provisioned by ${gateways.join(", ")}.`} placement="top">
      <Chip size="small" variant="outlined" color="success" label="Deployed" />
    </Tooltip>
  ) : (
    <Tooltip
      title="No AI gateway has provisioned it yet, so it isn't in effect anywhere."
      placement="top"
    >
      <Chip size="small" variant="outlined" color="warning" label="Not deployed" />
    </Tooltip>
  );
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
          ? new Error(
              "Endpoints could not be loaded. Reload the page; if it keeps failing, check " +
                "that the AI Gateway module is enabled.",
            )
          : undefined
      }
      isLoading={isLoading}
      isEmpty={!isLoading && endpoints.length === 0}
      emptyState={{
        illustration: <Network size={64} />,
        title: "No endpoints",
        description: "The default openai endpoint appears once a gateway reports it.",
      }}
    >
      <ResourceTable>
        <ResourceTable.Head>
          <ResourceTable.Row variant="table">
            <ResourceTable.Cell width="280px">Name</ResourceTable.Cell>
            <ResourceTable.Cell>Version</ResourceTable.Cell>
            <ResourceTable.Cell>Base path</ResourceTable.Cell>
            <ResourceTable.Cell>Client format</ResourceTable.Cell>
            <ResourceTable.Cell>Security</ResourceTable.Cell>
            <ResourceTable.Cell>Models</ResourceTable.Cell>
            <ResourceTable.Cell>Status</ResourceTable.Cell>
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
                    <ResourceTable.Name name={spec.displayName} />
                    {reserved && (
                      <Chip label="Default" size="small" variant="outlined" color="info" />
                    )}
                  </Stack>
                </ResourceTable.Cell>
                <ResourceTable.Cell>{spec.version}</ResourceTable.Cell>
                <ResourceTable.Cell>
                  <CodeCell value={spec.context} />
                </ResourceTable.Cell>
                <ResourceTable.Cell>{clientFormat(spec.inboundFormat).label}</ResourceTable.Cell>
                <ResourceTable.Cell>
                  <Chip size="small" variant="outlined" label={securityLabel(endpoint)} />
                </ResourceTable.Cell>
                <ResourceTable.Cell>{endpoint.status?.modelCount ?? 0}</ResourceTable.Cell>
                <ResourceTable.Cell>
                  {reserved ? (
                    <DefaultEndpointStatus endpoint={endpoint} />
                  ) : (
                    <DeploymentStatusCell status={endpoint.status} />
                  )}
                </ResourceTable.Cell>
              </ResourceTable.Row>
            );
          })}
        </ResourceTable.Body>
      </ResourceTable>
    </ResourceListShell>
  );
}
