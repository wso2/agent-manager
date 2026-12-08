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

import { useMemo } from "react";
import { generatePath, Link as RouterLink } from "react-router-dom";
import {
  Alert,
  AlertTitle,
  Box,
  Button,
  Chip,
  Link,
  ListingTable,
  Skeleton,
  Stack,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { Cpu } from "@wso2/oxygen-ui-icons-react";
import { useListModels } from "@agent-management-platform/api-client";
import { getErrorMessage } from "@agent-management-platform/shared-component";
import {
  absoluteRouteMap,
  type LLMProviderResponse,
  type ModelDocument,
} from "@agent-management-platform/types";
import {
  accessControlAllows,
  describePlacement,
  isModelsOnly,
  providerRequestFor,
  targetLabel,
  targetsOnProvider,
  type ProviderRequest,
} from "../../utils/modelUsage";

export type LLMProviderUsedByModelsTabProps = {
  providerData: LLMProviderResponse | null | undefined;
  orgName: string | undefined;
  /** Opens the provider's access control (own-route providers). */
  onGoToAccessControl?: () => void;
};

type Row = {
  model: ModelDocument;
  targets: string[];
  requests: ProviderRequest[];
};

const monoSx = { fontFamily: "monospace", fontSize: "0.8125rem" } as const;

/**
 * The Models that target this provider (GET /models?provider=<name>): which
 * target, the path each needs on an own-route provider, and where each Model
 * is deployed. Shown as the provider's "Models" tab; the hidden "Models offered" tab is
 * the provider's own model catalog.
 */
export function LLMProviderUsedByModelsTab({
  providerData,
  orgName,
  onGoToAccessControl,
}: LLMProviderUsedByModelsTabProps) {
  const handle = providerData?.id ?? "";
  const { data, isLoading, error } = useListModels(
    { orgName },
    { provider: handle, limit: 100 },
    { enabled: !!handle },
  );
  const ownRoute = !isModelsOnly(providerData?.exposure);

  const rows = useMemo<Row[]>(() => {
    if (!providerData) return [];
    const names = [providerData.id, providerData.name];
    return (data?.list ?? []).map((model) => {
      const targets = targetsOnProvider(model, names);
      const requests: ProviderRequest[] = [];
      for (const t of targets) {
        const r = providerRequestFor(providerData.template, t.name);
        if (r && !requests.some((x) => x.path === r.path && x.method === r.method)) {
          requests.push(r);
        }
      }
      return { model, targets: targets.map(targetLabel), requests };
    });
  }, [data, providerData]);

  // Paths Models need that the route's access control turns away.
  const blocked = useMemo(() => {
    if (!ownRoute || !providerData) return [];
    const out: { request: ProviderRequest; models: string[] }[] = [];
    for (const row of rows) {
      for (const request of row.requests) {
        if (accessControlAllows(providerData.accessControl, request)) continue;
        const entry = out.find(
          (b) => b.request.path === request.path && b.request.method === request.method,
        );
        const name = row.model.spec.displayName || row.model.metadata.name;
        if (entry) entry.models.push(name);
        else out.push({ request, models: [name] });
      }
    }
    return out;
  }, [ownRoute, providerData, rows]);

  if (!providerData) return null;

  const providerName = providerData.name || providerData.id;

  if (isLoading) {
    return (
      <Stack spacing={1}>
        {[1, 2, 3].map((i) => (
          <Skeleton key={i} variant="rounded" height={40} />
        ))}
      </Stack>
    );
  }

  if (error) {
    return (
      <Alert severity="error">
        Couldn&apos;t load the models that use this provider. {getErrorMessage(error)}
      </Alert>
    );
  }

  return (
    <Stack spacing={2}>
      <Stack spacing={0.5}>
        <Typography variant="subtitle1">Models that use this provider</Typography>
        <Typography variant="body2" color="text.secondary">
          {ownRoute
            ? `These models reach ${providerName} through its route, so its access control, rate limits and guardrails apply to their traffic.`
            : `These models call the vendor directly with ${providerName}'s credential. The provider goes to a gateway with each of them.`}
        </Typography>
      </Stack>

      {rows.length === 0 ? (
        <ListingTable.Container>
          <ListingTable.EmptyState
            illustration={<Cpu size={48} />}
            title="No models use this provider"
            description="Models that have a target on this provider are listed here."
          />
        </ListingTable.Container>
      ) : (
        <ListingTable.Container sx={{ overflowX: "auto" }}>
          <ListingTable density="compact">
            <ListingTable.Head>
              <ListingTable.Row>
                <ListingTable.Cell>Model</ListingTable.Cell>
                <ListingTable.Cell>Target</ListingTable.Cell>
                {ownRoute && <ListingTable.Cell>Path it needs</ListingTable.Cell>}
                <ListingTable.Cell>Deployment</ListingTable.Cell>
              </ListingTable.Row>
            </ListingTable.Head>
            <ListingTable.Body>
              {rows.map(({ model, targets, requests }) => {
                const href = generatePath(
                  absoluteRouteMap.children.org.children.models.children.view.path,
                  { orgId: orgName ?? "", modelId: model.metadata.name },
                );
                const placements = model.status?.gateways ?? [];
                return (
                  <ListingTable.Row key={model.metadata.name}>
                    <ListingTable.Cell>
                      <Stack direction="row" spacing={1} alignItems="baseline" flexWrap="wrap" useFlexGap>
                        <Link component={RouterLink} to={href} underline="hover" fontWeight={500}>
                          {model.spec.displayName || model.metadata.name}
                        </Link>
                        <Typography component="code" variant="caption" color="text.secondary" sx={monoSx}>
                          {model.spec.modelName}
                        </Typography>
                      </Stack>
                    </ListingTable.Cell>
                    <ListingTable.Cell>
                      <Stack spacing={0.25}>
                        {targets.map((t) => (
                          <Typography key={t} component="code" variant="body2" sx={monoSx}>
                            {t}
                          </Typography>
                        ))}
                      </Stack>
                    </ListingTable.Cell>
                    {ownRoute && (
                      <ListingTable.Cell>
                        {requests.length > 0 ? (
                          <Stack spacing={0.25}>
                            {requests.map((r) => (
                              <Typography
                                key={`${r.method} ${r.path}`}
                                component="code"
                                variant="body2"
                                sx={monoSx}
                              >
                                {r.method} {r.path}
                              </Typography>
                            ))}
                          </Stack>
                        ) : (
                          <Typography variant="body2" color="text.secondary">
                            —
                          </Typography>
                        )}
                      </ListingTable.Cell>
                    )}
                    <ListingTable.Cell>
                      {placements.length === 0 ? (
                        <Chip size="small" label="Not deployed" variant="outlined" />
                      ) : (
                        <Stack direction="row" spacing={0.5} flexWrap="wrap" useFlexGap>
                          {placements.map((p) => {
                            const d = describePlacement(p);
                            const chip = (
                              <Chip
                                key={p.gatewayId}
                                size="small"
                                color={d.color}
                                variant="outlined"
                                label={d.label}
                              />
                            );
                            return d.detail ? (
                              <Tooltip key={p.gatewayId} title={d.detail} placement="top" arrow>
                                {chip}
                              </Tooltip>
                            ) : (
                              chip
                            );
                          })}
                        </Stack>
                      )}
                    </ListingTable.Cell>
                  </ListingTable.Row>
                );
              })}
            </ListingTable.Body>
          </ListingTable>
        </ListingTable.Container>
      )}

      {blocked.map(({ request, models }) => (
        <Alert
          key={`${request.method} ${request.path}`}
          severity="warning"
          action={
            onGoToAccessControl ? (
              <Button color="inherit" size="small" onClick={onGoToAccessControl}>
                Edit access control
              </Button>
            ) : undefined
          }
        >
          <AlertTitle>
            Access control blocks {request.method} {request.path}
          </AlertTitle>
          <Box component="span">
            Models can&apos;t be deployed through this route until it allows that path. Used by{" "}
            {models.join(", ")}.
          </Box>
        </Alert>
      ))}
    </Stack>
  );
}

export default LLMProviderUsedByModelsTab;
