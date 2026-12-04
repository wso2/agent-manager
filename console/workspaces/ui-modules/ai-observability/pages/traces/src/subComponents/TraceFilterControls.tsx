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

import React, { useId } from "react";
import { isValid } from "date-fns";
import type { TraceListTimeRange } from "@agent-management-platform/types";
import { MAX_CUSTOM_RANGE_MS, TIME_RANGE_OPTIONS } from "@agent-management-platform/views";
import {
  AdapterDateFns,
  DatePickers,
  Form,
  FormHelperText,
  InputAdornment,
  Stack,
  TextField,
  ToggleButton,
  ToggleButtonGroup,
  Typography,
} from "@wso2/oxygen-ui";
import {
  MAX_TEXT_FILTER_LENGTH,
  THRESHOLDS,
  type ThresholdKey,
  type TraceFilterDraft,
  customError,
} from "../traceFilters";
import {
  type TraceTime,
  type TraceTimeDraft,
  customTimeDraft,
  isAppliedTime,
  presetMs,
  timeDraftError,
  timeRangeLabel,
} from "../traceTime";

const ANY = "any";
const CUSTOM = "custom";

export interface FilterSectionProps {
  title: string;
  children: React.ReactNode;
}

/** A titled group of drawer fields. */
export const FilterSection: React.FC<FilterSectionProps> = ({ title, children }) => (
  <Stack component="section" spacing={1.5}>
    <Typography variant="subtitle2" component="h3" sx={{ fontWeight: 600 }}>
      {title}
    </Typography>
    {children}
  </Stack>
);

export interface ThresholdFieldProps {
  thresholdKey: ThresholdKey;
  draft: TraceFilterDraft;
  onDraftChange: (draft: TraceFilterDraft) => void;
  onSubmit: () => void;
}

export interface PillGroupProps {
  options: { value: string; label: string }[];
  value: string;
  onChange: (value: string) => void;
  "aria-label"?: string;
  "aria-labelledby"?: string;
}

/** One-choice pills that wrap; a click on the selected pill keeps it. */
export const PillGroup: React.FC<PillGroupProps> = ({ options, value, onChange, ...aria }) => (
  <ToggleButtonGroup
    exclusive
    size="small"
    color="primary"
    value={value}
    {...aria}
    onChange={(_, next: string | null) => {
      if (next !== null) onChange(next);
    }}
    sx={{
      flexWrap: "wrap",
      gap: 0.75,
      "& .MuiToggleButton-root": {
        px: 1.5,
        py: 0.25,
        ml: 0,
        border: 1,
        borderColor: "divider",
        borderRadius: 999,
        textTransform: "none",
      },
      "& .MuiToggleButton-root.Mui-selected": { borderColor: "primary.main" },
    }}
  >
    {options.map((o) => (
      <ToggleButton key={o.value} value={o.value}>
        {o.label}
      </ToggleButton>
    ))}
  </ToggleButtonGroup>
);

/** Pills for Any, the presets and Custom; Custom opens a number field under them. */
export const ThresholdField: React.FC<ThresholdFieldProps> = ({
  thresholdKey: key,
  draft,
  onDraftChange,
  onSubmit,
}) => {
  const labelId = useId();
  const spec = THRESHOLDS[key];
  const value = draft.filters[key];
  const customText = draft.custom[key];
  const error = customError(draft, key);
  // A non-preset value, from the URL or an applied custom value, gets its own pill.
  const values = value === undefined || spec.presets.includes(value)
    ? spec.presets
    : [...spec.presets, value].sort((a, b) => a - b);
  const options = [
    { value: ANY, label: "Any" },
    ...values.map((n) => ({ value: String(n), label: spec.format(n) })),
    { value: CUSTOM, label: "Custom" },
  ];
  const selected = customText !== undefined ? CUSTOM : value === undefined ? ANY : String(value);

  /** Picks Any or a value and leaves Custom. */
  const pick = (next?: number) => {
    const custom = { ...draft.custom };
    delete custom[key];
    onDraftChange({ ...draft, filters: { ...draft.filters, [key]: next }, custom });
  };
  /** Sets the custom field's text. */
  const setCustom = (text: string) =>
    onDraftChange({ ...draft, custom: { ...draft.custom, [key]: text } });

  return (
    <Stack spacing={0.75}>
      <Typography id={labelId} variant="body2" color="text.secondary">
        {spec.label}
      </Typography>
      <PillGroup
        options={options}
        value={selected}
        aria-labelledby={labelId}
        onChange={(next) => {
          if (next === CUSTOM) setCustom(value === undefined ? "" : spec.inputValue(value));
          else pick(next === ANY ? undefined : Number(next));
        }}
      />
      {customText !== undefined && (
        <TextField
          size="small"
          autoFocus
          value={customText}
          error={!!error}
          helperText={error}
          onChange={(e) => setCustom(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter") onSubmit();
          }}
          slotProps={{
            htmlInput: {
              "aria-label": `Custom ${spec.label.toLowerCase()}`,
              inputMode: spec.unit ? "decimal" : "numeric",
            },
            input: spec.unit
              ? { endAdornment: <InputAdornment position="end">{spec.unit}</InputAdornment> }
              : undefined,
          }}
          sx={{ maxWidth: 160 }}
        />
      )}
    </Stack>
  );
};

