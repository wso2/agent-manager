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

import { useEffect, useId, useState } from "react";
import {
  Button,
  Dialog,
  DialogActions,
  DialogContent,
  IconButton,
  MenuItem,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { X } from "@wso2/oxygen-ui-icons-react";
import { SecondaryText, TextInput } from "@agent-management-platform/views";

export interface ProjectOption {
  name: string;
  displayName: string;
}

export interface ProjectPickerDialogProps {
  open: boolean;
  projects: ProjectOption[];
  /** The continue button's label, e.g. "Register an agent". */
  actionLabel: string;
  onContinue: (projectName: string) => void;
  onClose: () => void;
}

/** Asks which project a new agent goes in, when the organization has more than one. */
export function ProjectPickerDialog({
  open,
  projects,
  actionLabel,
  onContinue,
  onClose,
}: ProjectPickerDialogProps) {
  const titleId = useId();
  const [choice, setChoice] = useState<string>();
  // Each opening starts from the first project, so a choice can't outlive its org. Only on
  // opening: a list refetch while the dialog is open must keep the user's choice. Clearing
  // is enough, since `selected` falls back to the first project.
  useEffect(() => {
    if (open) setChoice(undefined);
  }, [open]);
  const selected = projects.some((p) => p.name === choice) ? choice : projects[0]?.name;

  return (
    <Dialog open={open} onClose={onClose} maxWidth="xs" fullWidth aria-labelledby={titleId}>
      <DialogContent sx={{ p: 3 }}>
        <Stack direction="row" alignItems="flex-start" spacing={2}>
          <Stack sx={{ flex: 1, minWidth: 0 }} spacing={0.5}>
            <Typography id={titleId} variant="h5" component="h2">
              Choose a project
            </Typography>
            <SecondaryText>The agent will live in this project.</SecondaryText>
          </Stack>
          <IconButton aria-label="Close" onClick={onClose} size="small" sx={{ mt: -0.5 }}>
            <X size={18} />
          </IconButton>
        </Stack>
        <Stack sx={{ mt: 3 }}>
          <TextInput
            select
            label="Project"
            // The select's own name: its label doesn't reach MUI's combobox.
            slotProps={{ select: { inputProps: { "aria-label": "Project" } } }}
            value={selected ?? ""}
            onChange={(event) => setChoice(event.target.value)}
          >
            {projects.map((project) => (
              <MenuItem key={project.name} value={project.name}>
                {project.displayName}
              </MenuItem>
            ))}
          </TextInput>
        </Stack>
      </DialogContent>
      <DialogActions sx={{ px: 3, pb: 3, pt: 0 }}>
        <Button variant="text" onClick={onClose}>
          Cancel
        </Button>
        <Button
          variant="contained"
          disabled={!selected}
          onClick={() => selected && onContinue(selected)}
        >
          {actionLabel}
        </Button>
      </DialogActions>
    </Dialog>
  );
}
