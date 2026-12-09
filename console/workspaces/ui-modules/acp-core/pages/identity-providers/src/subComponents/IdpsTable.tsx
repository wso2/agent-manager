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

import { type ReactNode, useMemo, useState } from "react";
import { Box, Button, Chip, Stack, Tooltip } from "@wso2/oxygen-ui";
import { KeyRound, Search, Trash } from "@wso2/oxygen-ui-icons-react";
import { generatePath, useNavigate, useParams } from "react-router-dom";
import {
  extractServerErrorMessage,
  useListIdps,
  useGetSettings,
} from "@agent-management-platform/api-client";
import {
  formatRelativeTime,
  isListEmpty,
  ResourceListShell,
} from "@agent-management-platform/shared-component";
import { useIdpFeatures } from "@agent-management-platform/feature-management";
import {
  RESOURCE_ROW_ACTIONS,
  RESOURCE_ROW_ACTIONS_SX,
  RESOURCE_ROW_TIME,
  ResourceTable,
} from "@agent-management-platform/views";
import { absoluteRouteMap, IDP_TYPE_PROVISION } from "@agent-management-platform/types";
import { providerLabel } from "../form/idpForm";
import { useConfirmDeleteIdp } from "../hooks/useConfirmDeleteIdp";

const viewPath = absoluteRouteMap.children.org.children.idps.children.view.path;

interface IdpsTableProps {
  /** The create button for the empty state; the page header has it otherwise. */
  addAction?: ReactNode;
}

export function IdpsTable({ addAction }: IdpsTableProps) {
  const { orgId = "" } = useParams<{ orgId: string }>();
  const navigate = useNavigate();
  const { canDelete } = useIdpFeatures();
  const confirmDelete = useConfirmDeleteIdp(orgId);
  const [search, setSearch] = useState("");

  const { data, isLoading, error } = useListIdps({ orgName: orgId });
  // Only labels the Type column; without it the column shows the provider's name.
  const providers = useGetSettings({ silent: true }).data?.identityProviderConfiguration;

  const idps = useMemo(() => data?.list ?? [], [data]);
  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return idps;
    return idps.filter((idp) =>
      [
        idp.displayName,
        idp.tokenEndpoint,
        providerLabel(idp.type, providers),
      ]
        .join(" ")
        .toLowerCase()
        .includes(q),
    );
  }, [idps, search, providers]);

  return (
    <ResourceListShell
      resourceName="identity-providers"
      contentSpacing={1}
      searchValue={search}
      onSearchChange={setSearch}
      searchPlaceholder="Search identity providers"
      searchDisabled={isLoading}
      error={
        error
          ? new Error(
              `Failed to load identity providers. ${
                extractServerErrorMessage(error) ?? "Please try again."
              }`,
            )
          : undefined
      }
      isLoading={isLoading}
      isEmpty={isListEmpty({ isLoading, count: idps.length, isFiltered: !!search.trim() })}
      isSearchEmpty={filtered.length === 0}
      emptyState={{
        illustration: <KeyRound size={64} />,
        title: "No identity providers yet",
        description: "Add one to get started.",
        action: addAction,
      }}
      searchEmptyState={{
        illustration: <Search size={64} />,
        title: "No identity providers match your search",
        description: "Try a different keyword or clear the search filter.",
      }}
    >
      <ResourceTable>
        <ResourceTable.Head>
          <ResourceTable.Row variant="table">
            <ResourceTable.Cell>Name</ResourceTable.Cell>
            <ResourceTable.Cell width="200px">Type</ResourceTable.Cell>
            <ResourceTable.Cell width="160px" align="right">
              Last Updated
            </ResourceTable.Cell>
          </ResourceTable.Row>
        </ResourceTable.Head>
        <ResourceTable.Body>
          {filtered.map((idp) => (
            <ResourceTable.Row
              key={idp.id}
              hover
              clickable
              sx={canDelete ? RESOURCE_ROW_ACTIONS_SX : undefined}
              onClick={() =>
                navigate(generatePath(viewPath, { orgId, idpId: idp.id }))
              }
            >
              <ResourceTable.Cell>
                <ResourceTable.Name name={idp.displayName} />
              </ResourceTable.Cell>
              {/* One column, as the API Portal has it: the type an identity provider registers
                  applications with, or Provision when they are created in the identity server. */}
              <ResourceTable.Cell>
                <Tooltip
                  title={
                    idp.type !== IDP_TYPE_PROVISION
                      ? "The platform registers OAuth applications here over Dynamic Client Registration."
                      : "The platform registers nothing here: applications are created at the identity " +
                        "server and imported by client id. Fixed at creation — add a new identity " +
                        "provider to register keys from the platform."
                  }
                >
                  <Chip
                    label={providerLabel(idp.type, providers)}
                    size="small"
                    variant="outlined"
                  />
                </Tooltip>
              </ResourceTable.Cell>
              <ResourceTable.Cell align="right">
                <Stack direction="row" alignItems="center" justifyContent="flex-end">
                  {idp.updatedAt && (
                    <ResourceTable.Time className={RESOURCE_ROW_TIME}>
                      {formatRelativeTime(idp.updatedAt)}
                    </ResourceTable.Time>
                  )}
                  {/* In the tab order even while hidden: tabbing to it reveals it. */}
                  {canDelete && (
                    <Box className={RESOURCE_ROW_ACTIONS}>
                      <Button
                        variant="outlined"
                        color="error"
                        size="small"
                        startIcon={<Trash size={14} />}
                        aria-label={`Delete ${idp.displayName}`}
                        onClick={(event) => {
                          event.stopPropagation();
                          confirmDelete(idp);
                        }}
                      >
                        Delete
                      </Button>
                    </Box>
                  )}
                </Stack>
              </ResourceTable.Cell>
            </ResourceTable.Row>
          ))}
        </ResourceTable.Body>
      </ResourceTable>
    </ResourceListShell>
  );
}
