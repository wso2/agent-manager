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

export function usePagePath(path: string) {
    const match = useMatch(path + "/:page/*");
    return { page: match?.params.page ?? null };
}

export function useActiveOrgPage() {
    const { page } = usePagePath(absoluteRouteMap.children.org.path);

    return useMemo(() => {
        if (
            page !== "project" &&
            page !== relativeRouteMap.children.org.children.projects.path &&
            page !== relativeRouteMap.children.org.children.newProject.path
        ) {
            return page;
        }
        return null;
    }, [page]);
}

export function useActiveProjectPage() {
    const { page } = usePagePath(absoluteRouteMap.children.org.children.projects.path);
    // `agents` is both the listing and the agent-detail prefix; only the bare
    // listing is a project-level page worth keeping when switching projects.
    const onAgentListing = !!useMatch(
        absoluteRouteMap.children.org.children.projects.children.agentListing.path,
    );

    return useMemo(() => {
        if (onAgentListing) {
            return relativeRouteMap.children.org.children.projects.children
                .agentListing.path;
        }
        if (
            page !== "agents" &&
            page !== relativeRouteMap.children.org.children.projects.children.agents.path &&
            page !== relativeRouteMap.children.org.children.projects.children.newAgent.path &&
            page !== relativeRouteMap.children.org.children.projects.children.edit.path
        ) {
            return page;
        }
        return null;
    }, [page, onAgentListing]);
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
