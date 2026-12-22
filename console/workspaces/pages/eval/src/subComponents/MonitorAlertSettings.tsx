/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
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
  Alert,
  Box,
  Button,
  Chip,
  Checkbox,
  FormControlLabel,
  Grid,
  IconButton,
  MenuItem,
  Stack,
  Switch,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { TextInput } from "@agent-management-platform/views";
import { useAvailableEventDestinations } from "@agent-management-platform/api-client";
import { Plus, Trash2 } from "@wso2/oxygen-ui-icons-react";
import type {
  MonitorEvaluator,
  MonitorScoreThreshold,
  MonitorAlertRequest,
  MonitorAlertResponse,
  ScoreThresholdAggregation,
  ScoreThresholdOperator,
} from "@agent-management-platform/types";

const MAX_THRESHOLDS = 20;
const MAX_CONSECUTIVE_BREACHES = 100;

const REMINDER_OPTIONS = [
  { minutes: 0, label: "Don't remind" },
  { minutes: 60, label: "Every hour" },
  { minutes: 6 * 60, label: "Every 6 hours" },
  { minutes: 12 * 60, label: "Every 12 hours" },
  { minutes: 24 * 60, label: "Every day" },
  { minutes: 3 * 24 * 60, label: "Every 3 days" },
  { minutes: 7 * 24 * 60, label: "Every 7 days" },
];

/** A threshold row being edited; the value is kept as typed. */
export interface ThresholdRow {
  key: number;
  evaluator: string;
  aggregation: ScoreThresholdAggregation;
  operator: ScoreThresholdOperator;
  value: string;
}

/** Shared alert settings for a monitor. */
export interface AlertSettingsValue {
  destinationIds: string[];
  notifyOnFailure: boolean;
  notifyOnSuccess: boolean;
  thresholds: ThresholdRow[];
  /** Runs in a row that must breach a threshold before it alerts, as typed. */
  consecutiveBreaches: string;
  /** How often a continuing breach alerts again; 0 never does. */
  reminderIntervalMinutes: number;
}

let nextRowKey = 0;

const toRow = (t: MonitorScoreThreshold): ThresholdRow => ({
  key: nextRowKey++,
  evaluator: t.evaluator,
  aggregation: t.aggregation,
  operator: t.operator,
  value: String(t.value),
});

const comparisonKey = (t: { evaluator: string; aggregation: string; operator: string }) =>
  `${t.evaluator}|${t.aggregation}|${t.operator}`;

/** Identifies a saved threshold, to mark the ones the latest run breached. */
export const thresholdKey = (t: MonitorScoreThreshold) => `${comparisonKey(t)}|${t.value}`;

/** New monitor alerts start with failures only. */
export function defaultAlertSettings(): AlertSettingsValue {
  return {
    destinationIds: [],
    notifyOnFailure: true,
    notifyOnSuccess: false,
    thresholds: [],
    consecutiveBreaches: "1",
    reminderIntervalMinutes: 0,
  };
}

export function alertSettingsFromResponse(alert: MonitorAlertResponse): AlertSettingsValue {
  return {
    destinationIds: alert.destinationIds ?? [],
    notifyOnFailure: alert.notifyOnFailure,
    notifyOnSuccess: alert.notifyOnSuccess,
    thresholds: alert.thresholds.map(toRow),
    consecutiveBreaches: String(alert.consecutiveBreaches ?? 1),
    reminderIntervalMinutes: alert.reminderIntervalMinutes ?? 0,
  };
}

const validConsecutiveBreaches = (typed: string) => {
  const n = Number(typed);
  return typed.trim() !== "" && Number.isInteger(n) && n >= 1 && n <= MAX_CONSECUTIVE_BREACHES;
};

export function toAlertRequest(value: AlertSettingsValue): MonitorAlertRequest {
  return {
    // Only shown, and so only checked, while there are thresholds.
    consecutiveBreaches: validConsecutiveBreaches(value.consecutiveBreaches)
      ? Number(value.consecutiveBreaches)
      : 1,
    reminderIntervalMinutes: value.reminderIntervalMinutes,
    destinationIds: value.destinationIds,
    notifyOnFailure: value.notifyOnFailure,
    notifyOnSuccess: value.notifyOnSuccess,
    thresholds: value.thresholds.map((r) => ({
      evaluator: r.evaluator,
      aggregation: r.aggregation,
      operator: r.operator,
      value: Number(r.value),
    })),
  };
}

