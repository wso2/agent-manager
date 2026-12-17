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

import { useEffect, useMemo, useState, type ReactNode } from "react";
import {
  Box,
  Button,
  CircularProgress,
  IconButton,
  SearchBar,
  Stack,
  TablePagination,
  Tooltip,
} from "@wso2/oxygen-ui";
import { Cpu, Trash, Unlink } from "@wso2/oxygen-ui-icons-react";
import { Link as RouterLink, useLocation, useNavigate } from "react-router-dom";
import {
  MODEL_DIALOG_REFUSAL_CODES,
  useDeleteModel,
  useDetachModel,
  type useListAllModels,
} from "@agent-management-platform/api-client";
import {
  addProviderPath,
  formatRelativeTime,
  importDeleteBlocked,
  ManagedBadge,
  managedReason,
  modelPath,
  NameListCell,
  type Refusal,
  RefusalAlert,
  refusalFromError,
  ResourceListShell,
  useConfirmationDialog,
  useModelsAccess,
} from "@agent-management-platform/shared-component";
import {
  RESOURCE_ROW_ACTIONS,
  RESOURCE_ROW_ACTIONS_SX,
  RESOURCE_ROW_TIME,
  ResourceTable,
  returnToState,
} from "@agent-management-platform/views";
import { RESERVED_MODEL_ENDPOINT, type ModelDocument } from "@agent-management-platform/types";

export interface ModelsTabProps {
  orgId: string;
  query: ReturnType<typeof useListAllModels>;
  /** The Add model button; absent without write access. */
  createAction?: ReactNode;
}

const matches = (model: ModelDocument, term: string) =>
  [model.spec.displayName, model.spec.modelName, model.metadata.name]
    .join(" ")
    .toLowerCase()
    .includes(term);

