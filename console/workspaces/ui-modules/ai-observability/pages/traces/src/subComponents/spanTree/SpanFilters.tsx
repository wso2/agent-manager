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

import { useRef, useState } from "react";
import {
  Box,
  Button,
  Checkbox,
  Collapse,
  FormControlLabel,
  Popover,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { ListFilter } from "@wso2/oxygen-ui-icons-react";
import { FilterChip } from "../TraceFilterBar";
import { prefersReducedMotion } from "./motion";
import { PillGroup } from "../TraceFilterControls";
import { SpanKindBadge, spanKindLabel } from "./SpanKindBadge";
import { isFiltering, NO_SPAN_FILTER, type SpanFilter } from "./spanTree";

const STATUS_LABEL: Record<SpanFilter["status"], string> = {
  all: "All",
  ok: "OK",
  error: "Errors",
};

interface SpanFiltersProps {
  value: SpanFilter;
  onChange: (value: SpanFilter) => void;
  /** Kinds present in the trace, with their span counts. */
  kinds: [string, number][];
  errorCount: number;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}

/** A Filters button with a popover for status and span kind, then a chip per active filter. */
export function SpanFiltersButton({
  value,
  onChange,
  kinds,
  errorCount,
  open,
  onOpenChange,
}: SpanFiltersProps) {
  const [button, setButton] = useState<HTMLButtonElement | null>(null);
  const toggleKind = (kind: string) =>
    onChange({
      ...value,
      kinds: value.kinds.includes(kind)
        ? value.kinds.filter((k) => k !== kind)
        : [...value.kinds, kind],
    });

  return (
    <>
      <Button
        size="small"
        variant="outlined"
        color="inherit"
        startIcon={<ListFilter size={16} />}
        aria-label="Filters for spans"
        aria-haspopup="dialog"
        ref={setButton}
        aria-expanded={open}
        onClick={() => onOpenChange(!open)}
      >
        Filters
      </Button>
      <Popover
        open={open && !!button}
        anchorEl={button}
        onClose={() => onOpenChange(false)}
        anchorOrigin={{ vertical: "bottom", horizontal: "left" }}
        slotProps={{
          paper: {
            sx: { p: 2, width: 300 },
            role: "dialog",
            "aria-label": "Span filters",
          },
        }}
      >
        <Stack spacing={2}>
          <Box>
            <Typography
              variant="subtitle2"
              id="span-filter-status"
              sx={{ mb: 1 }}
            >
              Status
            </Typography>
            <PillGroup
              aria-labelledby="span-filter-status"
              value={value.status}
              onChange={(status) =>
                onChange({ ...value, status: status as SpanFilter["status"] })
              }
              options={[
                { value: "all", label: "All" },
                { value: "ok", label: "OK" },
                { value: "error", label: `Errors ${errorCount}` },
              ]}
            />
          </Box>
          <Box>
            <Typography
              variant="subtitle2"
              id="span-filter-kind"
              sx={{ mb: 0.5 }}
            >
              Span kind
            </Typography>
            <Stack role="group" aria-labelledby="span-filter-kind">
              {kinds.map(([kind, count]) => (
                <FormControlLabel
                  key={kind}
                  sx={{ mx: 0, "& .MuiFormControlLabel-label": { flex: 1 } }}
                  control={
                    <Checkbox
                      size="small"
                      checked={value.kinds.includes(kind)}
                      onChange={() => toggleKind(kind)}
                      inputProps={{
                        "aria-label": `${spanKindLabel(kind)} (${count})`,
                      }}
                    />
                  }
                  label={
                    <Stack
                      direction="row"
                      alignItems="center"
                      justifyContent="space-between"
                    >
                      <SpanKindBadge kind={kind} />
                      <Typography
                        variant="body2"
                        color="text.secondary"
                        sx={{ fontVariantNumeric: "tabular-nums" }}
                      >
                        {count}
                      </Typography>
                    </Stack>
                  }
                />
              ))}
            </Stack>
          </Box>
          {isFiltering(value) && (
            <Box>
              <Button
                size="small"
                variant="text"
                onClick={() => onChange(NO_SPAN_FILTER)}
              >
                Clear filters
              </Button>
            </Box>
          )}
        </Stack>
      </Popover>
    </>
  );
}

/** One removable chip per active span filter, and Clear all for two or more. */
export function SpanFilterChips({
  value,
  onChange,
  onOpenChange,
}: Pick<SpanFiltersProps, "value" | "onChange" | "onOpenChange">) {
  const kindNames = value.kinds.map(spanKindLabel).join(", ");
  const chips = [
    value.status !== "all" && {
      key: "status",
      name: "Status",
      value: STATUS_LABEL[value.status],
      remove: () => onChange({ ...value, status: "all" }),
    },
    value.kinds.length > 0 && {
      key: "kind",
      name: "Kind",
      value: kindNames,
      remove: () => onChange({ ...value, kinds: [] }),
    },
  ].filter(Boolean) as {
    key: string;
    name: string;
    value: string;
    remove: () => void;
  }[];

  // While the row collapses away, keep showing the chips it had, but disabled: their
  // callbacks hold the old filter, so removing one would bring a cleared filter back.
  const last = useRef(chips);
  if (chips.length > 0) last.current = chips;
  const exiting = chips.length === 0;
  const shown = exiting ? last.current : chips;

  return (
    <Collapse
      in={chips.length > 0}
      timeout={prefersReducedMotion() ? 0 : "auto"}
      unmountOnExit
    >
      <Stack
        direction="row"
        spacing={1}
        alignItems="center"
        flexWrap="wrap"
        useFlexGap
      >
        {shown.map((c) => (
          <FilterChip
            key={c.key}
            chip={{
              name: c.name,
              value: c.value,
              label: `${c.name} ${c.value}`,
            }}
            onOpen={() => onOpenChange(true)}
            onRemove={c.remove}
            disabled={exiting}
          />
        ))}
        {shown.length >= 2 && (
          <Button
            size="small"
            variant="text"
            disabled={exiting}
            onClick={() => onChange(NO_SPAN_FILTER)}
          >
            Clear all
          </Button>
        )}
      </Stack>
    </Collapse>
  );
}
