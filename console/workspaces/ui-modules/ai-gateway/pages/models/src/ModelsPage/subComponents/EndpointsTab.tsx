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

import { useMemo, useState, type ReactNode } from "react";
import { Box, Button, Chip, SearchBar, Stack, Tooltip } from "@wso2/oxygen-ui";
import { Network, Trash } from "@wso2/oxygen-ui-icons-react";
import { useNavigate } from "react-router-dom";
import {
  MODEL_DIALOG_REFUSAL_CODES,
  useDeleteModelEndpoint,
} from "@agent-management-platform/api-client";
import {
  formatRelativeTime,
  ResourceListShell,
  useConfirmationDialog,
} from "@agent-management-platform/shared-component";
import {
  RESOURCE_ROW_ACTIONS,
  RESOURCE_ROW_ACTIONS_SX,
  RESOURCE_ROW_TIME,
  ResourceTable,
} from "@agent-management-platform/views";
import type { ModelEndpointDocument } from "@agent-management-platform/types";
import { isReservedEndpoint, useEndpoints, useModelsAccess } from "../../hooks/useModelsData";
import { clientFormat } from "../../utils/endpointForm";
import { refusalFromError, type Refusal } from "../../utils/refusals";
import { endpointPath } from "../../utils/paths";
import { RefusalAlert } from "../../subComponents/RefusalAlert";
import { CodeCell, DeploymentStatusCell } from "../../subComponents/ListCells";

export interface EndpointsTabProps {
  orgId: string;
  /** The Add endpoint button; absent without write access. */
  createAction?: ReactNode;
}

/** "API key" or "None": how callers of the endpoint authenticate. */
export function securityLabel(endpoint: ModelEndpointDocument): string {
  return endpoint.spec.security?.enabled === false ? "None" : "API key";
}

