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

import type { ReactNode } from "react";
import { Checkbox, FormControlLabel, Stack, Typography } from "@wso2/oxygen-ui";

export const MODELS_ONLY_LABEL = "Use for models only";

export const MODELS_ONLY_HELP =
  "No API route of its own: only models can use this provider, and it's deployed with them. " +
  "Add rate limits and guardrails on the model.";

export const OWN_ROUTE_HELP =
  "Gets its own API route that agents and LLM proxies can call. Models can use it too, " +
  "through that route.";

export interface ModelsOnlyCheckboxProps {
  checked: boolean;
  onChange: (checked: boolean) => void;
  disabled?: boolean;
  /** Extra text after the help, e.g. why a saved provider can't switch. */
  note?: ReactNode;
}

/** A provider's exposure as one choice: "none" when checked, "route" otherwise. */
export function ModelsOnlyCheckbox({ checked, onChange, disabled, note }: ModelsOnlyCheckboxProps) {
  return (
    <Stack spacing={0.5}>
      <FormControlLabel
        control={
          <Checkbox
            checked={checked}
            onChange={(e) => onChange(e.target.checked)}
            disabled={disabled}
          />
        }
        label={MODELS_ONLY_LABEL}
      />
      <Typography variant="body2" color="text.secondary">
        {checked ? MODELS_ONLY_HELP : OWN_ROUTE_HELP}
        {note ? <> {note}</> : null}
      </Typography>
    </Stack>
  );
}
