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

import { useEffect, useState, type ReactNode } from "react";
import {
  Box,
  Button,
  Chip,
  chipClasses,
  CircularProgress,
  IconButton,
  ListingTable,
  SearchBar,
  Stack,
  Switch,
  TablePagination,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { Archive, Eye, Pencil, ReceiptText, SearchX } from "@wso2/oxygen-ui-icons-react";
import { generatePath, useLocation, useNavigate, useParams } from "react-router-dom";
import {
  useDeprecateSubscriptionPlan,
  useGetSubscriptionPlan,
  useListSubscriptionPlans,
  useUpdateSubscriptionPlan,
} from "@agent-management-platform/api-client";
import {
  ResourceListShell,
  useConfirmationDialog,
} from "@agent-management-platform/shared-component";
import { returnToState } from "@agent-management-platform/views";
import { useFeatureAccess } from "@agent-management-platform/feature-management";
import { absoluteRouteMap, type SubscriptionPlan } from "@agent-management-platform/types";
import { PlanConditionChips } from "./PlanConditionChips";
import { PAGE_SIZE_OPTIONS } from "./pageSize";

const SEARCH_DEBOUNCE_MS = 300;

/** The value, once it has stopped changing for `delay` ms. */
function useDebouncedValue<T>(value: T, delay: number): T {
  const [debounced, setDebounced] = useState(value);
  useEffect(() => {
    const timer = setTimeout(() => setDebounced(value), delay);
    return () => clearTimeout(timer);
  }, [value, delay]);
  return debounced;
}

interface SubscriptionPlanTableProps {
  /** Shown in the empty state; the page owns how a plan gets created. */
  createAction?: ReactNode;
}

/** The organization's plans: a full-width search, then a table of name, conditions, status and
 * actions (the active switch, edit, deprecate), paged on the server. A deprecated plan is listed
 * read only, with View. */
/** Fixed column widths, as the management console's plans table has; Conditions takes the rest. */
const COLUMN_WIDTHS = { actions: 140, name: "24%", status: 128 } as const;

/** One action's slot, so the actions line up from row to row whichever of them a row has. */
const ACTION_SLOT = 40;
const SWITCH_SLOT = ACTION_SLOT + 8;

/** What the row's switch and Deprecate do, worded as the management console's plans table. */
const DEACTIVATE_HINT =
  "Deactivate: temporarily stops this plan from being offered on MCP proxies. Current offers and subscriptions keep working, and you can activate it again.";
const ACTIVATE_HINT = "Activate: lets this plan be offered on MCP proxies again.";
const DEPRECATE_HINT =
  "Deprecate: permanently stops this plan from being offered on MCP proxies or subscribed to. Current subscriptions keep working. This can’t be undone.";

/** The status chip: the colour says the state; caption-sized, as the publication cards show one. */
const statusChipSx = {
  typography: "caption",
  [`& .${chipClasses.label}`]: { px: 1.25 },
} as const;

// How long Deprecate waits for the plan's usage before opening the confirmation without it.
const USAGE_WAIT_MS = 3000;

export function SubscriptionPlanTable({ createAction }: SubscriptionPlanTableProps) {
  const { orgId = "" } = useParams<{ orgId: string }>();
  const navigate = useNavigate();
  const location = useLocation();
  const canUpdate = useFeatureAccess("subscription_plan_update");
  // Deprecating is the plans module's delete: the same permission gates it.
  const canDeprecate = useFeatureAccess("subscription_plan_delete");
  const { addConfirmation } = useConfirmationDialog();
  const [search, setSearch] = useState("");
  const [page, setPage] = useState(0);
  const [rowsPerPage, setRowsPerPage] = useState(PAGE_SIZE_OPTIONS[0]);
  const debouncedSearch = useDebouncedValue(search.trim(), SEARCH_DEBOUNCE_MS);

  const { data, isLoading, error, isPlaceholderData } = useListSubscriptionPlans(
    { orgName: orgId },
    { limit: rowsPerPage, offset: page * rowsPerPage, query: debouncedSearch || undefined },
  );
  // While the next page, search or organization loads, the rows on screen are the previous ones:
  // their actions are off, so none acts on a row that is no longer there.
  const stale = isPlaceholderData;
  const updatePlan = useUpdateSubscriptionPlan();
  const deprecatePlan = useDeprecateSubscriptionPlan();
  // Status switches being saved, keyed `${orgId}:${planId}`, with the status they are being set
  // to. Only those switches wait; the others stay usable. A Map, so no plan id hits an inherited
  // property.
  const [saving, setSaving] = useState<ReadonlyMap<string, SubscriptionPlan["status"]>>(
    () => new Map(),
  );
  const savingKey = (planId: string) => `${orgId}:${planId}`;
  // Switches of another organization are not on screen: drop them.
  useEffect(() => {
    setSaving(new Map());
  }, [orgId]);

  const plans = data?.list ?? [];
  const total = data?.pagination.total ?? 0;
  const lastPage = Math.max(0, Math.ceil(total / rowsPerPage) - 1);
  const currentPage = Math.min(page, lastPage);
  // The create prompt is for an organization with no plans, not for an empty search.
  const isFirstRun = !isLoading && total === 0 && debouncedSearch === "" && search.trim() === "";

  // A new search starts from the first page.
  useEffect(() => setPage(0), [debouncedSearch]);
  // A search that shrinks the list can leave `page` past the end.
  useEffect(() => {
    if (page > lastPage) setPage(lastPage);
  }, [page, lastPage]);

  const toggleStatus = (plan: SubscriptionPlan) => {
    const status = plan.status === "ACTIVE" ? "INACTIVE" : "ACTIVE";
    const key = savingKey(plan.id);
    // Removes only this call's own entry: a later toggle of the same switch has replaced it.
    const done = () =>
      setSaving((current) => {
        if (current.get(key) !== status) return current;
        const next = new Map(current);
        next.delete(key);
        return next;
      });
    setSaving((current) => new Map(current).set(key, status));
    // Each call's own promise releases its switch: a second toggle before this one finishes
    // replaces `mutate`'s per-call callbacks, which would leave this switch waiting.
    // On success the list already holds the new status; on failure the switch goes back. The
    // failure itself is shown by the hook.
    updatePlan
      .mutateAsync({
        // A partial update, so a stale row can't overwrite the plan's conditions.
        body: { displayName: plan.displayName, status },
        params: { orgName: orgId, planId: plan.id },
        successText: `${status === "ACTIVE" ? "Activated" : "Deactivated"} plan "${plan.displayName}".`,
      })
      .catch(() => undefined)
      .finally(done);
  };

  // Deprecating keeps the plan for the subscriptions on it, so it is allowed in use too; it can't
  // be undone, so the name must be typed to confirm. The plan's usage is read first, to say how
  // many MCP servers offer it; without it, or when it takes longer than USAGE_WAIT_MS, the dialog
  // still opens. The plan is held with its organization: switching organization discards it, so
  // the dialog never opens, or deprecates, on another organization's page.
  // `at` is when Deprecate was clicked: only a usage read that settles after it counts, so a cached
  // count from earlier can't stand in for the current one.
  const [deprecating, setDeprecating] = useState<
    { plan: SubscriptionPlan; orgId: string; at: number } | null
  >(null);
  const [usageTimedOut, setUsageTimedOut] = useState(false);
  const deprecatingUsage = useGetSubscriptionPlan({
    orgName: deprecating?.orgId ?? orgId,
    planId: deprecating?.plan.id,
  });
  const refetchUsage = deprecatingUsage.refetch;
  const confirmDeprecate = (plan: SubscriptionPlan) =>
    setDeprecating({ plan, orgId, at: Date.now() });
  useEffect(() => {
    setDeprecating(null);
  }, [orgId]);
  useEffect(() => {
    setUsageTimedOut(false);
    if (!deprecating) return undefined;
    // Read the usage again for this click, even when an earlier read is cached.
    void refetchUsage();
    const timer = setTimeout(() => setUsageTimedOut(true), USAGE_WAIT_MS);
    return () => clearTimeout(timer);
  }, [deprecating, refetchUsage]);
  useEffect(() => {
    if (!deprecating) return;
    if (deprecating.orgId !== orgId) {
      setDeprecating(null);
      return;
    }
    const read = !deprecatingUsage.isFetching &&
      ((deprecatingUsage.isSuccess && deprecatingUsage.dataUpdatedAt >= deprecating.at) ||
        (deprecatingUsage.isError && deprecatingUsage.errorUpdatedAt >= deprecating.at));
    if (!read && !usageTimedOut) return;
    const { plan, orgId: planOrgId } = deprecating;
    const offers =
      read && deprecatingUsage.isSuccess ? deprecatingUsage.data?.usage?.mcpProxies ?? 0 : 0;
    setDeprecating(null);
    addConfirmation({
      analytics: { action: "deprecate", entity: "subscription-plan" },
      confirmButtonColor: "error",
      confirmButtonText: "Deprecate",
      confirmationInputLabel: "Type the plan name to confirm",
      confirmationText: plan.displayName,
      description:
        `"${plan.displayName}" stays for the subscriptions on it, which keep working, but it ` +
        "can’t be edited, offered on an MCP server or subscribed to again. This can’t be undone." +
        (offers > 0
          ? ` It is offered on ${offers} MCP server${offers === 1 ? "" : "s"}, which keep it ` +
            "but can't offer it again once they remove it."
          : ""),
      onConfirm: () =>
        deprecatePlan.mutate({
          displayName: plan.displayName,
          orgName: planOrgId,
          planId: plan.id,
        }),
      title: "Deprecate plan",
    });
  }, [
    addConfirmation,
    deprecatePlan,
    deprecating,
    deprecatingUsage.data,
    deprecatingUsage.dataUpdatedAt,
    deprecatingUsage.errorUpdatedAt,
    deprecatingUsage.isError,
    deprecatingUsage.isFetching,
    deprecatingUsage.isSuccess,
    orgId,
    usageTimedOut,
  ]);

  const editPath = (plan: SubscriptionPlan) =>
    generatePath(absoluteRouteMap.children.org.children.subscriptionPlans.children.edit.path, {
      orgId,
      planId: plan.id,
    });

  return (
    <ResourceListShell
      emptyState={{
        action: createAction,
        description:
          "Plans set the conditions an agent subscribes to, such as how many requests, tool " +
          "calls or tokens it can use in a time window. Offer them on the MCP servers you manage.",
        illustration: <ReceiptText size={64} />,
        title: "Create your first subscription plan",
      }}
      error={error}
      isEmpty={isFirstRun}
      isLoading={isLoading}
      isSearchEmpty={plans.length === 0}
      onSearchChange={setSearch}
      resourceName="subscription-plans"
      searchEmptyState={{
        action: (
          <Button onClick={() => setSearch("")} variant="outlined">
            Clear search
          </Button>
        ),
        description: "Try a different search term.",
        illustration: <SearchX size={64} />,
        title: "No matching plans",
      }}
      searchPlaceholder="Search plans"
      searchValue={search}
      toolbar={
        <SearchBar
          fullWidth
          onChange={(event) => setSearch(event.target.value)}
          placeholder="Search plans"
          value={search}
        />
      }
    >
      <Stack spacing={2.5}>
        <ListingTable.Provider>
          <ListingTable.Container>
            {/* Fixed widths, so the columns stay put whatever the rows hold. */}
            <ListingTable sx={{ tableLayout: "fixed", width: "100%" }}>
              <ListingTable.Head>
                <ListingTable.Row>
                  <ListingTable.Cell sx={{ width: COLUMN_WIDTHS.name }}>Name</ListingTable.Cell>
                  <ListingTable.Cell>Conditions</ListingTable.Cell>
                  <ListingTable.Cell align="center" sx={{ width: COLUMN_WIDTHS.status }}>
                    Status
                  </ListingTable.Cell>
                  <ListingTable.Cell align="center" sx={{ width: COLUMN_WIDTHS.actions }}>
                    Actions
                  </ListingTable.Cell>
                </ListingTable.Row>
              </ListingTable.Head>
              <ListingTable.Body>
                {plans.map((plan) => {
                  const pendingStatus = saving.get(savingKey(plan.id));
                  const status = pendingStatus ?? plan.status;
                  const busy = deprecating?.plan.id === plan.id;
                  return (
                    <ListingTable.Row key={plan.id}>
                      <ListingTable.Cell>
                        <Typography
                          noWrap
                          sx={{ fontWeight: 600 }}
                          title={plan.displayName}
                          variant="body2"
                        >
                          {plan.displayName}
                        </Typography>
                      </ListingTable.Cell>
                      <ListingTable.Cell sx={{ overflow: "hidden" }}>
                        {/* One line in every row: the chips that fit, the rest in "+N". */}
                        <PlanConditionChips conditions={plan.conditions} singleLine />
                      </ListingTable.Cell>
                      <ListingTable.Cell align="center">
                        {/* Active green, Inactive yellow, Deprecated red. */}
                        <Chip
                          color={
                            plan.deprecated ? "error" : status === "ACTIVE" ? "success" : "warning"
                          }
                          label={
                            plan.deprecated ? "Deprecated" : status === "ACTIVE" ? "Active" : "Inactive"
                          }
                          size="small"
                          sx={statusChipSx}
                          variant="outlined"
                        />
                      </ListingTable.Cell>
                      <ListingTable.Cell align="center">
                        {/* Each action has its own slot, so they line up from row to row. */}
                        <Stack alignItems="center" direction="row" justifyContent="center">
                          <Box sx={{ display: "flex", justifyContent: "center", width: SWITCH_SLOT }}>
                            {/* A deprecated plan can't change, its status included. */}
                            {!plan.deprecated && (
                              <Tooltip
                                // As the management console's: what the switch does, shown
                                // only to someone who may use it.
                                title={
                                  !canUpdate
                                    ? ""
                                    : status === "ACTIVE"
                                      ? DEACTIVATE_HINT
                                      : ACTIVATE_HINT
                                }
                              >
                                {/* A span, so the tooltip still shows while the switch is off. */}
                                <span>
                                  <Switch
                                    checked={status === "ACTIVE"}
                                    disabled={!canUpdate || stale || pendingStatus !== undefined}
                                    onChange={() => toggleStatus(plan)}
                                    size="small"
                                    slotProps={{
                                      input: {
                                        "aria-label": `${plan.displayName}, ${
                                          status === "ACTIVE" ? "active" : "inactive"
                                        }`,
                                      },
                                    }}
                                  />
                                </span>
                              </Tooltip>
                            )}
                          </Box>
                          <Box sx={{ display: "flex", justifyContent: "center", width: ACTION_SLOT }}>
                            {plan.deprecated ? (
                              // Read only, so anyone who can list the plans can open it.
                              <Tooltip title={`View ${plan.displayName}`}>
                                <IconButton
                                  aria-label={`View ${plan.displayName}`}
                                  onClick={() =>
                                    navigate(editPath(plan), { state: returnToState(location) })
                                  }
                                  size="small"
                                >
                                  <Eye size={16} />
                                </IconButton>
                              </Tooltip>
                            ) : (
                              canUpdate && (
                                <Tooltip title={`Edit ${plan.displayName}`}>
                                  <IconButton
                                    aria-label={`Edit ${plan.displayName}`}
                                    disabled={stale}
                                    onClick={() =>
                                      navigate(editPath(plan), { state: returnToState(location) })
                                    }
                                    size="small"
                                  >
                                    <Pencil size={16} />
                                  </IconButton>
                                </Tooltip>
                              )
                            )}
                          </Box>
                          <Box sx={{ display: "flex", justifyContent: "center", width: ACTION_SLOT }}>
                            {!plan.deprecated && canDeprecate && (
                              <Tooltip title={DEPRECATE_HINT}>
                                <span>
                                  {/* Busy while the plan's usage is read for the confirmation. */}
                                  <IconButton
                                    aria-busy={busy}
                                    aria-label={`Deprecate ${plan.displayName}`}
                                    disabled={stale || busy}
                                    color="error"
                                    onClick={() => confirmDeprecate(plan)}
                                    size="small"
                                  >
                                    {busy ? <CircularProgress size={16} /> : <Archive size={16} />}
                                  </IconButton>
                                </span>
                              </Tooltip>
                            )}
                          </Box>
                        </Stack>
                      </ListingTable.Cell>
                    </ListingTable.Row>
                  );
                })}
              </ListingTable.Body>
            </ListingTable>
          </ListingTable.Container>
        </ListingTable.Provider>

        {total > PAGE_SIZE_OPTIONS[0] && (
          <TablePagination
            component="div"
            count={total}
            getItemAriaLabel={(type) => (type === "next" ? "Next page" : "Previous page")}
            labelDisplayedRows={({ count, from, to }) =>
              `${from}–${to} of ${count.toLocaleString()}`
            }
            labelRowsPerPage="Plans per page"
            onPageChange={(_, next) => setPage(next)}
            onRowsPerPageChange={(event) => {
              setRowsPerPage(parseInt(event.target.value, 10));
              setPage(0);
            }}
            page={currentPage}
            rowsPerPage={rowsPerPage}
            rowsPerPageOptions={PAGE_SIZE_OPTIONS}
          />
        )}
      </Stack>
    </ResourceListShell>
  );
}
