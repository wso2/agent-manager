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

import {
  Box,
  Form,
  Grid,
  LinearProgress,
  ListingTable,
  MenuItem,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { TextInput } from "@agent-management-platform/views";
import type { ModelRoutingPolicyName } from "@agent-management-platform/types";
import type { ModelFormErrors, TargetFormValue } from "../../utils/modelForm";
import { ROUTERS, targetRef, WEIGHTED_ROUTER, weightShares } from "../../utils/routing";

export interface RoutingSectionProps {
  targets: TargetFormValue[];
  router: ModelRoutingPolicyName;
  weights: Record<string, string>;
  suspendDuration: string;
  errors: ModelFormErrors;
  disabled?: boolean;
  onRouterChange: (router: ModelRoutingPolicyName) => void;
  onWeightChange: (targetKey: string, weight: string) => void;
  onSuspendDurationChange: (value: string) => void;
}

/** How requests are split between the targets; required with two or more. */
export function RoutingSection({
  targets,
  router,
  weights,
  suspendDuration,
  errors,
  disabled = false,
  onRouterChange,
  onWeightChange,
  onSuspendDurationChange,
}: RoutingSectionProps) {
  const multi = targets.length > 1;
  const shares = weightShares(targets.map((t) => Number(weights[t.key] ?? 0)));
  return (
    <Form.Section>
      <Form.Header>Routing</Form.Header>
      <Typography variant="body2" color="text.secondary">
        {multi
          ? "Required with more than one target. The policy picks a target for each request."
          : "With one target, every request goes to it. Add a target to split traffic."}
      </Typography>
      {multi && (
        <Stack spacing={2} sx={{ mt: 1 }}>
          <Grid container spacing={2}>
            <Grid size={{ xs: 12, md: 6, xl: 4 }}>
              <TextInput
                select
                id="routing-policy"
                label="Routing policy"
                size="small"
                slotProps={{ select: { SelectDisplayProps: { "aria-label": "Routing policy" } } }}
                value={router}
                onChange={(e) => onRouterChange(e.target.value as ModelRoutingPolicyName)}
                disabled={disabled}
                helperText="Routers the gateway ships at v1."
              >
                {ROUTERS.map((r) => (
                  <MenuItem key={r.name} value={r.name}>
                    {`${r.label} (${r.name})`}
                  </MenuItem>
                ))}
              </TextInput>
            </Grid>
            <Grid size={{ xs: 12, md: 6, xl: 4 }}>
              <TextInput
                id="routing-suspend"
                label="Skip a failing target for (optional)"
                size="small"
                type="number"
                placeholder="e.g. 30"
                value={suspendDuration}
                onChange={(e) => onSuspendDurationChange(e.target.value)}
                disabled={disabled}
                error={Boolean(errors.suspendDuration)}
                helperText={
                  errors.suspendDuration ??
                  "Seconds a target that fails is left out before it's tried again."
                }
                slotProps={{ htmlInput: { min: 1 } }}
              />
            </Grid>
          </Grid>
          {router === WEIGHTED_ROUTER && (
            <ListingTable.Container>
              <ListingTable>
                <ListingTable.Head>
                  <ListingTable.Row>
                    <ListingTable.Cell>Target</ListingTable.Cell>
                    <ListingTable.Cell sx={{ width: 160 }}>Weight</ListingTable.Cell>
                    <ListingTable.Cell sx={{ width: 220 }}>Share of traffic</ListingTable.Cell>
                  </ListingTable.Row>
                </ListingTable.Head>
                <ListingTable.Body>
                  {targets.map((t, i) => {
                    const ref = targetRef(t) || `Target ${i + 1}`;
                    return (
                      <ListingTable.Row key={t.key}>
                        <ListingTable.Cell>
                          <Typography variant="body2" component="code">
                            {ref}
                          </Typography>
                          {t.name && (
                            <Typography variant="caption" color="text.secondary" component="div">
                              {`${t.name}${t.provider ? ` on ${t.provider}` : ""}`}
                            </Typography>
                          )}
                        </ListingTable.Cell>
                        <ListingTable.Cell>
                          <TextInput
                            size="small"
                            type="number"
                            value={weights[t.key] ?? ""}
                            onChange={(e) => onWeightChange(t.key, e.target.value)}
                            disabled={disabled}
                            error={Boolean(errors[`weights.${i}`])}
                            helperText={errors[`weights.${i}`]}
                            slotProps={{
                              htmlInput: { min: 0, "aria-label": `Weight for ${ref}` },
                            }}
                          />
                        </ListingTable.Cell>
                        <ListingTable.Cell>
                          <Stack direction="row" spacing={1} alignItems="center">
                            <Box sx={{ flex: 1 }}>
                              <LinearProgress variant="determinate" value={shares[i]} />
                            </Box>
                            <Typography variant="body2" sx={{ width: 40, textAlign: "right" }}>
                              {`${shares[i]}%`}
                            </Typography>
                          </Stack>
                        </ListingTable.Cell>
                      </ListingTable.Row>
                    );
                  })}
                </ListingTable.Body>
              </ListingTable>
            </ListingTable.Container>
          )}
          {errors.weights && (
            <Typography variant="caption" color="error">
              {errors.weights}
            </Typography>
          )}
        </Stack>
      )}
    </Form.Section>
  );
}
