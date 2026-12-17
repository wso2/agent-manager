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
import { Box, Stack, Typography } from "@wso2/oxygen-ui";
import { IconTile } from "@agent-management-platform/views";

interface A2ASectionHeaderProps {
  icon: ReactNode;
  /** Tints the icon, e.g. while the section's feature is on. */
  selected?: boolean;
  title: string;
  /** Id of the control the title labels. */
  htmlFor?: string;
  description?: ReactNode;
  /** State chip beside the title. */
  status?: ReactNode;
  actions?: ReactNode;
}

/** Leads each section of the A2A tab: what it is, its state, and what can be done. */
export function A2ASectionHeader({
  icon, selected, title, htmlFor, description, status, actions,
}: A2ASectionHeaderProps) {
  return (
    <Stack direction="row" spacing={1.5} alignItems="center" useFlexGap flexWrap="wrap">
      <IconTile selected={selected} size={40}>{icon}</IconTile>
      <Box sx={{ flex: "1 1 240px", minWidth: 0 }}>
        <Stack direction="row" spacing={1} alignItems="center" useFlexGap flexWrap="wrap">
          <Typography
            variant="h6"
            {...(htmlFor ? { component: "label", htmlFor, sx: { cursor: "pointer" } } : {})}
          >
            {title}
          </Typography>
          {status}
        </Stack>
        {description && (
          <Typography variant="body2" color="text.secondary">{description}</Typography>
        )}
      </Box>
      {actions && (
        <Stack direction="row" spacing={1} alignItems="center" useFlexGap flexWrap="wrap">
          {actions}
        </Stack>
      )}
    </Stack>
  );
}