export interface AlertSettingsErrors {
  rows: (string | undefined)[];
  /** Nothing would ever notify. */
  nothingSelected: boolean;
  destinationRequired: boolean;
  consecutiveBreaches: boolean;
}

/** Checks the settings against the monitor's evaluators. */
export function validateAlertSettings(
  value: AlertSettingsValue,
  evaluators: MonitorEvaluator[],
): AlertSettingsErrors {
  const names = new Set(evaluators.map((e) => e.displayName));
  const counts = new Map<string, number>();
  value.thresholds.forEach((r) =>
    counts.set(comparisonKey(r), (counts.get(comparisonKey(r)) ?? 0) + 1),
  );
  const rows = value.thresholds.map((r) => {
    if (!r.evaluator || !names.has(r.evaluator)) return "Choose one of the monitor's evaluators";
    const v = Number(r.value);
    if (r.value.trim() === "" || Number.isNaN(v) || v < 0 || v > 1) {
      return "Enter a value between 0 and 1";
    }
    if ((counts.get(comparisonKey(r)) ?? 0) > 1) return "Another threshold already checks this";
    return undefined;
  });
  return {
    rows,
    destinationRequired: value.destinationIds.length === 0,
    consecutiveBreaches:
      value.thresholds.length > 0 && !validConsecutiveBreaches(value.consecutiveBreaches),
    nothingSelected:
      !value.notifyOnFailure && !value.notifyOnSuccess && value.thresholds.length === 0,
  };
}

export function hasAlertSettingsErrors(errors: AlertSettingsErrors): boolean {
  return (
    errors.destinationRequired ||
    errors.nothingSelected ||
    errors.consecutiveBreaches ||
    errors.rows.some(Boolean)
  );
}

interface MonitorAlertSettingsProps {
  orgName?: string;
  projName?: string;
  agentName?: string;
  value: AlertSettingsValue;
  onChange: (value: AlertSettingsValue) => void;
  /** The monitor's evaluators, which thresholds can be set on. */
  evaluators: MonitorEvaluator[];
  /** Keys (thresholdKey) of the thresholds the latest run breached. */
  breached?: Set<string>;
  /** Show validation errors, once the user has tried to save. */
  showErrors: boolean;
  /** Show the settings without letting them be changed. */
  readOnly?: boolean;
}

/**
 * Shared alert conditions and organization destinations for a monitor.
 */
