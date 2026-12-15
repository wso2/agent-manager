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

import { Link as RouterLink } from "react-router-dom";
import {
  alpha,
  Alert,
  Box,
  Button,
  Chip,
  Form,
  Stack,
  Tooltip,
  Typography,
} from "@wso2/oxygen-ui";
import { Check, CreditCard } from "@wso2/oxygen-ui-icons-react";
import { StateNotice } from "@agent-management-platform/views";
import { LoadingBox } from "../../subComponents/LoadingBox";
import {
  isRetired,
  unpublishablePlans,
  toggleAllPlans,
  toggleListingPlan,
  type ListingPlanOption,
} from "../listing";

export interface ListingPlansTabProps {
  /**
   * The cards (listingPlanOptions): the usable and retired ones for a draft, the listing's when
   * read only.
   */
  options: ListingPlanOption[];
  selected: string[];
  /** Left out: read only (the published version). */
  onChange?: (selected: string[]) => void;
  disabled?: boolean;
  loading?: boolean;
  /** Where the MCP proxy's own plans are offered (its Subscription Plans tab). */
  serverPlansHref?: string;
  /** The organization's plans can't be read: cards show handles only. */
  plansUnreadable?: boolean;
  /** The organization's plans failed to load, so what each allows isn't known. */
  plansFailed?: boolean;
  /** The plans the live listing offers: one since inactive or expired may be republished. */
  livePlans?: ListingPlanOption[];
  /** The plans the saved draft offers: listed first, so ticking a card never moves it. */
  savedPlans?: string[];
}

/** The card's colour: primary in the draft, success on the published version (as API CP). */
type Accent = "primary" | "success";

/** "Jan 1, 2030", as the API Control Plane shows a plan's expiry. */
const shortDate = (value: string) =>
  new Date(value).toLocaleDateString(undefined, { month: "short", day: "numeric", year: "numeric" });

/** Why a plan is greyed, as the API Control Plane's plan card tooltips say it, per version. */
const HINTS: Record<NonNullable<ListingPlanOption["problem"]>, { draft: string; published: string }> = {
  Deprecated: {
    draft:
      "Plan is deprecated. Its subscribers keep it, but once it is removed from the listing it can't be offered again.",
    published:
      "Plan is deprecated. Its subscribers keep it, but no one new can subscribe. Republish without it to remove it from the listing.",
  },
  Inactive: {
    draft:
      "Plan is inactive. A listing that offers it keeps it while it is selected, but once removed it can't be offered again until it is active.",
    published: "Plan is inactive. Republish to remove it from the listing.",
  },
  Expired: {
    draft:
      "Plan has expired. A listing that offers it keeps it while it is selected, but once removed it can't be offered again.",
    published:
      "Plan has expired. Its subscribers keep it, but no one new can subscribe. Republish without it to remove it from the listing.",
  },
  "Not offered": {
    draft: "",
    published: "The MCP proxy no longer offers this plan. Republish to remove it from the listing.",
  },
  Deleted: { draft: "", published: "This plan was deleted. Republish to remove it from the listing." },
};

/** The drawn checkbox (a real one can't sit in the card's button); grey for an unusable plan. */
function SelectionSquare({
  selected,
  accent,
  unavailable,
}: {
  selected: boolean;
  accent: Accent;
  unavailable: boolean;
}) {
  const color = unavailable ? "text.disabled" : `${accent}.main`;
  return (
    <Box
      sx={{
        alignItems: "center",
        bgcolor: selected ? color : "transparent",
        border: 1.5,
        borderColor: selected ? color : "text.disabled",
        borderRadius: "6px",
        color: "common.white",
        display: "flex",
        flexShrink: 0,
        height: 20,
        justifyContent: "center",
        width: 20,
      }}
    >
      {selected && <Check size={14} strokeWidth={3} />}
    </Box>
  );
}

const NAME_LINE_HEIGHT = 28;

/** Shown as available on the published version, as on the API Control Plane. */
const serves = (option: ListingPlanOption) =>
  !option.problem || (option.problem === "Deprecated" && !option.inactive);

