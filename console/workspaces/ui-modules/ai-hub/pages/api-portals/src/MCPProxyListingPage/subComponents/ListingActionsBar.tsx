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

import { useState, type ReactNode } from "react";
import {
  Box,
  Button,
  ButtonGroup,
  ListItemIcon,
  ListItemText,
  Menu,
  MenuItem,
  Stack,
} from "@wso2/oxygen-ui";
import {
  ChevronDown,
  CircleX,
  Megaphone,
  RefreshCw,
  TriangleAlert,
} from "@wso2/oxygen-ui-icons-react";

/** What the split button can do. */
export type ListingAction = "publish" | "deprecate" | "unpublish";

const ICON_SIZE = 16;
const COLOR = { publish: "primary", deprecate: "warning", unpublish: "error" } as const;

const icon = (action: ListingAction, republish: boolean): ReactNode =>
  action === "publish" ? (
    republish ? <RefreshCw size={ICON_SIZE} /> : <Megaphone size={ICON_SIZE} />
  ) : action === "deprecate" ? (
    <TriangleAlert size={ICON_SIZE} />
  ) : (
    <CircleX size={ICON_SIZE} />
  );

const label = (action: ListingAction, republish: boolean, running: boolean) => {
  if (action === "publish") {
    if (republish) return running ? "Republishing…" : "Republish";
    return running ? "Publishing…" : "Publish";
  }
  if (action === "deprecate") return running ? "Deprecating…" : "Deprecate";
  return running ? "Unpublishing…" : "Unpublish";
};

/** Every label the button can show for these actions, idle or running. */
const allLabels = (actions: ListingAction[], republish: boolean) =>
  actions.flatMap((a) => [label(a, republish, false), label(a, republish, true)]);

/**
 * The label shown, kept as wide as the widest of `labels` so the button never
 * resizes when the action or its state changes (as the API Control Plane).
 */
function ActionLabel({ current, labels }: { current: string; labels: string[] }) {
  return (
    <Box component="span" sx={{ display: "inline-grid", textAlign: "center" }}>
      {[...new Set(labels)].map((text) => (
        <Box
          component="span"
          key={text}
          aria-hidden={text === current ? undefined : true}
          sx={{ gridArea: "1 / 1", visibility: text === current ? "visible" : "hidden" }}
        >
          {text}
        </Box>
      ))}
    </Box>
  );
}

type SplitProps = {
  /** The actions offered, the first being the default; others sit behind the arrow. */
  actions: ListingAction[];
  available: Record<ListingAction, boolean>;
  running: Record<ListingAction, boolean>;
  run: Record<ListingAction, () => void>;
  /** Off while any action runs. */
  busy: boolean;
  /** Publish reads "Republish" once the listing is live and not deprecated. */
  republish: boolean;
  /** Changes whenever the live state does, so a picked action falls back to the default. */
  resetKey: string;
};

/**
 * A split button as on the API Control Plane's publish page: the main side runs the
 * action shown; picking another from the menu arms it rather than running it.
 */
function SplitActionButton({
  actions,
  available,
  running,
  run,
  busy,
  republish,
  resetKey,
}: SplitProps) {
  const [anchor, setAnchor] = useState<HTMLElement | null>(null);
  const [armed, setArmed] = useState<ListingAction>(actions[0]);
  const [seenKey, setSeenKey] = useState(resetKey);
  if (seenKey !== resetKey) {
    setSeenKey(resetKey);
    setArmed(actions[0]);
  }
  const current = available[armed] ? armed : actions[0];
  const others = actions.filter((a) => a !== current);
  // Nothing else to pick: the arrow is off too, so it never opens a menu of greyed items.
  const menuOff = busy || !others.some((a) => available[a]);
  return (
    <>
      <ButtonGroup variant="contained" color={COLOR[current]} disabled={busy}>
        <Button
          startIcon={icon(current, republish)}
          loading={running[current]}
          loadingPosition="start"
          onClick={run[current]}
          disabled={busy || !available[current]}
        >
          <ActionLabel
            current={label(current, republish, running[current])}
            labels={allLabels(actions, republish)}
          />
        </Button>
        <Button
          aria-label="More publish actions"
          disabled={menuOff}
          aria-haspopup="menu"
          onClick={(e) => setAnchor(e.currentTarget)}
          sx={{ px: 0.5 }}
        >
          <ChevronDown size={16} />
        </Button>
      </ButtonGroup>
      <Menu
        anchorEl={anchor}
        open={!!anchor}
        onClose={() => setAnchor(null)}
        anchorOrigin={{ horizontal: "left", vertical: "bottom" }}
        transformOrigin={{ horizontal: "left", vertical: "top" }}
      >
        {others.map((action) => (
          <MenuItem
            key={action}
            disabled={busy || !available[action]}
            onClick={() => {
              setAnchor(null);
              setArmed(action);
            }}
          >
            <ListItemIcon>{icon(action, republish)}</ListItemIcon>
            <ListItemText>{label(action, republish, false)}</ListItemText>
          </MenuItem>
        ))}
      </Menu>
    </>
  );
}

