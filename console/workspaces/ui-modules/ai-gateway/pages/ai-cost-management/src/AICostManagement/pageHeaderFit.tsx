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
import { Box } from "@wso2/oxygen-ui";

/** The parts of the shared page header, by where the title sits in them. */
export const TITLE_COLUMN = "div:has(> h1)";
export const LEFT_COLUMN = "div:has(> div > h1)";
export const HEADER_ROW = "div:has(> div > div > h1)";

/**
 * Keeps a page header inside the page whatever the budget is called. The shared header
 * keeps its title on one line and its columns at their content's width, so a long name,
 * description or label list pushed Edit and Disable far off screen. Inside this wrapper
 * the header columns may shrink and the title wraps (at any character, for a name with
 * no spaces). The wrapper adds no box of its own.
 */
export function FitPageHeader({ children }: { children: ReactNode }) {
  return (
    <Box
      sx={{
        display: "contents",
        // Oxygen gives the header's parts no class name a production build keeps, so they
        // are found from the title: its column, the column holding that one and the avatar,
        // and the row holding that and the actions.
        [`& ${TITLE_COLUMN}, & ${LEFT_COLUMN}`]: { minWidth: 0 },
        // In a narrow page the actions drop below the title instead of squeezing it.
        [`& ${HEADER_ROW}`]: { flexWrap: "wrap", rowGap: 1.5 },
        [`& ${LEFT_COLUMN}`]: { flex: "1 1 400px" },
        // The chips after the title drop below it when the line has no room for them.
        "& h1 > span": { flexWrap: "wrap" },
        "& h1 > span > span:first-of-type": {
          whiteSpace: "normal",
          overflowWrap: "anywhere",
          maxWidth: "none",
        },
      }}
    >
      {children}
    </Box>
  );
}
