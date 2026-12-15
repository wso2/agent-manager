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
import { Alert, Box, Button, Card, InputBase, Stack, Typography } from "@wso2/oxygen-ui";
import { LayoutTemplate, Plus } from "@wso2/oxygen-ui-icons-react";
import { MarkdownView, StateNotice } from "@agent-management-platform/views";

interface ListingLandingPageTabProps {
  value: string;
  onChange?: (next: string) => void;
  /** Fills the page with a starter made from the listing's details; offered with no page. */
  onCreateFromDetails?: () => void;
  error?: string;
  disabled: boolean;
  /** What is listed, as the texts name it. */
  itemNoun?: string;
  /** What it offers, as the starter hint names it: "tool" (MCP proxy), "skill" (agent). */
  partNoun?: string;
}

/** One outlined pane under a titled strip; its body scrolls within the row's height. */
function Pane({ title, children }: { title: string; children: ReactNode }) {
  return (
    <Card
      variant="outlined"
      component="section"
      aria-label={title}
      sx={{ display: "flex", flexDirection: "column", minHeight: 0, minWidth: 0, overflow: "hidden" }}
    >
      <Typography
        component="h3"
        variant="subtitle2"
        sx={{ borderBottom: 1, borderColor: "divider", flexShrink: 0, px: 2.5, py: 1.75 }}
      >
        {title}
      </Typography>
      {children}
    </Card>
  );
}

/**
 * The listing's landing page: Markdown the portal shows in place of its default overview.
 * As the API Control Plane: an empty state until a page is created from the details,
 * then the editor beside a live preview. HTML in it is removed when it is saved.
 */
export function ListingLandingPageTab({
  value,
  onChange,
  onCreateFromDetails,
  error,
  disabled,
  itemNoun = "MCP proxy",
  partNoun = "tool",
}: ListingLandingPageTabProps) {
  const readOnly = !onChange;
  // A page that exists stays in the editor even when cleared, so emptying it doesn't swap the view.
  const [started, setStarted] = useState(() => value.trim() !== "");
  // One that arrives later, saved by someone else, is no different.
  if (!started && value.trim() !== "") setStarted(true);
  // The starter just made, to tell it apart from a page edited since. The parent fills it in,
  // so it is caught on the first render that shows it.
  const [starter, setStarter] = useState<string>();
  const [awaitingStarter, setAwaitingStarter] = useState(false);
  if (awaitingStarter && value.trim() !== "") {
    setAwaitingStarter(false);
    setStarter(value);
  }
  const hasPage = value.trim() !== "" || (started && !readOnly);

  if (!hasPage) {
    return (
      <StateNotice
        icon={LayoutTemplate}
        compact
        contained={false}
        title="No landing page"
        description={
          readOnly
            ? `The AI Hub shows its default overview of the ${itemNoun}.`
            : `The AI Hub shows its default overview of the ${itemNoun}. Add a landing page to replace it with your own content.`
        }
        actions={
          !readOnly && onCreateFromDetails ? (
            <Button
              variant="outlined"
              startIcon={<Plus size={16} />}
              disabled={disabled}
              onClick={() => {
                onCreateFromDetails();
                setStarted(true);
                setAwaitingStarter(true);
              }}
            >
              Create from {itemNoun} details
            </Button>
          ) : undefined
        }
      />
    );
  }

  const preview = (
    <Pane title={readOnly ? "Published page" : "Preview"}>
      <Box sx={{ flex: 1, minHeight: 0, overflowY: "auto", p: 3, "& *": { fontSize: "0.875rem" } }}>
        {value.trim() ? (
          <MarkdownView content={value} />
        ) : (
          <Alert severity="info">Your landing page appears here as you write.</Alert>
        )}
      </Box>
    </Pane>
  );

  if (readOnly) return <Box sx={{ display: "grid", height: 480 }}>{preview}</Box>;

  const blank = value.trim() === "";
  // Still the page as first created: say where it came from.
  const generated = starter !== undefined && value === starter;
  return (
    <Stack spacing={2}>
      {(blank || generated) && (
        <Alert severity="info">
          {blank
            ? "A blank landing page is not published."
            : `Copied from the ${itemNoun} details when created. Update it here if they change. Publishing replaces the AI Hub's default overview.`}
        </Alert>
      )}
      {error && <Alert severity="error">{error}</Alert>}
      <Box
        sx={{
          display: "grid",
          gap: 3,
          gridAutoRows: "minmax(0, 1fr)",
          gridTemplateColumns: "repeat(auto-fit, minmax(340px, 1fr))",
          height: 480,
        }}
      >
        <Pane title="Markdown">
          <InputBase
            multiline
            value={value}
            disabled={disabled}
            onChange={(e) => onChange?.(e.target.value)}
            placeholder={`# What this ${itemNoun} does\n\nHow to connect, what each ${partNoun} is for, …`}
            inputProps={{ "aria-label": "Landing page (Markdown)", spellCheck: false }}
            sx={{
              "& textarea": { height: "100% !important", overflowY: "auto !important", resize: "none" },
              alignItems: "stretch",
              flex: 1,
              fontFamily: "monospace",
              lineHeight: 1.75,
              minHeight: 0,
              p: 2.5,
              typography: "body2",
            }}
          />
        </Pane>
        {preview}
      </Box>
      <Typography variant="caption" color="text.secondary">
        HTML in the page is removed when it is saved.
      </Typography>
    </Stack>
  );
}
