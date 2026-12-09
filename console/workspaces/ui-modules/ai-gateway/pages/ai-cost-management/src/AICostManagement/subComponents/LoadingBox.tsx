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

import { Skeleton, Stack } from "@wso2/oxygen-ui";

/** The rows a list shows while it loads, as the console's other lists show placeholder rows. */
export const LIST_ROWS = [52, 52, 52, 52, 52, 52];

/**
 * A grey placeholder where something is loading, as tall as what it replaces so the layout
 * does not jump (a skeleton, as the console's other pages use, not a spinner). Several heights
 * stack into one placeholder, announced once.
 */
export function LoadingBox({
  label,
  height,
}: {
  label: string;
  height: number | number[];
}) {
  const heights = Array.isArray(height) ? height : [height];
  return (
    <Stack spacing={2} role="status" aria-label={label} aria-busy="true">
      {heights.map((h, i) => (
        <Skeleton key={i} variant="rounded" height={h} />
      ))}
    </Stack>
  );
}
