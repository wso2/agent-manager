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
import { alpha, Box, Stack, Typography } from "@wso2/oxygen-ui";
import { Bot, Link2, ShieldCheck } from "@wso2/oxygen-ui-icons-react";

export type HostingVariant = "external" | "platform";

/** A box in the diagram: an icon over a label. `accent` tints it in the primary colour. */
function Tile({ icon, label, accent }: { icon: ReactNode; label: string; accent?: boolean }) {
  return (
    <Stack
      alignItems="center"
      justifyContent="center"
      spacing={0.5}
      sx={(theme) => ({
        width: 72,
        height: 60,
        px: 0.5,
        borderRadius: "8px",
        border: "1px solid",
        borderColor: accent ? alpha(theme.palette.primary.main, 0.5) : "divider",
        bgcolor: accent ? alpha(theme.palette.primary.main, 0.14) : "background.paper",
        color: accent ? "primary.main" : "text.secondary",
      })}
    >
      {icon}
      {/* Wraps rather than overflowing the box: "Control plane" takes two lines. */}
      <Typography
        variant="caption"
        fontWeight={500}
        color="text.primary"
        align="center"
        sx={{ fontSize: 11, lineHeight: 1.2, overflowWrap: "anywhere" }}
      >
        {label}
      </Typography>
    </Stack>
  );
}

/** The agent's runtime: a dashed frame titled RUNTIME around the agent. */
function Runtime({ accent }: { accent?: boolean }) {
  return (
    <Box
      sx={(theme) => ({
        position: "relative",
        p: 0.75,
        pt: 2.25,
        borderRadius: "10px",
        border: "1px dashed",
        borderColor: accent ? alpha(theme.palette.primary.main, 0.6) : "text.disabled",
      })}
    >
      <Typography
        variant="caption"
        sx={{
          position: "absolute",
          top: 3,
          left: 0,
          right: 0,
          textAlign: "center",
          fontWeight: 600,
          letterSpacing: "0.08em",
          fontSize: 9,
          color: accent ? "primary.main" : "text.secondary",
        }}
      >
        RUNTIME
      </Typography>
      <Tile icon={<Bot size={16} />} label="Agent" accent={accent} />
    </Box>
  );
}

const controlPlane = <Tile icon={<ShieldCheck size={16} />} label="Control plane" accent />;

/**
 * Who manages an agent's runtime, as a picture. External: the agent runs in your own
 * runtime and connects to the control plane. Platform: the platform runs it, so the
 * runtime sits inside the control plane's boundary.
 */
export function HostingDiagram({ variant }: { variant: HostingVariant }) {
  return (
    <Box
      aria-hidden
      sx={{
        width: 232,
        minHeight: 104,
        flexShrink: 0,
        display: { xs: "none", sm: "flex" },
        alignItems: "center",
        justifyContent: "center",
        borderRadius: "12px",
        bgcolor: "action.hover",
        p: 1.5,
      }}
    >
      {variant === "external" ? (
        <Stack direction="row" alignItems="center">
          <Runtime />
          <Stack
            direction="row"
            alignItems="center"
            sx={(theme) => ({
              color: "primary.main",
              "&::before, &::after": {
                content: '""',
                width: 6,
                borderTop: `1px dashed ${theme.palette.primary.main}`,
              },
            })}
          >
            <Link2 size={14} />
          </Stack>
          <Box
            sx={(theme) => ({
              p: 0.75,
              borderRadius: "10px",
              border: `1px solid ${alpha(theme.palette.primary.main, 0.5)}`,
            })}
          >
            {controlPlane}
          </Box>
        </Stack>
      ) : (
        <Stack
          direction="row"
          alignItems="center"
          sx={(theme) => ({
            p: 0.75,
            borderRadius: "12px",
            border: `1px solid ${alpha(theme.palette.primary.main, 0.5)}`,
          })}
        >
          <Runtime accent />
          <Box
            sx={(theme) => ({
              width: 10,
              borderTop: `1px solid ${alpha(theme.palette.primary.main, 0.6)}`,
            })}
          />
          {controlPlane}
        </Stack>
      )}
    </Box>
  );
}
