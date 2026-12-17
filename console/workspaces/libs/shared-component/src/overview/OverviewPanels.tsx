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

import { Fragment, type ComponentType } from "react";
import { Box, Card, Grid } from "@wso2/oxygen-ui";
import {
  useExternalComponentModulesByMountPoint,
  type ExternalComponentModule,
} from "@agent-management-platform/views";
import { NESTED_CARD_SX } from "../components/OverviewSectionCard";

type Row =
  | { kind: "full"; panel: ExternalComponentModule }
  | { kind: "half"; panels: ExternalComponentModule[] }
  | { kind: "split"; main: ExternalComponentModule[]; side: ExternalComponentModule[] };

const isColumn = (panel?: ExternalComponentModule) =>
  panel?.width === "main" || panel?.width === "side";

/**
 * Lays the panels out in rows: consecutive half-width panels pair into one row (a lone
 * one fills its row); consecutive "main" and "side" panels that name the same `row`
 * share one (without a `row`, a run of "main" panels and the run of "side" panels after
 * it do), the side ones in cards (see toCards); anything else takes a row of its own.
 */
function toRows(panels: ExternalComponentModule[]): Row[] {
  const rows: Row[] = [];
  let i = 0;
  while (i < panels.length) {
    const panel = panels[i];
    if (isColumn(panel)) {
      const main: ExternalComponentModule[] = [];
      const side: ExternalComponentModule[] = [];
      if (panel.row !== undefined) {
        // Named: everything of the row, whichever column it asks for.
        while (isColumn(panels[i]) && panels[i].row === panel.row) {
          const next = panels[i++];
          (next.width === "main" ? main : side).push(next);
        }
      } else {
        while (panels[i]?.width === "main" && panels[i].row === undefined) main.push(panels[i++]);
        while (panels[i]?.width === "side" && panels[i].row === undefined) side.push(panels[i++]);
      }
      rows.push({ kind: "split", main, side });
    } else if (panel.width === "half" && panels[i + 1]?.width === "half") {
      rows.push({ kind: "half", panels: [panel, panels[i + 1]] });
      i += 2;
    } else {
      rows.push(
        panel.width === "half" ? { kind: "half", panels: [panel] } : { kind: "full", panel },
      );
      i += 1;
    }
  }
  return rows;
}

const rowKey = (panels: ExternalComponentModule[]) => panels.map((p) => p.moduleName).join("+");

// A panel that has nothing to show renders null, leaving its wrapper empty: the wrapper
// is hidden, and a column whose wrappers are all empty is hidden too, so the other
// column of the row takes its width.
const HIDE_EMPTY_SX = {
  "& > :empty": { display: "none" },
  "&:not(:has(> :not(:empty)))": { display: "none" },
} as const;

/** Side panels in cards: neighbours naming the same `card` share one, others get one each. */
function toCards(panels: ExternalComponentModule[]): ExternalComponentModule[][] {
  const cards: ExternalComponentModule[][] = [];
  for (const panel of panels) {
    const last = cards[cards.length - 1];
    if (panel.card !== undefined && last?.[0].card === panel.card) last.push(panel);
    else cards.push([panel]);
  }
  return cards;
}

// The side column holds cards, which hold the panels' wrappers: hidden when no wrapper in
// any of its cards has content.
const HIDE_EMPTY_COLUMN_SX = {
  "&:not(:has(> * > :not(:empty)))": { display: "none" },
} as const;

/**
 * A side card section's padding, in spacing units: what a section's full-width footer
 * (see OverviewEmptyState) reaches past to meet the card's edges.
 */
export const OVERVIEW_SECTION_PX = 2.5;
export const OVERVIEW_SECTION_PY = 2;

// Two thirds and one third side by side from lg up: below it a third is too narrow for
// a side card's text, so the columns stack and the side cards share a grid instead.
const columnFlex = (grow: number) => ({ xs: "none", lg: `${grow} 1 0` });

