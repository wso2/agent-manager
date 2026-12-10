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
import { FormControlLabel, Stack, Switch, Typography } from "@wso2/oxygen-ui";

export const DEPLOY_ROUTE_LABEL = "Deploy API route";

export const DEPLOY_ROUTE_HELP =
  "The provider gets its own API route on its gateways, which agents and LLM proxies call. " +
  "Models can use it too.";

export const NO_ROUTE_HELP =
  "No API route is deployed for this provider. Only models can use it, and it's deployed " +
  "with them. Add rate limits and guardrails on the model.";

export interface DeployRouteSwitchProps {
  /** On: exposure "route". Off: exposure "none" (models only). */
  checked: boolean;
  onChange: (checked: boolean) => void;
  disabled?: boolean;
  /** Extra text after the help, e.g. why a saved provider can't switch. */
  note?: ReactNode;
}

/** A provider's exposure as one switch: "route" when on (the default), "none" when off. */
export function DeployRouteSwitch({ checked, onChange, disabled, note }: DeployRouteSwitchProps) {
  return (
    <Stack spacing={0.5}>
      <FormControlLabel
        control={
          <Switch
            checked={checked}
            onChange={(e) => onChange(e.target.checked)}
            disabled={disabled}
          />
        }
        label={DEPLOY_ROUTE_LABEL}
      />
      <Typography variant="body2" color="text.secondary">
        {checked ? DEPLOY_ROUTE_HELP : NO_ROUTE_HELP}
        {note ? <> {note}</> : null}
      </Typography>
    </Stack>
  );
}
