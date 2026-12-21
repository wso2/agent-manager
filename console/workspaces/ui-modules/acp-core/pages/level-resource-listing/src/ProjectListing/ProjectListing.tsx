/**
 * Copyright (c) 2025, Choreo Labs LLC. (https://choreolabs.com).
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

import { PageLayout, returnToState } from "@agent-management-platform/views";
import { useResourceAccess } from "@agent-management-platform/feature-management";
import {
  useDeleteProject,
  useListProjectsPage,
} from "@agent-management-platform/api-client";
import { generatePath, Link, useLocation, useNavigate, useParams } from "react-router-dom";
import {
  absoluteRouteMap,
  type ProjectDocument,
} from "@agent-management-platform/types";
import {
  Box,
  Button,
  ListingCard,
  ListingTable,
  SearchBar,
  Skeleton,
  TablePagination,
} from "@wso2/oxygen-ui";
import {
  Package,
  Plus,
  Search,
  Trash2 as TrashOutline,
} from "@wso2/oxygen-ui-icons-react";
import { type MouseEvent, useCallback, useEffect, useState } from "react";
import {
  formatRelativeTime,
  isListEmpty,
  useConfirmationDialog,
} from "@agent-management-platform/shared-component";
import { useDebouncedValue } from "../useDebouncedValue";

/** Page sizes that fill whole rows of the grid at 1–4 columns. */
const ROWS_PER_PAGE_OPTIONS = [12, 24, 48];

/** Matches ListingCard's own minimum so the loading skeletons line up. */
const CARD_HEIGHT = 160;

const projectGridTemplate = {
  xs: "repeat(1, minmax(0, 1fr))",
  md: "repeat(2, minmax(0, 1fr))",
  lg: "repeat(3, minmax(0, 1fr))",
  xl: "repeat(4, minmax(0, 1fr))",
  xxl: "repeat(5, minmax(0, 1fr))",
};


function ProjectCard(props: {
  project: ProjectDocument;
  handleDeleteProject?: (project: ProjectDocument) => void;
}) {
  const { project, handleDeleteProject } = props;
  const { orgId } = useParams();
  const navigate = useNavigate();

  const projectPath = generatePath(
    absoluteRouteMap.children.org.children.projects.path,
    { orgId, projectId: project.metadata.name }
  );

  const handleDeleteClick = useCallback(
    (event: MouseEvent<HTMLButtonElement>) => {
      event.preventDefault();
      event.stopPropagation();
      handleDeleteProject?.(project);
    },
    [handleDeleteProject, project]
  );

  return (
    // `onClick` keeps navigation client-side and avoids nesting the delete button in an anchor.
    <ListingCard
      title={project.spec.displayName}
      description={project.spec.description}
      icon={<Package size={20} />}
      updatedLabel="Created"
      updatedTime={formatRelativeTime(project.metadata.creationTimestamp ?? "")}
      updatedDateTime={project.metadata.creationTimestamp ?? ""}
      onClick={() => navigate(projectPath)}
      onDelete={handleDeleteProject ? handleDeleteClick : undefined}
      deleteLabel="Delete project"
    />
  );
}

function SkeletonCard() {
  return <Skeleton variant="rounded" height={CARD_HEIGHT} />;
}

