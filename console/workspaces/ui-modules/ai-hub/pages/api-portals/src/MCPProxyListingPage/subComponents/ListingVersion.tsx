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
import {
  alpha,
  Box,
  Paper,
  Stack,
  ToggleButton,
  ToggleButtonGroup,
  Typography,
} from "@wso2/oxygen-ui";
import { Circle, Eye, Pencil } from "@wso2/oxygen-ui-icons-react";
import type { ListingBanner, VersionView } from "../listing";

/**
 * Draft / Published, as the API Control Plane: always shown, Published off until the
 * item is live. The chosen side takes the colour of the frame it switches to.
 */
export function ListingVersionToggle({
  value,
  onChange,
  publishedAvailable,
  disabled,
}: {
  value: VersionView;
  onChange: (next: VersionView) => void;
  publishedAvailable: boolean;
  disabled?: boolean;
}) {
  return (
    <ToggleButtonGroup
      size="small"
      exclusive
      color={value === "published" ? "success" : "primary"}
      value={value}
      disabled={disabled}
      aria-label="Version to show"
      onChange={(_e, next: VersionView | null) => {
        if (next) onChange(next);
      }}
      sx={{ flexShrink: 0, mb: 1 }}
    >
      <ToggleButton value="draft" sx={{ gap: 1, textTransform: "none" }}>
        <Pencil size={16} />
        Draft
      </ToggleButton>
      <ToggleButton
        value="published"
        disabled={disabled || !publishedAvailable}
        sx={{ gap: 1, textTransform: "none" }}
      >
        <Eye size={16} />
        Published
      </ToggleButton>
    </ToggleButtonGroup>
  );
}

/**
 * The frame around one version of the listing: a banner saying when it last changed,
 * over the tab's content. The published version is set apart in the success colour,
 * so it is never unclear whether the fields are the working copy or the live one.
 */
export function ListingVersionCard({
  view,
  banner,
  children,
}: {
  view: VersionView;
  banner?: ListingBanner;
  children: ReactNode;
}) {
  const published = view === "published";
  return (
    <Paper
      variant="outlined"
      role="group"
      aria-label={published ? "Published version" : "Draft version"}
      data-testid={`listing-version-${view}`}
      sx={{ borderColor: published ? "success.main" : "divider", overflow: "hidden" }}
    >
      {banner && (
        <Stack
          direction="row"
          alignItems="center"
          spacing={1.5}
          sx={(theme) => ({
            bgcolor: published ? alpha(theme.palette.success.main, 0.08) : "action.hover",
            borderBottom: 1,
            borderColor: "divider",
            flexWrap: "wrap",
            px: 3,
            py: 1.5,
          })}
        >
          <Box sx={{ color: published ? "success.main" : "primary.main", display: "flex" }}>
            <Circle fill="currentColor" size={8} />
          </Box>
          <Typography variant="body2" color="text.secondary">
            {banner.text}
            {banner.unsaved && (
              <Box
                component="span"
                sx={(theme) => ({
                  bgcolor: alpha(theme.palette.warning.main, 0.16),
                  borderRadius: 1,
                  color: "warning.dark",
                  fontWeight: 600,
                  ml: banner.text ? 1 : 0,
                  px: 1,
                  py: 0.25,
                })}
              >
                Unsaved changes
              </Box>
            )}
          </Typography>
        </Stack>
      )}
      <Box sx={{ p: 3 }}>{children}</Box>
    </Paper>
  );
}
