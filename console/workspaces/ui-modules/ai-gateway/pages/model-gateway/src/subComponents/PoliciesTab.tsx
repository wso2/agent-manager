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

import { useEffect, useState } from "react";
import { Box, Button, Grid, Stack } from "@wso2/oxygen-ui";
import { useModelPoliciesCatalog } from "@agent-management-platform/api-client";
import {
  filterModelPolicies,
  isGatewayManaged,
  ManagedNotice,
  PoliciesSummary,
  policyFromSelection,
  policyLabel,
  PolicyListSection,
  type PolicySelection,
  rateLimitSummary,
  type Refusal,
  RefusalAlert,
  refusalFromError,
  refusalTitle,
  removeSelection,
  selectionFromPolicy,
  upsertSelection,
  useModelsAccess,
  useUnsavedChangesGuard,
} from "@agent-management-platform/shared-component";
import type { ModelDocument, ModelGatewayConfig } from "@agent-management-platform/types";

export interface PoliciesTabProps {
  orgId: string;
  model: ModelDocument;
  config: ModelGatewayConfig | undefined;
  onUpdate: (fields: Pick<ModelGatewayConfig, "policies" | "faultPolicies">) => Promise<unknown>;
  isUpdating: boolean;
}

interface Draft {
  policies: PolicySelection[];
  faultPolicies: PolicySelection[];
}

const withLabel = (p: PolicySelection): PolicySelection => ({ ...p, displayName: policyLabel(p) });

const draftOf = (config: ModelGatewayConfig | undefined): Draft => ({
  policies: (config?.policies ?? []).map(selectionFromPolicy),
  faultPolicies: (config?.faultPolicies ?? []).map(selectionFromPolicy),
});

const same = (a: Draft, b: Draft) => JSON.stringify(a) === JSON.stringify(b);

/**
 * The Model's gateway policies and fault policies, edited in place by users who can change its
 * gateway settings. Saving replaces both lists in the Model's gateway config.
 */
export function PoliciesTab({ orgId, model, config, onUpdate, isUpdating }: PoliciesTabProps) {
  const { canWriteGateway } = useModelsAccess();
  // The picker only fetches its catalog when it isn't filtered, so supply it here.
  const catalog = useModelPoliciesCatalog(orgId);
  const managed = isGatewayManaged(model);
  const [saved, setSaved] = useState(() => draftOf(config));
  const [draft, setDraft] = useState(saved);
  const [refusal, setRefusal] = useState<Refusal>();
  const dirty = !same(draft, saved);
  // Stays on while a save is pending: edits made meanwhile aren't in that save.
  useUnsavedChangesGuard(dirty);

  // A refetched config becomes the baseline unless there's a draft to keep.
  useEffect(() => {
    const next = draftOf(config);
    setSaved((prev) => (same(prev, next) ? prev : next));
    if (!dirty) setDraft(next);
    // Only a new config resets the draft.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [config]);

  if (!canWriteGateway || managed) {
    return (
      <Stack spacing={2}>
        {managed && <ManagedNotice managed={model.status?.managed} />}
        <Grid container spacing={3}>
          <Grid size={{ xs: 12, md: 6 }}>
            <PoliciesSummary title="Model policies" policies={config?.policies} />
          </Grid>
          <Grid size={{ xs: 12, md: 6 }}>
            <PoliciesSummary title="Fault policies" policies={config?.faultPolicies} />
          </Grid>
        </Grid>
      </Stack>
    );
  }

  const save = async () => {
    setRefusal(undefined);
    try {
      await onUpdate({
        policies: draft.policies.map(policyFromSelection),
        faultPolicies: draft.faultPolicies.map(policyFromSelection),
      });
      setSaved(draft);
    } catch (err) {
      setRefusal(refusalFromError(err));
    }
  };
  const set = (next: Partial<Draft>) => setDraft({ ...draft, ...next });

  return (
    <Stack spacing={3}>
      {refusal && (
        <RefusalAlert
          title={refusalTitle(refusal.code, "Couldn't save the policies")}
          refusal={refusal}
          onClose={() => setRefusal(undefined)}
        />
      )}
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
        policies={draft.policies.map(withLabel)}
        onAdd={(p) => set({ policies: upsertSelection(draft.policies, p) })}
        onEdit={(p) => set({ policies: upsertSelection(draft.policies, p) })}
        onRemove={(name, version) =>
          set({ policies: removeSelection(draft.policies, name, version) })
        }
        onReorder={(policies) => set({ policies })}
      />
      <PolicyListSection
        title="Fault policies"
        description=""
        addButtonLabel="Add fault policy"
        drawerAddTitle="Add fault policy"
        drawerEditTitle="Edit fault policy"
        policyNoun="fault policy"
        policies={draft.faultPolicies}
        onAdd={(p) => set({ faultPolicies: upsertSelection(draft.faultPolicies, p) })}
        onEdit={(p) => set({ faultPolicies: upsertSelection(draft.faultPolicies, p) })}
        onRemove={(name, version) =>
          set({ faultPolicies: removeSelection(draft.faultPolicies, name, version) })
        }
      />
      <Box display="flex" justifyContent="flex-end" gap={1}>
        <Button
          variant="outlined"
          onClick={() => {
            setDraft(saved);
            setRefusal(undefined);
          }}
          disabled={!dirty || isUpdating}
        >
          Discard
        </Button>
        <Button variant="contained" onClick={() => void save()} disabled={!dirty || isUpdating}>
          {isUpdating ? "Saving..." : "Save"}
        </Button>
      </Box>
    </Stack>
  );
}
