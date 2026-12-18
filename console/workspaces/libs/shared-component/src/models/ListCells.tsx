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

// Compact cells for the Models and Endpoints lists: long names and many values
// stay on one line, with the rest in a tooltip. Each tooltip trigger takes focus so
// keyboard users can open it too.

import { Chip, Stack, Tooltip, Typography } from "@wso2/oxygen-ui";

const ellipsis = {
  overflow: "hidden",
  textOverflow: "ellipsis",
  whiteSpace: "nowrap",
} as const;

export interface NameListCellProps {
  names: string[];
  /** How many to show before "+N". */
  max?: number;
}

/** A few names as chips, then "+N" with the full list on hover. */
export function NameListCell({ names, max = 2 }: NameListCellProps) {
  const shown = names.slice(0, max);
  const rest = names.length - shown.length;
  return (
    <Stack direction="row" spacing={0.5} alignItems="center" sx={{ minWidth: 0 }}>
      {shown.map((name) => (
        <Tooltip key={name} title={name} placement="top">
          <Chip
            size="small"
            variant="outlined"
            label={name}
            tabIndex={0}
            sx={{ maxWidth: 140 }}
          />
        </Tooltip>
      ))}
      {rest > 0 && (
        <Tooltip title={names.slice(max).join(", ")} placement="top">
          <Chip size="small" variant="outlined" label={`+${rest}`} tabIndex={0} />
        </Tooltip>
      )}
    </Stack>
  );
}

/** A path or other long code value on one line, in full on hover. */
export function CodeCell({ value, maxWidth = 220 }: { value: string; maxWidth?: number }) {
  return (
    <Tooltip title={value} placement="top">
      <Typography
        variant="body2"
        component="code"
        tabIndex={0}
        sx={{ ...ellipsis, display: "block", maxWidth }}
      >
        {value}
      </Typography>
    </Tooltip>
  );
}
