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

import { useMemo } from "react";
import { useParams } from "react-router-dom";
import {
  Alert,
  Autocomplete,
  Chip,
  Form,
  Grid,
  InputAdornment,
  Stack,
  TextField,
  Typography,
} from "@wso2/oxygen-ui";
import { TextInput } from "@agent-management-platform/views";
import { useAvailableEventDestinations } from "@agent-management-platform/api-client";
import type { MonitorEvaluator } from "@agent-management-platform/types";
import { alertBelowError, MAX_ALERT_CHANNELS } from "../form/schema";

interface MonitorAlertSettingsProps {
  /** The evaluators selected for the monitor. */
  evaluators: MonitorEvaluator[];
  /** Each evaluator's rule, as the percent typed, by display name. */
  alertBelow: Record<string, string>;
  alertChannels: string[];
  onAlertBelowChange: (displayName: string, text: string) => void;
  onAlertChannelsChange: (channels: string[]) => void;
  channelsError?: string;
}

/** The monitor's notification channels and one optional alert rule per evaluator. */
export function MonitorAlertSettings({
  evaluators,
  alertBelow,
  alertChannels,
  onAlertBelowChange,
  onAlertChannelsChange,
  channelsError,
}: MonitorAlertSettingsProps) {
  const { orgId, projectId, agentId } = useParams<{
    orgId: string;
    projectId: string;
    agentId: string;
  }>();
  const destinations = useAvailableEventDestinations({
    scope: "agent",
    orgName: orgId,
    projName: projectId,
    agentName: agentId,
  });
  // Channels are stored by handle and shown by name; one the list doesn't have shows its handle.
  const names = useMemo(
    () => new Map((destinations.data?.destinations ?? []).map((d) => [d.handle, d.name])),
    [destinations.data],
  );
  const available = useMemo(() => [...names.keys()], [names]);
  const labelOf = (handle: string) => names.get(handle) ?? handle;
  // Chosen channels stay listed so one that is gone can still be removed.
  const options = useMemo(
    () => [...new Set([...available, ...alertChannels])],
    [available, alertChannels],
  );
  const gone = destinations.data
    ? alertChannels.filter((handle) => !names.has(handle))
    : [];
  const full = alertChannels.length >= MAX_ALERT_CHANNELS;

  return (
    <Stack spacing={2}>
      <Stack spacing={0.5}>
        <Typography variant="subtitle1">Alerts</Typography>
        <Typography variant="body2" color="text.secondary">
          A run sends a notification when an evaluator&apos;s mean score is under its
          alert rule. When the monitor has a rule, a failed run sends one too.
        </Typography>
      </Stack>
      <Grid container spacing={2}>
        <Grid size={{ xs: 12, xl: 8 }}>
          <Form.ElementWrapper
            label="Notification channels (optional)"
            name="alertChannels"
          >
            <Autocomplete
              multiple
              size="small"
              options={options}
              value={alertChannels}
              onChange={(_, value) => onAlertChannelsChange(value)}
              getOptionLabel={labelOf}
              getOptionDisabled={(handle) => full && !alertChannels.includes(handle)}
              loading={destinations.isLoading}
              loadingText="Loading notification channels…"
              noOptionsText={
                available.length
                  ? "Every channel is chosen"
                  : "No notification channels yet"
              }
              renderTags={(handles, getTagProps) =>
                handles.map((handle, i) => {
                  const { key, ...props } = getTagProps({ index: i });
                  return <Chip key={key} size="small" label={labelOf(handle)} {...props} />;
                })
              }
              renderInput={(params) => (
                <TextField
                  {...params}
                  placeholder={alertChannels.length ? "" : "e.g. ops-alerts"}
                  error={!!channelsError}
                  helperText={
                    channelsError ??
                    "The organization's notification channels this project can use."
                  }
                  slotProps={{
                    htmlInput: {
                      ...params.inputProps,
                      "aria-label": "Notification channels",
                    },
                  }}
                />
              )}
            />
          </Form.ElementWrapper>
        </Grid>
      </Grid>
      {destinations.error ? (
        <Alert severity="error">
          Could not load the notification channels. Reload the page to choose them.
        </Alert>
      ) : destinations.data && available.length === 0 ? (
        <Alert severity="info">
          No notification channel is available to this project. An organization admin
          adds them under Events &gt; Destinations.
        </Alert>
      ) : gone.length > 0 ? (
        <Alert severity="warning">
          Not in this project&apos;s channel list: {gone.join(", ")}. Remove{" "}
          {gone.length === 1 ? "it" : "them"} before the channels can be saved.
        </Alert>
      ) : null}
      <Stack spacing={0.5}>
        <Typography variant="subtitle2">Alert rules</Typography>
        <Typography variant="caption" color="text.secondary">
          {evaluators.length
            ? "Alert when a run's mean score is under the value. Removing an evaluator removes its rule."
            : "Choose evaluators to set their rules."}
        </Typography>
      </Stack>
      <Grid container spacing={2}>
        {evaluators.map((evaluator, index) => {
          const text = alertBelow[evaluator.displayName] ?? "";
          const error = alertBelowError(text);
          return (
            <Grid key={evaluator.displayName} size={{ xs: 12, md: 6 }}>
              <TextInput
                id={`alert-below-${index}`}
                label={`Alert below for ${evaluator.displayName} (optional)`}
                placeholder="e.g. 70"
                value={text}
                onChange={(event) =>
                  onAlertBelowChange(evaluator.displayName, event.target.value)
                }
                error={!!error}
                helperText={error}
                slotProps={{
                  input: {
                    endAdornment: <InputAdornment position="end">%</InputAdornment>,
                  },
                  htmlInput: { inputMode: "decimal" },
                }}
              />
            </Grid>
          );
        })}
      </Grid>
    </Stack>
  );
}

export default MonitorAlertSettings;
