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

import type { ComponentType, ReactNode } from "react";
import { Box, Button, IconButton, Tooltip, Typography } from "@wso2/oxygen-ui";
import { ChevronRight, Info } from "@wso2/oxygen-ui-icons-react";
import { Link } from "react-router-dom";

interface OverviewCardHeaderProps {
  title: string;
  /** A small icon before the title, e.g. CircleDollarSign for Cost. */
  icon?: ComponentType<{ size?: number }>;
  /** Shown as a tooltip on an info icon right after the title. */
  titleInfo?: ReactNode;
  /** Shown right after the title, e.g. a count or a chip. */
  adornment?: ReactNode;
  /** Where the header's link goes; omit for no link. */
  actionHref?: string;
  actionLabel?: string;
}

/**
 * The header row of a card on the agent overview: an optional icon, the title, and a
 * "View" link at the right that opens the section's own page.
 */
export function OverviewCardHeader({
  title,
  icon: Icon,
  titleInfo,
  adornment,
  actionHref,
  actionLabel = "View",
}: OverviewCardHeaderProps) {
  return (
    <Box display="flex" alignItems="center" gap={1} minHeight={32}>
      {Icon && (
        <Box display="flex" color="text.secondary" flexShrink={0} aria-hidden>
          <Icon size={18} />
        </Box>
      )}
      <Typography variant="subtitle1" component="h3" fontWeight={600} noWrap>
        {title}
      </Typography>
      {titleInfo && (
        <Tooltip title={titleInfo}>
          {/* A button, not a bare icon, so the tooltip is reachable by keyboard. */}
          <IconButton aria-label={`More information about ${title}`} size="small">
            <Box display="flex" color="text.secondary">
              <Info size={13} />
            </Box>
          </IconButton>
        </Tooltip>
      )}
      <Box display="flex" alignItems="center" gap={1} flex={1} minWidth={0}>
        {adornment}
      </Box>
      {actionHref && (
        <Button
          size="small"
          variant="text"
          endIcon={<ChevronRight size={14} />}
          component={Link}
          to={actionHref}
        >
          {actionLabel}
        </Button>
      )}
    </Box>
  );
}
