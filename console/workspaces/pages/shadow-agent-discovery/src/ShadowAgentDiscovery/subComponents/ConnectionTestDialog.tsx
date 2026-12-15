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

import {
  Alert,
  Box,
  Button,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { useRef } from "react";
import type { ShadowConnectionCheck, ShadowConnectionTest } from "@agent-management-platform/types";
import { OutcomeChip, unlockLabels } from "../shadowUi";

/** What a check's agent listing means for a scan: found, missed, or not scanned. */
export function checkUnlocksLine(
  check: ShadowConnectionCheck,
  signalNames: Map<string, string>,
): string | undefined {
  if (!check.unlocks || check.unlocks.length === 0) return undefined;
  const labels = unlockLabels(check.unlocks, signalNames).join(", ");
  if (check.outcome === "ok") return `A scan finds: ${labels}`;
  if (check.outcome === "skipped") return `Not scanned: ${labels}`;
  return `A scan misses: ${labels}`;
}

/**
 * The summary line of a test. It follows the checks, not only `ok`: a connector
 * can pass with an optional listing it could not read, or with every listing
 * skipped. It speaks only for the listings tested: a connector may test a sample
 * (Amazon Bedrock, its first region), so a pass does not prove every listing is
 * readable.
 */
export function testSummary(result: ShadowConnectionTest): {
  severity: "success" | "info" | "warning";
  text: string;
} {
  const failed = result.checks.filter((c) => c.outcome !== "ok" && c.outcome !== "skipped");
  const tested = result.checks.filter((c) => c.outcome === "ok");
  const skipped = result.checks.some((c) => c.outcome === "skipped");
  if (result.ok && failed.length === 0 && tested.length === 0) {
    return {
      severity: "info",
      text: "The connection works, but no agent listing was tested, so this does not show what a scan can read.",
    };
  }
  if (result.ok && failed.length === 0) {
    return {
      severity: "success",
      text: skipped
        ? "The tested agent listings were readable. Skipped listings were not tested."
        : "The tested agent listings were readable.",
    };
  }
  if (result.ok) {
    return {
      severity: "warning",
      text: "The connection works, but some agent listings could not be read. A scan misses the agents in them.",
    };
  }
  return {
    severity: "warning",
    text: "Some checks did not pass. See what each check says, fix it, then test again.",
  };
}

/**
 * The result of testing a connector: one check per agent listing it reads, and
 * which agents a scan finds or misses because of it.
 */
export function ConnectionTestDialog({
  name,
  result,
  signalNames,
  onClose,
}: {
  /** The connector's name. */
  name: string | undefined;
  /** The test result; the dialog is open while it is set. */
  result: ShadowConnectionTest | null | undefined;
  /** Evidence codes to their names (the provider catalog's signals). */
  signalNames: Map<string, string>;
  onClose: () => void;
}) {
  // While it closes, the dialog keeps showing what it showed.
  const last = useRef<{ name: string | undefined; result: ShadowConnectionTest } | null>(null);
  if (result) last.current = { name, result };
  const shown = result ? { name, result } : last.current;
  const summary = shown ? testSummary(shown.result) : null;
  return (
    <Dialog open={!!result} onClose={onClose} maxWidth="sm" fullWidth>
      <DialogTitle>{shown?.name ? `Test results for ${shown.name}` : "Test results"}</DialogTitle>
      <DialogContent>
        <Stack spacing={1.5}>
          {summary && <Alert severity={summary.severity}>{summary.text}</Alert>}
          <Typography variant="body2" color="text.secondary">
            Agent Manager made one read-only call to each agent listing this connector reads. If a
            check fails, a scan misses the agents in that listing until you fix it.
          </Typography>
          {shown?.result.checks.map((ch) => {
            const unlocks = checkUnlocksLine(ch, signalNames);
            return (
              <Box
                key={ch.name}
                sx={{ border: 1, borderColor: "divider", borderRadius: 1, p: 1.5 }}
              >
                <Stack
                  direction="row"
                  spacing={1}
                  alignItems="center"
                  justifyContent="space-between"
                >
                  <Typography variant="body2" fontWeight={500}>
                    {ch.name}
                  </Typography>
                  <OutcomeChip outcome={ch.outcome} />
                </Stack>
                {ch.message && (
                  <Typography variant="caption" color="text.secondary" component="p">
                    {ch.message}
                  </Typography>
                )}
                {unlocks && (
                  <Typography variant="caption" color="text.secondary" component="p">
                    {unlocks}
                  </Typography>
                )}
              </Box>
            );
          })}
        </Stack>
      </DialogContent>
      <DialogActions sx={{ justifyContent: "flex-start", px: 3, pb: 2 }}>
        <Button variant="outlined" onClick={onClose}>
          Close
        </Button>
      </DialogActions>
    </Dialog>
  );
}

export default ConnectionTestDialog;
