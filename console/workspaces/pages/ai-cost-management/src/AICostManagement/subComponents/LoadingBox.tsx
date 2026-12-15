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
 * KIND, either express or implied. See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { Box, CircularProgress } from "@wso2/oxygen-ui";

/** The rows a list shows while it loads; the spinner takes the room they would. */
export const LIST_ROWS = [52, 52, 52, 52, 52, 52];

/** The space between the blocks of a page, in px (the console's spacing of 2). */
const BLOCK_GAP = 16;

/**
 * A centred spinner as tall as what it replaces, so the layout does not jump. Several
 * heights are the blocks of one page: the spinner takes their total height, once.
 */
export function LoadingBox({
  label,
  height,
  size,
}: {
  label: string;
  height: number | number[];
  size?: number;
}) {
  const heights = Array.isArray(height) ? height : [height];
  const total = heights.reduce((sum, h) => sum + h, 0) + BLOCK_GAP * (heights.length - 1);
  return (
    <Box
      sx={{
        display: "flex",
        alignItems: "center",
        justifyContent: "center",
        height: total,
      }}
    >
      <CircularProgress aria-label={label} size={size} />
    </Box>
  );
}
