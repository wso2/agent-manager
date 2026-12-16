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

import { Box, Chip, ListingCard, Stack, Typography } from "@wso2/oxygen-ui";
import { formatRelativeTime } from "@agent-management-platform/shared-component";
import { returnToState } from "@agent-management-platform/views";
import { absoluteRouteMap, type CatalogItem } from "@agent-management-platform/types";
import { generatePath, useLocation, useNavigate } from "react-router-dom";

const agentRoute = absoluteRouteMap.children.org.children.catalog.children.agent;

/** The first letter of the name, as the card's badge. */
function Initial({ name }: { name: string }) {
  return (
    <Typography component="span" variant="subtitle1" sx={{ fontWeight: 600, lineHeight: 1 }}>
      {(name.trim()[0] ?? "?").toUpperCase()}
    </Typography>
  );
}

/** An agent in the Catalog: what it is, what it does, its project and when it last changed. */
export function CatalogAgentCard({ orgId, item }: { orgId: string; item: CatalogItem }) {
  const navigate = useNavigate();
  const location = useLocation();
  const open = () =>
    navigate(
      generatePath(agentRoute.path, {
        orgId,
        catalogProjectId: item.project.name,
        catalogAgentId: item.name,
      }),
      // So the overview's Back returns to the list as it was: tab, search and filters.
      { state: returnToState(location) },
    );

  return (
    <ListingCard
      title={
        <Stack direction="row" spacing={1} alignItems="center" sx={{ minWidth: 0 }}>
          <Box component="span" sx={{ minWidth: 0, overflow: "hidden", textOverflow: "ellipsis" }}>
            {item.displayName}
          </Box>
          <Chip size="small" color="primary" variant="outlined" label="Agent" />
        </Stack>
      }
      description={item.description}
      icon={<Initial name={item.displayName || item.name} />}
      updatedLabel={`${item.project.displayName || item.project.name} · Updated`}
      updatedTime={formatRelativeTime(item.updatedAt)}
      updatedDateTime={item.updatedAt}
      onClick={open}
    />
  );
}