export function ModelsTab({ orgId, query, createAction }: ModelsTabProps) {
  const navigate = useNavigate();
  const location = useLocation();
  const { canWrite } = useModelsAccess();
  const { addConfirmation } = useConfirmationDialog();
  const { mutateAsync: deleteModel } = useDeleteModel({ quietCodes: MODEL_DIALOG_REFUSAL_CODES });
  const { mutate: detachModel } = useDetachModel();

  const [search, setSearch] = useState("");
  const [page, setPage] = useState(0);
  const [rowsPerPage, setRowsPerPage] = useState(5);
  const [refusal, setRefusal] = useState<{ title: string; refusal: Refusal }>();

  const models = useMemo(() => query.data?.list ?? [], [query.data?.list]);
  const term = search.trim().toLowerCase();
  const visible = useMemo(
    () => (term ? models.filter((m) => matches(m, term)) : models),
    [models, term],
  );

  useEffect(() => {
    if (page !== 0 && page * rowsPerPage >= visible.length) setPage(0);
  }, [visible.length, page, rowsPerPage]);

  const paged = visible.slice(page * rowsPerPage, page * rowsPerPage + rowsPerPage);

  const confirmDelete = (model: ModelDocument) =>
    addConfirmation({
      analytics: { entity: "model", action: "delete" },
      title: `Delete ${model.spec.displayName}?`,
      description: `Deleting undeploys ${model.spec.displayName}. Apps that call it stop working.`,
      confirmButtonText: "Delete",
      confirmButtonColor: "error",
      confirmButtonIcon: <Trash size={16} />,
      onConfirm: () => {
        setRefusal(undefined);
        deleteModel({ orgName: orgId, modelId: model.metadata.name }).catch((err: unknown) => {
          const r = refusalFromError(err);
          if (r.kind !== "message") {
            setRefusal({ title: `Can't delete ${model.spec.displayName}`, refusal: r });
          }
        });
      },
    });

  // A module manages the Model until detached; then it can be changed or deleted here.
  const confirmDetach = (model: ModelDocument) =>
    addConfirmation({
      analytics: { entity: "model", action: "detach" },
      title: `Detach ${model.spec.displayName}?`,
      description:
        `${model.spec.displayName} stays, but its module stops managing it. You can then change ` +
        "or delete it here, and a later import of the same name is refused.",
      confirmButtonText: "Detach",
      confirmButtonIcon: <Unlink size={16} />,
      onConfirm: () => detachModel({ orgName: orgId, modelId: model.metadata.name }),
    });

  const toolbar = (
    <Stack direction="row" spacing={1.5} alignItems="center">
      <SearchBar
        placeholder="Search models"
        size="small"
        width="standard"
        value={search}
        onChange={(e: React.ChangeEvent<HTMLInputElement>) => {
          setSearch(e.target.value);
          setPage(0);
        }}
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
          onClose={() => setRefusal(undefined)}
        />
      )}
      <ResourceListShell
        resourceName="models"
        contentSpacing={1}
        searchValue={search}
        onSearchChange={setSearch}
        toolbar={toolbar}
        error={
          query.error
            ? new Error("Models could not be loaded. Reload the page and try again.")
            : undefined
        }
        isLoading={query.isLoading}
        loadingPlaceholder={
          <Box display="flex" justifyContent="center" alignItems="center" minHeight={240}>
            <CircularProgress aria-label="Loading models" />
          </Box>
        }
        isEmpty={!query.isLoading && models.length === 0}
        isSearchEmpty={visible.length === 0}
        emptyState={{
          illustration: <Cpu size={64} />,
          title: "No models yet",
          description:
            "A model gives your agents and apps one name to call, served by your LLM providers.",
          action: createAction ? (
            <Stack direction="row" spacing={1} justifyContent="center">
              {createAction}
              <Button
                variant="outlined"
                component={RouterLink}
                to={addProviderPath(orgId)}
                state={returnToState(location)}
              >
                Add LLM provider
              </Button>
            </Stack>
          ) : undefined,
        }}
        searchEmptyState={{
          illustration: <Cpu size={64} />,
          title: "No models match your search",
          description: "Try a different keyword or clear the search filter.",
        }}
      >
        <Stack>
          <ResourceTable>
            <ResourceTable.Head>
              <ResourceTable.Row variant="table">
                <ResourceTable.Cell width="300px">Name</ResourceTable.Cell>
                <ResourceTable.Cell>Version</ResourceTable.Cell>
                <ResourceTable.Cell>Endpoints</ResourceTable.Cell>
                <ResourceTable.Cell width="140px" align="right">
                  Created
                </ResourceTable.Cell>
              </ResourceTable.Row>
            </ResourceTable.Head>
            <ResourceTable.Body>
              {paged.map((model) => {
                const { spec, metadata } = model;
                // The core refuses to delete a Model a module manages until it is detached.
                const deleteBlocked = importDeleteBlocked(model);
                const endpoints = spec.endpoints?.length
                  ? spec.endpoints
                  : [RESERVED_MODEL_ENDPOINT];
                return (
                  <ResourceTable.Row
                    key={metadata.name}
                    hover
                    clickable
                    onClick={() => navigate(modelPath(orgId, metadata.name))}
                    sx={canWrite ? RESOURCE_ROW_ACTIONS_SX : undefined}
                  >
                    <ResourceTable.Cell>
                      <Stack direction="row" spacing={1} alignItems="center" sx={{ minWidth: 0 }}>
                        <ResourceTable.Name name={spec.displayName} />
                        <ManagedBadge managed={model.status?.managed} />
                      </Stack>
                    </ResourceTable.Cell>
                    <ResourceTable.Cell>{spec.version}</ResourceTable.Cell>
                    <ResourceTable.Cell>
                      <NameListCell names={endpoints} />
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
                          <Stack
                            direction="row"
                            spacing={1}
                            alignItems="center"
                            className={RESOURCE_ROW_ACTIONS}
                          >
                            {deleteBlocked && (
                              <Tooltip title="Detach">
                                <IconButton
                                  size="small"
                                  aria-label={`Detach ${spec.displayName}`}
                                  onClick={() => confirmDetach(model)}
                                >
                                  <Unlink size={16} />
                                </IconButton>
                              </Tooltip>
                            )}
                            <Tooltip title={managedReason(model)}>
                              <Box component="span">
                                <Button
                                  variant="outlined"
                                  color="error"
                                  size="small"
                                  startIcon={<Trash size={14} />}
                                  aria-label={`Delete ${spec.displayName}`}
                                  disabled={deleteBlocked}
                                  onClick={() => confirmDelete(model)}
                                >
                                  Delete
                                </Button>
                              </Box>
                            </Tooltip>
                          </Stack>
                        )}
                      </Stack>
                    </ResourceTable.Cell>
                  </ResourceTable.Row>
                );
              })}
            </ResourceTable.Body>
          </ResourceTable>
        </Stack>
        {/* Against the smallest page size, so the pager stays to change it back. */}
        {visible.length > 5 && (
          <TablePagination
            component="div"
            count={visible.length}
            page={page}
            rowsPerPage={rowsPerPage}
            onPageChange={(_e, next) => setPage(next)}
            onRowsPerPageChange={(e) => {
              setRowsPerPage(parseInt(e.target.value, 10));
              setPage(0);
            }}
            rowsPerPageOptions={[5, 10, 25]}
          />
        )}
      </ResourceListShell>
    </Stack>
  );
}