export function ProjectListing() {
  const { orgId } = useParams();
  const location = useLocation();
  const { canWrite } = useResourceAccess("project");

  const [search, setSearch] = useState("");
  const [page, setPage] = useState(0);
  const [rowsPerPage, setRowsPerPage] = useState(ROWS_PER_PAGE_OPTIONS[0]);

  // The server searches and pages the list; the search waits for typing to pause.
  const searchTerm = useDebouncedValue(search).trim();
  const searching = searchTerm !== "";
  const {
    data: projects,
    isPending: isLoadingProjects,
    isPlaceholderData,
  } = useListProjectsPage(
    { orgName: orgId },
    { limit: rowsPerPage, offset: page * rowsPerPage, search: searchTerm },
  );
  // The org's projects, or with a search the matches: what the paginator pages over.
  const total = projects?.pagination?.total ?? projects?.list?.length ?? 0;
  // Settled on the current search: a page held over from the last one says nothing yet.
  const settled = !!projects && !isPlaceholderData;

  const { addConfirmation } = useConfirmationDialog();
  const { mutate: deleteProject, isPending: isDeletingProject } = useDeleteProject();

  const handleDeleteProject = useCallback(
    (project: ProjectDocument) => {
      addConfirmation({
        analytics: { entity: "project", action: "delete" },
        title: "Delete Project?",
        description: `Are you sure you want to delete the project "${project.spec.displayName}"? This action cannot be undone.`,
        onConfirm: () => {
          deleteProject({ orgName: orgId, projName: project.metadata.name });
        },
        confirmButtonColor: "error",
        confirmButtonIcon: <TrashOutline size={16} />,
        confirmButtonText: "Delete",
      });
    },
    [addConfirmation, deleteProject, orgId]
  );

  // A new search starts from the first page.
  useEffect(() => {
    setPage(0);
  }, [searchTerm]);

  // Deleting a project can leave the current page past the end; step back to the last page.
  useEffect(() => {
    if (!settled) return;
    const lastPage = Math.max(0, Math.ceil(total / rowsPerPage) - 1);
    if (page > lastPage) setPage(lastPage);
  }, [settled, total, rowsPerPage, page]);

  const visibleProjects = projects?.list ?? [];

  const createButton = canWrite ? (
    <Button
      variant="contained"
      color="primary"
      startIcon={<Plus size={16} />}
      component={Link}
      to={generatePath(absoluteRouteMap.children.org.children.newProject.path, { orgId })}
      state={returnToState(location)}
    >
      Add project
    </Button>
  ) : undefined;

  const isEmpty = isListEmpty({
    isLoading: isLoadingProjects,
    count: total,
    isFiltered: searching,
  });

  // The empty state carries its own create button, so the header one waits for data.
  return (
    <PageLayout
      title="All Projects"
      disableIcon
      actions={total || searching ? createButton : undefined}
    >
      {isEmpty ? (
        <ListingTable.Container>
          <ListingTable.EmptyState
            illustration={<Package size={64} />}
            title="No projects yet"
            description="Create a project to group your agents and their configuration."
            action={createButton}
          />
        </ListingTable.Container>
      ) : (
        <Box sx={{ display: "flex", flexDirection: "column", gap: 4 }}>
          <SearchBar
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder="Search projects"
            size="small"
            width="standard"
          />

          {searching && settled && total === 0 ? (
            <ListingTable.Container>
              <ListingTable.EmptyState
                illustration={<Search size={64} />}
                title="No projects match your search"
                description="Try a different keyword or clear the search filter."
              />
            </ListingTable.Container>
          ) : (
            <Box sx={{ display: "grid", gridTemplateColumns: projectGridTemplate, gap: 2, width: "100%" }}>
              {isLoadingProjects || isDeletingProject
                ? Array.from({ length: 4 }).map((_, i) => <SkeletonCard key={i} />)
                : visibleProjects.map((project) => (
                  <ProjectCard
                    key={project.metadata.name}
                    project={project}
                    handleDeleteProject={canWrite ? handleDeleteProject : undefined}
                  />
                ))}
            </Box>
          )}

          {total > ROWS_PER_PAGE_OPTIONS[0] && (
            <TablePagination
              rowsPerPageOptions={ROWS_PER_PAGE_OPTIONS}
              component="div"
              count={total}
              rowsPerPage={rowsPerPage}
              page={page}
              onPageChange={(_, newPage) => setPage(newPage)}
              onRowsPerPageChange={(e) => {
                setRowsPerPage(parseInt(e.target.value, 10));
                setPage(0);
              }}
              labelRowsPerPage="Projects per page:"
            />
          )}
        </Box>
      )}
    </PageLayout>
  );
}
