/**
 * Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
 *
 * Choreo Labs licenses this file to you under the Apache License,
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

import type { SxProps, Theme } from "@wso2/oxygen-ui";

/**
 * Styles for a quick-filter ToggleButtonGroup on a listing toolbar (status on
 * Traces, level on Logs). The theme's selected state is only a faint tint, too
 * close to an unselected button to read at a glance, so a selected button gets
 * a primary tint, primary text and border, and a heavier weight.
 */
export const filterToggleGroupSx: SxProps<Theme> = (theme) => {
  const primary = theme.vars?.palette.primary.mainChannel;
  const tint = (opacity: number) =>
    primary ? `rgba(${primary} / ${opacity})` : undefined;
  return {
    "& .MuiToggleButton-root": { px: 1.75, textTransform: "none" },
    "& .MuiToggleButton-root.Mui-selected": {
      bgcolor: tint(0.14),
      color: "primary.main",
      fontWeight: 600,
      borderColor: "primary.main",
      // Above its neighbours, so the shared edge shows the primary border.
      zIndex: 1,
      "&:hover": { bgcolor: tint(0.22) },
    },
  };
};
