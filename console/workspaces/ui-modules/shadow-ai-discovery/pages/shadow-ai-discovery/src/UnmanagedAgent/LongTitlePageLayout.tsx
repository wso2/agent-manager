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

import { Box } from "@wso2/oxygen-ui";
import { PageLayout, type PageLayoutProps } from "@agent-management-platform/views";

/**
 * `contain: inline-size` keeps the title from widening the page header and pushing the
 * page actions off screen: the title takes the width it is given and ellipsizes.
 * `display: contents` leaves the page's own layout as it is.
 */
const LONG_TITLE_SX = {
  display: "contents",
  "& .MuiTypography-h1 > span": { contain: "inline-size" },
} as const;

/**
 * A page whose title is an agent's name, which can be long: a code agent is named with
 * its file path.
 */
export function LongTitlePageLayout(props: PageLayoutProps) {
  return (
    <Box sx={LONG_TITLE_SX}>
      <PageLayout {...props} />
    </Box>
  );
}
