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

import { Box, Button, CircularProgress, Paper, Stack, Typography } from "@wso2/oxygen-ui";

export interface UnsavedChangesBarProps {
  count: number;
  onDiscard: () => void;
  onSave: () => void;
  saving?: boolean;
  /** Shown in place of the count when the changes can't be saved yet. */
  blockedReason?: string;
}

/** Floats at the bottom of the page while there are unsaved changes. */
export function UnsavedChangesBar({
  count,
  onDiscard,
  onSave,
  saving = false,
  blockedReason,
}: UnsavedChangesBarProps) {
  if (count === 0) return null;
  return (
    <Box
      sx={{
        position: "sticky",
        bottom: 24,
        display: "flex",
        justifyContent: "center",
        mt: 3,
        zIndex: (theme) => theme.zIndex.appBar,
        pointerEvents: "none",
      }}
    >
      <Paper
        variant="outlined"
        role="status"
        sx={{ pointerEvents: "auto", borderRadius: "16px", px: 2.5, py: 1.5, boxShadow: 6 }}
      >
        <Stack direction="row" spacing={2} alignItems="center">
          <Stack direction="row" spacing={1} alignItems="center">
            <Box
              sx={{ width: 8, height: 8, borderRadius: "50%", bgcolor: "primary.main", flexShrink: 0 }}
            />
            <Typography variant="body2">
              {blockedReason ?? `${count} unsaved ${count === 1 ? "change" : "changes"}`}
            </Typography>
          </Stack>
          <Button variant="outlined" onClick={onDiscard} disabled={saving}>
            Discard
          </Button>
          <Button
            variant="contained"
            onClick={onSave}
            disabled={saving || Boolean(blockedReason)}
            startIcon={saving ? <CircularProgress size={16} /> : undefined}
          >
            Save changes
          </Button>
        </Stack>
      </Paper>
    </Box>
  );
}