function PlanCard({
  option,
  selected,
  onToggle,
  readOnly,
}: {
  option: ListingPlanOption;
  selected: boolean;
  onToggle?: () => void;
  readOnly: boolean;
}) {
  const accent: Accent = readOnly ? "success" : "primary";
  // As the API Control Plane: a published deprecated plan is only tagged, as it still serves.
  const unavailable = readOnly ? !serves(option) : !!option.problem;
  const highlighted = selected && !unavailable;
  const deleted = option.problem === "Deleted";
  const hint = option.problem ? HINTS[option.problem][readOnly ? "published" : "draft"] : "";
  return (
    <Tooltip title={hint} describeChild>
      <Form.CardButton
        role="checkbox"
        aria-checked={selected}
        aria-disabled={!onToggle}
        aria-label={option.displayName}
        data-testid={`listing-plan-${option.id}`}
        onClick={onToggle}
        selected={highlighted}
        tabIndex={onToggle ? 0 : -1}
        sx={(theme) => ({
          alignItems: "flex-start",
          borderColor: highlighted ? `${accent}.main` : "divider",
          display: "flex",
          flexDirection: "column",
          gap: 2,
          height: "100%",
          p: 2.5,
          width: "100%",
          ...(unavailable && { "&:hover": { borderColor: "divider" } }),
          ...(highlighted && {
            backgroundColor: alpha(theme.palette[accent].main, 0.06),
            "&:hover": { borderColor: `${accent}.main` },
          }),
          ...(!onToggle && { cursor: "default" }),
        })}
      >
        <Box sx={{ alignItems: "flex-start", display: "flex", gap: 1.5, minWidth: 0, width: "100%" }}>
          <Box sx={{ alignItems: "center", display: "flex", flexShrink: 0, height: NAME_LINE_HEIGHT }}>
            <SelectionSquare selected={selected} accent={accent} unavailable={unavailable} />
          </Box>
          <Box sx={{ display: "flex", flex: 1, flexDirection: "column", gap: 0.75, minWidth: 0 }}>
            <Box sx={{ alignItems: "center", display: "flex", gap: 1, minHeight: NAME_LINE_HEIGHT, minWidth: 0 }}>
              <Typography
                noWrap
                component={deleted ? "del" : "span"}
                variant="subtitle1"
                sx={{ fontWeight: 600, minWidth: 0, color: unavailable ? "text.secondary" : undefined }}
              >
                {option.displayName}
              </Typography>
              {option.problem && !deleted && (
                <Chip size="small" variant="outlined" color="warning" label={option.problem} sx={{ flexShrink: 0 }} />
              )}
            </Box>
            {option.expiryTime && !deleted && (
              <Chip
                size="small"
                label={`Expires ${shortDate(option.expiryTime)}`}
                sx={{ alignSelf: "flex-start" }}
              />
            )}
          </Box>
        </Box>
        {/* As the API Control Plane's card: what a subscriber chooses by, not its limits. */}
        <Box sx={{ minHeight: 40, textAlign: "start", width: "100%" }}>
          {deleted ? (
            <Typography variant="body2" color="text.secondary">
              Deleted since last publish
            </Typography>
          ) : (
            option.description && (
              <Typography
                variant="body2"
                color="text.secondary"
                sx={{
                  display: "-webkit-box",
                  overflow: "hidden",
                  WebkitBoxOrient: "vertical",
                  WebkitLineClamp: 2,
                  wordBreak: "break-word",
                }}
              >
                {option.description}
              </Typography>
            )
          )}
        </Box>
      </Form.CardButton>
    </Tooltip>
  );
}

/** How many plans are picked (draft) or published, the number larger in the version's colour. */
function SelectionSummary({
  readOnly,
  count,
  total,
}: {
  readOnly: boolean;
  count: number;
  total: number;
}) {
  const n = (
    <Typography component="span" sx={{ color: readOnly ? "success.main" : "primary.main", fontSize: 20, fontWeight: 500 }}>
      {count}
    </Typography>
  );
  return (
    <Typography variant="body2" color="text.secondary">
      {readOnly ? (
        <>
          {n} {count === 1 ? "plan" : "plans"} published
        </>
      ) : (
        <>
          {n} of {total} plans selected
        </>
      )}
    </Typography>
  );
}

/**
 * "Subscription plans": which of the MCP proxy's plans this listing offers on the portal,
 * laid out as the API Control Plane's tab (count, Select all, plan cards with their limit).
 */
