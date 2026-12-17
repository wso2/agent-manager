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
import { useMatch } from "react-router-dom";
import { absoluteRouteMap, relativeRouteMap } from "@agent-management-platform/types";
import { useCanReadOrgEvents } from "@agent-management-platform/api-client";

export function usePagePath(path: string) {
    const match = useMatch(path + "/:page/*");
    return { page: match?.params.page ?? null };
}

const orgPages = relativeRouteMap.children.org.children;
const projectPages = orgPages.projects.children;

// Pages that have an org-level and a project-level version, as [org, project]. Switching
// level from the header keeps such a page: org Agents -> a project's Agents and back.
const CROSS_LEVEL_PAGES: ReadonlyArray<readonly [string, string]> = [
    [orgPages.orgAgents.path, projectPages.agentListing.path],
    [orgPages.mcpServers.path, projectPages.mcpServers.path],
    [orgPages.mcpProxies.path, projectPages.mcpProxies.path],
    [orgPages.a2aProxies.path, projectPages.a2aProxies.path],
    [orgPages.events.path, projectPages.events.path],
];
const PROJECT_PAGE_OF_ORG_PAGE = new Map(CROSS_LEVEL_PAGES.map(([o, p]) => [o, p]));
const ORG_PAGE_OF_PROJECT_PAGE = new Map(CROSS_LEVEL_PAGES.map(([o, p]) => [p, o]));

// The current page inside a project, if it's one worth keeping when switching projects.
function useProjectPage() {
    const { page } = usePagePath(absoluteRouteMap.children.org.children.projects.path);
    // `agents` is both the listing and the agent-detail prefix. An agent's pages sit under
    // Agents in the menu, so leaving one from the header lands on Agents, not on Home.
    const onAgentListing = !!useMatch(
        absoluteRouteMap.children.org.children.projects.children.agentListing.path,
    );
    const onAgentPage = !!useMatch(
        absoluteRouteMap.children.org.children.projects.children.agents.wildPath,
    );

    return useMemo(() => {
        if (onAgentListing || onAgentPage) {
            return projectPages.agentListing.path;
        }
        if (
            page !== "agents" &&
            page !== projectPages.agents.path &&
            page !== projectPages.newAgent.path &&
            page !== projectPages.edit.path
        ) {
            return page;
        }
        return null;
    }, [page, onAgentListing, onAgentPage]);
}

/**
 * The page an organization link in the header keeps: the current org page, or, inside a
 * project, the org version of the current project page (when it has one).
 */
export function useActiveOrgPage() {
    const { page } = usePagePath(absoluteRouteMap.children.org.path);
    const projectPage = useProjectPage();
    // Project Events is open to anyone who can see the project; org Events also needs the
    // events scopes (the same check as the settings plugin's nav entry), so without them
    // it is not kept.
    const canReadOrgEvents = useCanReadOrgEvents();

    return useMemo(() => {
        if (page === "project") {
            const orgPage = (projectPage && ORG_PAGE_OF_PROJECT_PAGE.get(projectPage)) ?? null;
            if (orgPage === orgPages.events.path && !canReadOrgEvents) return null;
            return orgPage;
        }
        if (page !== orgPages.projects.path && page !== orgPages.newProject.path) {
            return page;
        }
        return null;
    }, [page, projectPage, canReadOrgEvents]);
}

/**
 * The page a project link in the header keeps: the current project page, or, outside a
 * project, the project version of the current org page (when it has one).
 */
export function useActiveProjectPage() {
    const { page: orgPage } = usePagePath(absoluteRouteMap.children.org.path);
    const projectPage = useProjectPage();

    return useMemo(() => {
        if (orgPage === "project") {
            return projectPage;
        }
        return (orgPage && PROJECT_PAGE_OF_ORG_PAGE.get(orgPage)) ?? null;
    }, [orgPage, projectPage]);
}

export function useActiveAgentPage() {
    const { page } = usePagePath(
        absoluteRouteMap.children.org.children.projects.children.agents.path,
    );

    return useMemo(() => {
        // Standard agent pages own their own nav highlight; everything else
        // (custom/component pages) reuses `page` as the active label. Monitors
        // now live under `environment/:envId`, so they fall under "environment".
        if (
            page !== "environment" &&
            page !==
                relativeRouteMap.children.org.children.projects.children.agents
                    .children.edit.path
        ) {
            return page;
        }
        return null;
    }, [page]);
}
