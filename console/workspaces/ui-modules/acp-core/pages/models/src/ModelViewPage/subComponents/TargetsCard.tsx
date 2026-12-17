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

import { Chip, Link, ListingTable, Stack, Typography } from "@wso2/oxygen-ui";
import { Link as RouterLink } from "react-router-dom";
import type { LLMProviderResponse, ModelSpec } from "@agent-management-platform/types";
import { useLLMProvidersModelsOnly } from "@agent-management-platform/api-client";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import {
  providerPath,
  routerLabel,
  ViewSectionCard,
  targetRef,
  targetWeight,
  templateLabel,
  WEIGHTED_ROUTER,
  weightShares,
} from "@agent-management-platform/shared-component";

export interface TargetsCardProps {
  orgId: string;
  spec: ModelSpec;
  providersByHandle: Map<string, LLMProviderResponse>;
}

/** One sentence on how the router splits requests. */
export function routingSentence(spec: ModelSpec): string {
  const routing = spec.routing;
  if (!routing) return "Every request goes to the one target.";
  const name = `${routerLabel(routing.policy.name)} (${routing.policy.name} ${routing.policy.version})`;
  const how =
    routing.policy.name === WEIGHTED_ROUTER
      ? `${name} splits requests between the targets by weight.`
      : `${name} sends requests to the targets in turn.`;
  const suspend = routing.params?.suspendDuration;
  const skip =
    typeof suspend === "number" ? ` A failing target is skipped for ${suspend} seconds.` : "";
  return `${how} The first target is the default.${skip}`;
}

export function TargetsCard({ orgId, spec, providersByHandle }: TargetsCardProps) {
  // A provider's exposure is one of its gateway settings, read for all providers at once.
  const { modelsOnly: modelsOnlyProviders } = useLLMProvidersModelsOnly(
    { orgName: orgId },
    { enabled: useFeatureAccess("llm_provider_gateway_read") },
  );
  const weighted = spec.routing?.policy.name === WEIGHTED_ROUTER;
  const weights = spec.targets.map((t) => targetWeight(spec, t) ?? 0);
  const shares = weightShares(weights);
  return (
    <ViewSectionCard title="Targets and routing" description={routingSentence(spec)}>
      <ListingTable.Container>
        <ListingTable>
          <ListingTable.Head>
            <ListingTable.Row>
              <ListingTable.Cell>Target model</ListingTable.Cell>
              <ListingTable.Cell>LLM provider</ListingTable.Cell>
              {weighted && <ListingTable.Cell>Weight</ListingTable.Cell>}
              <ListingTable.Cell>Connection</ListingTable.Cell>
            </ListingTable.Row>
          </ListingTable.Head>
          <ListingTable.Body>
            {spec.targets.map((t, i) => {
              const provider = providersByHandle.get(t.provider);
              const modelsOnly = modelsOnlyProviders.has(t.provider);
              return (
                <ListingTable.Row key={`${t.provider}/${targetRef(t)}`}>
                  <ListingTable.Cell>
                    <Stack direction="row" spacing={1} alignItems="center">
                      <Typography
                        variant="body2"
                        component="code"
                        sx={{ overflowWrap: "anywhere" }}
                      >
                        {t.name}
                      </Typography>
                      {i === 0 && <Chip size="small" color="info" label="Default" />}
                    </Stack>
                    {/* Set only when two targets share a model name; routing tells them apart. */}
                    {t.alias?.trim() && (
                      <Typography variant="caption" color="text.secondary" component="div">
                        Routing name: {t.alias.trim()}
                      </Typography>
                    )}
                  </ListingTable.Cell>
                  <ListingTable.Cell>
                    {provider ? (
                      <Link component={RouterLink} to={providerPath(orgId, provider.uuid)}>
                        {t.provider}
                      </Link>
                    ) : (
                      t.provider
                    )}
                    {provider && ` · ${templateLabel(provider.template)}`}
                  </ListingTable.Cell>
                  {weighted && (
                    <ListingTable.Cell>{`${weights[i]} · ${shares[i]}% of traffic`}</ListingTable.Cell>
                  )}
                  <ListingTable.Cell>
                    {provider && (
                      <Chip
                        size="small"
                        variant="outlined"
                        color={modelsOnly ? "success" : "warning"}
                        label={modelsOnly ? "Direct" : "Via provider's route"}
                      />
                    )}
                  </ListingTable.Cell>
                </ListingTable.Row>
              );
            })}
          </ListingTable.Body>
        </ListingTable>
      </ListingTable.Container>
    </ViewSectionCard>
  );
}
