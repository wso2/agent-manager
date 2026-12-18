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

import type { ReactNode } from "react";
import { Link, generatePath, useMatch, useParams, useSearchParams } from "react-router-dom";
import { Box, Tab, Tabs } from "@wso2/oxygen-ui";
import { absoluteRouteMap } from "@agent-management-platform/types";
import { withSearchParams } from "../../utils/withSearchParams";

const identityRoutes = absoluteRouteMap.children.org.children.thunderInstances.children;

type Section = "roles" | "groups";

interface AgentIdentitySectionTabsProps {
  /** Shown at the right end of the tab bar, e.g. the list's create button. */
  action?: ReactNode;
}

/**
 * The Roles and Groups tabs of the Agent identities page, at the top of the listing card.
 * Each tab is its own route, keeping the selected environment (`envName`).
 */
export function AgentIdentitySectionTabs({ action }: AgentIdentitySectionTabsProps) {
  const { orgId = "" } = useParams<{ orgId: string }>();
  const [searchParams] = useSearchParams();
  const onGroups = !!useMatch(identityRoutes.groups.wildPath);
  const value: Section = onGroups ? "groups" : "roles";
  const href = (section: Section) =>
    withSearchParams(generatePath(identityRoutes[section].path, { orgId }), searchParams);

  return (
    <Box
      sx={{
        display: "flex",
        alignItems: "center",
        gap: 2,
        px: 2,
        py: action ? 1 : 0,
        borderBottom: 1,
        borderColor: "divider",
      }}
    >
      <Tabs value={value} sx={{ flex: 1, minWidth: 0 }}>
        <Tab value="roles" label="Roles" component={Link} to={href("roles")} />
        <Tab value="groups" label="Groups" component={Link} to={href("groups")} />
      </Tabs>
      {action}
    </Box>
  );
}