export interface FilterTextFieldProps {
  label: string;
  placeholder: string;
  value?: string;
  monospace?: boolean;
  disabled?: boolean;
  onChange: (value: string) => void;
  onSubmit: () => void;
}

/** A labelled text field; Enter submits the drawer. */
export const FilterTextField: React.FC<FilterTextFieldProps> = ({
  label,
  placeholder,
  value,
  monospace = false,
  disabled = false,
  onChange,
  onSubmit,
}) => {
  const id = useId();
  return (
    <Stack spacing={0.75}>
      <Typography component="label" htmlFor={id} variant="body2" color="text.secondary">
        {label}
      </Typography>
      <TextField
        id={id}
        size="small"
        fullWidth
        placeholder={placeholder}
        value={value ?? ""}
        disabled={disabled}
        onChange={(e) => onChange(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter") onSubmit();
        }}
        slotProps={{ htmlInput: { maxLength: MAX_TEXT_FILTER_LENGTH } }}
        sx={monospace ? { "& input": { fontFamily: "monospace" } } : undefined}
      />
    </Stack>
  );
};

export interface TimeRangeFieldProps {
  time: TraceTimeDraft;
  /** The list's window; the pickers check only a window that differs from it. */
  applied: TraceTime;
  onChange: (time: TraceTimeDraft) => void;
}

/** One picker of the custom window, labelled above as on the header's time picker. */
const TimePicker: React.FC<{
  label: string;
  value: Date | null;
  min?: Date;
  max?: Date;
  onChange: (value: Date | null) => void;
}> = ({ label, value, min, max, onChange }) => {
  const id = useId();
  return (
    <Form.ElementWrapper label={label} name={id}>
      <DatePickers.DateTimePicker
        value={value}
        onChange={onChange}
        minDateTime={min}
        maxDateTime={max}
        slotProps={{ textField: { id, size: "small", fullWidth: true } }}
      />
    </Form.ElementWrapper>
  );
};

/** Pills for the presets and Custom; Custom opens a start and an end picker under them. */
export const TimeRangeField: React.FC<TimeRangeFieldProps> = ({ time, applied, onChange }) => {
  const preset = "preset" in time ? time.preset : undefined;
  // A pasted preset the panel doesn't offer, such as 3h, gets its own pill in length order.
  const presets = preset && !TIME_RANGE_OPTIONS.some((o) => o.value === preset)
    ? [...TIME_RANGE_OPTIONS, { value: preset, label: timeRangeLabel(preset) }].sort(
      (a, b) => presetMs(a.value) - presetMs(b.value),
    )
    : TIME_RANGE_OPTIONS;
  const options = [...presets, { value: CUSTOM, label: "Custom" }];
  const now = new Date();
  const error = timeDraftError(time, applied);
  // The applied window isn't marked, even when a shared link set it past the 14 days.
  const checked = !isAppliedTime(time, applied);

  return (
    <Stack spacing={1.5}>
      <PillGroup
        aria-label="Time range"
        options={options}
        value={preset ?? CUSTOM}
        onChange={(next) =>
          onChange(
            next === CUSTOM ? customTimeDraft(time) : { preset: next as TraceListTimeRange },
          )}
      />
      {!("preset" in time) && (
        <Stack spacing={0.75}>
          <DatePickers.LocalizationProvider dateAdapter={AdapterDateFns}>
            <Stack direction={{ xs: "column", sm: "row" }} spacing={2}>
              <TimePicker
                label="Start"
                value={time.start}
                min={checked ? new Date(now.getTime() - MAX_CUSTOM_RANGE_MS) : undefined}
                max={checked ? now : undefined}
                onChange={(start) => onChange({ ...time, start })}
              />
              <TimePicker
                label="End"
                value={time.end}
                min={checked && time.start && isValid(time.start) ? time.start : undefined}
                max={checked ? now : undefined}
                onChange={(end) => onChange({ ...time, end })}
              />
            </Stack>
          </DatePickers.LocalizationProvider>
          {error && <FormHelperText error>{error}</FormHelperText>}
        </Stack>
      )}
    </Stack>
  );
};
