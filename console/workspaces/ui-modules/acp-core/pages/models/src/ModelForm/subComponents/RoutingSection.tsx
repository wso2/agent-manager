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

import { useCallback, useMemo, useState } from "react";
import {
  Box,
  Button,
  Card,
  CardContent,
  Chip,
  Form,
  Grid,
  LinearProgress,
  ListingTable,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { Route } from "@wso2/oxygen-ui-icons-react";
import { TextInput } from "@agent-management-platform/views";
import type { ModelRoutingPolicyName } from "@agent-management-platform/types";
import {
  filterRoutingPolicies,
  type GuardrailDefinition,
  type GuardrailsCatalogResponse,
  useModelRoutingPoliciesCatalog,
} from "@agent-management-platform/api-client";
import {
  BUILT_IN_ROUTER_VERSION,
  isBuiltInRouter,
  ROUTERS,
  majorVersion,
  type ModelFormErrors,
  PolicySelectorDrawer,
  routerLabel,
  type TargetFormValue,
  targetRef,
  WEIGHTED_ROUTER,
  weightShares,
} from "@agent-management-platform/shared-component";

/**
 * A routing policy picked in the drawer: its major version and, for a router other than the
 * built-in ones, its params.
 */
export interface RouterChange {
  version: string;
  params?: Record<string, unknown>;
}

export interface RoutingSectionProps {
  orgId: string;
  targets: TargetFormValue[];
  /** Unset for a saved Model without routing, which sends every request to its first target. */
  router: ModelRoutingPolicyName | undefined;
  /** The router's major version, such as v1. */
  routerVersion?: string;
  /** Params of a router other than the built-in ones. */
  routerParams?: Record<string, unknown>;
  weights: Record<string, string>;
  suspendDuration: string;
  errors: ModelFormErrors;
  disabled?: boolean;
  onRouterChange: (router: ModelRoutingPolicyName, change: RouterChange) => void;
  onWeightChange: (targetKey: string, weight: string) => void;
  onSuspendDurationChange: (value: string) => void;
}

/**
 * The routers every gateway ships, as catalog rows. The drawer lists them when the policy catalog
 * can't be read because the console has no AI Gateway module, so a Model with two or more targets
 * can still be given routing.
 */
export const BUILT_IN_ROUTING_CATALOG: GuardrailsCatalogResponse = {
  count: ROUTERS.length,
  data: ROUTERS.map((r) => ({
    name: r.name,
    version: BUILT_IN_ROUTER_VERSION,
    displayName: r.label,
    description: "",
    provider: "hub",
    source: "hub",
    categories: ["Routing"],
    isLatest: true,
    status: "installed",
  })),
  hubAvailable: false,
  availabilityScope: "org_managed",
  availabilityKnown: false,
};

/**
 * How requests are split between the targets; required with two or more. The routing policy is
 * picked in a drawer that lists the policy catalog's Routing policies. The built-in routers take
 * their params from the targets (and, weighted, their weights); any other router is configured in
 * the drawer's settings form.
 */
export function RoutingSection({
  orgId,
  targets,
  router,
  routerVersion,
  routerParams,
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
  const [drawer, setDrawer] = useState<"pick" | "edit" | null>(null);
  const catalog = useModelRoutingPoliciesCatalog(orgId, multi);
  // The query doesn't run without the AI Gateway module: offer the built-in routers instead.
  const catalogData =
    catalog.data ?? (!catalog.isLoading && !catalog.error ? BUILT_IN_ROUTING_CATALOG : undefined);
  const builtIn = isBuiltInRouter(router);
  const version = routerVersion ?? BUILT_IN_ROUTER_VERSION;

  const isCurrent = useCallback(
    (p: GuardrailDefinition) => p.name === router && majorVersion(p.version) === version,
    [router, version],
  );
  const current = useMemo(() => catalogData?.data.find(isCurrent), [catalogData, isCurrent]);
  // Editing a router the catalog no longer has an editable row for shows its params read-only.
  const editable = current && (current.status !== "not_installed" || current.parameters !== undefined);

  const handleSubmit = (policy: GuardrailDefinition, settings: Record<string, unknown>) => {
    onRouterChange(policy.name, { version: majorVersion(policy.version), params: settings });
    setDrawer(null);
  };

  return (
    <Form.Section>
      <Form.Header>Routing</Form.Header>
      {!multi && (
        <Typography variant="body2" color="text.secondary">
          With one target, every request goes to it. Add a target to split traffic.
        </Typography>
      )}
      {multi && (
        <Stack spacing={2} sx={{ mt: 1 }}>
          <Card variant="outlined">
            <CardContent>
              <Stack
                direction={{ xs: "column", sm: "row" }}
                spacing={2}
                alignItems={{ xs: "flex-start", sm: "center" }}
                justifyContent="space-between"
              >
                <Stack spacing={0.5} sx={{ minWidth: 0 }}>
                  <Typography variant="caption" color="text.secondary">
                    Routing policy
                  </Typography>
                  {router ? (
                    <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap">
                      <Typography variant="body2" fontWeight={500}>
                        {current?.displayName || routerLabel(router)}
                      </Typography>
                      <Chip label={version} size="small" variant="outlined" />
                      <Typography variant="caption" color="text.secondary" component="code">
                        {router}
                      </Typography>
                    </Stack>
                  ) : (
                    <Typography variant="body2" color="text.secondary">
                      None set: every request goes to the first target. Choose a routing policy to
                      split traffic.
                    </Typography>
                  )}
                </Stack>
                <Stack direction="row" spacing={1}>
                  {router && !builtIn && (
                    <Button
                      variant="outlined"
                      size="small"
                      onClick={() => setDrawer("edit")}
                      disabled={disabled}
                    >
                      Edit settings
                    </Button>
                  )}
                  <Button
                    variant={router ? "outlined" : "contained"}
                    size="small"
                    startIcon={<Route size={16} />}
                    onClick={() => setDrawer("pick")}
                    disabled={disabled}
                  >
                    {router ? "Change routing policy" : "Choose routing policy"}
                  </Button>
                </Stack>
              </Stack>
            </CardContent>
          </Card>
          {/* With none set, a skip time routes round robin, as a built-in router would. */}
          {(!router || builtIn) && (
            <Grid container spacing={2}>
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
          )}
          {router && !builtIn && (
            <Typography variant="body2" color="text.secondary">
              {Object.keys(routerParams ?? {}).length
                ? "This policy's settings are sent as they are; they name targets by alias or model name."
                : "This policy has no settings. Use Edit settings to configure it."}
            </Typography>
          )}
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
      <PolicySelectorDrawer
        open={drawer !== null}
        onClose={() => setDrawer(null)}
        onSubmit={handleSubmit}
        catalogData={catalogData}
        isLoadingCatalog={catalog.isLoading}
        catalogError={catalog.error ?? undefined}
        filterPolicies={filterRoutingPolicies}
        isAdded={isCurrent}
        selectOnly={(p) => isBuiltInRouter(p.name)}
        {...(drawer === "edit" && router
          ? {
              editPolicyKey: `${router}@${version}`,
              matchEdit: isCurrent,
              existingSettings: routerParams,
              ...(editable ? {} : { unavailablePolicy: { name: router } }),
            }
          : {})}
        title="Routing policies"
        subtitle="Choose how requests are spread across the targets. Only policies in the Routing category are listed."
        policyNoun="routing policy"
        loadingLabel="Loading routing policies..."
        searchPlaceholder="Search routing policies"
        catalogErrorLabel="Failed to load routing policies."
        emptySearchTitle="No routing policies match your search"
        emptyCatalogTitle="No routing policies available"
        emptyCatalogDescription="No policy in the catalog is in the Routing category."
      />
    </Form.Section>
  );
}
