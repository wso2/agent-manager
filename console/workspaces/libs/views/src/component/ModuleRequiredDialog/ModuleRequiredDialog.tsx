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
import { Link as RouterLink } from "react-router-dom";
import { globalConfig } from "@agent-management-platform/types";
import {
  moduleDocsLabel,
  moduleRequiredText,
  moduleRequiredTitle,
  type ModuleRequiredReason,
} from "./copy";

export interface ModuleRequiredDialogProps {
  /** The item the user chose, e.g. "Groups"; null keeps the dialog closed. */
  itemLabel: string | null;
  /** The server module it needs, e.g. "Agent Identity". */
  module: string;
  /** Every sidebar item the module adds, shown as what turning it on brings. */
  adds: string[];
  /** Docs page on enabling the module, appended to docsUrl; the docs home if unset. */
  docsPath?: string;
  /** Why the module's pages are missing. Defaults to "not-enabled". */
  reason?: ModuleRequiredReason;
  /** The module's setup page (an in-app path), offered in place of the docs link. */
  setupHref?: string;
  /** Which of `adds` the user chose, to make it stand out. Defaults to `itemLabel`. */
  highlight?: string;
  onClose: () => void;
}

/**
 * Explains that a sidebar item's feature comes from a module that isn't turned on (an
 * administrator enables it in the server's configuration) or isn't installed. Links to
 * the docs, or to the module's setup page.
 */
export function ModuleRequiredDialog(props: ModuleRequiredDialogProps) {
  const open = props.itemLabel !== null;
  // Callers clear the item on close, but the dialog is still fading out with its content:
  // keep showing the last one until it is gone.
  const lastShown = useRef(props);
  useEffect(() => {
    if (open) lastShown.current = props;
  });
  const { itemLabel, module, adds, docsPath, reason = "not-enabled", setupHref, highlight } =
    open ? props : lastShown.current;
  const { onClose } = props;
  const docsLabel = moduleDocsLabel(reason, module, itemLabel);
  const docsHref = globalConfig?.docsUrl && docsLabel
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
      {/* Scrolls when the window is short; only the hero clips its rings. */}
      <DialogContent sx={{ p: 0, position: "relative" }}>
        <IconButton
          aria-label="Close"
          onClick={onClose}
          size="small"
          sx={{ position: "absolute", top: 12, right: 12, zIndex: 1 }}
        >
          <X size={18} />
        </IconButton>

        {/* Hero: the lock in a glow of the brand colour, over faint rings. */}
        <Box
          aria-hidden
          sx={(theme) => ({
            position: "relative",
            overflow: "hidden",
            height: 176,
            display: "flex",
            alignItems: "center",
            justifyContent: "center",
            background:
              `radial-gradient(ellipse 70% 120% at 50% 0%, ` +
              `${alpha(theme.palette.primary.main, 0.28)}, transparent 70%)`,
          })}
        >
          {[224, 152].map((size) => (
            <Box
              key={size}
              sx={(theme) => ({
                position: "absolute",
                width: size,
                height: size,
                borderRadius: "50%",
                border: `1px solid ${alpha(theme.palette.primary.main, size > 200 ? 0.1 : 0.18)}`,
              })}
            />
          ))}
          <Box
            sx={(theme) => ({
              position: "relative",
              width: 80,
              height: 80,
              display: "flex",
              alignItems: "center",
              justifyContent: "center",
              borderRadius: "24px",
              color: "primary.contrastText",
              bgcolor: "primary.main",
              boxShadow:
                `0 0 0 8px ${alpha(theme.palette.primary.main, 0.14)}, ` +
                `0 16px 48px ${alpha(theme.palette.primary.main, 0.45)}`,
            })}
          >
            <Lock size={34} />
          </Box>
        </Box>

        <Stack alignItems="center" spacing={1.5} sx={{ px: { xs: 3, sm: 6 }, pb: 1, textAlign: "center" }}>
          <Typography
            variant="caption"
            sx={{
              color: "primary.main",
              textTransform: "uppercase",
              letterSpacing: "0.12em",
              fontWeight: 600,
            }}
          >
            {module} module
          </Typography>
          <Typography id={titleId} variant="h4" component="h2" sx={{ fontWeight: 600 }}>
            {moduleRequiredTitle(reason, module, itemLabel)}
          </Typography>
          <Typography variant="body1" color="text.secondary">
            {/* A module an org admin turns on would instead point to the org's Settings
                page (see PluginNavRequirement). */}
            {moduleRequiredText(reason, module, itemLabel)}
          </Typography>
        </Stack>

        {adds.length > 0 && (
          <Stack alignItems="center" spacing={1.5} sx={{ px: { xs: 3, sm: 6 }, pt: 3 }}>
            <Typography
              variant="caption"
              color="text.secondary"
              sx={{ textTransform: "uppercase", letterSpacing: "0.08em", fontWeight: 500 }}
            >
              Included with {module}
            </Typography>
            <Stack direction="row" spacing={1} useFlexGap flexWrap="wrap" justifyContent="center">
              {adds.map((label) => (
                // The item the user chose stands out among what the module brings.
                <Chip
                  key={label}
                  label={label}
                  variant="outlined"
                  color={label === (highlight ?? itemLabel) ? "primary" : "default"}
                />
              ))}
            </Stack>
          </Stack>
        )}
      </DialogContent>
      <DialogActions sx={{ px: 3, pb: 4, pt: 4, justifyContent: "center", gap: 1 }}>
        {/* With setup steps or docs to open, that is the next step; otherwise closing is. */}
        <Button variant={setupHref || docsHref ? "text" : "contained"} onClick={onClose}>
          Got it
        </Button>
        {setupHref && (
          <Button component={RouterLink} to={setupHref} variant="contained" onClick={onClose}>
            Set up {module}
          </Button>
        )}
        {!setupHref && docsHref && (
          <Button
            component="a"
            href={docsHref}
            target="_blank"
            rel="noopener noreferrer"
            variant="contained"
            endIcon={<ExternalLink size={16} />}
          >
            {docsLabel}
          </Button>
        )}
      </DialogActions>
    </Dialog>
  );
}
