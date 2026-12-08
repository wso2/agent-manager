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
import { Card, CardContent, Chip, Grid, Stack, Tooltip, Typography } from "@wso2/oxygen-ui";
import { Trash } from "@wso2/oxygen-ui-icons-react";
import { useNavigate } from "react-router-dom";
import {
  MODEL_DIALOG_REFUSAL_CODES,
  useDeleteModel,
  useListModelAPIKeys,
  useListModelConsumers,
} from "@agent-management-platform/api-client";
import { useConfirmationDialog } from "@agent-management-platform/shared-component";
import type { ModelDocument } from "@agent-management-platform/types";
import { useModelsAccess } from "../../hooks/useModelsData";
import { plural, refusalFromError, refusalTitle, type Refusal } from "../../utils/refusals";
import { routingLabel } from "../../utils/routing";
import { modelsPath } from "../../utils/paths";
import { RefusalAlert } from "../../subComponents/RefusalAlert";
import { DangerZone, FactCard, FactGrid } from "../../subComponents/SectionCard";
import { PoliciesSummary } from "../../subComponents/PoliciesSummary";
import { UsedByCard } from "./UsedByCard";

/** Target providers shown as chips; the rest fold into a "+N" chip. */
const MAX_PROVIDER_CHIPS = 5;

export interface OverviewTabProps {
  orgId: string;
  model: ModelDocument;
}

export function OverviewTab({ orgId, model }: OverviewTabProps) {
  const navigate = useNavigate();
  const { canWrite, canManageKeys } = useModelsAccess();
  const { addConfirmation } = useConfirmationDialog();
  const modelId = model.metadata.name;
  const { spec } = model;
  const endpointNames = spec.endpoints?.length ? spec.endpoints : ["openai"];

  const consumers = useListModelConsumers({ orgName: orgId, modelId });
  const keys = useListModelAPIKeys({ orgName: orgId, modelId }, { enabled: canManageKeys });
  const { mutateAsync: deleteModel, isPending: deleting } = useDeleteModel({
    quietCodes: MODEL_DIALOG_REFUSAL_CODES,
  });
  const [deleteRefusal, setDeleteRefusal] = useState<Refusal>();

  const consumerList = consumers.data?.consumers ?? [];
  const agentCount = new Set(consumerList.map((c) => `${c.projectName}/${c.consumerName}`)).size;
  const keyList = keys.data?.keys ?? [];
  const agentKeys = keyList.filter((k) => k.managedBy).length;
  const providers = [...new Set(spec.targets.map((t) => t.provider))];
  const shownProviders = providers.slice(0, MAX_PROVIDER_CHIPS);
  const moreProviders = providers.slice(MAX_PROVIDER_CHIPS);

  const confirmDelete = () =>
    addConfirmation({
      analytics: { entity: "model", action: "delete" },
      title: `Delete ${spec.displayName}?`,
      description:
        `Deleting undeploys ${spec.modelName} and revokes the API keys issued on it. Clients ` +
        "that send this model name get \"model not found\".",
      confirmButtonText: "Delete",
      confirmButtonColor: "error",
      confirmButtonIcon: <Trash size={16} />,
      onConfirm: () => {
        setDeleteRefusal(undefined);
        deleteModel({ orgName: orgId, modelId })
          .then(() => navigate(modelsPath(orgId), { replace: true }))
          .catch((err: unknown) => {
            const r = refusalFromError(err);
            if (r.kind !== "message") setDeleteRefusal(r);
          });
      },
    });

  return (
    <Stack spacing={3}>
      <FactGrid>
        <FactCard label="Routing" value={routingLabel(spec)} />
        <FactCard
          label="Target providers"
          value={
            <Stack direction="row" spacing={0.5} flexWrap="wrap" useFlexGap>
              {shownProviders.map((p) => (
                <Chip key={p} size="small" variant="outlined" label={p} />
              ))}
              {moreProviders.length > 0 && (
                <Tooltip title={moreProviders.join(", ")} placement="top" arrow>
                  <Chip size="small" variant="outlined" label={`+${moreProviders.length}`} />
                </Tooltip>
              )}
            </Stack>
          }
        />
        <FactCard label="Endpoints" value={endpointNames.join(", ")} />
        {canManageKeys ? (
          <FactCard
            label="API keys"
            value={keys.isLoading ? "…" : `${keyList.length} active · ${agentKeys} for agents`}
          />
        ) : (
          <FactCard
            label="Used by"
            value={consumers.isLoading ? "…" : plural(agentCount, "agent")}
          />
        )}
      </FactGrid>

      <UsedByCard
        orgId={orgId}
        consumers={consumerList}
        isLoading={consumers.isLoading}
        isError={consumers.isError}
      />

      <Card variant="outlined">
        <CardContent>
          <Typography variant="h6" component="h2" sx={{ mb: 2 }}>
            Policies
          </Typography>
          <Grid container spacing={3}>
            <Grid size={{ xs: 12, md: 6 }}>
              <PoliciesSummary title="Model policies" policies={spec.policies} />
            </Grid>
            <Grid size={{ xs: 12, md: 6 }}>
              <PoliciesSummary title="Fault policies" policies={spec.faultPolicies} />
            </Grid>
          </Grid>
        </CardContent>
      </Card>

      {canWrite && (
        <DangerZone
          description={
            `Deleting undeploys ${spec.modelName} from its gateway and revokes the API keys ` +
            "issued on it. Delete is refused while agents' model configurations use this model" +
            (agentCount ? ` (${agentCount} today, see Used by)` : "") +
            ". Delete them, or switch them to another model, first."
          }
          buttonLabel="Delete model"
          onClick={confirmDelete}
          disabled={deleting}
        >
          {deleteRefusal && (
            <RefusalAlert
              title={
                deleteRefusal.kind === "bindings"
                  ? `Can't delete ${spec.displayName}`
                  : refusalTitle(deleteRefusal.code, `Can't delete ${spec.displayName}`)
              }
              refusal={deleteRefusal}
              onClose={() => setDeleteRefusal(undefined)}
            />
          )}
        </DangerZone>
      )}
    </Stack>
  );
}
