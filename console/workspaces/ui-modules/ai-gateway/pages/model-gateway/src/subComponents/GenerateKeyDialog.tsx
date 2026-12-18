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

import { useState } from "react";
import {
  AdapterDateFns,
  Alert,
  Button,
  DatePickers,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Form,
  Stack,
} from "@wso2/oxygen-ui";
import { TextInput } from "@agent-management-platform/views";
import type { APIKeyInfo } from "@agent-management-platform/types";
import { checkExpiry, checkKeyName, endOfDayIso, KEY_NAME_MAX } from "../utils/apiKeys";

export interface GenerateKeyDialogProps {
  open: boolean;
  keys: APIKeyInfo[];
  isPending: boolean;
  /** A refusal of the last attempt. */
  error?: string;
  onCancel: () => void;
  onGenerate: (input: { name: string; expiresAt?: string }) => void;
}

/** Name and optional expiry of a new Model key. */
export function GenerateKeyDialog({
  open,
  keys,
  isPending,
  error,
  onCancel,
  onGenerate,
}: GenerateKeyDialogProps) {
  const [name, setName] = useState("");
  const [expires, setExpires] = useState<Date | null>(null);
  const [touched, setTouched] = useState(false);
  // Set on submit: the dialog may stay open past the end of the picked day.
  const [expiryError, setExpiryError] = useState<string>();
  const check = checkKeyName(name, keys);
  const expiryValid = !expires || !Number.isNaN(expires.getTime());

  const close = () => {
    setName("");
    setExpires(null);
    setTouched(false);
    setExpiryError(undefined);
    onCancel();
  };

  const submit = () => {
    setTouched(true);
    const expiryProblem = checkExpiry(expires);
    setExpiryError(expiryProblem);
    if (check.error || expiryProblem) return;
    onGenerate({ name: name.trim(), ...(expires ? { expiresAt: endOfDayIso(expires) } : {}) });
  };

  return (
    <Dialog
      open={open}
      onClose={isPending ? undefined : close}
      aria-labelledby="generate-key-title"
      maxWidth="sm"
      fullWidth
    >
      <DialogTitle id="generate-key-title">Generate API key</DialogTitle>
      <DialogContent>
        <DatePickers.LocalizationProvider dateAdapter={AdapterDateFns}>
          <Stack spacing={2} sx={{ pt: 1 }}>
            {error && <Alert severity="error">{error}</Alert>}
            <TextInput
              id="model-key-name"
              label="Name"
              size="small"
              placeholder="e.g. billing-service"
              value={name}
              maxLength={KEY_NAME_MAX}
              hideCharacterCount={name.length < KEY_NAME_MAX - 10}
              onChange={(e) => setName(e.target.value)}
              onBlur={() => setTouched(true)}
              disabled={isPending}
              error={touched && Boolean(check.error)}
              helperText={
                (touched && check.error) ||
                (check.replaces
                  ? `Replaces the key ${check.replaces}: its old value stops working.`
                  : "Lowercase letters, numbers and hyphens. Using an existing key's name replaces that key. Names of agent keys (agent-…) can't be used; those keys are managed from the agent's model configuration.")
              }
            />
            <Form.ElementWrapper label="Expires (optional)" name="model-key-expires">
              <DatePickers.DatePicker
                value={expires}
                onChange={(value) => {
                  setExpires(value);
                  setExpiryError(undefined);
                }}
                minDate={new Date()}
                disabled={isPending}
                slotProps={{
                  textField: {
                    size: "small",
                    fullWidth: true,
                    error: !expiryValid || Boolean(expiryError),
                    helperText:
                      expiryError ??
                      "Leave empty for a key that doesn't expire. It expires at the end of the day.",
                  },
                  field: { clearable: true },
                }}
              />
            </Form.ElementWrapper>
          </Stack>
        </DatePickers.LocalizationProvider>
      </DialogContent>
      <DialogActions sx={{ justifyContent: "flex-start", px: 3, pb: 2 }}>
        <Button variant="outlined" onClick={close} disabled={isPending}>
          Cancel
        </Button>
        <Button variant="contained" onClick={submit} disabled={isPending}>
          {isPending ? "Generating..." : "Generate"}
        </Button>
      </DialogActions>
    </Dialog>
  );
}
