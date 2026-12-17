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

import { alpha, Card, CardActionArea, Chip, Divider, Stack, Typography } from "@wso2/oxygen-ui";
import { Plug } from "@wso2/oxygen-ui-icons-react";
import { exactDate, formatRelativeTime } from "@agent-management-platform/shared-component";
import { returnToState } from "@agent-management-platform/views";
import { absoluteRouteMap, type ShadowFindingSummary } from "@agent-management-platform/types";
import { generatePath, useLocation, useNavigate } from "react-router-dom";
import { kindLabel, ownerLabel, providerLabel } from "../ShadowAIDiscovery/shadowUi";
import { ProviderLogoTile } from "../ShadowAIDiscovery/providerLogos";

const agentRoute = absoluteRouteMap.children.org.children.catalog.children.unmanagedAgent;

/** A tinted chip naming what kind of agent this is, as the Managed tab's cards have. */
function KindChip({ label }: { label: string }) {
  return (
    <Chip
      size="small"
      label={label}
      sx={(theme) => ({
        bgcolor: alpha(theme.palette.primary.main, 0.15),
        color: "primary.main",
        fontWeight: 500,
      })}
    />
  );
}

/**
 * An unmanaged agent in the Catalog, laid out like a managed agent's card: its platform's
 * logo, name and kind; where it was found and who created it; and, under a divider, the
 * connector that found it and when a scan last saw it. The whole card opens its page.
 */
export function UnmanagedAgentCard({ orgId, f }: { orgId: string; f: ShadowFindingSummary }) {
  const navigate = useNavigate();
  const location = useLocation();
  const open = () =>
    navigate(
      generatePath(agentRoute.path, { orgId, findingId: f.id }),
      // So the agent page's Back returns to the list as it was: tab, search and filters.
      { state: returnToState(location) },
    );
  const owner = ownerLabel(f.ownerHint);
  const where = [providerLabel(f.provider), f.scope].filter(Boolean).join(" · ");
  const connectors =
    f.foundBy.length > 0 ? f.foundBy.map((s) => s.connectionName) : [f.connectionName];
  const foundBy =
    connectors.length > 1 ? `${connectors[0]} and ${connectors.length - 1} more` : connectors[0];

  return (
    <Card
      variant="outlined"
      sx={{
        height: "100%",
        transition: "border-color 0.2s",
        "&:hover, &:focus-within": { borderColor: "primary.main" },
      }}
    >
      <CardActionArea
        onClick={open}
        sx={{ height: "100%", display: "flex", flexDirection: "column", alignItems: "stretch" }}
      >
        <Stack spacing={2} sx={{ p: 3, flex: 1 }}>
          <Stack direction="row" spacing={2} alignItems="flex-start">
            <ProviderLogoTile provider={f.provider} size={48} />
            <Stack spacing={0.75} sx={{ minWidth: 0 }}>
              <Typography variant="subtitle1" sx={{ fontWeight: 600 }} noWrap title={f.displayName}>
                {f.displayName}
              </Typography>
              <Stack direction="row" spacing={0.75} useFlexGap flexWrap="wrap">
                <KindChip label={kindLabel(f.kind, f.provider)} />
              </Stack>
            </Stack>
          </Stack>
          <Stack spacing={0.5} sx={{ flex: 1, minWidth: 0 }}>
            <Typography variant="body2" color="text.secondary" noWrap title={where}>
              {where}
            </Typography>
            <Typography variant="body2" color="text.secondary" noWrap title={owner || undefined}>
              {owner ? `Created by ${owner}` : "Creator not reported"}
            </Typography>
          </Stack>
          <Divider />
          <Stack direction="row" spacing={1} alignItems="center" justifyContent="space-between">
            <Stack
              direction="row"
              spacing={1}
              alignItems="center"
              sx={{ minWidth: 0, color: "text.secondary" }}
            >
              <Plug size={16} aria-label="Found by" />
              <Typography variant="body2" color="text.secondary" noWrap title={connectors.join(", ")}>
                {foundBy}
              </Typography>
            </Stack>
            <Typography
              variant="body2"
              color="text.secondary"
              component="time"
              dateTime={f.lastSeenAt}
              title={`Last seen ${exactDate(f.lastSeenAt)}`}
              sx={{ flexShrink: 0 }}
            >
              {formatRelativeTime(f.lastSeenAt)}
            </Typography>
          </Stack>
        </Stack>
      </CardActionArea>
    </Card>
  );
}
