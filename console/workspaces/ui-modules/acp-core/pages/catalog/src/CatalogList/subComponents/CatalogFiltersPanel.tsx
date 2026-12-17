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

import { useCallback, useEffect } from "react";
import {
  Button,
  Grow,
  IconButton,
  MenuItem,
  Paper,
  Popper,
  type PopperProps,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { X as CloseIcon } from "@wso2/oxygen-ui-icons-react";
import { TextInput } from "@agent-management-platform/views";
import {
  ALL_LABELS,
  type CatalogFilterOptions,
  optionsFor,
  PANEL_FILTER_KEYS,
  PANEL_FILTER_NAMES,
  type PanelFilters,
} from "../catalogFilters";

export const FILTERS_PANEL_ID = "catalog-filters-panel";

const PANEL_WIDTH = 360;

// Space between the Filters button and the panel.
const PANEL_GAP = 6;

// Caps the panel's height at the space left below the button (16px margin), so Filter
// stays on screen. Popper reruns it on resize.
const PANEL_MODIFIERS: PopperProps["modifiers"] = [
  { name: "offset", options: { offset: [0, PANEL_GAP] } },
  {
    name: "fitBelowAnchor",
    enabled: true,
    phase: "beforeWrite",
    fn: ({ state }) => {
      const anchorBottom = state.elements.reference.getBoundingClientRect().bottom;
      state.elements.popper.style.setProperty(
        "--catalog-filters-max-height",
        `${window.innerHeight - anchorBottom - PANEL_GAP - 16}px`,
      );
    },
  },
];

export interface CatalogFiltersPanelProps {
  /** The Filters button the panel hangs from. */
  anchorEl: HTMLElement;
  draft: PanelFilters;
  options: CatalogFilterOptions;
  onDraftChange: (draft: PanelFilters) => void;
  onReset: () => void;
  onApply: () => void;
  onClose: () => void;
}

/** Panel under the Filters button that edits a draft; Filter applies it, Escape discards it. */
export function CatalogFiltersPanel({
  anchorEl,
  draft,
  options,
  onDraftChange,
  onReset,
  onApply,
  onClose,
}: CatalogFiltersPanelProps) {
  // A callback ref, as the panel mounts in the portal after this component.
  const focusOnMount = useCallback(
    (el: HTMLElement | null) => el?.focus({ preventScroll: true }),
    [],
  );

  // Escape closes the panel; an open select menu takes its own Escape first.
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [onClose]);

  return (
    <Popper
      open
      anchorEl={anchorEl}
      placement="bottom-end"
      transition
      role="presentation"
      modifiers={PANEL_MODIFIERS}
      sx={{ zIndex: (theme) => theme.zIndex.mobileStepper }}
    >
      {({ TransitionProps }) => (
        <Grow {...TransitionProps} style={{ transformOrigin: "right top" }}>
          <Paper
            ref={focusOnMount}
            id={FILTERS_PANEL_ID}
            component="aside"
            aria-label="Filters"
            tabIndex={-1}
            elevation={8}
            sx={{
              width: PANEL_WIDTH,
              maxWidth: "calc(100vw - 32px)",
              // Scrolls inside on short windows, so Filter stays reachable.
              maxHeight: "var(--catalog-filters-max-height)",
              display: "flex",
              flexDirection: "column",
              border: 1,
              borderColor: "divider",
              borderRadius: 1.5,
              overflow: "hidden",
              outline: "none",
              // Opaque, so the cards don't show through.
              bgcolor: "background.default",
              backgroundImage: "none",
            }}
          >
            <Stack
              direction="row"
              alignItems="center"
              justifyContent="space-between"
              sx={{ pl: 2.5, pr: 1.5, py: 1.5, borderBottom: 1, borderColor: "divider" }}
            >
              <Typography variant="h6" component="h2">
                Filters
              </Typography>
              <IconButton size="small" aria-label="Close filters" onClick={onClose}>
                <CloseIcon size={18} />
              </IconButton>
            </Stack>
            <Stack spacing={1.5} sx={{ flex: 1, minHeight: 0, overflowY: "auto", px: 2.5, py: 2 }}>
              <Typography variant="subtitle2" component="h3" sx={{ fontWeight: 600 }}>
                Ownership
              </Typography>
              {PANEL_FILTER_KEYS.map((key) => (
                <TextInput
                  key={key}
                  select
                  size="small"
                  fullWidth
                  label={PANEL_FILTER_NAMES[key]}
                  value={draft[key]}
                  onChange={(e) => onDraftChange({ ...draft, [key]: e.target.value })}
                  // A select with nothing chosen still shows its "All …" choice.
                  slotProps={{ select: { displayEmpty: true }, inputLabel: { shrink: true } }}
                >
                  <MenuItem value="">{ALL_LABELS[key]}</MenuItem>
                  {optionsFor(options, key).map((option) => (
                    <MenuItem key={option.value} value={option.value}>
                      {option.label}
                    </MenuItem>
                  ))}
                </TextInput>
              ))}
            </Stack>
            <Stack
              direction="row"
              alignItems="center"
              justifyContent="space-between"
              sx={{ px: 2.5, py: 1.5, borderTop: 1, borderColor: "divider" }}
            >
              <Button variant="text" onClick={onReset}>
                Reset
              </Button>
              <Button variant="contained" onClick={onApply}>
                Filter
              </Button>
            </Stack>
          </Paper>
        </Grow>
      )}
    </Popper>
  );
}
