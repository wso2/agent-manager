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

import { useEffect, useRef, useState } from "react";
import { Box, Button, IconButton, Tooltip, Typography } from "@wso2/oxygen-ui";
import { Plus as Add, X as RemoveIcon } from "@wso2/oxygen-ui-icons-react";
import { TextInput } from "@agent-management-platform/views";
import { INPUT_LIMITS } from "@agent-management-platform/types";

/** Mirrors the backend label rules (utils/labels.go in agent-manager-service). */
export const MAX_LABELS_PER_RESOURCE = 10;
const LABEL_KEY_REGEX = /^[a-zA-Z0-9]([a-zA-Z0-9._-]*[a-zA-Z0-9])?$/;
const LABEL_VALUE_REGEX = /^([a-zA-Z0-9]([a-zA-Z0-9._-]*[a-zA-Z0-9])?)?$/;
const MAX_LABEL_LENGTH = 63;

export function validateLabelKey(key: string): string | undefined {
  if (!key) return "Key is required";
  if (key.length > MAX_LABEL_LENGTH)
    return `Key must be at most ${MAX_LABEL_LENGTH} characters`;
  if (!LABEL_KEY_REGEX.test(key))
    return "Use letters, digits, '.', '_' or '-', starting and ending with a letter or digit";
  return undefined;
}

export function validateLabelValue(value: string): string | undefined {
  if (value.length > MAX_LABEL_LENGTH)
    return `Value must be at most ${MAX_LABEL_LENGTH} characters`;
  if (!LABEL_VALUE_REGEX.test(value))
    return "Use letters, digits, '.', '_' or '-', starting and ending with a letter or digit";
  return undefined;
}

interface LabelsEditorProps {
  /** Current labels as a key/value map. */
  value: Record<string, string>;
  onChange: (labels: Record<string, string>) => void;
  disabled?: boolean;
  /** When true, the section title is hidden */
  hideTitle?: boolean;
  title?: string;
  description?: string;
}

interface LabelRow {
  id: number;
  key: string;
  value: string;
}

interface RowErrors {
  key?: string;
  value?: string;
}

let nextRowId = 0;
const toRows = (labels: Record<string, string>): LabelRow[] =>
  Object.entries(labels).map(([key, value]) => ({ id: nextRowId++, key, value }));

/**
 * Errors for each row. A row left completely empty has none: it is simply not a label
 * yet. A key used by an earlier row is a duplicate.
 */
function rowErrors(rows: LabelRow[]): RowErrors[] {
  const seen = new Set<string>();
  return rows.map((row) => {
    if (!row.key && !row.value) return {};
    const errors: RowErrors = {
      key:
        validateLabelKey(row.key) ??
        (seen.has(row.key) ? "A label with this key already exists" : undefined),
      value: validateLabelValue(row.value),
    };
    if (row.key) seen.add(row.key);
    return errors;
  });
}

/** The labels the rows describe: only the rows without errors, in order. */
function labelsOf(rows: LabelRow[], errors: RowErrors[]): Record<string, string> {
  const labels: Record<string, string> = {};
  rows.forEach((row, i) => {
    if (row.key && !errors[i].key && !errors[i].value) labels[row.key] = row.value;
  });
  return labels;
}

/**
 * Key/value label editor. Each label is a row of key and value fields that take
 * effect as they are typed; "Add label" adds an empty row and removing a row removes
 * its label. Rows use the same validation rules the backend enforces, and a row with
 * an error is left out of the labels until it is fixed.
 */
export const LabelsEditor = ({
  value,
  onChange,
  disabled = false,
  hideTitle = false,
  title = "Labels (Optional)",
  description = "Attach key/value labels to organize and filter resources.",
}: LabelsEditorProps) => {
  const [rows, setRows] = useState<LabelRow[]>(() => toRows(value));
  // The row whose key field takes focus: the one "Add label" just added.
  const [focusRowId, setFocusRowId] = useState<number | null>(null);
  // What this editor last reported. A `value` that differs came from outside (the
  // resource loaded, or the form was reset), so the rows start over from it.
  const lastReported = useRef(JSON.stringify(value));
  const serializedValue = JSON.stringify(value);
  useEffect(() => {
    if (serializedValue === lastReported.current) return;
    lastReported.current = serializedValue;
    setRows(toRows(JSON.parse(serializedValue) as Record<string, string>));
  }, [serializedValue]);

  const errors = rowErrors(rows);
  const atCapacity = rows.length >= MAX_LABELS_PER_RESOURCE;

  const update = (next: LabelRow[]) => {
    setRows(next);
    const labels = labelsOf(next, rowErrors(next));
    const serialized = JSON.stringify(labels);
    if (serialized === lastReported.current) return;
    lastReported.current = serialized;
    onChange(labels);
  };

  const handleAdd = () => {
    const row = { id: nextRowId++, key: "", value: "" };
    setFocusRowId(row.id);
    update([...rows, row]);
  };

  const handleChange = (id: number, field: "key" | "value", text: string) =>
    update(rows.map((row) => (row.id === id ? { ...row, [field]: text } : row)));

  const handleRemove = (id: number) => update(rows.filter((row) => row.id !== id));

  return (
    <Box display="flex" flexDirection="column" gap={1.5} width="100%">
      {!hideTitle && <Typography variant="h6">{title}</Typography>}
      <Typography variant="body2">{description}</Typography>

      {rows.map((row, i) => (
        <Box key={row.id} display="flex" gap={1} alignItems="flex-start">
          <Box flex={1} minWidth={0}>
            <TextInput
              maxLength={INPUT_LIMITS.KEY}
              hideCharacterCount
              size="small"
              value={row.key}
              onChange={(e) => handleChange(row.id, "key", e.target.value)}
              placeholder="Key, e.g. env"
              autoFocus={row.id === focusRowId}
              error={!!errors[i].key}
              helperText={errors[i].key}
              disabled={disabled}
              slotProps={{ htmlInput: { "aria-label": `Label ${i + 1} key` } }}
            />
          </Box>
          <Box flex={1} minWidth={0}>
            <TextInput
              maxLength={INPUT_LIMITS.VALUE}
              hideCharacterCount
              size="small"
              value={row.value}
              onChange={(e) => handleChange(row.id, "value", e.target.value)}
              placeholder="Value, e.g. production"
              error={!!errors[i].value}
              helperText={errors[i].value}
              disabled={disabled}
              slotProps={{ htmlInput: { "aria-label": `Label ${i + 1} value` } }}
            />
          </Box>
          {!disabled && (
            // Lines the button up with the field, whose helper text may grow below it.
            <Box pt={0.5}>
              <Tooltip title="Remove label">
                <IconButton
                  size="small"
                  aria-label={`Remove label ${i + 1}`}
                  onClick={() => handleRemove(row.id)}
                >
                  <RemoveIcon size={18} />
                </IconButton>
              </Tooltip>
            </Box>
          )}
        </Box>
      ))}

      {!disabled && (
        <Box display="flex" justifyContent="flex-start">
          <Tooltip
            title={
              atCapacity ? `At most ${MAX_LABELS_PER_RESOURCE} labels per resource` : ""
            }
          >
            {/* A span, so the tooltip still shows while the button is disabled. */}
            <span>
              <Button
                startIcon={<Add size={16} />}
                variant="outlined"
                color="primary"
                size="small"
                onClick={handleAdd}
                disabled={atCapacity}
              >
                Add label
              </Button>
            </span>
          </Tooltip>
        </Box>
      )}
    </Box>
  );
};
