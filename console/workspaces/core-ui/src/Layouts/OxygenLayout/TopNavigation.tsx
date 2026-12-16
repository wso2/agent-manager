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
  orgRouteId,
  useListOrganizations,
  useListProjects,
} from "@agent-management-platform/api-client";
import { absoluteRouteMap, relativeRouteMap } from "@agent-management-platform/types";
import {
  Header,
  HeaderBreadcrumbs,
  type HeaderBreadcrumbsItem,
  type HeaderBreadcrumbsLevel,
} from "@wso2/oxygen-ui";
import { Box, Building2 } from "@wso2/oxygen-ui-icons-react";
import { forwardRef, useMemo, type ComponentPropsWithoutRef } from "react";
import { generatePath, Link, useLocation, useNavigate, useParams } from "react-router-dom";
import { useActiveOrgPage, useActiveProjectPage } from "./path-map";
import { useAuthHooks } from "@agent-management-platform/auth";
import { returnToState } from "@agent-management-platform/views";

const orgLabel = (
  org?: { name: string; displayName: string },
  fallbackName?: string,
) => {
  if (org?.displayName) {
    return org.displayName;
  }
  return fallbackName || org?.name;
};

/**
 * HeaderBreadcrumbs hands link targets over as `href`; react-router's Link
 * wants `to`. Adapting here keeps menu entries real anchors (middle-click,
 * open-in-new-tab) while navigating client-side.
 */
const RouterLink = forwardRef<
  HTMLAnchorElement,
  Omit<ComponentPropsWithoutRef<typeof Link>, "to"> & { href: string }
>(function RouterLink({ href, ...rest }, ref) {
  return <Link ref={ref} to={href} {...rest} />;
});

// The "All projects" entry of the project switcher. Underscores can't appear in a project
// name, so it never collides with a real project.
const ALL_PROJECTS_ID = "__all-projects__";
const AGENTS_PAGE = relativeRouteMap.children.org.children.projects.children.agentListing.path;

const withSuffix = (path: string, suffix?: string | null) =>
  suffix ? `${path}/${suffix}` : path;

export function TopNavigation() {
  const { userInfo } = useAuthHooks();
  const navigate = useNavigate();
  const location = useLocation();
  const { orgId, projectId } = useParams<{
    orgId: string;
    projectId: string;
  }>();

  const commonOrgPages = useActiveOrgPage();
  const commonProjectPages = useActiveProjectPage();

  const { data: organizations } = useListOrganizations();
  const selectedOrganization = useMemo(
    () =>
      organizations?.organizations?.find(
        (organization) => orgRouteId(organization) === orgId,
      ),
    [organizations, orgId],
  );
  const hasOtherOrgs = (organizations?.total ?? 0) > 1;
  // With a single org, its displayName may not be set yet — fall back to the
  // org name/handle from the user's own IDP claims rather than the raw org id.
  const soloOrgFallbackName = !hasOtherOrgs
    ? userInfo?.ouName || userInfo?.ouHandle
    : undefined;

  const { data: projects } = useListProjects({ orgName: orgId });
  const selectedProject = useMemo(
    () => projects?.list?.find((project) => project.metadata.name === projectId),
    [projects, projectId],
  );

  const levels = useMemo(() => {
    const result: HeaderBreadcrumbsLevel[] = [];

    if (organizations?.organizations && selectedOrganization) {
      const toItem = (
        org: (typeof organizations.organizations)[number],
        fallback?: string,
      ): HeaderBreadcrumbsItem => ({
        id: orgRouteId(org),
        name: orgLabel(org, fallback) ?? orgRouteId(org),
        href: withSuffix(
          generatePath(absoluteRouteMap.children.org.path, {
            orgId: orgRouteId(org),
          }),
          commonOrgPages,
        ),
      });
      result.push({
        id: "organization",
        label: "Organization",
        icon: <Building2 size={20} />,
        pluralLabel: "Organizations",
        // A single org has nothing to switch to, so the menu lists only it.
        items: hasOtherOrgs
          ? organizations.organizations.map((org) => toItem(org))
          : [toItem(selectedOrganization, soloOrgFallbackName)],
        selectedId: orgRouteId(selectedOrganization),
        createAction: false,
        manageAction: false,
      });
    }

    // Create pages return to where they were opened from, so the link is
    // followed in code with the current location as router state.
    // A switcher is for moving to a resource, so the one just created is opened;
    // Cancel still returns here.
    const openCreatePage =
      (href: string) => (event: { preventDefault: () => void }) => {
        event.preventDefault();
        navigate(href, { state: { ...returnToState(location), openCreated: true } });
      };

    if (projects?.list && orgId) {
      // Agents also has an org-level page listing every project's agents: there the
      // switcher reads "All projects", and inside a project it offers the way back.
      const onAgentsPage = commonProjectPages === AGENTS_PAGE;
      const allProjectsItem: HeaderBreadcrumbsItem = {
        id: ALL_PROJECTS_ID,
        name: "All projects",
        href: generatePath(absoluteRouteMap.children.org.children.orgAgents.path, { orgId }),
      };
      const newProjectPath = generatePath(
        absoluteRouteMap.children.org.children.newProject.path,
        { orgId },
      );
      result.push({
        id: "project",
        label: "Project",
        icon: <Box size={20} />,
        items: [
          ...(onAgentsPage ? [allProjectsItem] : []),
          ...projects.list.map((project) => ({
            id: project.metadata.name,
            name: project.spec.displayName,
            href: withSuffix(
              generatePath(absoluteRouteMap.children.org.children.projects.path, {
                orgId,
                projectId: project.metadata.name,
              }),
              commonProjectPages,
            ),
          })),
        ],
        selectedId:
          selectedProject?.metadata.name ??
          (onAgentsPage && !projectId ? ALL_PROJECTS_ID : undefined),
        openLabel: "Select or create a project",
        createAction: {
          label: "Create a Project",
          href: newProjectPath,
          onClick: openCreatePage(newProjectPath),
        },
        manageAction: false,
      });
    }

    return result;
  }, [
    organizations,
    selectedOrganization,
    hasOtherOrgs,
    soloOrgFallbackName,
    projects,
    selectedProject,
    orgId,
    projectId,
    commonOrgPages,
    commonProjectPages,
    navigate,
    location,
  ]);

  return (
    <Header.Switchers showDivider={false}>
      <HeaderBreadcrumbs
        levels={levels}
        linkComponent={RouterLink}
        onNavigate={(_levelId, item) => {
          if (item.href) {
            navigate(item.href);
          }
        }}
        showIcons
        aria-label="Organization, project and agent"
      />
    </Header.Switchers>
  );
}
