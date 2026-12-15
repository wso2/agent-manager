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

/** A spinner in a box about as high as the content it stands for, so the page doesn't jump. */
export function LoadingBox({ label, height }: { label: string; height: number }) {
  return (
    <Box sx={{ alignItems: "center", display: "flex", height, justifyContent: "center" }}>
      <CircularProgress aria-label={label} />
    </Box>
  );
}
