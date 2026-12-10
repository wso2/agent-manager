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
  type EvaluatorConfigParam,
  type EvaluatorResponse,
  INPUT_LIMITS,
} from "@agent-management-platform/types";
import {
  DrawerWrapper,
  DrawerHeader,
  DrawerContent,
} from "@agent-management-platform/views";
import {
  Box,
  Button,
  Chip,
  Form,
  IconButton,
  MenuItem,
  Slider,
  Stack,
  Switch,
  TextField,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { Plus, Trash, Book } from "@wso2/oxygen-ui-icons-react";
import { useCallback, useEffect, useMemo, useState } from "react";
import {
  useConfirmationDialog,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";

interface EvaluatorDetailsDrawerProps {
  evaluator: EvaluatorResponse | null;
  open: boolean;
  onClose: () => void;
  isSelected: boolean;
  onAdd: (config: Record<string, unknown>) => void;
  onRemove: () => void;
  initialConfig?: Record<string, unknown>;
  providerTemplate?: string;
}

function keyToDisplay(key: string): string {
  return key
    .replace(/([A-Z])/g, " $1") // Add space before capital letters
    .replace(/[_-]+/g, " ") // Replace underscores and hyphens with space
    .replace(/\s+/g, " ") // Replace multiple spaces with a single space
    .trim() // Trim leading and trailing spaces
    .replace(/^./, (str) => str.toUpperCase()); // Capitalize the first letter
}

interface ConfigParamFieldProps {
  param: EvaluatorConfigParam;
  value: unknown;
  onChange: (value: unknown) => void;
  error?: string;
  disabledReason?: string;
}

function ConfigParamField({
  param,
  value,
  onChange,
  error,
  disabledReason,
}: ConfigParamFieldProps) {
  const { description, key, required, type, enumValues, max, min } = param;
  const helperText = error ? error : description || "No description provided.";
  const label = keyToDisplay(key);
  const labelWithRequired = required ? `* ${label}` : label;

  if (disabledReason) {
    return (
      <Tooltip title={disabledReason} describeChild>
        <Box
          tabIndex={0}
          role="group"
          aria-label={`${label} setting unavailable`}
        >
          <Form.ElementWrapper label={label} name={key}>
            <TextField
              fullWidth
              disabled
              value={value ?? ""}
              type={
                type === "float" || type === "number" || type === "integer"
                  ? "number"
                  : "text"
              }
              helperText="Uses the provider’s default sampling behavior."
              sx={{ pointerEvents: "none" }}
            />
          </Form.ElementWrapper>
        </Box>
      </Tooltip>
    );
  }

  if (type === "enum" || (enumValues?.length ?? 0) > 0) {
    const selectValue = typeof value === "string" ? value : "";
    return (
      <Form.ElementWrapper label={labelWithRequired} name={key}>
        <TextField
          select
          value={selectValue}
          required={required}
          error={!!error}
          helperText={helperText}
          onChange={(event) => onChange(event.target.value)}
        >
          {!required && <MenuItem value="">Select a value</MenuItem>}
          {(enumValues ?? []).map((option) => (
            <MenuItem key={option} value={option}>
              {option}
            </MenuItem>
          ))}
        </TextField>
      </Form.ElementWrapper>
    );
  }

  if (type === "boolean") {
    const checked = typeof value === "boolean" ? value : false;
    return (
      <Form.ElementWrapper label={labelWithRequired} name={key}>
        <Stack direction="row" alignItems="center" spacing={1}>
          <Switch
            checked={checked}
            onChange={(_, nextChecked) => onChange(nextChecked)}
          />
          <Typography variant="caption" color="text.secondary">
            {helperText}
          </Typography>
        </Stack>
      </Form.ElementWrapper>
    );
  }

  if (type === "integer") {
    const numericValue = typeof value === "number" ? value : undefined;
    if (min !== undefined && max !== undefined) {
      const sliderValue = numericValue ?? min;
      return (
        <Form.ElementWrapper label={labelWithRequired} name={key}>
          <Stack spacing={1}>
            <Slider
              value={sliderValue}
              min={min}
              max={max}
              step={1}
              valueLabelDisplay="auto"
              onChange={(_, sliderValue_local) => {
                const nextValue = Array.isArray(sliderValue_local)
                  ? sliderValue_local[0]
                  : sliderValue_local;
                onChange(nextValue);
              }}
            />
            <Typography variant="caption" color="text.secondary">
              {helperText}
            </Typography>
          </Stack>
        </Form.ElementWrapper>
      );
    }
    return (
      <Form.ElementWrapper label={labelWithRequired} name={key}>
        <TextField
          fullWidth
          type="number"
          value={numericValue ?? ""}
          slotProps={{
            input: {
              inputProps: {
                min,
                max,
                step: 1,
              },
            },
          }}
          required={required}
          error={!!error}
          helperText={helperText}
          onChange={(event) => {
            const raw = event.target.value;
            if (raw === "") {
              onChange(undefined);
              return;
            }
            const nextValue = Number(raw);
            // A schema that forbids negatives should not let one be typed at
            // all. The confirm-time check still covers paste and stored values.
            if (min !== undefined && min >= 0 && nextValue < 0) {
              return;
            }
            onChange(nextValue);
          }}
        />
      </Form.ElementWrapper>
    );
  }

  if (type === "float" || type === "number") {
    const numericValue = typeof value === "number" ? value : undefined;
    if (min !== undefined && max !== undefined) {
      const sliderStep = Math.max((max - min) / 100, 0.01);
      const sliderValue = numericValue ?? min ?? max ?? 0;
      return (
        <Form.ElementWrapper label={labelWithRequired} name={key}>
          <Stack spacing={1}>
            <Slider
              value={sliderValue}
              min={min}
              max={max}
              step={sliderStep}
              valueLabelDisplay="auto"
              onChange={(_, sliderValue_local) => {
                const nextValue = Array.isArray(sliderValue_local)
                  ? sliderValue_local[0]
                  : sliderValue_local;
                onChange(
                  typeof nextValue === "number" ? nextValue : Number(nextValue),
                );
              }}
            />
            <Typography variant="caption" color="text.secondary">
              {helperText}
            </Typography>
          </Stack>
        </Form.ElementWrapper>
      );
    }
    return (
      <Form.ElementWrapper label={labelWithRequired} name={key}>
        <TextField
          type="number"
          value={numericValue ?? ""}
          slotProps={{
            input: {
              inputProps: {
                min,
                max,
                step: 0.01,
              },
            },
          }}
          required={required}
          error={!!error}
          helperText={helperText}
          onChange={(event) => {
            const raw = event.target.value;
            if (raw === "") {
              onChange(undefined);
              return;
            }
            const nextValue = Number(raw);
            // A schema that forbids negatives should not let one be typed at
            // all. The confirm-time check still covers paste and stored values.
            if (min !== undefined && min >= 0 && nextValue < 0) {
              return;
            }
            onChange(nextValue);
          }}
        />
      </Form.ElementWrapper>
    );
  }

  if (type === "array") {
    const entries =
      Array.isArray(value) && (value as string[]).length
        ? (value as string[])
        : [""];
    const canRemove = entries.length > 1;
    return (
      <Form.ElementWrapper label={labelWithRequired} name={key}>
        <Stack spacing={2} pt={2}>
          {entries.map((entryValue, index) => (
            <Stack
              key={`${key}-${index}`}
              direction="row"
              spacing={1}
              alignItems="center"
            >
              <TextField
                slotProps={{ htmlInput: { maxLength: INPUT_LIMITS.VALUE } }}
                fullWidth
                value={entryValue}
                placeholder={`Value ${index + 1}`}
                onChange={(event) => {
                  const next = [...entries];
                  next[index] = event.target.value;
                  onChange(next);
                }}
              />
              <Tooltip
                title={
                  canRemove ? "Remove value" : "At least one value is required"
                }
              >
                <span>
                  <IconButton
                    size="small"
                    color="error"
                    disabled={!canRemove}
                    onClick={() => {
                      if (!canRemove) {
                        return;
                      }
                      const next = entries.filter(
                        (_, itemIndex) => itemIndex !== index,
                      );
                      onChange(next.length ? next : [""]);
                    }}
                  >
                    <Trash size={16} />
                  </IconButton>
                </span>
              </Tooltip>
            </Stack>
          ))}
          <Box>
            <Button
              variant="outlined"
              size="small"
              startIcon={<Plus size={16} />}
              onClick={() => onChange([...entries, ""])}
            >
              Add another value
            </Button>
          </Box>
          <Typography variant="caption" color="text.secondary">
            {helperText}
          </Typography>
        </Stack>
      </Form.ElementWrapper>
    );
  }

  if (type === "string") {
    const textValue =
      typeof value === "string"
        ? value
        : value !== undefined && value !== null
          ? String(value)
          : "";
    return (
      <Form.ElementWrapper label={labelWithRequired} name={key}>
        <TextField
          slotProps={{ htmlInput: { maxLength: INPUT_LIMITS.VALUE } }}
          value={textValue}
          required={required}
          error={!!error}
          helperText={helperText}
          onChange={(event) => onChange(event.target.value)}
        />
      </Form.ElementWrapper>
    );
  }

  return (
    <Box sx={{ border: 1, borderColor: "divider", borderRadius: 1, p: 1.5 }}>
      <Typography variant="body2" fontWeight={600}>
        {label} ({type})
        {required && (
          <Typography component="span" color="error" sx={{ ml: 0.5 }}>
            *
          </Typography>
        )}
      </Typography>
      <Typography variant="caption" color="text.secondary">
        {helperText}
      </Typography>
    </Box>
  );
}

function getInitialValue(
  param: EvaluatorConfigParam,
  existing?: unknown,
): unknown {
  if (existing !== undefined) {
    return existing;
  }
  if (param.default !== undefined) {
    return param.default;
  }
  switch (param.type) {
    case "boolean":
      return false;
    case "integer":
    case "float":
    case "number":
      if (param.min !== undefined) {
        return param.min;
      }
      if (param.max !== undefined) {
        return param.max;
      }
      return 0;
    case "array":
      return [];
    default:
      return "";
  }
}

export function EvaluatorDetailsDrawer({
  evaluator,
  open,
  onClose,
  isSelected,
  onAdd,
  onRemove,
  initialConfig,
  providerTemplate,
}: EvaluatorDetailsDrawerProps) {
  const [configValues, setConfigValues] = useState<Record<string, unknown>>({});
  const [savedConfig, setSavedConfig] = useState<Record<string, unknown>>({});
  const [validationErrors, setValidationErrors] = useState<
    Record<string, string>
  >({});
  const { addConfirmation } = useConfirmationDialog();

  const isLlmJudge = evaluator?.type === "llm_judge";
  const omitTemperature = isLlmJudge && providerTemplate === "anthropic";

  useEffect(() => {
    if (!evaluator) {
      setConfigValues({});
      setSavedConfig({});
      setValidationErrors({});
      return;
    }
    const nextConfig: Record<string, unknown> = {};
    (evaluator.configSchema ?? []).forEach((param) => {
      nextConfig[param.key] = getInitialValue(
        param,
        initialConfig?.[param.key],
      );
    });
    setConfigValues(nextConfig);
    setSavedConfig(nextConfig);
    setValidationErrors({});
  }, [open, initialConfig, evaluator]);

  const isDirty = useMemo(
    () => JSON.stringify(configValues) !== JSON.stringify(savedConfig),
    [configValues, savedConfig],
  );
  useUnsavedChangesGuard(open && isDirty);

  const handleRequestClose = useCallback(() => {
    if (!isDirty) {
      onClose();
      return;
    }
    addConfirmation({
      analytics: { entity: "evaluator", action: "discard-changes" },
      title: "Discard unsaved changes?",
      description:
        "You have unsaved changes in this evaluator's configuration. Closing now will discard them.",
      confirmButtonText: "Discard changes",
      confirmButtonColor: "error",
      onConfirm: onClose,
    });
  }, [addConfirmation, isDirty, onClose]);

  const handleConfigChange = useCallback((key: string, value: unknown) => {
    setConfigValues((prev) => ({ ...prev, [key]: value }));
    setValidationErrors((prev) => {
      if (!prev[key]) return prev;
      const next = { ...prev };
      delete next[key];
      return next;
    });
  }, []);

  const handleConfirmSelection = useCallback(() => {
    const errors: Record<string, string> = {};
    (evaluator?.configSchema ?? []).forEach((param) => {
      const value = configValues[param.key];
      if (omitTemperature && param.key === "temperature") return;
      const isEmpty =
        value === undefined ||
        value === null ||
        (typeof value === "string" && value.trim() === "") ||
        (Array.isArray(value) &&
          (value.length === 0 ||
            value.every(
              (item: unknown) => typeof item === "string" && item.trim() === "",
            )));
      if (param.required && isEmpty) {
        errors[param.key] = `${keyToDisplay(param.key)} is required`;
        return;
      }
      if (
        !isEmpty &&
        (param.type === "integer" ||
          param.type === "float" ||
          param.type === "number")
      ) {
        const numberValue = typeof value === "number" ? value : Number(value);
        if (!Number.isFinite(numberValue)) {
          errors[param.key] = `${keyToDisplay(param.key)} must be a number`;
        } else if (param.type === "integer" && !Number.isInteger(numberValue)) {
          errors[param.key] = `${keyToDisplay(param.key)} must be an integer`;
        } else if (param.min !== undefined && numberValue < param.min) {
          errors[param.key] =
            `${keyToDisplay(param.key)} must be at least ${param.min}`;
        } else if (param.max !== undefined && numberValue > param.max) {
          errors[param.key] =
            `${keyToDisplay(param.key)} must be at most ${param.max}`;
        }
      }
    });
    if (Object.keys(errors).length > 0) {
      setValidationErrors(errors);
      return;
    }
    setValidationErrors({});
    const filteredConfig = Object.fromEntries(
      Object.entries(configValues).map(([key, value]) => [
        key,
        Array.isArray(value)
          ? (value as unknown[]).filter(
              (v) => !(typeof v === "string" && v.trim() === ""),
            )
          : value,
      ]),
    );
    onAdd(filteredConfig);
    setConfigValues(filteredConfig);
    setSavedConfig(filteredConfig);
  }, [configValues, evaluator, onAdd, omitTemperature]);

  // Sort config params: "model" always first, rest in original order
  const configSchema = useMemo(() => {
    const schema = evaluator?.configSchema ?? [];
    const modelIdx = schema.findIndex((p) => p.key === "model");
    if (modelIdx <= 0) return schema;
    return [
      schema[modelIdx],
      ...schema.slice(0, modelIdx),
      ...schema.slice(modelIdx + 1),
    ];
  }, [evaluator]);

  return (
    <DrawerWrapper open={open} onClose={handleRequestClose} maxWidth={520}>
      <DrawerHeader
        title={`${evaluator?.displayName} v${evaluator?.version ?? "n/a"}`}
        onClose={handleRequestClose}
        icon={<Book size={24} />}
      />
      <DrawerContent>
        <Stack spacing={3} direction="row">
          {evaluator && (
            <Stack spacing={3} width="100%">
              <Stack spacing={1}>
                <Typography variant="caption">
                  {evaluator.description}
                </Typography>
              </Stack>

              <Stack direction="row" spacing={1} flexWrap="wrap">
                {(evaluator.tags ?? []).map((tag) => (
                  <Chip key={tag} size="small" label={tag} variant="outlined" />
                ))}
                {(!evaluator.tags || evaluator.tags.length === 0) && (
                  <Typography variant="caption" color="text.secondary">
                    No tags provided for this evaluator.
                  </Typography>
                )}
              </Stack>

              <Stack spacing={1} width="100%">
                <Typography variant="subtitle2">
                  Configuration Parameters
                </Typography>
                {isLlmJudge && (
                  <Typography variant="caption" color="text.secondary">
                    LLM judges call the organization&apos;s judge connection.
                  </Typography>
                )}
                {configSchema.length > 0 ? (
                  <Form.Stack flexGrow={1} width="100%">
                    {configSchema.map((param) => (
                      <Form.Section key={param.key}>
                        <ConfigParamField
                          disabledReason={
                            omitTemperature && param.key === "temperature"
                              ? "Temperature settings aren’t supported by the Anthropic provider. Anthropic’s default sampling behavior will be used instead." +
                                (evaluator.isBuiltin === false
                                  ? " Your saved temperature value is retained for providers that support it."
                                  : "")
                              : undefined
                          }
                          param={param}
                          value={configValues[param.key]}
                          onChange={(nextValue) =>
                            handleConfigChange(param.key, nextValue)
                          }
                          error={validationErrors[param.key]}
                        />
                      </Form.Section>
                    ))}
                  </Form.Stack>
                ) : (
                  !isLlmJudge && (
                    <Typography variant="caption" color="text.secondary">
                      This evaluator does not require additional configuration.
                    </Typography>
                  )
                )}
              </Stack>

              <Stack direction="row" justifyContent="flex-end" spacing={1}>
                <Button variant="text" onClick={handleRequestClose}>
                  Close
                </Button>
                {isSelected && (
                  <Button variant="outlined" color="error" onClick={onRemove}>
                    Remove
                  </Button>
                )}
                <Button
                  variant="contained"
                  color="primary"
                  onClick={handleConfirmSelection}
                >
                  {isSelected ? "Save changes" : "Add evaluator"}
                </Button>
              </Stack>
            </Stack>
          )}
        </Stack>
      </DrawerContent>
    </DrawerWrapper>
  );
}

export default EvaluatorDetailsDrawer;
