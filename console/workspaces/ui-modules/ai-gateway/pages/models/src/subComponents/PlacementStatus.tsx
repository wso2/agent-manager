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

import { Box, Chip, Stack, Typography } from "@wso2/oxygen-ui";
import type { ChipColor } from "../utils/deploymentStatus";

export interface StatusChipProps {
  label: string;
  color: ChipColor;
}

/** A deployment state, with a dot like the design's status chips. */
export function StatusChip({ label, color }: StatusChipProps) {
  return (
    <Chip
      size="small"
      label={label}
      color={color}
      variant={color === "default" ? "outlined" : "filled"}
      sx={{ maxWidth: "100%", "& .MuiChip-label": { whiteSpace: "normal" } }}
    />
  );
}

export interface ReasonBoxProps {
  /** A sentence for the code, before what the gateway sent. */
  sentence?: string;
  code?: string;
  detail?: string;
}

/** What the gateway reported, as sent: the code, then its detail. */
export function ReasonBox({ sentence, code, detail }: ReasonBoxProps) {
  if (!sentence && !code && !detail) return null;
  return (
    <Stack spacing={0.5} sx={{ minWidth: 0 }}>
      {sentence && (
        <Typography variant="caption" color="text.secondary">
          {sentence}
        </Typography>
      )}
      {(code || detail) && (
        <Box
          component="code"
          sx={{
            display: "block",
            fontFamily: "monospace",
            fontSize: "0.75rem",
            bgcolor: "action.hover",
            borderRadius: 1,
            px: 1,
            py: 0.5,
            overflowWrap: "anywhere",
            whiteSpace: "pre-wrap",
          }}
        >
          {[code, detail].filter(Boolean).join(": ")}
        </Box>
      )}
    </Stack>
  );
}