export type DraftActionsBarProps = {
  /** The user may publish, deprecate and unpublish: shows the split button. Default true. */
  showPublish?: boolean;
  /** Live on the portal (published or deprecated): Unpublish is offered. */
  isLive: boolean;
  /** Live and not deprecated: Deprecate is offered, and Publish reads "Republish". */
  canDeprecate: boolean;
  /** There are edits to save. */
  canSaveDraft: boolean;
  /** Publishing is possible at all (deployed, portal active, something to list). */
  canPublish: boolean;
  saving: boolean;
  publishing: boolean;
  deprecating: boolean;
  unpublishing: boolean;
  onSaveDraft: () => void;
  onPublish: () => void;
  onDeprecate: () => void;
  onUnpublish: () => void;
};

/**
 * The draft's action row: Save draft, and a split button whose main side is Publish,
 * with Deprecate and Unpublish behind the arrow (as the API Control Plane). Left-aligned,
 * as every form action row in this console.
 */
export function DraftActionsBar(props: DraftActionsBarProps) {
  const busy = props.saving || props.publishing || props.deprecating || props.unpublishing;
  return (
    <Stack direction="row" spacing={1} justifyContent="flex-start" alignItems="stretch">
      <Button
        variant="outlined"
        loading={props.saving}
        loadingPosition="start"
        onClick={props.onSaveDraft}
        disabled={busy || !props.canSaveDraft}
      >
        <ActionLabel
          current={props.saving ? "Saving…" : "Save draft"}
          labels={["Save draft", "Saving…"]}
        />
      </Button>
      {props.showPublish !== false && (
      <SplitActionButton
        actions={["publish", "deprecate", "unpublish"]}
        available={{
          publish: props.canPublish,
          deprecate: props.canDeprecate,
          unpublish: props.isLive,
        }}
        running={{
          publish: props.publishing,
          deprecate: props.deprecating,
          unpublish: props.unpublishing,
        }}
        run={{
          publish: props.onPublish,
          deprecate: props.onDeprecate,
          unpublish: props.onUnpublish,
        }}
        busy={busy}
        republish={props.canDeprecate}
        resetKey={`${props.isLive}:${props.canDeprecate}`}
      />
      )}
    </Stack>
  );
}

export type PublishedActionsBarProps = {
  canDeprecate: boolean;
  deprecating: boolean;
  unpublishing: boolean;
  onDeprecate: () => void;
  onUnpublish: () => void;
};

/** The published version's action row: Unpublish, with Deprecate behind the arrow. */
export function PublishedActionsBar(props: PublishedActionsBarProps) {
  const busy = props.deprecating || props.unpublishing;
  return (
    <Stack direction="row" justifyContent="flex-start" alignItems="stretch">
      <SplitActionButton
        actions={["unpublish", "deprecate"]}
        available={{ publish: false, deprecate: props.canDeprecate, unpublish: true }}
        running={{ publish: false, deprecate: props.deprecating, unpublish: props.unpublishing }}
        run={{
          publish: () => undefined,
          deprecate: props.onDeprecate,
          unpublish: props.onUnpublish,
        }}
        busy={busy}
        republish={false}
        resetKey={String(props.canDeprecate)}
      />
    </Stack>
  );
}
