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
  ListingTable,
  Chip,
  Stack,
  Typography,
  IconButton,
  TablePagination,
  Tooltip,
  Skeleton,
  Alert,
} from "@wso2/oxygen-ui";
import {
  Trash,
  Monitor,
  AlertTriangle,
  Edit,
  Copy,
} from "@wso2/oxygen-ui-icons-react";
import {
  formatRelativeTime,
  useConfirmationDialog,
} from "@agent-management-platform/shared-component";
import { generatePath, useNavigate, useParams } from "react-router-dom";
import {
  absoluteRouteMap,
  MonitorStatus,
  type MonitorLatestRun,
  type MonitorResponse,
} from "@agent-management-platform/types";
import {
  useDeleteMonitor,
  useListMonitors,
} from "@agent-management-platform/api-client";
import { useFeatureAccess, useResourceAccess } from "@agent-management-platform/feature-management";
import { MonitorStartStopButton } from "./MonitorStartStopButton";
import { formatNextRun } from "../utils/monitorFormUtils";

const getStatusColor = (status: MonitorStatus) => {
  switch (status) {
    case "Active":
      return "success";
    case "Suspended":
      return "default";
    default:
      return "error";
  }
};

/** The last ended run, as Agent Manager holds it, so no row asks observability-controller. */
function LastRun({ run, nextRunTime }: { run?: MonitorLatestRun; nextRunTime?: string }) {
  if (!run) {
    return (
      <Typography variant="caption" color="text.secondary">
        No runs yet
      </Typography>
    );
  }
  const failed = run.status === "failed";
  return (
    <Stack spacing={0.5}>
      <Tooltip title={failed ? (run.errorMessage ?? "") : ""}>
        <Stack direction="row" spacing={1} alignItems="center">
          <Chip
            size="small"
            variant="outlined"
            label={failed ? "Failed" : "Completed"}
            color={failed ? "error" : "success"}
          />
          <Typography variant="caption" color="text.secondary">
            {formatRelativeTime(run.completedAt)}
          </Typography>
        </Stack>
      </Tooltip>
      {nextRunTime && (
        <Typography variant="caption" color="text.secondary">
          Next run {formatNextRun(nextRunTime)}
        </Typography>
      )}
    </Stack>
  );
}

interface MonitorTableProps {
  /** CTA shown in the empty state; the page owns how a monitor gets created. */
  createAction?: ReactNode;
}

