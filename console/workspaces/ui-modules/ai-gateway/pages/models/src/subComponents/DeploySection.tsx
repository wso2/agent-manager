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
import { Alert, Checkbox, Form, FormControlLabel, Typography } from "@wso2/oxygen-ui";
import { EnvironmentGatewaySelector } from "@agent-management-platform/shared-component";
import type { GatewayResponse } from "@agent-management-platform/types";

export interface DeploySectionProps {
  orgId: string;
  /** "Deploy after creating" / "Deploy after saving". */
  label: string;
  help: ReactNode;
  checked: boolean;
  onCheckedChange: (checked: boolean) => void;
  /** The gateways the org has; none shows a "connect a gateway first" note. */
  gateways: GatewayResponse[];
  /** Chosen gateways, by UUID as Model and endpoint placement takes them: one per environment. */
  gatewayIds: string[];
  onGatewayIdsChange: (gatewayIds: string[]) => void;
  /** False while an environment with several gateways has none chosen. */
  onValidityChange?: (valid: boolean) => void;
  gatewayError?: string;
  isLoading?: boolean;
  disabled?: boolean;
  /** Replaces the controls, e.g. "Deployed on default; move it from the model's page." */
  placedNote?: ReactNode;
}

/** The form's optional deploy step: a checkbox and the gateways to place it on. */
export function DeploySection({
  orgId,
  label,
  help,
  checked,
  onCheckedChange,
  gateways,
  gatewayIds,
  onGatewayIdsChange,
  onValidityChange,
  gatewayError,
  isLoading = false,
  disabled = false,
  placedNote,
}: DeploySectionProps) {
  // The selector names gateways by handle; Model and endpoint placement takes UUIDs.
  const handleOf = new Map(gateways.map((g) => [g.uuid, g.name]));
  const uuidOf = new Map(gateways.map((g) => [g.name, g.uuid]));
  return (
    <Form.Section>
      <Form.Header>Deploy</Form.Header>
      {placedNote ? (
        <Typography variant="body2" color="text.secondary">
          {placedNote}
        </Typography>
      ) : (
        <Form.Stack spacing={2}>
          <FormControlLabel
            control={
              <Checkbox
                checked={checked}
                onChange={(e) => onCheckedChange(e.target.checked)}
                disabled={disabled}
              />
            }
            label={label}
          />
          {checked &&
            (!isLoading && gateways.length === 0 ? (
              <Alert severity="info">
                No AI gateway is available yet. Save now and deploy once a gateway is connected.
              </Alert>
            ) : (
              <EnvironmentGatewaySelector
                orgId={orgId}
                value={gatewayIds.map((id) => handleOf.get(id) ?? id)}
                onChange={(handles) => onGatewayIdsChange(handles.map((h) => uuidOf.get(h) ?? h))}
                onValidityChange={onValidityChange}
                disabled={disabled || isLoading}
              />
            ))}
          {checked && gatewayError && (
            <Typography variant="caption" color="error">
              {gatewayError}
            </Typography>
          )}
          <Typography variant="body2" color="text.secondary">
            {help}
          </Typography>
        </Form.Stack>
      )}
    </Form.Section>
  );
}
