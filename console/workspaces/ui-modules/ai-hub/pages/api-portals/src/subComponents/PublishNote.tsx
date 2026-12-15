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

import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { alpha, Box, Button, Typography } from "@wso2/oxygen-ui";
import { AlertTriangle, Info, ServerCrash } from "@wso2/oxygen-ui-icons-react";

/** The one action a note offers: a link to the page that fixes it, or a click. */
export type PublishNoteAction = { label: string } & (
  | { to: string }
  | { onClick: () => void; disabled?: boolean }
);

interface PublishNoteProps {
  /** error: what publishing needs failed to load; warning: it can't go ahead yet; info: it can. */
  severity: "error" | "warning" | "info";
  title: string;
  children: ReactNode;
  action?: PublishNoteAction;
}

const SEVERITY_ICON = { error: ServerCrash, warning: AlertTriangle, info: Info } as const;

/**
 * The banner a listing page shows above its content when the item can't be
 * published (or updated) now: tinted in its severity's
 * colour with a thin border, an icon tile, the title and text in the page's
 * colours, and its one action as a button inside. The page stays usable
 * (portals, existing listings), so it is a banner, not a StateNotice. Not
 * being on a gateway gets none: as on the API Control Plane, the gateway is
 * preferred, not required.
 */
export function PublishNote({ severity, title, children, action }: PublishNoteProps) {
  const Icon = SEVERITY_ICON[severity];
  const button = action ? (
    "to" in action ? (
      <Button
        variant="outlined"
        size="small"
        component={Link}
        to={action.to}
        sx={{ flexShrink: 0, whiteSpace: "nowrap" }}
      >
        {action.label}
      </Button>
    ) : (
      <Button
        variant="outlined"
        size="small"
        onClick={action.onClick}
        disabled={action.disabled}
        sx={{ flexShrink: 0, whiteSpace: "nowrap" }}
      >
        {action.label}
      </Button>
    )
  ) : null;
  return (
    <Box
      role={severity === "error" ? "alert" : "status"}
      sx={(theme) => ({
        display: "flex",
        alignItems: "center",
        flexWrap: { xs: "wrap", sm: "nowrap" },
        gap: 2,
        px: 2.5,
        py: 1.75,
        borderRadius: 2,
        border: 1,
        borderColor: alpha(theme.palette[severity].main, 0.35),
        bgcolor: alpha(theme.palette[severity].main, 0.08),
      })}
    >
      <Box
        sx={(theme) => ({
          display: "flex",
          alignItems: "center",
          justifyContent: "center",
          width: 36,
          height: 36,
          flexShrink: 0,
          borderRadius: 1.5,
          color: `${severity}.main`,
          bgcolor: alpha(theme.palette[severity].main, 0.15),
        })}
      >
        <Icon size={18} />
      </Box>
      <Box sx={{ flex: 1, minWidth: 0 }}>
        <Typography variant="subtitle2" sx={{ fontWeight: 600 }}>
          {title}
        </Typography>
        <Typography variant="body2" color="text.secondary">
          {children}
        </Typography>
      </Box>
      {button}
    </Box>
  );
}
