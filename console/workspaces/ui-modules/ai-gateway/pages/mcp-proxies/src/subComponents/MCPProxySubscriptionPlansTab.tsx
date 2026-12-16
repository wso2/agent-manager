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
  useEffect,
  useMemo,
  useState,
  type ChangeEvent,
  type MouseEvent,
} from "react";
import { Link as RouterLink, generatePath } from "react-router-dom";
import {
  alpha,
  Alert,
  Box,
  Button,
  Chip,
  Dialog,
  DialogActions,
  DialogContent,
  DialogContentText,
  DialogTitle,
  Form,
  Grid,
  SearchBar,
  Skeleton,
  Stack,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import {
  Check,
  Layers,
  SearchX,
  ShieldCheck,
} from "@wso2/oxygen-ui-icons-react";
import {
  extractServerErrorMessage,
  useListAllSubscriptionPlans,
} from "@agent-management-platform/api-client";
import {
  absoluteRouteMap,
  type MCPProxy,
  type MCPProxyEndpoint,
  type MCPProxyPolicy,
  type SubscriptionPlan,
} from "@agent-management-platform/types";
import { managedLockReason } from "@agent-management-platform/shared-component";
import { StateNotice } from "@agent-management-platform/views";
import { useFeatureAccess, useResourceAccess } from "@agent-management-platform/feature-management";
import {
  missingPolicies,
  policyDetails,
  policyLabel,
  requiredPolicies,
  withPoliciesAdded,
} from "./subscriptionPolicies";

/** Whether a plan's expiry time has passed. An expired plan counts as inactive. */
export const isExpired = (plan: { expiryTime?: string }, now: number = Date.now()): boolean => {
  if (!plan.expiryTime) return false;
  const at = Date.parse(plan.expiryTime);
  return !Number.isNaN(at) && at <= now;
};

/** One card: a plan of the organization, or a handle the proxy offers that isn't listed. */
export type PlanOption = {
  id: string;
  displayName: string;
  description?: string;
  expiryTime?: string;
  status?: SubscriptionPlan["status"];
  /**
   * A deprecated (or inactive, or expired) plan can't be offered anew; one the proxy offers
   * stays, and can be unticked.
   */
  deprecated?: boolean;
  conditions?: SubscriptionPlan["conditions"];
  /**
   * A selected plan the plan list didn't include (for example, a list kept from before a failed
   * refetch): its conditions, and so the policies it needs, are unknown.
   */
  unknown?: boolean;
};

/**
 * The cards: active plans that aren't deprecated, plus the selected plans whatever their status. A
 * plan since deactivated or deprecated stays while it is selected; once unticked it leaves the
 * list, as it can't be offered anew.
 */
export function planOptions(
  plans: SubscriptionPlan[],
  selected: string[],
  now: number = Date.now(),
  offered: string[] = [],
): PlanOption[] {
  const byId = new Map(plans.map((p) => [p.id, p]));
  const options: PlanOption[] = plans
    .filter(
      (p) =>
        (p.status === "ACTIVE" && !p.deprecated && !isExpired(p, now)) ||
        selected.includes(p.id) ||
        // An offered plan unticked here stays listed, greyed out, until the removal is saved.
        offered.includes(p.id),
    )
    .map((p) => ({
      id: p.id,
      displayName: p.displayName,
      description: p.description,
      expiryTime: p.expiryTime,
      status: p.status,
      deprecated: p.deprecated,
      conditions: p.conditions,
    }));
  for (const id of selected) {
    if (!byId.has(id)) options.push({ id, displayName: id, unknown: true });
  }
  return options;
}

/**
 * Why unticking an offered plan needs confirming, as the management console words it: a plan that
 * can't be offered anew can't come back once its removal is saved.
 */
export function removalMessage(option: PlanOption): string {
  const name = `\u201c${option.displayName}\u201d`;
  if (option.deprecated) {
    return `${name} is deprecated. If you remove it and save, you can\u2019t offer it on this MCP proxy again.`;
  }
  if (option.status === "INACTIVE") {
    return `${name} is inactive. If you remove it and save, you can\u2019t offer it on this MCP proxy again unless the plan is activated.`;
  }
  return `${name} has expired. If you remove it and save, you can\u2019t offer it on this MCP proxy again.`;
}

/**
 * The options whose name, description or id holds the search, case aside, as the management
 * console's plan search; the order (and so the selection) is kept.
 */
export function matchingPlans(
  options: PlanOption[],
  search: string,
): PlanOption[] {
  const term = search.trim().toLowerCase();
  if (term === "") return options;
  return options.filter((o) =>
    [o.displayName, o.description ?? "", o.id].some((text) =>
      text.toLowerCase().includes(term),
    ),
  );
}

/** What the Deprecated or Expired chip of a plan means, worded as the management console's. */
export function statusHint(option: PlanOption): string {
  return option.deprecated
    ? "This plan is deprecated. It keeps serving this MCP proxy\u2019s subscribers, but once removed it can\u2019t be offered again."
    : "This plan has expired. It keeps serving this MCP proxy\u2019s subscribers, but once removed it can\u2019t be offered again.";
}

/**
 * The count over the cards, as the management console's: "3 of 9 plans offered" while editable,
 * with the number in the primary colour; "3 plans offered" in green when read only.
 */
function OfferedSummary({
  count,
  readOnly,
  total,
}: {
  count: number;
  readOnly: boolean;
  total: number;
}) {
  const number = (
    <Typography
      component="span"
      sx={{
        color: readOnly ? "success.main" : "primary.main",
        fontSize: 20,
        fontWeight: 500,
      }}
    >
      {count}
    </Typography>
  );
  return (
    <Typography
      color="text.secondary"
      data-testid="offered-summary"
      variant="body2"
    >
      {number}
      {readOnly
        ? ` ${count === 1 ? "plan" : "plans"} offered`
        : ` of ${total} ${total === 1 ? "plan" : "plans"} offered`}
    </Typography>
  );
}

/** The options with the offered plans first, each group keeping its order (a stable sort). */
export function offeredFirst(
  options: PlanOption[],
  offered: string[],
): PlanOption[] {
  const isOffered = (o: PlanOption) => offered.includes(o.id);
  return [
    ...options.filter(isOffered),
    ...options.filter((o) => !isOffered(o)),
  ];
}

/**
 * Whether the required policies of the selected plans are known: every selected plan is in the
 * plan list. While one isn't, no policies are offered for attaching, as its conditions would
 * read as none.
 */
export const conditionsKnown = (selected: string[], options: PlanOption[]): boolean => {
  const byId = new Map(options.map((o) => [o.id, o]));
  return selected.every((id) => {
    const o = byId.get(id);
    return o !== undefined && !o.unknown;
  });
};

/** Whether a plan can be offered anew: active, not expired and not deprecated. */
export const isAvailable = (option: PlanOption, now: number = Date.now()): boolean =>
  !option.deprecated && option.status === "ACTIVE" && !isExpired(option, now);

/** The next expiry time after `now` among the plans, when one is due; the clock moves on then. */
export function nextExpiry(
  plans: readonly { expiryTime?: string }[],
  now: number,
): number | undefined {
  let next: number | undefined;
  for (const p of plans) {
    const at = p.expiryTime ? Date.parse(p.expiryTime) : NaN;
    if (!Number.isNaN(at) && at > now && (next === undefined || at < next)) next = at;
  }
  return next;
}

/**
 * The plans ticked on this tab (selected, not yet offered) that can no longer be offered
 * anew, checked at the moment of saving: one may have expired since it was ticked.
 */
export function newlyUnavailable(
  selected: string[],
  offered: string[],
  options: PlanOption[],
  now: number = Date.now(),
): PlanOption[] {
  return options.filter(
    (o) => selected.includes(o.id) && !offered.includes(o.id) && !o.unknown && !isAvailable(o, now),
  );
}

/** Whether a policy is among the ones the selected plans still need. */
export const stillMissing = (
  policy: { name: string; version: string },
  missing: readonly { name: string; version: string }[],
): boolean => missing.some((m) => m.name === policy.name && m.version === policy.version);

// setTimeout's longest delay; an expiry further off is waited for in steps.
const MAX_TIMER_MS = 2_147_483_647;

export function samePlans(a: string[], b: string[]): boolean {
  return a.length === b.length && a.every((id) => b.includes(id));
}

/** Toggles a plan, keeping the order plans were picked in. */
export function togglePlan(selected: string[], id: string): string[] {
  return selected.includes(id) ? selected.filter((s) => s !== id) : [...selected, id];
}

/** "Jan 1, 2030", as the API control plane shows a plan's expiry. */
export const shortDate = (value: string) =>
  new Date(value).toLocaleDateString(undefined, {
    month: "short",
    day: "numeric",
    year: "numeric",
  });

const CHECK_SIZE = 20;
const NAME_LINE_HEIGHT = 28;

/** The plan's name on one line; the whole name on hover, only when it is cut short. */
function PlanName({ name, unavailable }: { name: string; unavailable?: boolean }) {
  const [cut, setCut] = useState(false);
  return (
    <Tooltip describeChild disableHoverListener={!cut} title={name}>
      <Typography
        noWrap
        variant="subtitle1"
        onMouseEnter={(e: MouseEvent<HTMLElement>) =>
          setCut(e.currentTarget.scrollWidth > e.currentTarget.clientWidth)
        }
        sx={{ color: unavailable ? "text.secondary" : undefined, fontWeight: 600, minWidth: 0 }}
      >
        {name}
      </Typography>
    </Tooltip>
  );
}

/** Up to two lines of description; the whole text on hover, only when it is cut short. */
function PlanDescription({ text }: { text: string }) {
  const [cut, setCut] = useState(false);
  return (
    <Tooltip describeChild disableHoverListener={!cut} title={text} placement="bottom-start">
      <Typography
        variant="body2"
        color="text.secondary"
        onMouseEnter={(e: MouseEvent<HTMLElement>) =>
          setCut(e.currentTarget.scrollHeight > e.currentTarget.clientHeight)
        }
        sx={{
          display: "-webkit-box",
          overflow: "hidden",
          WebkitBoxOrient: "vertical",
          WebkitLineClamp: 2,
          wordBreak: "break-word",
        }}
      >
        {text}
      </Typography>
    </Tooltip>
  );
}

/** The drawn checkbox: a real one can't sit inside the card's button. */
function SelectionSquare({ selected }: { selected: boolean }) {
  return (
    <Box
      sx={{
        alignItems: "center",
        bgcolor: selected ? "primary.main" : "transparent",
        border: 1.5,
        borderColor: selected ? "primary.main" : "text.disabled",
        borderRadius: "6px",
        color: "primary.contrastText",
        display: "flex",
        flexShrink: 0,
        height: CHECK_SIZE,
        justifyContent: "center",
        width: CHECK_SIZE,
      }}
    >
      {selected && <Check size={14} strokeWidth={3} />}
    </Box>
  );
}

/** One plan: the whole card is the checkbox. Name, expiry, then the description. */
function PlanCard({
  option,
  selected,
  onToggle,
  removing = false,
}: {
  option: PlanOption;
  selected: boolean;
  onToggle?: () => void;
  /** Unticked here and offered: removed on save, greyed out and unselectable until then. */
  removing?: boolean;
}) {
  const readOnly = !onToggle || removing;
  return (
    <Form.CardButton
      role="checkbox"
      aria-checked={selected}
      aria-disabled={readOnly}
      aria-label={option.displayName}
      data-testid={`plan-card-${option.id}`}
      onClick={readOnly ? undefined : onToggle}
      selected={selected}
      tabIndex={readOnly ? -1 : 0}
      sx={(theme) => ({
        alignItems: "flex-start",
        borderColor: selected ? "primary.main" : "divider",
        display: "flex",
        flexDirection: "column",
        gap: 1.5,
        height: "100%",
        p: 2.5,
        width: "100%",
        ...(selected && { backgroundColor: alpha(theme.palette.primary.main, 0.06) }),
        ...(readOnly && { cursor: "default" }),
        ...(removing && { opacity: 0.5 }),
      })}
    >
      <Box sx={{ alignItems: "flex-start", display: "flex", gap: 1.5, minWidth: 0, width: "100%" }}>
        <Box sx={{ alignItems: "center", display: "flex", height: NAME_LINE_HEIGHT }}>
          <SelectionSquare selected={selected} />
        </Box>
        <Box sx={{ display: "flex", flex: 1, flexDirection: "column", gap: 0.75, minWidth: 0 }}>
          <Box
            sx={{ alignItems: "center", display: "flex", gap: 1, minHeight: NAME_LINE_HEIGHT }}
          >
            <PlanName
              name={option.displayName}
              unavailable={!isAvailable(option)}
            />
            {/* A state, coloured as the management console's: Deprecated red, Inactive and
                Expired yellow. */}
            {!isAvailable(option) && option.status !== undefined && (
              <Tooltip
                describeChild
                // As the management console's: Deprecated and Expired explain what removing does;
                // Inactive says it all (it can be activated again).
                disableHoverListener={
                  !option.deprecated && option.status === "INACTIVE"
                }
                title={statusHint(option)}
              >
                <Chip
                  color={option.deprecated ? "error" : "warning"}
                  label={
                    option.deprecated
                      ? "Deprecated"
                      : option.status === "INACTIVE"
                        ? "Inactive"
                        : "Expired"
                  }
                  size="small"
                  sx={{ flexShrink: 0 }}
                  variant="outlined"
                />
              </Tooltip>
            )}
          </Box>
          {option.expiryTime && (
            <Chip
              size="small"
              label={`Expires ${shortDate(option.expiryTime)}`}
              sx={{ alignSelf: "flex-start" }}
            />
          )}
        </Box>
      </Box>
      <Box sx={{ minHeight: 40, textAlign: "start", width: "100%" }}>
        {option.description && <PlanDescription text={option.description} />}
      </Box>
    </Form.CardButton>
  );
}

/** The policies, one per line, as `name version`. */
function PolicyBullets({ policies }: { policies: MCPProxyPolicy[] }) {
  return (
    <Box component="ul" sx={{ m: 0, mt: 0.5, pl: 2.5 }}>
      {policies.map((p) => (
        <li key={p.name}>
          <Box component="code" sx={{ fontFamily: "monospace" }}>
            {policyLabel(p)}
          </Box>
        </li>
      ))}
    </Box>
  );
}

/** The policies as bordered rows: icon, display name, version chip and a one-line summary. */
function PolicyRows({ policies }: { policies: MCPProxyPolicy[] }) {
  return (
    <Stack component="ul" spacing={1} sx={{ listStyle: "none", m: 0, p: 0 }}>
      {policies.map((p) => {
        const { title, version, summary } = policyDetails(p);
        return (
          <Box
            component="li"
            key={p.name}
            sx={{
              alignItems: "center",
              border: 1,
              borderColor: "divider",
              borderRadius: 1,
              display: "flex",
              gap: 1.5,
              px: 2,
              py: 1.25,
            }}
          >
            <Box sx={{ color: "primary.main", display: "flex", flexShrink: 0 }}>
              <ShieldCheck size={18} />
            </Box>
            <Box sx={{ flex: 1, minWidth: 0 }}>
              <Typography variant="body2" sx={{ fontWeight: 500 }}>
                {title}
              </Typography>
              {summary && (
                <Typography variant="caption" color="text.secondary" sx={{ display: "block" }}>
                  {summary}
                </Typography>
              )}
            </Box>
            <Chip size="small" variant="outlined" label={version} sx={{ flexShrink: 0 }} />
          </Box>
        );
      })}
    </Stack>
  );
}

export type MCPProxySubscriptionPlansTabProps = {
  proxy: MCPProxy;
  orgName?: string;
  /** Saves the proxy with these plans, and the endpoints when their policies changed. */
  onSave: (subscriptionPlans: string[], endpoints?: MCPProxyEndpoint[]) => Promise<unknown>;
  isSaving: boolean;
  /** Offers to attach the policies the plans need; ATTACH_POLICIES_ENABLED when left out. */
  attachPolicies?: boolean;
};

// Will enable attaching once attaching subscription-validation v2 together with other policies
// works (see #2742). Until then, the attach popup and the missing-policies warning are hidden,
// and the user attaches the policies on the endpoints.
export const ATTACH_POLICIES_ENABLED = false;

type AttachPrompt = { plan: string; policies: MCPProxyPolicy[] } | null;

/**
 * The plans an MCP proxy offers, for every endpoint. Plans are the core's, so it needs no other
 * module.
 */
export function MCPProxySubscriptionPlansTab({
  proxy,
  orgName,
  onSave,
  isSaving,
  attachPolicies = ATTACH_POLICIES_ENABLED,
}: MCPProxySubscriptionPlansTabProps) {
  const { canWrite } = useResourceAccess("mcp_proxy");
  const canReadPlans = useFeatureAccess("subscription_plan_read");
  const offered = useMemo(() => proxy.subscriptionPlans ?? [], [proxy.subscriptionPlans]);
  const savedEndpoints = useMemo(() => proxy.endpoints ?? [], [proxy.endpoints]);
  const [selected, setSelected] = useState<string[]>(offered);
  // An offered plan that can't be offered anew, waiting for the user to confirm its untick.
  const [pendingRemoval, setPendingRemoval] = useState<PlanOption | null>(null);
  const [search, setSearch] = useState("");
  const [endpoints, setEndpoints] =
    useState<MCPProxyEndpoint[]>(savedEndpoints);
  const [prompt, setPrompt] = useState<AttachPrompt>(null);
  const [saveError, setSaveError] = useState<string>();
  // Saved data arriving resets the edit, and with it any open prompt to attach policies, which
  // was worked out from the selection it replaces.
  useEffect(() => {
    setSelected(offered);
    setPrompt(null);
  }, [offered]);
  useEffect(() => {
    setEndpoints(savedEndpoints);
    setPrompt(null);
  }, [savedEndpoints]);

  // Every page: an offered plan past the first still needs its conditions for the policy checks.
  const { data, isLoading, error } = useListAllSubscriptionPlans({
    orgName: canReadPlans ? orgName : undefined,
  });
  // The clock the cards are filtered by, moved on when a plan expires, so a plan that expires
  // while the tab is open stops being offered.
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const at = nextExpiry(data?.list ?? [], now);
    if (at === undefined) return undefined;
    const timer = setTimeout(() => setNow(Date.now()), Math.min(at - Date.now() + 1, MAX_TIMER_MS));
    return () => clearTimeout(timer);
  }, [data, now]);
  const options = useMemo(
    () => planOptions(data?.list ?? [], selected, now, offered),
    [data, selected, now, offered],
  );
  const byId = useMemo(() => new Map(options.map((o) => [o.id, o])), [options]);
  const plansOf = (ids: string[]) =>
    ids.flatMap((id) => byId.get(id) ?? []).map((o) => ({ conditions: o.conditions ?? [] }));

  // A proxy an AI Gateway manages offers the plans it was imported with, read only.
  const editable = canWrite && canReadPlans && !proxy.projectName && !proxy.managed;
  // The plans the proxy offers come first, in the list's order, then the rest. Sorted by what is
  // saved, not by the ticks, so a card doesn't move from under the pointer when it is clicked.
  const shown = useMemo(() => {
    const visible = editable
      ? options
      : options.filter((o) => offered.includes(o.id));
    return offeredFirst(visible, offered);
  }, [editable, options, offered]);
  const matching = useMemo(() => matchingPlans(shown, search), [shown, search]);
  const policiesChanged = endpoints !== savedEndpoints;
  const dirty = !samePlans(selected, offered) || policiesChanged;
  // A selected plan missing from the list (a refetch failed after it was offered) has unknown
  // conditions: nothing is offered for attaching until the list has it.
  const known = conditionsKnown(selected, options);
  const missing =
    data && known ? missingPolicies(requiredPolicies(plansOf(selected)), endpoints) : [];

  const attachMissing = (policies: MCPProxyPolicy[]) =>
    setEndpoints((eps) =>
      eps.map((ep) => ({ ...ep, policies: withPoliciesAdded(ep.policies ?? [], policies) })),
    );

  const toggle = (option: PlanOption) => {
    // A plan since deactivated or deprecated can be unticked, never ticked anew.
    if (!selected.includes(option.id) && !isAvailable(option)) return;
    // Unticking one asks first: once the removal is saved, it can't be offered again.
    if (
      selected.includes(option.id) &&
      !isAvailable(option) &&
      !option.unknown
    ) {
      setPendingRemoval(option);
      return;
    }
    const next = togglePlan(selected, option.id);
    setSelected(next);
    if (next.length < selected.length) return;
    // A newly picked plan offers the policies it needs that some endpoint still lacks.
    // No prompt while any selected plan's conditions are unknown: its policies can't be worked out.
    if (option.unknown || !conditionsKnown(next, options)) return;
    const needed = missingPolicies(
      requiredPolicies(plansOf([option.id])),
      endpoints,
    );
    if (attachPolicies && needed.length > 0) {
      setPrompt({ plan: option.displayName, policies: needed });
    }
  };

  const discard = () => {
    setPendingRemoval(null);
    setSelected(offered);
    setEndpoints(savedEndpoints);
    setPrompt(null);
    setSaveError(undefined);
  };
  const save = async () => {
    setSaveError(undefined);
    // A plan ticked while it was available may have expired since; the offered ones may stay
    // as they are.
    const unavailable = newlyUnavailable(selected, offered, options);
    if (unavailable.length > 0) {
      setSaveError(
        `${unavailable.map((o) => o.displayName).join(", ")} can't be offered any more. ` +
          "Untick it and save again.",
      );
      return;
    }
    try {
      await onSave(selected, policiesChanged ? endpoints : undefined);
    } catch (e) {
      setSaveError(
        extractServerErrorMessage(e) ?? "Couldn't save the subscription plans. Try again.",
      );
    }
  };
  const plansHref = orgName
    ? generatePath(absoluteRouteMap.children.org.children.subscriptionPlans.path, {
        orgId: orgName,
      })
    : undefined;

  return (
    <Stack spacing={2.5} data-testid="mcp-proxy-subscription-plans">
      {proxy.managed && <Alert severity="info">{managedLockReason(proxy.managed)}</Alert>}
      <Stack
        alignItems="center"
        direction="row"
        justifyContent="space-between"
        spacing={2}
      >
        <Typography variant="body2">
          Plans agents can subscribe to on this MCP proxy, across all its
          endpoints.
        </Typography>
        {data && shown.length > 0 && (
          <Box sx={{ flexShrink: 0 }}>
            <OfferedSummary
              // Only the plans the list has: one it is missing is not counted.
              count={
                selected.filter((id) => byId.has(id) && !byId.get(id)?.unknown)
                  .length
              }
              readOnly={!editable}
              total={shown.length}
            />
          </Box>
        )}
      </Stack>
      {/* Only with plans to search; it narrows the cards, keeping their order and ticks. */}
      {shown.length > 0 && !(isLoading && canReadPlans) && (
        <SearchBar
          onChange={(e: ChangeEvent<HTMLInputElement>) =>
            setSearch(e.target.value)
          }
          placeholder="Search plans"
          size="small"
          value={search}
          width="standard"
        />
      )}

      {attachPolicies && data && !known && (
        <Alert severity="warning">
          Some selected plans couldn&apos;t be loaded, so the policies they need are unknown. Reload
          the plans before attaching policies.
        </Alert>
      )}
      {/* Hidden while the attach dialog is open; shown once it is skipped. */}
      {attachPolicies && missing.length > 0 && prompt === null && (
        <Alert
          severity="warning"
          action={
            editable ? (
              <Button
                color="inherit"
                size="small"
                onClick={() => setPrompt({ plan: "The selected plans", policies: missing })}
              >
                Attach
              </Button>
            ) : undefined
          }
        >
          You have not yet attached the following required policies:
          <PolicyBullets policies={missing} />
        </Alert>
      )}
      {error ? (
        <Alert severity="error">
          Couldn&apos;t load the subscription plans. Refresh the page to try again.
        </Alert>
      ) : null}

      {isLoading && canReadPlans ? (
        <Grid container spacing={2}>
          {[0, 1, 2].map((i) => (
            <Grid key={i} size={{ xs: 12, sm: 6, md: 4 }}>
              <Skeleton variant="rounded" height={120} />
            </Grid>
          ))}
        </Grid>
      ) : shown.length === 0 && !error ? (
        // A failed read shows only its error: the plans may well exist.
        <StateNotice
          icon={Layers}
          compact
          title={editable ? "No active subscription plans" : "No plans offered"}
          description={
            editable
              ? "Create a plan, then come back to offer it on this MCP proxy."
              : "This MCP proxy doesn't offer any subscription plans."
          }
          actions={
            editable && plansHref ? (
              <Button component={RouterLink} to={plansHref} variant="outlined">
                Go to Subscription Plans
              </Button>
            ) : undefined
          }
        />
      ) : matching.length === 0 && shown.length > 0 ? (
        <StateNotice
          icon={SearchX}
          compact
          title="No plans match your search"
          description="Try a different search term."
          actions={
            <Button onClick={() => setSearch("")} variant="outlined">
              Clear search
            </Button>
          }
        />
      ) : (
        <Grid container spacing={2}>
          {matching.map((option) => (
            <Grid key={option.id} size={{ xs: 12, sm: 6, md: 4 }}>
              <PlanCard
                option={option}
                removing={
                  offered.includes(option.id) &&
                  !selected.includes(option.id) &&
                  !isAvailable(option)
                }
                selected={selected.includes(option.id)}
                onToggle={editable && !isSaving ? () => toggle(option) : undefined}
              />
            </Grid>
          ))}
        </Grid>
      )}

      {saveError && <Alert severity="error">{saveError}</Alert>}
      {editable && (
        <Stack direction="row" spacing={1.5} justifyContent="flex-end">
          <Button variant="outlined" onClick={discard} disabled={!dirty || isSaving}>
            Discard
          </Button>
          <Button
            variant="contained"
            onClick={() => void save()}
            disabled={!dirty || isSaving}
          >
            {isSaving ? "Saving..." : "Save"}
          </Button>
        </Stack>
      )}

      {/* Cancel keeps the plan offered, as it was. */}
      <Dialog
        aria-labelledby="remove-plan-title"
        fullWidth
        maxWidth="sm"
        onClose={() => setPendingRemoval(null)}
        open={pendingRemoval !== null}
      >
        <DialogTitle id="remove-plan-title">Remove this plan?</DialogTitle>
        <DialogContent>
          <DialogContentText>
            {pendingRemoval && removalMessage(pendingRemoval)}
          </DialogContentText>
          <Typography color="text.secondary" variant="caption">
            Until you save, Discard brings it back.
          </Typography>
        </DialogContent>
        <DialogActions sx={{ gap: 1, px: 3, pb: 2.5 }}>
          <Button onClick={() => setPendingRemoval(null)} variant="outlined">
            Cancel
          </Button>
          <Button
            color="warning"
            onClick={() => {
              if (pendingRemoval)
                setSelected((s) => togglePlan(s, pendingRemoval.id));
              setPendingRemoval(null);
            }}
            variant="contained"
          >
            Remove
          </Button>
        </DialogActions>
      </Dialog>

      <Dialog
        open={prompt !== null}
        onClose={() => setPrompt(null)}
        maxWidth="sm"
        fullWidth
      >
        <DialogTitle sx={{ alignItems: "center", display: "flex", gap: 1.5 }}>
          <Box
            sx={(theme) => ({
              alignItems: "center",
              backgroundColor: alpha(theme.palette.primary.main, 0.1),
              borderRadius: 1,
              color: "primary.main",
              display: "flex",
              flexShrink: 0,
              height: 36,
              justifyContent: "center",
              width: 36,
            })}
          >
            <ShieldCheck size={20} />
          </Box>
          Attach required policies?
        </DialogTitle>
        <DialogContent>
          <Stack spacing={2}>
            <DialogContentText>
              <Box component="strong" sx={{ color: "text.primary", fontWeight: 600 }}>
                {prompt?.plan}
              </Box>{" "}
              needs these policies, which some endpoints of this MCP proxy don&apos;t have yet.
            </DialogContentText>
            {prompt && <PolicyRows policies={prompt.policies} />}
            <Alert severity="info" variant="outlined">
              Added to every endpoint. Save to deploy.
            </Alert>
          </Stack>
        </DialogContent>
        <DialogActions sx={{ gap: 1, px: 3, pb: 2.5 }}>
          <Button variant="outlined" onClick={() => setPrompt(null)}>
            Skip
          </Button>
          <Button
            variant="contained"
            onClick={() => {
              // Only what the current selection still lacks: it may have changed since.
              if (prompt) attachMissing(prompt.policies.filter((p) => stillMissing(p, missing)));
              setPrompt(null);
            }}
          >
            Attach policies
          </Button>
        </DialogActions>
      </Dialog>
    </Stack>
  );
}
