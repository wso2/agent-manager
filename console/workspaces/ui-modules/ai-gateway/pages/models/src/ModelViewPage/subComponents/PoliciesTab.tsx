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

import { Grid, Stack } from "@wso2/oxygen-ui";
import { useLLMPoliciesCatalog } from "@agent-management-platform/api-client";
import { PolicyListSection, type PolicySelection } from "@agent-management-platform/shared-component";
import type { ModelDocument } from "@agent-management-platform/types";
import { GatewayManagedNotice } from "@agent-management-platform/views";
import { useModelsAccess } from "../../hooks/useModelsData";
import {
  filterModelPolicies,
  policyLabel,
  rateLimitSummary,
  removeSelection,
  upsertSelection,
} from "../../utils/policies";
import { PoliciesSummary } from "../../subComponents/PoliciesSummary";
import { ModelSectionEditor } from "./ModelSectionEditor";
import { GATEWAY_MANAGED_MESSAGES, isGatewayManaged } from "../../utils/gatewayManaged";

export interface PoliciesTabProps {
  orgId: string;
  model: ModelDocument;
}

const withLabel = (p: PolicySelection): PolicySelection => ({ ...p, displayName: policyLabel(p) });

/** The Model's policies and fault policies, edited in place by users who can change Models. */
export function PoliciesTab({ orgId, model }: PoliciesTabProps) {
  const { canWrite } = useModelsAccess();
  // The picker only fetches its catalog when it isn't filtered, so supply it here.
  const catalog = useLLMPoliciesCatalog(orgId);
  const managed = isGatewayManaged(model);
  if (!canWrite || managed) {
    return (
      <Stack spacing={2}>
        {managed && <GatewayManagedNotice message={GATEWAY_MANAGED_MESSAGES.policies} />}
        <Grid container spacing={3}>
          <Grid size={{ xs: 12, md: 6 }}>
            <PoliciesSummary title="Model policies" policies={model.spec.policies} />
          </Grid>
          <Grid size={{ xs: 12, md: 6 }}>
            <PoliciesSummary title="Fault policies" policies={model.spec.faultPolicies} />
          </Grid>
        </Grid>
      </Stack>
    );
  }
  return (
    <ModelSectionEditor orgId={orgId} model={model}>
      {({ values, update }) => (
        <>
          <PolicyListSection
            title="Model policies"
            description="Guardrails, rate limits or other policies on this model."
            addButtonLabel="Add policy"
            drawerAddTitle="Add policy"
            drawerEditTitle="Edit policy"
            filterPolicies={filterModelPolicies}
            catalogData={catalog.data}
            isLoadingCatalog={catalog.isLoading}
            catalogError={catalog.error}
            getPolicySummary={rateLimitSummary}
            policies={values.policies.map(withLabel)}
            onAdd={(p) => update({ ...values, policies: upsertSelection(values.policies, p) })}
            onEdit={(p) => update({ ...values, policies: upsertSelection(values.policies, p) })}
            onRemove={(name, version) =>
              update({ ...values, policies: removeSelection(values.policies, name, version) })
            }
            onReorder={(policies) => update({ ...values, policies })}
          />
          <PolicyListSection
            title="Fault policies"
            description=""
            addButtonLabel="Add fault policy"
            drawerAddTitle="Add fault policy"
            drawerEditTitle="Edit fault policy"
            policyNoun="fault policy"
            policies={values.faultPolicies}
            onAdd={(p) =>
              update({ ...values, faultPolicies: upsertSelection(values.faultPolicies, p) })
            }
            onEdit={(p) =>
              update({ ...values, faultPolicies: upsertSelection(values.faultPolicies, p) })
            }
            onRemove={(name, version) =>
              update({
                ...values,
                faultPolicies: removeSelection(values.faultPolicies, name, version),
              })
            }
          />
        </>
      )}
    </ModelSectionEditor>
  );
}
