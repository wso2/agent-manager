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
import type { ModelDocument } from "@agent-management-platform/types";
import { GatewayManagedNotice } from "@agent-management-platform/views";
import { useModelsAccess, useProviders } from "../../hooks/useModelsData";
import {
  emptyTarget,
  type ModelFormValues,
  type TargetFormValue,
  withRouter,
} from "../../utils/modelForm";
import { RoutingSection } from "../../ModelForm/subComponents/RoutingSection";
import { TargetsSection } from "../../ModelForm/subComponents/TargetsSection";
import { ModelSectionEditor } from "./ModelSectionEditor";
import { TargetsCard } from "./TargetsCard";
import { GATEWAY_MANAGED_MESSAGES, isGatewayManaged } from "../../utils/gatewayManaged";

export interface RoutingTabProps {
  orgId: string;
  model: ModelDocument;
}

/** Adds a target with weight 1; the first keeps whatever weight it had. */
function withNewTarget(values: ModelFormValues): ModelFormValues {
  const target = emptyTarget();
  const [first] = values.targets;
  return {
    ...values,
    targets: [...values.targets, target],
    weights: {
      ...values.weights,
      ...(values.targets.length === 1 && first && !values.weights[first.key]
        ? { [first.key]: "1" }
        : {}),
      [target.key]: "1",
    },
  };
}

/**
 * The Model's targets and how requests are spread across them, edited in place by users who
 * can change Models.
 */
export function RoutingTab({ orgId, model }: RoutingTabProps) {
  const { canWrite } = useModelsAccess();
  const { providers, byHandle, isLoading } = useProviders(orgId);
  if (isGatewayManaged(model)) {
    return (
      <Stack spacing={2}>
        <GatewayManagedNotice message={GATEWAY_MANAGED_MESSAGES.routing} />
        <TargetsCard orgId={orgId} spec={model.spec} providersByHandle={byHandle} />
      </Stack>
    );
  }
  if (!canWrite) {
    return <TargetsCard orgId={orgId} spec={model.spec} providersByHandle={byHandle} />;
  }
  return (
    <ModelSectionEditor orgId={orgId} model={model}>
      {({ values, update, errors, disabled }) => {
        const setTargets = (targets: TargetFormValue[]) => update({ ...values, targets });
        return (
          <>
            <TargetsSection
              orgId={orgId}
              targets={values.targets}
              providers={providers}
              providersLoading={isLoading}
              errors={errors}
              disabled={disabled}
              onChange={(index, next) =>
                setTargets(values.targets.map((t, i) => (i === index ? next : t)))
              }
              onAdd={() => update(withNewTarget(values))}
              onRemove={(index) => setTargets(values.targets.filter((_, i) => i !== index))}
            />
            {values.targets.length > 1 && (
              <RoutingSection
                targets={values.targets}
                router={values.router}
                weights={values.weights}
                suspendDuration={values.suspendDuration}
                errors={errors}
                disabled={disabled}
                onRouterChange={(router) => update(withRouter(values, router))}
                onWeightChange={(key, weight) =>
                  update({ ...values, weights: { ...values.weights, [key]: weight } })
                }
                onSuspendDurationChange={(suspendDuration) =>
                  update({ ...values, suspendDuration })
                }
              />
            )}
          </>
        );
      }}
    </ModelSectionEditor>
  );
}
