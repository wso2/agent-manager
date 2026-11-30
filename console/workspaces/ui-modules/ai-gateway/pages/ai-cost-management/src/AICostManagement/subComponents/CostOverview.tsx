/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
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
import {
  Card,
  CardContent,
  Grid,
  Skeleton,
  Link,
  Stack,
  Typography,
} from "@wso2/oxygen-ui";
import { ChartColumnStacked, ServerCrash } from "@wso2/oxygen-ui-icons-react";
import { Link as RouterLink } from "react-router-dom";
import { StateNotice } from "@agent-management-platform/views";
import {
  buildCostChart,
  changePercent,
  formatChange,
  formatUsdCents,
  groupKey,
  keptMonths,
  monthLabel,
  monthlyTotals,
  unpricedTotals,
  zeroCostNote,
} from "../costFormat";
import { CostFilterBar, useCostSelection } from "./CostFilters";
import { CostChart } from "./CostChart";

/** Groups shown on their own in the chart; the rest are summed as "Other". */
const TOP_GROUPS = 5;

interface CostOverviewProps {
  orgName?: string;
  /** Set on a project's page: only its cost, grouped by what is below a project. */
  projectName?: string;
  /** Set on an agent's page (with its project): only that agent's cost. */
  agentName?: string;
  /** The Requests charged $0 page; the Dashboard selection goes with it. */
  unpricedHref?: string;
}

function Tile({
  label,
  value,
  caption,
  highlight,
  action,
}: {
  label: string;
  value: string;
  caption?: string;
  highlight?: boolean;
  action?: React.ReactNode;
}) {
  return (
    <Card variant="outlined" sx={{ height: "100%" }}>
      <CardContent>
        <Typography variant="body2" color="text.secondary">
          {label}
        </Typography>
        <Typography
          variant="h5"
          fontWeight={600}
          sx={{
            mt: 0.5,
            fontSize: "1.25rem",
            color: highlight ? "primary.main" : "text.primary",
            fontVariantNumeric: "tabular-nums",
          }}
        >
          {value}
        </Typography>
        {(caption || action) && (
          <Typography variant="caption" color="text.secondary">
            {caption}
            {caption && action ? " · " : ""}
            {action}
          </Typography>
        )}
      </CardContent>
    </Card>
  );
}

/** What LLM traffic cost in the kept months, grouped and picked by one dimension. */
export function CostOverview({
  orgName,
  projectName,
  agentName,
  unpricedHref,
}: CostOverviewProps) {
  const selection = useCostSelection(orgName, projectName, agentName);
  const {
    projectScoped,
    groupBy,
    picked,
    names,
    allGroups,
    isLoading,
    error,
    searchParams,
  } = selection;
  const months = useMemo(() => keptMonths(allGroups), [allGroups]);
  const groups = useMemo(
    () =>
      picked.length
        ? allGroups.filter((g) => picked.includes(groupKey(g, groupBy)))
        : allGroups,
    [allGroups, picked, groupBy],
  );

  const totals = monthlyTotals(groups, months);
  const current = totals[months.length - 1] ?? 0;
  const last = totals[months.length - 2] ?? 0;
  const beforeLast = totals[months.length - 3] ?? 0;
  const threeMonths = totals.reduce((a, b) => a + b, 0);
  const change = changePercent(beforeLast, last);
  // This month so far against the whole of last month.
  const currentChange = changePercent(last, current);
  const { missingPrice: missing, usageUnavailable: unavailable } =
    unpricedTotals(groups);

  const {
    series,
    rows: chartRows,
    zeroCost,
  } = buildCostChart(groups, months, groupBy, projectScoped, names, TOP_GROUPS);

  const thisMonth = months.length ? monthLabel(months[months.length - 1]) : "";
  const lastMonth =
    months.length > 1 ? monthLabel(months[months.length - 2]) : "";
  const firstMonth = months.length ? monthLabel(months[0]) : "";

  if (error) {
    return (
      <StateNotice
        compact
        icon={ServerCrash}
        tone="error"
        title="Couldn't load cost"
        description="Couldn't load costs. Reload to try again."
      />
    );
  }

  return (
    <Stack spacing={2.5}>
      <CostFilterBar selection={selection} />

      <Grid container spacing={2}>
        {isLoading ? (
          [0, 1, 2, 3].map((i) => (
            <Grid key={i} size={{ xs: 12, sm: 6, lg: 3 }}>
              <Skeleton variant="rounded" height={104} />
            </Grid>
          ))
        ) : (
          <>
            <Grid size={{ xs: 12, sm: 6, lg: 3 }}>
              <Tile
                label={`This month (${thisMonth}) so far`}
                value={formatUsdCents(current)}
                caption={
                  currentChange === undefined
                    ? undefined
                    : formatChange(currentChange, lastMonth)
                }
                highlight
              />
            </Grid>
            <Grid size={{ xs: 12, sm: 6, lg: 3 }}>
              <Tile
                label={`Last month (${lastMonth})`}
                value={formatUsdCents(last)}
                caption={
                  change === undefined
                    ? undefined
                    : formatChange(
                        change,
                        monthLabel(months[months.length - 3] ?? ""),
                      )
                }
              />
            </Grid>
            <Grid size={{ xs: 12, sm: 6, lg: 3 }}>
              <Tile
                label={`Last 3 months (${firstMonth}–${thisMonth})`}
                value={formatUsdCents(threeMonths)}
                caption={`Includes ${thisMonth} so far`}
              />
            </Grid>
            <Grid size={{ xs: 12, sm: 6, lg: 3 }}>
              <Tile
                label={`Requests charged $0 (${firstMonth}–${thisMonth})`}
                value={String(missing + unavailable)}
                caption={`${missing} no price · ${unavailable} no usage`}
                action={
                  unpricedHref && (
                    <Link
                      component={RouterLink}
                      to={`${unpricedHref}?${searchParams.toString()}`}
                      underline="hover"
                    >
                      Details
                    </Link>
                  )
                }
              />
            </Grid>
          </>
        )}
      </Grid>

      <Card variant="outlined">
        <CardContent>
          <Typography variant="subtitle1" sx={{ mb: 1 }}>
            Monthly cost (USD)
          </Typography>
          {isLoading ? (
            <Skeleton variant="rounded" height={396} />
          ) : groups.length === 0 ? (
            <StateNotice
              compact
              icon={ChartColumnStacked}
              title="No traffic yet"
              description="Costs appear once requests flow through a gateway."
            />
          ) : (
            <CostChart rows={chartRows} series={series} />
          )}
          {zeroCost.length > 0 && (
            <Typography
              variant="caption"
              color="text.secondary"
              sx={{ display: "block", mt: 1 }}
            >
              {zeroCostNote(zeroCost)}
            </Typography>
          )}
          <Typography
            variant="caption"
            color="text.secondary"
            sx={{ display: "block", mt: zeroCost.length ? 0.25 : 1 }}
          >
            UTC months · last 3 months
          </Typography>
        </CardContent>
      </Card>
    </Stack>
  );
}