export function MonitorTable({ createAction }: MonitorTableProps) {
  const navigate = useNavigate();
  const [searchValue, setSearchValue] = useState("");
  const [page, setPage] = useState(0);
  const [rowsPerPage, setRowsPerPage] = useState(5);
  const { addConfirmation } = useConfirmationDialog();
  const { canWrite } = useResourceAccess("monitor");
  // Start/stop needs monitor:execute on the server, not an update scope.
  const canExecute = useFeatureAccess("monitor_execute");

  const { agentId, orgId, projectId, envId } = useParams<{
    orgId: string;
    projectId: string;
    agentId: string;
    envId: string;
  }>();
  const {
    data: monitorsList,
    isLoading,
    error,
  } = useListMonitors(
    {
      orgName: orgId,
      projName: projectId,
      agentName: agentId,
    },
  );

  const { mutate: deleteMonitor } = useDeleteMonitor();

  const monitors = useMemo(() => {
    return (monitorsList?.monitors ?? []).map((monitor: MonitorResponse) => ({
      id: monitor.id,
      displayName: monitor.displayName,
      name: monitor.name,
      dataSource: monitor.type === "future" ? "Continuous" : "Historical",
      evaluators:
        monitor.evaluators
          ?.map((evaluator) => evaluator.displayName ?? evaluator.identifier)
          .filter((name): name is string => Boolean(name)) ?? [],
      type: monitor.type,
      status: monitor.status ?? "Unknown",
      latestRun: monitor.latestRun,
      nextRunTime: monitor.nextRunTime,
    }));
  }, [monitorsList?.monitors]);
  const filteredMonitors = useMemo(() => {
    const term = searchValue.trim().toLowerCase();
    if (!term) {
      return monitors;
    }
    return monitors.filter((monitor) => {
      const haystack = [
        monitor.displayName,
        monitor.name,
        monitor.dataSource,
        ...monitor.evaluators,
        monitor.status,
      ]
        .join(" ")
        .toLowerCase();
      return haystack.includes(term);
    });
  }, [monitors, searchValue]);

  useEffect(() => {
    if (page !== 0 && page * rowsPerPage >= filteredMonitors.length) {
      setPage(0);
    }
  }, [filteredMonitors.length, page, rowsPerPage]);

  const toolbar = (
    <ListingTable.Toolbar
      showSearch
      searchValue={searchValue}
      onSearchChange={setSearchValue}
      searchPlaceholder="Search monitors"
    />
  );

  if (error) {
    return (
      <ListingTable.Container>
        {toolbar}
        <Alert
          severity="error"
          icon={<AlertTriangle size={18} />}
          sx={{ alignSelf: "stretch" }}
        >
          {error instanceof Error
            ? error.message
            : "Failed to load monitors. Please try again."}
        </Alert>
      </ListingTable.Container>
    );
  }

  if (isLoading) {
    return (
      <ListingTable.Container>
        {toolbar}
        <Stack spacing={1} m={2}>
          <Skeleton variant="rounded" height={60} />
          <Skeleton variant="rounded" height={60} />
          <Skeleton variant="rounded" height={60} />
          <Skeleton variant="rounded" height={60} />
        </Stack>
      </ListingTable.Container>
    );
  }

  // Nothing to search when there are no monitors at all, so the toolbar goes.
  if (!monitors.length) {
    return (
      <ListingTable.Container>
        <ListingTable.EmptyState
          illustration={<Monitor size={64} />}
          title="No monitors yet"
          description="Create a monitor to start tracking your evaluations."
          action={createAction}
        />
      </ListingTable.Container>
    );
  }

  if (!filteredMonitors.length) {
    return (
      <ListingTable.Container>
        {toolbar}
        <ListingTable.EmptyState
          illustration={<Monitor size={64} />}
          title="No monitors match your search"
          description="Try adjusting your search keywords."
        />
      </ListingTable.Container>
    );
  }

  const paginatedMonitors = filteredMonitors.slice(
    page * rowsPerPage,
    page * rowsPerPage + rowsPerPage,
  );

  return (
    <ListingTable.Container>
      {toolbar}
      <ListingTable>
        <ListingTable.Head>
          <ListingTable.Row>
            <ListingTable.Cell>Name</ListingTable.Cell>
            <ListingTable.Cell align="center">Status</ListingTable.Cell>
            <ListingTable.Cell>Data Source</ListingTable.Cell>
            <ListingTable.Cell>Last Run</ListingTable.Cell>
            <ListingTable.Cell>Evaluators</ListingTable.Cell>
            {(canWrite || canExecute) && <ListingTable.Cell>Actions</ListingTable.Cell>}
          </ListingTable.Row>
        </ListingTable.Head>
        <ListingTable.Body>
          {paginatedMonitors.map((monitor) => (
            <ListingTable.Row
              key={monitor.id}
              hover
              sx={{ cursor: "pointer" }}
              onClick={() =>
                navigate(
                  generatePath(
                    absoluteRouteMap.children.org.children.projects.children
                      .agents.children.environment.children.evaluation.children
                      .monitor.children.view.path,
                    {
                      agentId,
                      orgId,
                      projectId,
                      envId,
                      monitorId: monitor.name,
                    },
                  ),
                )
              }
            >
              <ListingTable.Cell>
                <Stack spacing={0.5}>
                  <Typography variant="body2">{monitor.displayName}</Typography>
                </Stack>
              </ListingTable.Cell>
              <ListingTable.Cell align="center">
                <Chip
                  size="small"
                  label={monitor.status}
                  variant="outlined"
                  color={getStatusColor(monitor.status)}
                  sx={{ ml: 1 }}
                />
              </ListingTable.Cell>
              <ListingTable.Cell>{monitor.dataSource}</ListingTable.Cell>
              <ListingTable.Cell>
                <LastRun run={monitor.latestRun} nextRunTime={monitor.nextRunTime} />
              </ListingTable.Cell>
              <ListingTable.Cell>
                <Stack direction="row" spacing={1} flexWrap="wrap">
                  {monitor.evaluators.slice(0, 2).map((evaluator) => (
                    <Chip key={evaluator} size="small" label={evaluator} />
                  ))}
                  {monitor.evaluators.length > 2 && (
                    <Tooltip title={monitor.evaluators.join(", ")}>
                      <Typography variant="caption" color="text.secondary">
                        {`+${monitor.evaluators.length - 2} more...`}
                      </Typography>
                    </Tooltip>
                  )}
                </Stack>
              </ListingTable.Cell>
              {(canWrite || canExecute) && (
              <ListingTable.Cell onClick={(e) => e.stopPropagation()}>
                <Stack direction="row" spacing={1} alignItems="center">
                  {canExecute && (
                    <MonitorStartStopButton
                      monitorName={monitor.name}
                      monitorType={monitor.type}
                      monitorStatus={monitor.status}
                      orgId={orgId}
                      projectId={projectId}
                      agentId={agentId}
                    />
                  )}
                  {canWrite && (
                    <>
                      <IconButton
                        aria-label={`Edit monitor ${monitor.displayName}`}
                        onClick={() =>
                          navigate(
                            generatePath(
                              absoluteRouteMap.children.org.children.projects
                                .children.agents.children.environment.children
                                .evaluation.children.monitor.children.edit.path,
                              {
                                agentId,
                                orgId,
                                projectId,
                                envId,
                                monitorId: monitor.name,
                              },
                            ),
                          )
                        }
                      >
                        <Edit size={16} />
                      </IconButton>
                      <Tooltip title="Duplicate">
                        <IconButton
                          aria-label={`Duplicate monitor ${monitor.displayName}`}
                          onClick={() =>
                            navigate({
                              pathname: generatePath(
                                absoluteRouteMap.children.org.children.projects
                                  .children.agents.children.environment.children
                                  .evaluation.children.monitor.children.create.path,
                                { agentId, orgId, projectId, envId },
                              ),
                              search: `?duplicateFrom=${encodeURIComponent(monitor.name)}`,
                            })
                          }
                        >
                          <Copy size={16} />
                        </IconButton>
                      </Tooltip>
                      <Tooltip title="Delete Monitor">
                        <IconButton
                          color="error"
                          aria-label={`Delete monitor ${monitor.displayName}`}
                          onClick={() =>
                            addConfirmation({
                              analytics: { entity: "monitor", action: "delete" },
                              title: "Delete Monitor",
                              description:
                                "Are you sure you want to delete this monitor? This action cannot be undone.",
                              confirmButtonText: "Delete",
                              onConfirm: () => {
                                //delete action
                                deleteMonitor(
                                  {
                                    monitorName: monitor.name,
                                    orgName: orgId,
                                    projName: projectId,
                                    agentName: agentId,
                                  },
                                  {},
                                );
                              },
                            })
                          }
                        >
                          <Trash size={16} />
                        </IconButton>
                      </Tooltip>
                    </>
                  )}
                </Stack>
              </ListingTable.Cell>
              )}
            </ListingTable.Row>
          ))}
        </ListingTable.Body>
      </ListingTable>
      {filteredMonitors.length > 5 && (
        <TablePagination
          component="div"
          count={filteredMonitors.length}
          page={page}
          rowsPerPage={rowsPerPage}
          onPageChange={(_event, newPage) => setPage(newPage)}
          onRowsPerPageChange={(event) => {
            setRowsPerPage(parseInt(event.target.value, 10));
            setPage(0);
          }}
          rowsPerPageOptions={[5, 10, 25]}
        />
      )}
    </ListingTable.Container>
  );
}
