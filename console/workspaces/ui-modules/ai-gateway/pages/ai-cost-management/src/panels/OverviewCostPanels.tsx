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

// The cost section the LLM provider page shows, which opens the Dashboard picked to that
// provider, and the parts an agent's Cost tab shares with it.
import React, { useEffect, useState, type ReactNode } from "react";
import { Box, Button, Stack, Typography } from "@wso2/oxygen-ui";
import { ChevronRight, Plus } from "@wso2/oxygen-ui-icons-react";
import { useFeatureManagement } from "@agent-management-platform/feature-management";
import { useConfirmIfUnsaved } from "@agent-management-platform/shared-component";
import { useIsUIPageInstalled } from "@agent-management-platform/views";
import { generatePath, Link } from "react-router-dom";
import { absoluteRouteMap } from "@agent-management-platform/types";
import { EntityCostChart, EntityCostTiles } from "./EntityCostPanel";
import {
  QuickBudgetDialog,
  type QuickBudgetDialogProps,
} from "./QuickBudgetDialog";

const orgNav = absoluteRouteMap.children.org.children;

type AddBudgetProps = Omit<QuickBudgetDialogProps, "onClose">;

/** "Add budget" and its quick form, for users who may create budgets. */
export function AddBudget(props: AddBudgetProps): ReactNode {
  const canCreate = useFeatureManagement().hasAccess("budget_create");
  const [open, setOpen] = useState(false);
  // The draft belongs to the organization it was opened in.
  useEffect(() => setOpen(false), [props.orgName]);
  // The form can leave the page; changes not saved there are asked about first.
  const confirmIfUnsaved = useConfirmIfUnsaved();
  if (!canCreate) return null;
  return (
    <>
      <Button
        size="small"
        variant="outlined"
        startIcon={<Plus size={14} />}
        onClick={() => confirmIfUnsaved(() => setOpen(true))}
        sx={{ borderRadius: 999, textTransform: "none", whiteSpace: "nowrap" }}
      >
        Add budget
      </Button>
      {open && (
        // Keyed by what it is for: its form is filled once, and the page can move to
        // another entity while it is open.
        <QuickBudgetDialog
          key={JSON.stringify(props.start)}
          {...props}
          onClose={() => setOpen(false)}
        />
      )}
    </>
  );
}

/** The LLM provider cost section's header. */
export function CostSectionHeader({ add }: { add?: ReactNode }) {
  return (
    <Box
      display="flex"
      justifyContent="space-between"
      alignItems="center"
      mb={1.5}
    >
      <Typography
        variant="subtitle2"
        color="text.secondary"
        sx={{ fontWeight: 600 }}
      >
        Cost
      </Typography>
      {add}
    </Box>
  );
}

/** "View cost details", below a Cost section's figures. */
function ViewCostDetails({ href }: { href: string }) {
  return (
    <Box sx={{ mt: 1 }}>
      <Button
        component={Link}
        to={href}
        size="small"
        variant="text"
        endIcon={<ChevronRight size={14} />}
        sx={{ minWidth: 0, px: 0, fontSize: "0.75rem" }}
      >
        View cost details
      </Button>
    </Box>
  );
}

/** The organization's budget pages. */
export function budgetRoutes(orgId: string) {
  // Budgets are created and managed at organization level.
  const page = orgNav.costManagement;
  return {
    createHref: generatePath(page.children.budgets.children.create.path, {
      orgId,
    }),
    viewHref: (budgetName: string) =>
      generatePath(page.children.budgets.children.view.path, {
        orgId,
        budgetName,
      }),
  };
}

/** The Dashboard, grouped by `groupBy` and picked to `pick`. */
export function dashboardHref(base: string, groupBy?: string, pick?: string): string {
  if (!groupBy || !pick) return base;
  const q = new URLSearchParams({ groupBy, pick });
  return `${base}?${q.toString()}`;
}

/**
 * One entity's cost: the three totals stacked on the left, a short chart by model beside
 * them, the same height, and the link to its details.
 */
export function CostSummary({
  orgName,
  filter,
  detailsHref,
}: {
  orgName: string;
  /** The entity's cost filter, e.g. `agent:payments/checkout`. */
  filter: string;
  detailsHref: string;
}) {
  return (
    <>
      <Stack
        direction={{ xs: "column", md: "row" }}
        spacing={1.5}
        alignItems="stretch"
      >
        {/* Wider tiles, a narrower chart with slim bars. */}
        <Box sx={{ width: { xs: "100%", md: "40%" }, flexShrink: 0 }}>
          <EntityCostTiles orgName={orgName} filter={filter} stacked />
        </Box>
        <Box sx={{ flex: 1, minWidth: 0 }}>
          <EntityCostChart
            orgName={orgName}
            filter={filter}
            groupBy="model"
            height={130}
            maxBarSize={120}
            fill
          />
        </Box>
      </Stack>
      <ViewCostDetails href={detailsHref} />
    </>
  );
}

/**
 * An LLM provider's cost, a section of its Overview tab, headed as the tab's other
 * sections (Invoke URL & API Key).
 */
export const LLMProviderCostSection: React.FC<{
  orgId: string;
  /** The provider's handle, as budgets and cost name it. */
  providerId: string;
  /** Shown to the user. */
  providerName?: string;
}> = ({ orgId, providerId, providerName }) => {
  const base = generatePath(orgNav.costManagement.path, { orgId });
  const canReadCost = useFeatureManagement().hasAccess("cost_read");
  // This section is imported by the provider page, not turned on as a plugin: it follows the
  // Cost page's own state, so it is not shown where that page is turned off for the console,
  // nor to users who cannot read costs.
  if (useIsUIPageInstalled("ai-gateway/ai-cost-management") !== true || !canReadCost) return null;
  return (
    <Box sx={{ width: "100%" }}>
      <CostSectionHeader
        add={
          <AddBudget
            orgName={orgId}
            start={{ provider: providerId }}
            kind="LLM provider"
            label={providerName ?? providerId}
            {...budgetRoutes(orgId)}
          />
        }
      />
      <CostSummary
        orgName={orgId}
        filter={`llmProvider:${providerId}`}
        detailsHref={dashboardHref(base, "llmProvider", providerId)}
      />
    </Box>
  );
};
