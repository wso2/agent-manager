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
import { Box, Button, Chip, CircularProgress, Stack, Tooltip } from "@wso2/oxygen-ui";
import { Fingerprint, KeyRound, Search, Trash } from "@wso2/oxygen-ui-icons-react";
import { generatePath, useNavigate, useParams } from "react-router-dom";
import {
  extractServerErrorMessage,
  useListIdentityProviders,
  useGetSettings,
} from "@agent-management-platform/api-client";
import {
  formatRelativeTime,
  isListEmpty,
  ResourceListShell,
} from "@agent-management-platform/shared-component";
import { useIdentityProviderFeatures } from "@agent-management-platform/feature-management";
import {
  RESOURCE_ROW_ACTIONS,
  RESOURCE_ROW_ACTIONS_SX,
  RESOURCE_ROW_TIME,
  ResourceTable,
} from "@agent-management-platform/views";
import { absoluteRouteMap, IDENTITY_PROVIDER_TYPE_PROVISION } from "@agent-management-platform/types";
import { typeLabel } from "../form/identityProviderForm";
import { useConfirmDeleteIdentityProvider } from "../hooks/useConfirmDeleteIdentityProvider";

const viewPath = absoluteRouteMap.children.org.children.idps.children.view.path;

interface IdentityProvidersTableProps {
  /** The create button for the empty state; the page header has it otherwise. */
  addAction?: ReactNode;
}

export function IdentityProvidersTable({ addAction }: IdentityProvidersTableProps) {
  const { orgId = "" } = useParams<{ orgId: string }>();
  const navigate = useNavigate();
  const { canDelete } = useIdentityProviderFeatures();
  const confirmDelete = useConfirmDeleteIdentityProvider(orgId);
  const [search, setSearch] = useState("");

  const { data, isLoading, error } = useListIdentityProviders({ orgName: orgId });
  // Only labels the Type column; without it the column shows the type itself.
  const types = useGetSettings({ silent: true }).data?.identityProviderConfiguration;

  const idps = useMemo(() => data?.list ?? [], [data]);
  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return idps;
    return idps.filter((idp) =>
      [
        idp.displayName,
        idp.tokenEndpoint,
        typeLabel(idp.type, types),
      ]
        .join(" ")
        .toLowerCase()
        .includes(q),
    );
  }, [idps, search, types]);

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
      loadingPlaceholder={
        <Box display="flex" justifyContent="center" alignItems="center" minHeight={240}>
          <CircularProgress aria-label="Loading identity providers" />
        </Box>
      }
      isEmpty={isListEmpty({ isLoading, count: idps.length, isFiltered: !!search.trim() })}
      isSearchEmpty={filtered.length === 0}
      emptyState={{
        illustration: <KeyRound size={64} />,
        title: "No identity providers yet",
        description:
          "An identity provider is the server that issues OAuth2 tokens to your applications. " +
          "Add one to create OAuth2 clients on it.",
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
            <ResourceTable.Cell width="280px">Type</ResourceTable.Cell>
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
                navigate(generatePath(viewPath, { orgId, identityProviderId: idp.id }))
              }
            >
              <ResourceTable.Cell>
                <ResourceTable.Name name={idp.displayName} />
              </ResourceTable.Cell>
              {/* One column, as the API Portal has it: the identity server product, or identity
                  server managed when clients are created there. */}
              <ResourceTable.Cell>
                <Stack direction="row" alignItems="center" spacing={1} sx={{ flexWrap: "nowrap" }}>
                <Tooltip
                  title={
                    idp.type !== IDENTITY_PROVIDER_TYPE_PROVISION
                      ? "The platform creates OAuth2 clients here for you."
                      : "OAuth2 clients are created in the identity server and imported here."
                  }
                >
                  <Chip
                    label={typeLabel(idp.type, types)}
                    size="small"
                    variant="outlined"
                  />
                </Tooltip>
                {idp.agentId?.enabled && (
                  <Tooltip title="Agents take their identity from tokens this identity provider issues.">
                    <Chip
                      label="AgentID"
                      size="small"
                      variant="outlined"
                      icon={<Fingerprint size={14} />}
                    />
                  </Tooltip>
                )}
                </Stack>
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
