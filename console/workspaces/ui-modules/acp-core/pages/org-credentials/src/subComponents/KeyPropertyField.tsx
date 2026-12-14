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

import {
  Box,
  Button,
  Checkbox,
  FormControl,
  FormControlLabel,
  FormGroup,
  FormHelperText,
  FormLabel,
  IconButton,
  MenuItem,
  Stack,
  Switch,
  Tooltip,
} from "@wso2/oxygen-ui";
import { Plus, Trash } from "@wso2/oxygen-ui-icons-react";
import { TextInput } from "@agent-management-platform/views";
import type { IdentityProviderKeyProperty } from "@agent-management-platform/types";
import type { KeyPropertyValue } from "../form/keyProperties";

interface KeyPropertyFieldProps {
  property: IdentityProviderKeyProperty;
  value: KeyPropertyValue;
  required: boolean;
  error?: string;
  disabled?: boolean;
  onChange: (value: KeyPropertyValue) => void;
}

const DEFAULT_CHOICE = "__default__";

const PLACEHOLDERS: Partial<Record<IdentityProviderKeyProperty["type"], string>> = {
  uri: "e.g. https://app.example.com",
  number: "e.g. 3600",
};

/** An example value for a text property, by what it holds. */
const TEXT_PLACEHOLDERS: Record<string, string> = {
  client_name: "e.g. Orders service",
  consumerKey: "e.g. 7f3c2a9b1e4d4c6f",
  software_id: "e.g. orders-service",
  software_version: "e.g. 1.0.0",
};

/** A placeholder for one entry of a list, by what the list holds. */
function entryPlaceholder(name: string): string {
  if (name.endsWith("_uris")) return "e.g. https://app.example.com/callback";
  if (name === "contacts") return "e.g. team@example.com";
  if (name === "scope") return "e.g. orders:read";
  return "Enter a value";
}

/** A property of an OAuth2 key, rendered for its declared type. */
export function KeyPropertyField({
  property: p,
  value,
  required,
  error,
  disabled,
  onChange,
}: KeyPropertyFieldProps) {
  const id = `oauth2-key-${p.name}`;
  // A property with a declared default always holds a value, so it is not marked optional.
  const label = required || p.default !== undefined ? p.label : `${p.label} (optional)`;
  const helperText = error ?? p.description;

  if (p.type === "boolean") {
    return (
      <FormControl>
        <FormControlLabel
          control={
            <Switch
              id={id}
              checked={value === true}
              disabled={disabled}
              onChange={(_, v) => onChange(v)}
            />
          }
          label={p.label}
        />
        {helperText && <FormHelperText error={!!error}>{helperText}</FormHelperText>}
      </FormControl>
    );
  }

  // A few fixed choices: every one visible, ticked or not.
  if (p.type === "multiselect") {
    const chosen = Array.isArray(value) ? value : [];
    // A stored value the identity provider no longer offers stays visible, ticked, so it can be
    // cleared: the form refuses to save it (keyPropertyErrors).
    const options = withStaleOptions(p.options ?? [], chosen);
    return (
      <FormControl component="fieldset" fullWidth>
        <FormLabel component="legend" focused={false}>{label}</FormLabel>
        <FormGroup row>
          {options.map((o) => (
            <FormControlLabel
              key={o.value}
              label={o.label}
              control={
                <Checkbox
                  size="small"
                  checked={chosen.includes(o.value)}
                  disabled={disabled}
                  onChange={(_, on) =>
                    onChange(
                      options
                        .map((x) => x.value)
                        .filter((v) => (v === o.value ? on : chosen.includes(v))),
                    )
                  }
                />
              }
            />
          ))}
        </FormGroup>
        {helperText && <FormHelperText error={!!error}>{helperText}</FormHelperText>}
      </FormControl>
    );
  }

  // Free-form entries, one row each: callback URLs, contacts, scopes.
  if (p.type === "string_list") {
    const rows = Array.isArray(value) && value.length ? value : [""];
    const set = (next: string[]) => onChange(next);
    return (
      <FormControl fullWidth>
        <FormLabel htmlFor={`${id}-0`} focused={false}>{label}</FormLabel>
        <Stack spacing={1}>
          {rows.map((row, index) => (
            <Stack key={index} direction="row" spacing={1} alignItems="center">
              <TextInput
                id={`${id}-${index}`}
                size="small"
                fullWidth
                value={row}
                placeholder={entryPlaceholder(p.name)}
                // The label above names the first row only; each row names itself.
                slotProps={{ htmlInput: { "aria-label": `${p.label} ${index + 1}` } }}
                disabled={disabled}
                error={!!error}
                onChange={(e) => set(rows.map((r, i) => (i === index ? e.target.value : r)))}
              />
              <Tooltip title="Remove">
                <span>
                  <IconButton
                    size="small"
                    aria-label={`Remove ${p.label.toLowerCase()} ${index + 1}`}
                    disabled={disabled || (rows.length === 1 && row === "")}
                    onClick={() => set(rows.filter((_, i) => i !== index))}
                  >
                    <Trash size={16} />
                  </IconButton>
                </span>
              </Tooltip>
            </Stack>
          ))}
          {/* In the rows' stack, so it sits the same gap below the last row as rows do. */}
          <Box>
            <Button
              size="small"
              variant="outlined"
              startIcon={<Plus size={14} />}
              disabled={disabled}
              onClick={() => set([...rows, ""])}
            >
              Add
            </Button>
          </Box>
        </Stack>
        {helperText && <FormHelperText error={!!error}>{helperText}</FormHelperText>}
      </FormControl>
    );
  }

  const text = typeof value === "string" ? value : "";
  // An optional select's empty choice is a sentinel: MUI renders an empty-string value as no
  // selection at all, hiding the choice's label.
  const selectValue = p.type === "select" && text === "" ? DEFAULT_CHOICE : text;
  return (
    <TextInput
      id={id}
      label={label}
      size="small"
      select={p.type === "select"}
      type={p.type === "number" ? "number" : "text"}
      placeholder={PLACEHOLDERS[p.type] ?? TEXT_PLACEHOLDERS[p.name] ?? "e.g. value"}
      value={selectValue}
      onChange={(e) => onChange(p.type === "select" && e.target.value === DEFAULT_CHOICE ? "" : e.target.value)}
      error={!!error}
      helperText={helperText}
      disabled={disabled}
    >
      {p.type === "select" && !required && p.default === undefined && (
        <MenuItem value={DEFAULT_CHOICE}>— None —</MenuItem>
      )}
      {p.type === "select" &&
        withStaleOptions(p.options ?? [], text ? [text] : []).map((o) => (
          <MenuItem key={o.value} value={o.value}>
            {o.label}
          </MenuItem>
        ))}
    </TextInput>
  );
}

/** options, then each chosen value they no longer hold, labelled as no longer offered. */
function withStaleOptions(
  options: { value: string; label: string }[],
  chosen: string[],
): { value: string; label: string }[] {
  const stale = chosen.filter((v) => !options.some((o) => o.value === v));
  return [...options, ...stale.map((v) => ({ value: v, label: `${v} (no longer offered)` }))];
}
