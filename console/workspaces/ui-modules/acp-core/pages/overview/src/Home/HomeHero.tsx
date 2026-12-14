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

import { alpha, Box, Button, Card, Stack, Typography } from "@wso2/oxygen-ui";
import { Cloud, Globe, Plus } from "@wso2/oxygen-ui-icons-react";

const INDIGO = "#7079F2";
const R = 100;

// Great circles at fixed tilts, so the wireframe looks random but renders the same every time.
const RINGS = [
  [0, 0.18], [18, 0.62], [36, 0.35], [54, 0.85], [72, 0.12], [90, 0.5], [108, 0.74],
  [126, 0.28], [144, 0.92], [162, 0.44], [10, 0.96], [64, 0.68], [118, 0.06], [152, 0.58],
] as const;

const DOTS = [
  [-52, -78], [-30, -58], [-22, -54], [42, -64], [70, -62], [-80, -30], [-36, -20], [12, -10],
  [-88, 6], [16, 26], [98, -4], [96, 14], [-34, 58], [-70, 66], [0, 92], [72, 68], [62, 76],
  [32, 78],
] as const;

/** A wireframe globe with an orange core. Decorative only. */
function HeroGlobe() {
  return (
    <Box
      component="svg"
      viewBox="-120 -120 240 240"
      aria-hidden
      sx={{ width: "100%", maxWidth: 360, height: "auto", overflow: "visible" }}
    >
      <defs>
        <radialGradient id="home-globe-core">
          <stop offset="0%" stopColor="#F26B3A" stopOpacity={0.45} />
          <stop offset="45%" stopColor="#F26B3A" stopOpacity={0.12} />
          <stop offset="100%" stopColor={INDIGO} stopOpacity={0.06} />
        </radialGradient>
      </defs>
      <circle r={R} fill="url(#home-globe-core)" />
      <g>
        {RINGS.map(([deg, squash], i) => (
          <ellipse
            key={i}
            rx={R}
            ry={R * squash}
            transform={`rotate(${deg})`}
            fill="none"
            stroke={INDIGO}
            strokeOpacity={0.55}
            strokeWidth={0.6}
          />
        ))}
        {DOTS.map(([x, y], i) => (
          <circle key={i} cx={x} cy={y} r={i % 3 === 0 ? 2.2 : 1.4} fill={INDIGO} />
        ))}
      </g>
      <circle r={R} fill="none" stroke={INDIGO} strokeOpacity={0.8} strokeWidth={1} />
      <path
        d={`M ${R * Math.cos(1.75)} ${R * Math.sin(1.75)} A ${R} ${R} 0 0 0 ${R * Math.cos(1.3)} ${R * Math.sin(1.3)}`}
        fill="none"
        stroke="#F26B3A"
        strokeWidth={1.4}
        strokeLinecap="round"
      />
      <circle cx={R * Math.cos(1.3)} cy={R * Math.sin(1.3)} r={2.6} fill="#F26B3A" />
    </Box>
  );
}

/** Home's lead card: what the platform governs, and the way to add something to it. */
export function HomeHero({ onAdd }: { onAdd: () => void }) {
  return (
    <Card
      variant="outlined"
      sx={(theme) => ({
        height: "100%",
        position: "relative",
        overflow: "hidden",
        borderColor: alpha(theme.palette.primary.main, 0.3),
        backgroundImage: `radial-gradient(ellipse at 0% 0%, ${alpha(theme.palette.primary.main, 0.1)} 0%, transparent 45%)`,
      })}
    >
      <Stack
        direction={{ xs: "column", md: "row" }}
        alignItems="center"
        spacing={4}
        sx={{ height: "100%", px: { xs: 3, md: 6 }, py: { xs: 3, md: 3.5 } }}
      >
        <Stack spacing={2} sx={{ flex: 1.25, minWidth: 0, maxWidth: 760 }}>
          <Typography
            variant="overline"
            color="primary"
            sx={{ fontWeight: 600, letterSpacing: "0.16em", lineHeight: 1.5 }}
          >
            Start here
          </Typography>
          <Typography variant="h2" component="h2" sx={{ fontWeight: 600, maxWidth: 560 }}>
            Govern every agent and
            <br />
            AI service
          </Typography>
          <Typography variant="body1" color="text.secondary">
            Bring in agents wherever they run, on the platform or hosted elsewhere. Connect them
            to models and MCP tools, then trace, evaluate, and control every run.
          </Typography>
          <Stack direction="row" alignItems="center" spacing={2} sx={{ whiteSpace: "nowrap" }}>
            <Typography variant="body2">Supports</Typography>
            <Stack direction="row" alignItems="center" spacing={0.75} sx={{ color: "primary.main" }}>
              <Cloud size={16} aria-hidden />
              <Typography variant="body2" color="inherit">
                Platform-hosted
              </Typography>
            </Stack>
            <Stack direction="row" alignItems="center" spacing={0.75} sx={{ color: "primary.main" }}>
              <Globe size={16} aria-hidden />
              <Typography variant="body2" color="inherit">
                Externally hosted
              </Typography>
            </Stack>
          </Stack>
          <Box sx={{ pt: 1 }}>
            <Button
              variant="contained"
              size="large"
              startIcon={<Plus size={18} />}
              onClick={onAdd}
              aria-haspopup="dialog"
            >
              Add agent or AI service
            </Button>
          </Box>
        </Stack>
        <Box
          sx={{
            flex: 1,
            display: { xs: "none", md: "flex" },
            justifyContent: "flex-end",
            alignItems: "center",
          }}
        >
          <HeroGlobe />
        </Box>
      </Stack>
    </Card>
  );
}