// The side cards below lg: as many across as fit at a readable width, one on a phone.
const SIDE_CARD_MIN_PX = 280;

/**
 * Renders the panels modules contribute at an overview mount point, in their
 * `order`, each with `props`, laid out by their `width` (see PanelWidth). A panel
 * that has nothing to show should render null: in a main/side row its column then
 * gives its width to the other; to give up its half of a half-width row instead, it
 * should not be active (an activation hook), so its partner takes the full row.
 */
export function OverviewPanels<P extends object>({
  mountPoint,
  props,
}: {
  mountPoint: string;
  props: P;
}) {
  const panels = useExternalComponentModulesByMountPoint(mountPoint);
  const render = (panel: ExternalComponentModule) => {
    const Panel = panel.component as unknown as ComponentType<P>;
    return <Panel {...props} />;
  };
  return (
    <>
      {toRows(panels).map((row) => {
        if (row.kind === "full") {
          return <Fragment key={row.panel.moduleName}>{render(row.panel)}</Fragment>;
        }
        if (row.kind === "half") {
          return (
            <Grid key={rowKey(row.panels)} container spacing={2} sx={{ mb: 1.5 }}>
              {row.panels.map((panel) => (
                <Grid
                  key={panel.moduleName}
                  size={{ xs: 12, md: row.panels.length === 2 ? 6 : 12 }}
                >
                  {render(panel)}
                </Grid>
              ))}
            </Grid>
          );
        }
        return (
          <Box
            key={rowKey([...row.main, ...row.side])}
            data-testid="overview-split-row"
            sx={{
              display: "flex",
              flexDirection: { xs: "column", lg: "row" },
              // The columns end level: a main panel that can fills the side cards' height
              // (the agent map). The side cards keep their own, so a tall main column
              // doesn't stretch them into empty space.
              alignItems: "stretch",
              gap: 2,
              mb: 2,
            }}
          >
            {row.main.length > 0 && (
              <Box
                data-testid="overview-main-column"
                sx={{
                  flex: columnFlex(2),
                  minWidth: 0,
                  display: "flex",
                  flexDirection: "column",
                  gap: 2,
                  // Room a panel may take by growing (flex: 1); others keep their height.
                  "& > *": { flexGrow: 1, display: "flex", flexDirection: "column" },
                  ...HIDE_EMPTY_SX,
                }}
              >
                {row.main.map((panel) => (
                  <Box key={panel.moduleName}>{render(panel)}</Box>
                ))}
              </Box>
            )}
            {row.side.length > 0 && (
              // A stack of cards from lg up, a grid of them below; the panels sharing a
              // card are its sections, each divided from the one above.
              <Box
                data-testid="overview-side-column"
                sx={{
                  flex: columnFlex(1),
                  minWidth: 0,
                  display: { xs: "grid", lg: "flex" },
                  gridTemplateColumns: {
                    xs: `repeat(auto-fill, minmax(min(100%, ${SIDE_CARD_MIN_PX}px), 1fr))`,
                    lg: "none",
                  },
                  flexDirection: "column",
                  gap: 2,
                  ...HIDE_EMPTY_COLUMN_SX,
                }}
              >
                {toCards(row.side).map((card) => (
                  <Card
                    key={rowKey(card)}
                    variant="outlined"
                    data-testid="overview-side-card"
                    sx={{
                      ...NESTED_CARD_SX,
                      display: "flex",
                      flexDirection: "column",
                      ...HIDE_EMPTY_SX,
                      "& > :not(:empty) ~ :not(:empty)": { borderTop: 1, borderColor: "divider" },
                    }}
                  >
                    {card.map((panel) => (
                      <Box
                        key={panel.moduleName}
                        sx={{ px: OVERVIEW_SECTION_PX, py: OVERVIEW_SECTION_PY }}
                      >
                        {render(panel)}
                      </Box>
                    ))}
                  </Card>
                ))}
              </Box>
            )}
          </Box>
        );
      })}
    </>
  );
}
