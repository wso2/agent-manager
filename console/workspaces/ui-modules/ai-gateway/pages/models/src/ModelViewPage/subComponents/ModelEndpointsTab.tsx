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

import { Stack } from "@wso2/oxygen-ui";
import { RESERVED_MODEL_ENDPOINT, type ModelDocument } from "@agent-management-platform/types";
import { GatewayManagedNotice } from "@agent-management-platform/views";
import { useEndpoints, useModelsAccess } from "../../hooks/useModelsData";
import { EndpointsSection } from "../../ModelForm/subComponents/EndpointsSection";
import { GATEWAY_MANAGED_MESSAGES, isGatewayManaged } from "../../utils/gatewayManaged";
import { ModelSectionEditor } from "./ModelSectionEditor";

export interface ModelEndpointsTabProps {
  orgId: string;
  model: ModelDocument;
}

/**
 * The model endpoints that serve the Model. Users who can change Models pick them in place; a
 * Model a gateway created, or a reader, sees the same list read-only.
 */
export function ModelEndpointsTab({ orgId, model }: ModelEndpointsTabProps) {
  const { canWrite } = useModelsAccess();
  const { endpoints, isLoading } = useEndpoints(orgId);
  const current = model.spec.endpoints?.length ? model.spec.endpoints : [RESERVED_MODEL_ENDPOINT];

  if (isGatewayManaged(model) || !canWrite) {
    return (
      <Stack spacing={2}>
        {isGatewayManaged(model) && (
          <GatewayManagedNotice message={GATEWAY_MANAGED_MESSAGES.endpoints} />
        )}
        <EndpointsSection
          endpoints={endpoints}
          isLoading={isLoading}
          selected={current}
          disabled
          onChange={() => undefined}
        />
      </Stack>
    );
  }
  return (
    <ModelSectionEditor orgId={orgId} model={model}>
      {({ values, update, errors, disabled }) => (
        <EndpointsSection
          endpoints={endpoints}
          isLoading={isLoading}
          selected={values.endpoints}
          error={errors.endpoints}
          disabled={disabled}
          onChange={(selected) => update({ ...values, endpoints: selected })}
        />
      )}
    </ModelSectionEditor>
  );
}
