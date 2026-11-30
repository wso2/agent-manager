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

import { useEffect, useId, useRef } from "react";
import {
  alpha,
  Box,
  Button,
  Chip,
  Dialog,
  DialogActions,
  DialogContent,
  IconButton,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { ExternalLink, Lock, X } from "@wso2/oxygen-ui-icons-react";
import { globalConfig } from "@agent-management-platform/types";

export interface ModuleRequiredDialogProps {
  /** The item the user chose, e.g. "Groups"; null keeps the dialog closed. */
  itemLabel: string | null;
  /** The server module it needs, e.g. "Agent Identity". */
  module: string;
  /** Every sidebar item the module adds, shown as what turning it on brings. */
  adds: string[];
  /** Docs page on enabling the module, appended to docsUrl; the docs home if unset. */
  docsPath?: string;
  onClose: () => void;
}

/**
 * Explains that a sidebar item's feature comes from a server module that isn't turned
 * on: an administrator enables it in the server's configuration. Links to the docs.
 */
export function ModuleRequiredDialog(props: ModuleRequiredDialogProps) {
  const open = props.itemLabel !== null;
  // Callers clear the item on close, but the dialog is still fading out with its content:
  // keep showing the last one until it is gone.
  const lastShown = useRef(props);
  useEffect(() => {
    if (open) lastShown.current = props;
  });
  const { itemLabel, module, adds, docsPath } = open ? props : lastShown.current;
  const { onClose } = props;
  const docsHref = globalConfig?.docsUrl
    ? `${globalConfig.docsUrl.replace(/\/+$/, "")}${docsPath ?? "/"}`
    : undefined;
  const titleId = useId();

  return (
    <Dialog
      open={open}
      onClose={onClose}
      maxWidth="sm"
      fullWidth
      aria-labelledby={titleId}
    >
      <DialogContent sx={{ p: 3 }}>
        <Stack direction="row" spacing={2.5} alignItems="flex-start">
          <Box
            sx={(theme) => ({
              width: 48,
              height: 48,
              flexShrink: 0,
              display: "flex",
              alignItems: "center",
              justifyContent: "center",
              borderRadius: "12px",
              color: "primary.main",
              bgcolor: alpha(theme.palette.primary.main, 0.12),
            })}
          >
            <Lock size={22} />
          </Box>
          <Box sx={{ flex: 1, minWidth: 0 }}>
            <Typography id={titleId} variant="h5" component="h2">
              {itemLabel} needs the {module} module
            </Typography>
            <Typography variant="body2" color="text.secondary" sx={{ mt: 1 }}>
              {/* A server-wide module: the step is the server's configuration, which the
                  docs link explains. A module an org admin turns on would instead point to
                  the org's Settings page (see PluginNavRequirement). */}
              The {module} module is turned on in the server&apos;s configuration, which an
              administrator of this deployment manages. Once it&apos;s on, {itemLabel} opens
              straight away.
            </Typography>
          </Box>
          <IconButton aria-label="Close" onClick={onClose} size="small" sx={{ mt: -0.5 }}>
            <X size={18} />
          </IconButton>
        </Stack>

        {adds.length > 0 && (
          <Box
            sx={{
              mt: 3,
              p: 2,
              border: 1,
              borderColor: "divider",
              borderRadius: "12px",
              bgcolor: "action.hover",
            }}
          >
            <Typography
              variant="caption"
              color="text.secondary"
              sx={{ textTransform: "uppercase", letterSpacing: "0.08em", fontWeight: 500 }}
            >
              {module} adds
            </Typography>
            <Stack direction="row" spacing={1} useFlexGap flexWrap="wrap" sx={{ mt: 1 }}>
              {adds.map((label) => (
                <Chip key={label} label={label} variant="outlined" />
              ))}
            </Stack>
          </Box>
        )}
      </DialogContent>
      <DialogActions sx={{ px: 3, pb: 3, pt: 0 }}>
        {docsHref && (
          <Button
            component="a"
            href={docsHref}
            target="_blank"
            rel="noopener noreferrer"
            variant="text"
            endIcon={<ExternalLink size={16} />}
          >
            How to enable {module}
          </Button>
        )}
        <Box sx={{ flex: 1 }} />
        <Button variant="contained" onClick={onClose}>
          Got it
        </Button>
      </DialogActions>
    </Dialog>
  );
}
