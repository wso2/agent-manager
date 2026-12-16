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

import { Chip, Stack, Tooltip } from "@wso2/oxygen-ui";
import {
  FactCard,
  FactGrid,
  OverviewPanels,
  routingLabel,
} from "@agent-management-platform/shared-component";
import {
  PLUGIN_MOUNT_POINTS,
  RESERVED_MODEL_ENDPOINT,
  type ModelDocument,
  type ModelTabProps,
} from "@agent-management-platform/types";

/** Target providers shown as chips; the rest fold into a "+N" chip. */
const MAX_PROVIDER_CHIPS = 5;

export interface OverviewTabProps {
  orgId: string;
  model: ModelDocument;
}

/** The Model's own facts, then what modules add about it (e.g. where the gateway serves it). */
export function OverviewTab({ orgId, model }: OverviewTabProps) {
  const { spec } = model;
  const endpointNames = spec.endpoints?.length ? spec.endpoints : [RESERVED_MODEL_ENDPOINT];
  const providers = [...new Set(spec.targets.map((t) => t.provider))];
  const shownProviders = providers.slice(0, MAX_PROVIDER_CHIPS);
  const moreProviders = providers.slice(MAX_PROVIDER_CHIPS);
  const panelProps: ModelTabProps = { orgName: orgId, modelId: model.metadata.name };

  return (
    <Stack spacing={3}>
      <FactGrid>
        <FactCard label="Model name" value={spec.modelName} />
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
      </FactGrid>
      <OverviewPanels mountPoint={PLUGIN_MOUNT_POINTS.modelOverview} props={panelProps} />
    </Stack>
  );
}
