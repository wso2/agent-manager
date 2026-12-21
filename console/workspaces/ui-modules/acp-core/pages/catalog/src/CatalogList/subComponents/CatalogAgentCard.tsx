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

import { alpha, Box, Card, CardActionArea, Chip, Divider, Stack, Typography } from "@wso2/oxygen-ui";
import { Users } from "@wso2/oxygen-ui-icons-react";
import { exactDate, formatRelativeTime } from "@agent-management-platform/shared-component";
import { markdownToPlainText, returnToState } from "@agent-management-platform/views";
import { absoluteRouteMap, type CatalogItem } from "@agent-management-platform/types";
import { generatePath, useLocation, useNavigate } from "react-router-dom";

const agentRoute = absoluteRouteMap.children.org.children.catalog.children.agent;

/** The first letter of the name in a tinted round badge. */
function Initial({ name }: { name: string }) {
  return (
    <Box
      aria-hidden
      sx={(theme) => ({
        width: 48,
        height: 48,
        flexShrink: 0,
        borderRadius: "50%",
        display: "flex",
        alignItems: "center",
        justifyContent: "center",
        bgcolor: alpha(theme.palette.primary.main, 0.15),
        color: "primary.main",
        fontSize: 20,
        fontWeight: 600,
      })}
    >
      {(name.trim()[0] ?? "?").toUpperCase()}
    </Box>
  );
}

/** A tinted chip naming what kind of item this is. */
function KindChip({ label }: { label: string }) {
  return (
    <Chip
      size="small"
      label={label}
      sx={(theme) => ({
        bgcolor: alpha(theme.palette.primary.main, 0.15),
        color: "primary.main",
        fontWeight: 500,
      })}
    />
  );
}

/**
 * An agent in the Catalog: its badge, name and kind; what it does; and, under a divider,
 * its project and when it last changed. The whole card opens the agent's page.
 */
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
      // So the agent page's Back returns to the list as it was: tab, search and filters.
      { state: returnToState(location) },
    );
  const name = item.displayName || item.name;

  return (
    <Card
      variant="outlined"
      sx={{
        height: "100%",
        transition: "border-color 0.2s",
        "&:hover, &:focus-within": { borderColor: "primary.main" },
      }}
    >
      <CardActionArea
        onClick={open}
        sx={{ height: "100%", display: "flex", flexDirection: "column", alignItems: "stretch" }}
      >
        <Stack spacing={2} sx={{ p: 3, flex: 1 }}>
          <Stack direction="row" spacing={2} alignItems="flex-start">
            <Initial name={name} />
            <Stack spacing={0.75} sx={{ minWidth: 0 }}>
              <Typography variant="subtitle1" sx={{ fontWeight: 600 }} noWrap title={name}>
                {name}
              </Typography>
              <Stack direction="row" spacing={0.75} useFlexGap flexWrap="wrap">
                <KindChip label="Agent" />
              </Stack>
            </Stack>
          </Stack>
          <Typography
            variant="body2"
            color="text.secondary"
            sx={{
              flex: 1,
              display: "-webkit-box",
              WebkitLineClamp: 2,
              WebkitBoxOrient: "vertical",
              overflow: "hidden",
            }}
          >
            {(item.description && markdownToPlainText(item.description, { oneLine: true })) || "No description"}
          </Typography>
          <Divider />
          <Stack direction="row" spacing={1} alignItems="center" justifyContent="space-between">
            <Stack
              direction="row"
              spacing={1}
              alignItems="center"
              sx={{ minWidth: 0, color: "text.secondary" }}
            >
              <Users size={16} aria-label="Project" />
              <Typography variant="body2" color="text.secondary" noWrap>
                {item.project.displayName || item.project.name}
              </Typography>
            </Stack>
            <Typography
              variant="body2"
              color="text.secondary"
              component="time"
              dateTime={item.updatedAt}
              title={exactDate(item.updatedAt)}
              sx={{ flexShrink: 0 }}
            >
              {formatRelativeTime(item.updatedAt)}
            </Typography>
          </Stack>
        </Stack>
      </CardActionArea>
    </Card>
  );
}