export function ListingPlansTab({
  options,
  selected,
  onChange,
  disabled,
  loading,
  serverPlansHref,
  plansUnreadable,
  plansFailed,
  livePlans = [],
  savedPlans = [],
}: ListingPlansTabProps) {
  if (loading) return <LoadingBox label="Loading the subscription plans" height={160} />;
  const readOnly = !onChange;
  const shown = readOnly ? options.filter((o) => selected.includes(o.id)) : options;
  // The live listing's plans this draft doesn't tick, or the proxy no longer offers: publishing
  // the draft takes them off the AI Hub.
  const liveDropped = readOnly
    ? []
    : livePlans.filter((o) => o.problem !== "Deleted" && !selected.includes(o.id));
  const them = liveDropped.length === 1 ? "it" : "them";
  const liveDroppedAlert = liveDropped.length > 0 && (
    <Alert severity="warning">
      {`The live listing offers ${liveDropped.map((o) => o.displayName).join(", ")}, which this draft ` +
        `does not select. Publishing the draft removes ${them} from the AI Hub, and developers can ` +
        `no longer subscribe to ${them}.`}
    </Alert>
  );
  if (shown.length === 0) {
    const empty = (
      <StateNotice
        icon={CreditCard}
        compact
        contained={false}
        title={readOnly ? "This listing has no subscription plans" : "This MCP proxy offers no subscription plans"}
        description={
          readOnly
            ? "Developers find this listing and connect to it; they can't subscribe to it."
            : "A listing offers the plans its MCP proxy offers. Offer plans on the proxy first, then pick them here."
        }
        actions={
          !readOnly && serverPlansHref ? (
            <Button variant="outlined" component={RouterLink} to={serverPlansHref}>
              {"Go to the proxy's plans"}
            </Button>
          ) : undefined
        }
      />
    );
    return liveDroppedAlert ? (
      <Stack spacing={2.5}>
        {liveDroppedAlert}
        {empty}
      </Stack>
    ) : (
      empty
    );
  }
  const usable = options.filter((o) => o.usable);
  // Still ticked, but a publish would be refused with them.
  const retired = readOnly ? [] : options.filter((o) => isRetired(o) && selected.includes(o.id));
  const liveIds = livePlans.map((o) => o.id);
  const blocking = readOnly ? [] : unpublishablePlans(options, selected, liveIds);
  const selectedUsable = usable.filter((o) => selected.includes(o.id)).length;
  const allSelected = usable.length > 0 && selectedUsable === usable.length;
  // As the API Control Plane orders them: the published version lists the unavailable plans first;
  // the draft lists the saved plans first, so ticking a card never moves it.
  const ordered = readOnly
    ? [...shown].sort((a, b) => Number(serves(a)) - Number(serves(b)))
    : [...shown].sort(
        (a, b) => Number(!savedPlans.includes(a.id)) - Number(!savedPlans.includes(b.id)),
      );
  return (
    <Stack spacing={2.5} sx={{ containerType: "inline-size" }}>
      <Box sx={{ alignItems: "center", display: "flex", gap: 2, justifyContent: "space-between", minHeight: 32 }}>
        <SelectionSummary
          readOnly={readOnly}
          count={readOnly ? shown.length : selectedUsable + retired.length}
          total={usable.length + retired.length}
        />
        {!readOnly && (
          <Button
            size="small"
            variant="text"
            disabled={disabled || usable.length === 0}
            onClick={() => onChange(toggleAllPlans(options, selected))}
          >
            {allSelected ? "Clear all" : "Select all"}
          </Button>
        )}
      </Box>
      {plansUnreadable && (
        <Alert severity="info">{"You can't read subscription plans, so only their handles are shown."}</Alert>
      )}
      {plansFailed && (
        <Alert severity="warning">
          {"The organization's plans couldn't be loaded, so their details aren't shown."}
        </Alert>
      )}
      {blocking.length > 0 && (
        <Alert severity="error">
          {`${blocking.map((o) => o.displayName).join(", ")} ${
            blocking.length === 1 ? "is" : "are"
          } deprecated, inactive or expired. The draft keeps ${
            blocking.length === 1 ? "it" : "them"
          } selected, but ${
            blocking.length === 1 ? "it" : "they"
          } must be cleared before the listing can be published.`}
        </Alert>
      )}
      {liveDroppedAlert}
      <Box
        sx={{
          display: "grid",
          gap: 2,
          gridAutoRows: "1fr",
          // Four a row, fewer once a card would drop below ~250px (as the API Control Plane).
          gridTemplateColumns: "repeat(4, minmax(0, 1fr))",
          "@container (max-width: 1059px)": { gridTemplateColumns: "repeat(3, minmax(0, 1fr))" },
          "@container (max-width: 809px)": { gridTemplateColumns: "repeat(2, minmax(0, 1fr))" },
          "@container (max-width: 519px)": { gridTemplateColumns: "minmax(0, 1fr)" },
        }}
      >
        {ordered.map((option) => (
          <PlanCard
            key={option.id}
            option={option}
            readOnly={readOnly}
            selected={selected.includes(option.id)}
            onToggle={
              // A retired plan can be unticked, never ticked.
              readOnly || disabled || (!option.usable && !selected.includes(option.id))
                ? undefined
                : () => onChange(toggleListingPlan(selected, option.id))
            }
          />
        ))}
      </Box>
    </Stack>
  );
}