export function MonitorAlertSettings({
  orgName,
  projName,
  agentName,
  value,
  onChange,
  evaluators,
  breached,
  showErrors,
  readOnly = false,
}: MonitorAlertSettingsProps) {
  const errors = validateAlertSettings(value, evaluators);
  const destinations = useAvailableEventDestinations({ scope: "agent", orgName, projName, agentName });
  const available = destinations.data?.destinations ?? [];
  const unavailableIds = value.destinationIds.filter(
    (id) => !available.some((destination) => destination.id === id),
  );
  const selectedUnavailable = unavailableIds.length > 0;

  // A value saved through the API need not be one of the options.
  const reminderOptions = REMINDER_OPTIONS.some((o) => o.minutes === value.reminderIntervalMinutes)
    ? REMINDER_OPTIONS
    : [
        ...REMINDER_OPTIONS,
        {
          minutes: value.reminderIntervalMinutes,
          label: `Every ${value.reminderIntervalMinutes} minutes`,
        },
      ];

  const updateRow = (key: number, patch: Partial<ThresholdRow>) =>
    onChange({
      ...value,
      thresholds: value.thresholds.map((r) => (r.key === key ? { ...r, ...patch } : r)),
    });

  const addRow = () =>
    onChange({
      ...value,
      thresholds: [
        ...value.thresholds,
        {
          key: nextRowKey++,
          evaluator: evaluators[0]?.displayName ?? "",
          aggregation: "mean",
          operator: "below",
          value: "0.7",
        },
      ],
    });

  return (
    <Stack spacing={3}>
      <Grid container spacing={2}>
        <Grid size={{ xs: 12, xl: 8 }}>
          <TextInput
            select
            label="Destinations"
            value={value.destinationIds}
            disabled={readOnly || destinations.isLoading || !!destinations.error}
            onChange={(event) => {
              const picked = event.target.value as unknown as string | string[];
              onChange({
                ...value,
                destinationIds: typeof picked === "string" ? picked.split(",") : picked,
              });
            }}
            error={showErrors && errors.destinationRequired}
            helperText={
              showErrors && errors.destinationRequired
                ? "Select at least one destination."
                : "Alerts are sent to organization destinations available to this project."
            }
            slotProps={{
              select: {
                multiple: true,
                displayEmpty: true,
                renderValue: (selected) => {
                  const ids = selected as string[];
                  if (ids.length === 0) {
                    return (
                      <Typography color="text.secondary">
                        {destinations.isLoading ? "Loading destinations…" : "Select destinations"}
                      </Typography>
                    );
                  }
                  return (
                    <Box sx={{ display: "flex", flexWrap: "wrap", gap: 0.5 }}>
                      {ids.map((id) => (
                        <Chip
                          key={id}
                          size="small"
                          label={
                            available.find((d) => d.id === id)?.name ?? "Unavailable destination"
                          }
                        />
                      ))}
                    </Box>
                  );
                },
              },
            }}
          >
            {available.map((destination) => (
              <MenuItem key={destination.id} value={destination.id}>
                <Checkbox size="small" checked={value.destinationIds.includes(destination.id)} />
                {destination.name}
              </MenuItem>
            ))}
            {/* Listed so they can be unticked: otherwise nothing removes them. */}
            {!destinations.isLoading &&
              unavailableIds.map((id) => (
                <MenuItem key={id} value={id}>
                  <Checkbox size="small" checked />
                  Unavailable destination
                </MenuItem>
              ))}
          </TextInput>
        </Grid>
      </Grid>
      {destinations.error ? (
        <Alert severity="error">Could not load destinations. Try again before saving alert settings.</Alert>
      ) : !destinations.isLoading && available.length === 0 ? (
        <Alert severity="info">An organization administrator must make a destination available to this project.</Alert>
      ) : !destinations.isLoading && selectedUnavailable ? (
        <Alert severity="warning">A selected destination is no longer available. Remove it from Destinations before saving.</Alert>
      ) : null}
      <Stack spacing={1}>
        <Typography variant="subtitle2">Runs</Typography>
        <FormControlLabel
          control={
            <Switch
              disabled={readOnly}
              checked={value.notifyOnFailure}
              onChange={(e) => onChange({ ...value, notifyOnFailure: e.target.checked })}
            />
          }
          label="When a run fails or cannot start"
        />
        <FormControlLabel
          control={
            <Switch
              disabled={readOnly}
              checked={value.notifyOnSuccess}
              onChange={(e) => onChange({ ...value, notifyOnSuccess: e.target.checked })}
            />
          }
          label="Every time a run completes"
        />
      </Stack>

      <Stack spacing={1.5}>
        <Box>
          <Typography variant="subtitle2">Score thresholds</Typography>
          <Typography variant="body2" color="text.secondary">
            An alert is sent when a run&apos;s score crosses a threshold, and again when it is
            back within it, not on every run. Set reminders to hear about a score that stays
            outside its threshold. Scores range from 0 to 1.
          </Typography>
        </Box>
        {evaluators.length === 0 && (
          <Alert severity="info">Select evaluators to set score thresholds on them.</Alert>
        )}
        {value.thresholds.map((row, i) => {
          const error = showErrors ? errors.rows[i] : undefined;
          const isBreached = breached?.has(
            thresholdKey({
              evaluator: row.evaluator,
              aggregation: row.aggregation,
              operator: row.operator,
              value: Number(row.value),
            }),
          );
          return (
            <Stack key={row.key} spacing={0.5}>
              <Grid container spacing={1} sx={{ alignItems: "flex-start" }}>
                <Grid size={{ xs: 12, md: 5 }}>
                  <TextInput
                    select
                    label="Evaluator"
                    disabled={readOnly}
                    value={row.evaluator}
                    onChange={(e) => updateRow(row.key, { evaluator: e.target.value })}
                    error={!!error && error.includes("evaluators")}
                  >
                    {evaluators.map((ev) => (
                      <MenuItem key={ev.displayName} value={ev.displayName}>
                        {ev.displayName}
                      </MenuItem>
                    ))}
                  </TextInput>
                </Grid>
                <Grid size={{ xs: 6, md: 3 }}>
                  <TextInput
                    select
                    label="Alert when"
                    disabled={readOnly}
                    value={row.operator}
                    onChange={(e) =>
                      updateRow(row.key, { operator: e.target.value as ScoreThresholdOperator })
                    }
                  >
                    <MenuItem value="below">Below</MenuItem>
                    <MenuItem value="above">Above</MenuItem>
                  </TextInput>
                </Grid>
                <Grid size={{ xs: 5, md: 3 }}>
                  <TextInput
                    label="Value"
                    disabled={readOnly}
                    type="number"
                    placeholder="e.g. 0.7"
                    value={row.value}
                    onChange={(e) => updateRow(row.key, { value: e.target.value })}
                    error={!!error && error.includes("between")}
                    slotProps={{ htmlInput: { min: 0, max: 1, step: 0.05 } }}
                  />
                </Grid>
                {/* Below the field labels, level with the inputs. */}
                <Grid size={{ xs: 1 }} sx={{ pt: 3.5 }}>
                  <Tooltip title="Remove threshold">
                    <span>
                      <IconButton
                        aria-label="Remove threshold"
                        disabled={readOnly}
                        onClick={() =>
                          onChange({
                            ...value,
                            thresholds: value.thresholds.filter((r) => r.key !== row.key),
                          })
                        }
                      >
                        <Trash2 size={16} />
                      </IconButton>
                    </span>
                  </Tooltip>
                </Grid>
              </Grid>
              {(error || isBreached) && (
                <Stack direction="row" spacing={1} alignItems="center">
                  {isBreached && (
                    <Chip size="small" color="warning" label="Breached by the latest run" />
                  )}
                  {error && (
                    <Typography variant="caption" color="error">
                      {error}
                    </Typography>
                  )}
                </Stack>
              )}
            </Stack>
          );
        })}
        <Box>
          <Button
            size="small"
            startIcon={<Plus size={16} />}
            onClick={addRow}
            disabled={
              readOnly || evaluators.length === 0 || value.thresholds.length >= MAX_THRESHOLDS
            }
          >
            Add threshold
          </Button>
        </Box>
        {value.thresholds.length > 0 && (
          <Grid container spacing={2}>
            <Grid size={{ xs: 12, md: 6 }}>
              <TextInput
                label="Runs in a row before alerting"
                type="number"
                disabled={readOnly}
                value={value.consecutiveBreaches}
                onChange={(e) => onChange({ ...value, consecutiveBreaches: e.target.value })}
                error={showErrors && errors.consecutiveBreaches}
                helperText={
                  showErrors && errors.consecutiveBreaches
                    ? `Enter a whole number from 1 to ${MAX_CONSECUTIVE_BREACHES}.`
                    : "Use 2 or more to ignore a single bad run."
                }
                slotProps={{ htmlInput: { min: 1, max: MAX_CONSECUTIVE_BREACHES, step: 1 } }}
              />
            </Grid>
            <Grid size={{ xs: 12, md: 6 }}>
              <TextInput
                select
                label="Remind while still crossed"
                disabled={readOnly}
                value={value.reminderIntervalMinutes}
                onChange={(e) =>
                  onChange({ ...value, reminderIntervalMinutes: Number(e.target.value) })
                }
                helperText="Sent after a run, so never more often than the monitor runs."
              >
                {reminderOptions.map((option) => (
                  <MenuItem key={option.minutes} value={option.minutes}>
                    {option.label}
                  </MenuItem>
                ))}
              </TextInput>
            </Grid>
          </Grid>
        )}
      </Stack>

      {showErrors && errors.nothingSelected && (
        <Alert severity="warning">
          Choose at least one alert condition, or disable alerting.
        </Alert>
      )}
    </Stack>
  );
}