export function EndpointsTab({ orgId, createAction }: EndpointsTabProps) {
  const navigate = useNavigate();
  const { canWrite } = useModelsAccess();
  const { addConfirmation } = useConfirmationDialog();
  const { endpoints, isLoading, error } = useEndpoints(orgId);
  const { mutateAsync: deleteEndpoint } = useDeleteModelEndpoint({
    quietCodes: MODEL_DIALOG_REFUSAL_CODES,
  });
  const [search, setSearch] = useState("");
  const [refusal, setRefusal] = useState<{ title: string; refusal: Refusal }>();

  const term = search.trim().toLowerCase();
  const visible = useMemo(
    () =>
      term
        ? endpoints.filter((e) =>
            [e.spec.displayName, e.metadata.name, e.spec.context]
              .join(" ")
              .toLowerCase()
              .includes(term),
          )
        : endpoints,
    [endpoints, term],
  );

  const confirmDelete = (endpoint: ModelEndpointDocument) =>
    addConfirmation({
      analytics: { entity: "model-endpoint", action: "delete" },
      title: `Delete ${endpoint.spec.displayName}?`,
      description:
        `Deleting removes ${endpoint.spec.displayName} from every gateway. It can't be deleted ` +
        "while a model uses it.",
      confirmButtonText: "Delete",
      confirmButtonColor: "error",
      confirmButtonIcon: <Trash size={16} />,
      onConfirm: () => {
        setRefusal(undefined);
        deleteEndpoint({ orgName: orgId, endpointId: endpoint.metadata.name }).catch(
          (err: unknown) => {
            const r = refusalFromError(err);
            if (r.kind !== "message") {
              setRefusal({ title: `Can't delete ${endpoint.spec.displayName}`, refusal: r });
            }
          },
        );
      },
    });

  const toolbar = (
    <Stack direction="row" spacing={1.5} alignItems="center">
      <SearchBar
        placeholder="Search endpoints"
        size="small"
        width="standard"
        value={search}
        onChange={(e: React.ChangeEvent<HTMLInputElement>) => setSearch(e.target.value)}
      />
      <Box flexGrow={1} />
      {createAction}
    </Stack>
  );

  return (
    <Stack spacing={2}>
      {refusal && (
        <RefusalAlert
          title={refusal.title}
          refusal={refusal.refusal}
          footer="Remove the endpoint from those models, or delete them, first."
          onClose={() => setRefusal(undefined)}
        />
      )}
      <ResourceListShell
        resourceName="model-endpoints"
        contentSpacing={1}
        searchValue={search}
        onSearchChange={setSearch}
        toolbar={toolbar}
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
        isSearchEmpty={visible.length === 0}
        emptyState={{
          illustration: <Network size={64} />,
          title: "No endpoints",
          description: "The default openai endpoint appears once a gateway is connected.",
          action: createAction,
        }}
        searchEmptyState={{
          illustration: <Network size={64} />,
          title: "No endpoints match your search",
          description: "Try a different keyword or clear the search filter.",
        }}
      >
        <Stack>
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
                <ResourceTable.Cell width="140px" align="right">
                  Created
                </ResourceTable.Cell>
              </ResourceTable.Row>
            </ResourceTable.Head>
            <ResourceTable.Body>
              {visible.map((endpoint) => {
                const { spec, metadata } = endpoint;
                const reserved = isReservedEndpoint(endpoint);
                return (
                  <ResourceTable.Row
                    key={metadata.name}
                    hover
                    clickable
                    onClick={() => navigate(endpointPath(orgId, metadata.name))}
                    sx={canWrite ? RESOURCE_ROW_ACTIONS_SX : undefined}
                  >
                    <ResourceTable.Cell>
                      <Stack direction="row" spacing={1} alignItems="center" sx={{ minWidth: 0 }}>
                        <ResourceTable.Name
                          name={spec.displayName}
                          subtitle={<Box component="code">{metadata.name}</Box>}
                        />
                        {reserved && (
                          <Chip label="Default" size="small" variant="outlined" color="info" />
                        )}
                      </Stack>
                    </ResourceTable.Cell>
                    <ResourceTable.Cell>{spec.version}</ResourceTable.Cell>
                    <ResourceTable.Cell>
                      <CodeCell value={spec.context} />
                    </ResourceTable.Cell>
                    <ResourceTable.Cell>
                      {clientFormat(spec.inboundFormat).label}
                    </ResourceTable.Cell>
                    <ResourceTable.Cell>
                      <Chip
                        size="small"
                        variant="outlined"
                        color={reserved || spec.security?.enabled !== false ? "default" : "warning"}
                        label={securityLabel(endpoint)}
                      />
                    </ResourceTable.Cell>
                    <ResourceTable.Cell>{endpoint.status?.modelCount ?? 0}</ResourceTable.Cell>
                    <ResourceTable.Cell>
                      {reserved ? (
                        <Tooltip title="Every gateway in the organization serves it." placement="top">
                          <Chip size="small" variant="outlined" color="success" label="Deployed" />
                        </Tooltip>
                      ) : (
                        <DeploymentStatusCell status={endpoint.status} />
                      )}
                    </ResourceTable.Cell>
                    <ResourceTable.Cell align="right" onClick={(e) => e.stopPropagation()}>
                      <Stack
                        direction="row"
                        alignItems="center"
                        spacing={1}
                        justifyContent="flex-end"
                      >
                        {metadata.creationTimestamp && (
                          <ResourceTable.Time className={RESOURCE_ROW_TIME}>
                            {formatRelativeTime(metadata.creationTimestamp)}
                          </ResourceTable.Time>
                        )}
                        {/* In the tab order even while hidden: tabbing to it reveals it. */}
                        {canWrite && (
                          <Box className={RESOURCE_ROW_ACTIONS}>
                            <Tooltip
                              title={reserved ? "Default endpoint can't be deleted." : ""}
                            >
                              <span>
                                <Button
                                  variant="outlined"
                                  color="error"
                                  size="small"
                                  startIcon={<Trash size={14} />}
                                  aria-label={`Delete ${spec.displayName}`}
                                  disabled={reserved}
                                  onClick={() => confirmDelete(endpoint)}
                                >
                                  Delete
                                </Button>
                              </span>
                            </Tooltip>
                          </Box>
                        )}
                      </Stack>
                    </ResourceTable.Cell>
                  </ResourceTable.Row>
                );
              })}
            </ResourceTable.Body>
          </ResourceTable>
        </Stack>
      </ResourceListShell>
    </Stack>
  );
}
