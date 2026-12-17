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

import { Box, CircularProgress } from "@wso2/oxygen-ui";

/**
 * The body of an agent overview card while its first request loads: a spinner under the
 * card's OverviewCardHeader, not a skeleton, as the card may turn out empty, which looks
 * nothing like its figures. Give the header no "View" link meanwhile: an empty card may
 * offer its own way in instead.
 */
export function OverviewCardLoading({ label }: { label: string }) {
  return (
    <Box display="flex" justifyContent="center" py={3}>
      <CircularProgress size={24} aria-label={label} />
    </Box>
  );
}
