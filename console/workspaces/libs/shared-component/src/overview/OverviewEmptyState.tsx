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
import { Box, Divider, Stack, Typography } from "@wso2/oxygen-ui";
import { ArrowRight } from "@wso2/oxygen-ui-icons-react";
import { Link as RouterLink } from "react-router-dom";
import { OVERVIEW_SECTION_PX, OVERVIEW_SECTION_PY } from "./OverviewPanels";

interface OverviewEmptyStateProps {
  /** What is missing, e.g. "No monitors yet". */
  title: string;
  /** What adding it gives, in a sentence. */
  description: ReactNode;
  /** The way to add it, for users who may; omit otherwise. */
  action?: { label: string; href: string };
}

/**
 * The body of an agent overview card whose subject isn't set up yet, the same in every
 * card under its OverviewCardHeader: what is missing and what adding it gives, then, as
 * on Home's resource cards, a footer across the card that adds it. A row, not a button:
 * the overview's one button-weight action is the setup checklist's. With an action, the
 * card's header should leave out its "View" link, so the card offers one way in.
 * Reaches past its section's padding (OVERVIEW_SECTION_PX/PY) to the card's edges.
 */
export function OverviewEmptyState({ title, description, action }: OverviewEmptyStateProps) {
  return (
    <Box mt={1} data-testid="overview-empty-state">
      <Typography variant="body2" fontWeight={500}>
        {title}
      </Typography>
      <Typography variant="body2" color="text.secondary" mt={0.25}>
        {description}
      </Typography>
      {action && (
        <Box mx={-OVERVIEW_SECTION_PX} mb={-OVERVIEW_SECTION_PY} mt={OVERVIEW_SECTION_PY}>
          <Divider />
          <Stack
            component={RouterLink}
            to={action.href}
            direction="row"
            justifyContent="space-between"
            alignItems="center"
            sx={(theme) => ({
              px: OVERVIEW_SECTION_PX,
              py: 1.5,
              color: "primary.main",
              textDecoration: "none",
              "&:hover": {
                bgcolor: `rgba(${theme.vars?.palette.primary.mainChannel} / 0.06)`,
              },
            })}
          >
            <Typography variant="subtitle2" color="inherit">
              {action.label}
            </Typography>
            <ArrowRight size={16} aria-hidden />
          </Stack>
        </Box>
      )}
    </Box>
  );
}
