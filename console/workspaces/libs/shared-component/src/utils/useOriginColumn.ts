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

import { useCallback, useMemo } from "react";
import { useListAllProjects } from "@agent-management-platform/api-client";

/**
 * The column of a mixed organization and project listing that tells where an item is from. The
 * organization's page names each item's project, blank for its own items; a project's page
 * gives each item's level, "Organization" or "Project".
 */
export function useOriginColumn(orgId: string, projectId?: string) {
  const { data: projects } = useListAllProjects({ orgName: projectId ? "" : orgId });
  const projectNames = useMemo(
    () => new Map((projects?.list ?? []).map((p) => [p.metadata.name, p.spec.displayName])),
    [projects],
  );

  const originOf = useCallback(
    (projectName?: string) => {
      if (projectId) return projectName ? "Project" : "Organization";
      return projectName ? projectNames.get(projectName) || projectName : "";
    },
    [projectId, projectNames],
  );
  return { title: projectId ? "Level" : "Project", originOf };
}
