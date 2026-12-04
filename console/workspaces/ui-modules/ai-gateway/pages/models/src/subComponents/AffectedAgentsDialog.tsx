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
import {
  Button,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import type { AffectedBinding } from "@agent-management-platform/types";
import { plural } from "../utils/refusals";
import { AffectedAgentsList } from "./AffectedAgentsList";

export interface AffectedAgentsDialogProps {
  open: boolean;
  bindings: AffectedBinding[];
  /** The server's message, or the page's own lead-in. */
  intro: ReactNode;
  /** What the operators must do. */
  outro?: ReactNode;
  describe?: (binding: AffectedBinding) => string | undefined;
  isPending?: boolean;
  onCancel: () => void;
  /** Repeats the change with ?force=true. */
  onConfirm: () => void;
}

/** "This change affects N agents": a save that breaks bound agents, with Change anyway. */
export function AffectedAgentsDialog({
  open,
  bindings,
  intro,
  outro,
  describe,
  isPending = false,
  onCancel,
  onConfirm,
}: AffectedAgentsDialogProps) {
  const agents = new Set(bindings.map((b) => `${b.projectName}/${b.agentName}`)).size;
  return (
    <Dialog
      open={open}
      onClose={isPending ? undefined : onCancel}
      aria-labelledby="affects-agents-title"
      maxWidth="sm"
      fullWidth
    >
      <DialogTitle id="affects-agents-title">
        {`This change affects ${plural(agents, "agent")}`}
      </DialogTitle>
      <DialogContent>
        <Stack spacing={1.5}>
          <Typography variant="body2">{intro}</Typography>
          <AffectedAgentsList bindings={bindings} describe={describe} />
          <Typography variant="body2" color="text.secondary">
            {outro ??
              "Their operators must update these agents, or their calls fail after the change."}
          </Typography>
        </Stack>
      </DialogContent>
      <DialogActions sx={{ justifyContent: "flex-start", px: 3, pb: 2 }}>
        <Button variant="outlined" onClick={onCancel} disabled={isPending}>
          Cancel
        </Button>
        <Button variant="contained" color="error" onClick={onConfirm} disabled={isPending}>
          {isPending ? "Saving..." : "Change anyway"}
        </Button>
      </DialogActions>
    </Dialog>
  );
}
